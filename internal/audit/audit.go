package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mcpmerge"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/skills"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

const (
	PolicyDirName  = ".csaw"
	PolicyFileName = "policy.yml"
)

const DefaultPolicyTemplate = `# csaw project policy
#
# Keep project-owned context in the repo. Use this file for context that must be
# composed, pinned, blocked, or audited as local state.

# Sources that must be mounted before work starts.
#
# A string checks only the source name:
#   - team
#
# An object can also require the configured source URL and project pin. The
# ref is the csaw project pin set by "csaw pin <source>@<ref>"; audit does not
# infer it from the source checkout's current branch.
required_sources: []
#  - name: client-acme
#    url: git@example.com:org/client-acme-ai.git
#    ref: main

# Sources that must not be active in this project. Glob patterns are supported.
blocked_sources: []
#  - other-client-*
#  - personal-experimental

# The only repositories context may come from. When this list is not empty,
# every active source must match an entry. Entries are repository URLs in any
# form, or "host/path" globs. A source with no remote URL (a plain local
# directory) is matched as local:<source name>.
allowed_sources: []
#  - git@example.com:org/client-acme-ai.git
#  - example.com/org/*
#  - local:personal

# Artifact kinds that must not be mounted. Valid values:
# instructions, rules, agents, skills, hooks, mcp, ignore.
blocked_kinds: []
#  - mcp
#  - agents

# Mounted project paths that must not be active. Glob patterns are supported.
blocked_paths: []
#  - .mcp.json
#  - .claude/agents/**

# Artifact kinds that must be mounted. Valid values:
# instructions, rules, agents, skills, hooks, mcp, ignore.
required_kinds: []
#  - instructions
#  - rules

# Require a .csaw/lock.yml that git tracks and that the mounted context
# matches. csaw writes the lock on every mount and update; commit it with
# "git add -f .csaw/lock.yml". Audit then reports lock.untracked when it is
# not committed, lock.unmounted when nothing is mounted, and lock.mismatch
# when the mounted files or source commits differ from it.
require_lock: false

# The most context the mount may ask an agent to read, in tokens by csaw's
# fixed estimate: a token for every four bytes, the number csaw status
# shows. max_always_tokens limits the part a tool reads at the start of
# every session (instructions and rules). 0 sets no limit.
max_context_tokens: 0
max_always_tokens: 0
`

type Severity string

const (
	SeverityOK    Severity = "ok"
	SeverityWarn  Severity = "warn"
	SeverityError Severity = "error"
)

type SourceRequirement struct {
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
	Ref  string `json:"ref,omitempty"`
}

type Policy struct {
	RequiredSources []SourceRequirement `json:"required_sources,omitempty"`
	BlockedSources  []string            `json:"blocked_sources,omitempty"`
	// AllowedSources, when not empty, lists the only repositories context
	// may come from: URLs in any form or "host/path" globs, and
	// "local:<name>" for a source with no remote URL.
	AllowedSources []string     `json:"allowed_sources,omitempty"`
	BlockedKinds   []mount.Kind `json:"blocked_kinds,omitempty"`
	BlockedPaths   []string     `json:"blocked_paths,omitempty"`
	RequiredKinds  []mount.Kind `json:"required_kinds,omitempty"`
	// RequireLock requires a .csaw/lock.yml that git tracks and that the
	// mounted context matches.
	RequireLock bool `json:"require_lock,omitempty"`
	// MaxContextTokens, when above zero, is the most context the mount
	// may hold, by the fixed estimate of internal/budget. MaxAlwaysTokens
	// limits the part read at the start of every session.
	MaxContextTokens int64 `json:"max_context_tokens,omitempty"`
	MaxAlwaysTokens  int64 `json:"max_always_tokens,omitempty"`
	// UnknownKeys are top-level keys this csaw does not understand. They
	// are reported rather than rejected so a policy written for a newer
	// csaw still loads, and a misspelled key does not pass silently.
	UnknownKeys []string `json:"-"`
}

// What a report describes.
const (
	// SubjectMount is the context mounted in the project on this machine.
	SubjectMount = "mount"
	// SubjectLock is .csaw/lock.yml alone, with nothing mounted.
	SubjectLock = "lock"
)

type Finding struct {
	ID       string   `json:"id"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	Source   string   `json:"source,omitempty"`
	Kind     string   `json:"kind,omitempty"`
	Path     string   `json:"path,omitempty"`
	Detail   string   `json:"detail,omitempty"`
	// Policy is "org" for a finding that comes from an organization
	// policy, and empty for every other.
	Policy string `json:"policy,omitempty"`
	// Layer says which organization policy that is: its place in
	// Report.OrgPolicies, counted from 1, and 0 for every other finding.
	// It is for csaw's own commands and is not part of the JSON.
	Layer int `json:"-"`
}

type Report struct {
	ProjectRoot string `json:"project_root"`
	// Subject is SubjectMount or SubjectLock.
	Subject     string `json:"subject"`
	PolicyPath  string `json:"policy_path,omitempty"`
	PolicyFound bool   `json:"policy_found"`
	// PolicyGiven reports that the policy was named on the command line
	// and read in place of the project's own.
	PolicyGiven bool `json:"policy_given,omitempty"`
	// OrgPolicies lists the organization policies the context was also
	// held to.
	OrgPolicies []string `json:"org_policies,omitempty"`
	Mounted     int      `json:"mounted"`
	// LockDigest is the digest of .csaw/lock.yml, when there is one.
	LockDigest string `json:"lock_digest,omitempty"`
	// Budget is how much context the mount, or the lock, asks an agent to
	// read.
	Budget   *budget.Report `json:"budget,omitempty"`
	Findings []Finding      `json:"findings"`
}

type InitOptions struct {
	Force bool
}

func InitPolicy(projectRoot string, options InitOptions) (string, bool, error) {
	existing, found, err := ExistingPolicyPath(projectRoot)
	if err != nil {
		return "", false, err
	}
	if found && !options.Force {
		return "", false, fmt.Errorf("%s already exists; rerun with --force to overwrite", existing)
	}

	// The policy directory is part of the project and may have arrived
	// as a link; the template is written only inside the project.
	relative := PolicyDirName + "/" + PolicyFileName
	created := true
	if found {
		relative = PolicyDirName + "/" + filepath.Base(existing)
		created = false
	}
	target, err := workspace.ProjectPath(projectRoot, relative)
	if err != nil {
		return "", false, err
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", false, err
	}
	if err := runtime.WriteFileAtomic(target, []byte(DefaultPolicyTemplate), 0o644); err != nil {
		return "", false, err
	}
	return target, created, nil
}

// sourceFact is what the policy checks need to know about one source.
type sourceFact struct {
	// URL is the repository the source's files came from; empty for a
	// plain local directory.
	URL string
	// Ref is the branch, tag, or commit the source was asked to track for
	// this project; empty means none was requested.
	Ref string
}

// Options adjusts an audit.
type Options struct {
	// PolicyPath, when set, names a policy file that is read in place of
	// the project's own .csaw/policy.yml. A project's policy arrives
	// through the same pull request as the lock it is checked against, so
	// whoever changes one can change the other. A policy kept somewhere
	// that pull request cannot write (the base branch, a repository the
	// organization owns) holds the project to rules it cannot loosen.
	PolicyPath string
	// ExpectDigest, when set, is the digest the lock must have, as
	// lock.ParseDigest returns it.
	ExpectDigest string
}

// loadPolicyFor returns the policy an audit checks against: the one the
// options name, or else the project's own.
func loadPolicyFor(projectRoot string, options Options) (Policy, string, bool, error) {
	if options.PolicyPath == "" {
		return LoadPolicy(projectRoot)
	}
	given, err := filepath.Abs(options.PolicyPath)
	if err != nil {
		return Policy{}, "", false, err
	}
	content, err := runtime.ReadFileNoLink(given)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return Policy{}, "", false, fmt.Errorf("there is no policy file at %s", given)
	case errors.Is(err, runtime.ErrNotPlainFile):
		return Policy{}, "", false, fmt.Errorf("%w. csaw reads a policy only from a plain file", err)
	case err != nil:
		return Policy{}, "", false, err
	}
	policy, err := parsePolicy(content)
	if err != nil {
		return Policy{}, "", false, fmt.Errorf("%s: %w", given, err)
	}
	return policy, given, true, nil
}

// Run audits the context mounted in the project on this machine.
func Run(projectRoot string, paths runtime.Paths) (Report, error) {
	return RunWith(projectRoot, paths, Options{})
}

// RunWith is Run with options.
func RunWith(projectRoot string, paths runtime.Paths, options Options) (Report, error) {
	policy, policyPath, policyFound, err := loadPolicyFor(projectRoot, options)
	if err != nil {
		return Report{}, err
	}

	orgs, err := loadOrgPolicies()
	if err != nil {
		return Report{}, err
	}

	statuses, err := mountedStatuses(projectRoot, paths)
	if err != nil {
		return Report{}, err
	}

	report := Report{
		ProjectRoot: projectRoot,
		Subject:     SubjectMount,
		PolicyPath:  policyPath,
		PolicyFound: policyFound,
		PolicyGiven: options.PolicyPath != "",
		Mounted:     len(statuses),
	}
	report.addPolicyFindings(policy, policyPath, policyFound, "audit can check that mounted files are healthy, but nothing says which sources and kinds this project allows; csaw audit --init writes a policy to fill in")

	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Report{}, err
	}
	infos, err := lock.SourceInfos(context.Background(), git.ExecGit{}, paths, projectRoot)
	if err != nil {
		return Report{}, err
	}
	// The lock is checked first because its result decides how a source
	// that has moved on is reported, but its findings are listed after
	// mount health as before.
	lockReport := Report{Subject: SubjectMount}
	settled, err := lockReport.checkLock(projectRoot, state, infos, anyRequiresLock(policy, orgs), len(statuses))
	if err != nil {
		return Report{}, err
	}
	locked, lockFound, err := lock.Read(projectRoot)
	if err != nil {
		return Report{}, err
	}
	if lockFound {
		report.LockDigest = lock.Digest(locked)
	}
	lockReport.checkDigest(options.ExpectDigest, locked, lockFound)
	// The budget is of what is mounted, which is what an agent reads:
	// personal files count, and the files they are mounted over do not.
	var context budget.Report
	if len(state.Entries) > 0 {
		mounted, err := lock.OfEverythingMounted(state, infos)
		if err != nil {
			return Report{}, err
		}
		context = budget.OfMount(projectRoot, mounted)
		report.Budget = &context
	}
	report.checkMountHealth(statuses, settled)
	report.checkSkills(statuses)
	report.Findings = append(report.Findings, lockReport.Findings...)
	report.checkPersonal(state)
	// MCP servers merged into a tool's own settings file are context from
	// a source like any mounted file, and the rules apply to them.
	statuses = append(statuses[:len(statuses):len(statuses)], report.checkMergedMCP(projectRoot)...)
	report.checkCheckouts(paths, statuses)
	if policyFound {
		// A source is described by what was recorded when its files were
		// mounted; sources as configured now fill in for anything older.
		facts := make(map[string]sourceFact, len(infos))
		for name, info := range infos {
			facts[name] = sourceFact{URL: info.URL, Ref: info.RefRequested}
		}
		for _, source := range state.Sources {
			facts[source.Name] = sourceFact{URL: source.URL, Ref: source.RefRequested}
		}
		report.checkPolicy(policy, statuses, facts)
		report.checkBudget(policy, context)
	}
	if len(orgs) > 0 {
		facts := make(map[string]sourceFact, len(infos))
		for name, info := range infos {
			facts[name] = sourceFact{URL: info.URL, Ref: info.RefRequested}
		}
		for _, source := range state.Sources {
			facts[source.Name] = sourceFact{URL: source.URL, Ref: source.RefRequested}
		}
		report.checkOrgPolicies(orgs, statuses, facts, context)
	}

	return report, nil
}

// RunLock audits .csaw/lock.yml against the project policy without looking
// at what is mounted. It needs no sources and no network, so it suits CI:
// it answers whether the context the project has committed to is allowed.
func RunLock(projectRoot string) (Report, error) {
	return RunLockWith(projectRoot, Options{})
}

// RunLockWith is RunLock with options.
func RunLockWith(projectRoot string, options Options) (Report, error) {
	policy, policyPath, policyFound, err := loadPolicyFor(projectRoot, options)
	if err != nil {
		return Report{}, err
	}
	orgs, err := loadOrgPolicies()
	if err != nil {
		return Report{}, err
	}
	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return Report{}, err
	}

	report := Report{
		ProjectRoot: projectRoot,
		Subject:     SubjectLock,
		PolicyPath:  policyPath,
		PolicyFound: policyFound,
		PolicyGiven: options.PolicyPath != "",
		Mounted:     len(locked.Entries),
	}
	report.addPolicyFindings(policy, policyPath, policyFound, "audit can check that the lock is well formed, but nothing says which sources and kinds this project allows; csaw audit --init writes a policy to fill in")

	if !found {
		report.add(Finding{
			ID:       "lock.missing",
			Severity: SeverityError,
			Message:  "no project lock found",
			Path:     lock.RelPath,
			Detail:   "mount a profile with csaw use, then commit the lock with git add -f " + lock.RelPath,
		})
		report.checkDigest(options.ExpectDigest, locked, false)
		return report, nil
	}
	report.LockDigest = lock.Digest(locked)
	context := budget.Of(locked)
	report.Budget = &context
	report.add(Finding{
		ID:       "lock.loaded",
		Severity: SeverityOK,
		Message:  fmt.Sprintf("lock loaded: %d file(s) from %d source(s)", len(locked.Entries), len(locked.Sources)),
		Path:     lock.RelPath,
	})
	report.checkLockValid(locked)
	report.checkLockTracked(projectRoot, anyRequiresLock(policy, orgs))
	report.checkLockShareable(locked)
	report.checkDigest(options.ExpectDigest, locked, true)

	statuses := make([]drift.Status, 0, len(locked.Entries))
	for _, entry := range locked.Entries {
		statuses = append(statuses, drift.Status{RelativePath: entry.Path, SourceName: entry.Source, Healthy: true})
	}
	facts := make(map[string]sourceFact, len(locked.Sources))
	for _, source := range locked.Sources {
		facts[source.Name] = sourceFact{URL: source.URL, Ref: source.RefRequested}
	}
	if policyFound {
		report.checkPolicy(policy, statuses, facts)
		report.checkBudget(policy, context)
	}
	report.checkOrgPolicies(orgs, statuses, facts, context)
	return report, nil
}

func (r *Report) addPolicyFindings(policy Policy, policyPath string, found bool, missingDetail string) {
	if !found {
		r.add(Finding{
			ID:       "policy.missing",
			Severity: SeverityWarn,
			Message:  "no project policy found",
			Path:     filepath.ToSlash(filepath.Join(PolicyDirName, PolicyFileName)),
			Detail:   missingDetail,
		})
		return
	}
	loaded := Finding{
		ID:       "policy.loaded",
		Severity: SeverityOK,
		Message:  "project policy loaded",
		Path:     policyPath,
	}
	if r.PolicyGiven {
		loaded.Message = "policy given with --policy loaded"
		loaded.Detail = "the project's own " + filepath.ToSlash(filepath.Join(PolicyDirName, PolicyFileName)) + ", if it has one, is not read"
	}
	r.add(loaded)
	for _, key := range policy.UnknownKeys {
		r.add(Finding{
			ID:       "policy.unknown_key",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("policy key %q is not one csaw checks", key),
			Path:     policyPath,
			Detail:   "known keys: " + strings.Join(policyKeys, ", "),
		})
	}
	// The starter policy csaw audit --init writes has every list empty. Left
	// that way it checks nothing, and an audit that passes against it reads
	// the same as one that passes against a policy with rules.
	if policy.setsNoRules() {
		r.add(Finding{
			ID:       "policy.empty",
			Severity: SeverityWarn,
			Message:  "the policy sets no rules, so nothing is checked against it",
			Path:     policyPath,
			Detail:   "set at least one of: " + strings.Join(policyKeys, ", "),
		})
	}
}

// setsNoRules reports whether a policy asks for nothing: every list empty
// and require_lock off.
func (p Policy) setsNoRules() bool {
	return len(p.RequiredSources) == 0 && len(p.BlockedSources) == 0 && len(p.AllowedSources) == 0 &&
		len(p.BlockedKinds) == 0 && len(p.BlockedPaths) == 0 && len(p.RequiredKinds) == 0 && !p.RequireLock &&
		p.MaxContextTokens == 0 && p.MaxAlwaysTokens == 0
}

// checkPolicy applies every policy rule to the active entries. facts
// describes the sources those entries came from.
func (r *Report) checkPolicy(policy Policy, statuses []drift.Status, facts map[string]sourceFact) {
	r.checkRequiredSources(policy.RequiredSources, statuses, facts)
	r.checkBlockedSources(policy.BlockedSources, statuses)
	r.checkAllowedSources(policy.AllowedSources, statuses, facts)
	r.checkBlockedKinds(policy.BlockedKinds, statuses)
	r.checkBlockedPaths(policy.BlockedPaths, statuses)
	r.checkRequiredKinds(policy.RequiredKinds, statuses)
}

func LoadPolicy(projectRoot string) (Policy, string, bool, error) {
	candidate, found, err := ExistingPolicyPath(projectRoot)
	if err != nil {
		return Policy{}, "", false, err
	}
	if !found {
		return Policy{}, "", false, nil
	}

	// Like the lock, the policy arrives through git, and a link in its
	// place is not read: the rules a project is held to are the ones in
	// the project.
	content, err := runtime.ReadFileNoLink(candidate)
	if err != nil {
		if errors.Is(err, runtime.ErrNotPlainFile) {
			return Policy{}, "", false, fmt.Errorf("%w. csaw reads a policy only from a file of the project's own", err)
		}
		return Policy{}, "", false, err
	}

	policy, err := parsePolicy(content)
	if err != nil {
		return Policy{}, "", false, fmt.Errorf("%s: %w", candidate, err)
	}
	return policy, candidate, true, nil
}

func ExistingPolicyPath(projectRoot string) (string, bool, error) {
	candidates := []string{
		filepath.Join(projectRoot, PolicyDirName, PolicyFileName),
		filepath.Join(projectRoot, PolicyDirName, "policy.yaml"),
	}

	for _, candidate := range candidates {
		// Not followed: a link that leads nowhere is still a policy file
		// someone put there, and not the same as no policy.
		_, err := os.Lstat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", false, err
		}
		return candidate, true, nil
	}

	return "", false, nil
}

// policyKeys are the top-level keys of a policy file.
var policyKeys = []string{"required_sources", "blocked_sources", "allowed_sources", "blocked_kinds", "blocked_paths", "required_kinds", "require_lock", "max_context_tokens", "max_always_tokens"}

// tokenLimit reads one of the context limits: a whole number, zero for no
// limit.
func tokenLimit(key string, value any) (int64, error) {
	var limit int64
	switch number := value.(type) {
	case int:
		limit = int64(number)
	case int64:
		limit = number
	case uint64:
		limit = int64(number)
	default:
		return 0, fmt.Errorf("%s: expected a whole number of tokens, got %v", key, value)
	}
	if limit < 0 {
		return 0, fmt.Errorf("%s: expected zero (no limit) or more, got %d", key, limit)
	}
	return limit, nil
}

func parsePolicy(content []byte) (Policy, error) {
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(runtime.StripBOM(string(content))), &raw); err != nil {
		// A file that is good YAML and not a set of named rules (a bare
		// list, a line of text) gets its own message in place of the
		// YAML library's about types.
		var anything any
		if yaml.Unmarshal([]byte(runtime.StripBOM(string(content))), &anything) == nil && anything != nil {
			if _, named := anything.(map[string]any); !named {
				return Policy{}, fmt.Errorf("a policy is a set of named rules (%s), and this file holds something else at its top level", strings.Join(policyKeys, ", "))
			}
		}
		return Policy{}, err
	}

	var policy Policy
	var err error

	known := make(map[string]bool, len(policyKeys))
	for _, key := range policyKeys {
		known[key] = true
	}
	for key := range raw {
		if !known[key] {
			policy.UnknownKeys = append(policy.UnknownKeys, key)
		}
	}
	sort.Strings(policy.UnknownKeys)

	if value, ok := raw["required_sources"]; ok {
		policy.RequiredSources, err = normalizeSourceRequirements(value)
		if err != nil {
			return Policy{}, fmt.Errorf("required_sources: %w", err)
		}
	}

	if value, ok := raw["blocked_sources"]; ok {
		policy.BlockedSources, err = normalizeStringList(value)
		if err != nil {
			return Policy{}, fmt.Errorf("blocked_sources: %w", err)
		}
		for _, pattern := range policy.BlockedSources {
			if _, err := path.Match(pattern, ""); err != nil {
				return Policy{}, fmt.Errorf("blocked_sources: invalid pattern %q: %w", pattern, err)
			}
		}
	}

	if value, ok := raw["allowed_sources"]; ok {
		policy.AllowedSources, err = normalizeStringList(value)
		if err != nil {
			return Policy{}, fmt.Errorf("allowed_sources: %w", err)
		}
		for _, pattern := range policy.AllowedSources {
			if _, err := doublestar.Match(allowedSourcePattern(pattern), ""); err != nil {
				return Policy{}, fmt.Errorf("allowed_sources: invalid pattern %q: %w", pattern, err)
			}
		}
	}

	if value, ok := raw["blocked_kinds"]; ok {
		policy.BlockedKinds, err = normalizeKindList("blocked_kinds", value)
		if err != nil {
			return Policy{}, err
		}
	}

	if value, ok := raw["blocked_paths"]; ok {
		policy.BlockedPaths, err = normalizePathPatterns(value)
		if err != nil {
			return Policy{}, fmt.Errorf("blocked_paths: %w", err)
		}
	}

	if value, ok := raw["required_kinds"]; ok {
		policy.RequiredKinds, err = normalizeKindList("required_kinds", value)
		if err != nil {
			return Policy{}, err
		}
	}

	if value, ok := raw["require_lock"]; ok {
		flag, isBool := value.(bool)
		if !isBool {
			return Policy{}, fmt.Errorf("require_lock: expected true or false, got %v", value)
		}
		policy.RequireLock = flag
	}

	if value, ok := raw["max_context_tokens"]; ok {
		if policy.MaxContextTokens, err = tokenLimit("max_context_tokens", value); err != nil {
			return Policy{}, err
		}
	}
	if value, ok := raw["max_always_tokens"]; ok {
		if policy.MaxAlwaysTokens, err = tokenLimit("max_always_tokens", value); err != nil {
			return Policy{}, err
		}
	}

	return policy, nil
}

func normalizeKindList(field string, value any) ([]mount.Kind, error) {
	rawKinds, err := normalizeStringList(value)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", field, err)
	}

	kinds := make([]mount.Kind, 0, len(rawKinds))
	for _, rawKind := range rawKinds {
		kind, err := mount.ParseKind(rawKind)
		if err != nil {
			return nil, err
		}
		kinds = append(kinds, kind)
	}
	return kinds, nil
}

func normalizePathPatterns(value any) ([]string, error) {
	patterns, err := normalizeStringList(value)
	if err != nil {
		return nil, err
	}

	normalized := make([]string, 0, len(patterns))
	for _, pattern := range patterns {
		pattern = runtime.NormalizeRegistryPath(pattern)
		if pattern == "" || pattern == "." {
			return nil, errors.New("path pattern cannot be empty")
		}
		// Paths are counted from the project root. A leading slash, as
		// .gitignore writes "at the root", matched nothing here, and the
		// rule then passed every audit.
		if strings.HasPrefix(pattern, "/") {
			return nil, fmt.Errorf("%q starts with a slash. Paths here are counted from the project root already: write %q", pattern, strings.TrimLeft(pattern, "/"))
		}
		if pattern == ".." || strings.HasPrefix(pattern, "../") || strings.Contains(pattern, "/../") || strings.HasSuffix(pattern, "/..") {
			return nil, fmt.Errorf("%q leads out of the project, where nothing is mounted", pattern)
		}
		if _, err := doublestar.PathMatch(pattern, ""); err != nil {
			return nil, fmt.Errorf("invalid pattern %q: %w", pattern, err)
		}
		normalized = append(normalized, pattern)
	}
	return normalized, nil
}

func normalizeSourceRequirements(value any) ([]SourceRequirement, error) {
	list, ok := value.([]any)
	if !ok {
		return nil, errors.New("expected a list")
	}

	requirements := make([]SourceRequirement, 0, len(list))
	for _, item := range list {
		switch typed := item.(type) {
		case string:
			name := strings.TrimSpace(typed)
			if name == "" {
				return nil, errors.New("source name cannot be empty")
			}
			requirements = append(requirements, SourceRequirement{Name: name})
		case map[string]any:
			requirement, err := normalizeSourceRequirementMap(typed)
			if err != nil {
				return nil, err
			}
			requirements = append(requirements, requirement)
		case map[any]any:
			converted := make(map[string]any, len(typed))
			for key, value := range typed {
				text, ok := key.(string)
				if !ok {
					return nil, errors.New("source requirement field names must be strings")
				}
				converted[text] = value
			}
			requirement, err := normalizeSourceRequirementMap(converted)
			if err != nil {
				return nil, err
			}
			requirements = append(requirements, requirement)
		default:
			return nil, errors.New("expected source names or objects")
		}
	}

	return requirements, nil
}

func normalizeSourceRequirementMap(value map[string]any) (SourceRequirement, error) {
	var requirement SourceRequirement
	for key, raw := range value {
		text, ok := raw.(string)
		if !ok {
			return SourceRequirement{}, fmt.Errorf("%s must be a string", key)
		}
		switch key {
		case "name":
			requirement.Name = strings.TrimSpace(text)
		case "url":
			requirement.URL = strings.TrimSpace(text)
		case "ref":
			requirement.Ref = strings.TrimSpace(text)
		default:
			return SourceRequirement{}, fmt.Errorf("unknown source requirement field %q", key)
		}
	}
	if requirement.Name == "" {
		return SourceRequirement{}, errors.New("source requirement missing name")
	}
	return requirement, nil
}

func normalizeStringList(value any) ([]string, error) {
	list, ok := value.([]any)
	if !ok {
		return nil, errors.New("expected a list")
	}

	values := make([]string, 0, len(list))
	for _, item := range list {
		text, ok := item.(string)
		if !ok {
			return nil, errors.New("expected list items to be strings")
		}
		text = strings.TrimSpace(text)
		if text == "" {
			return nil, errors.New("list items cannot be empty")
		}
		values = append(values, text)
	}
	return values, nil
}

func mountedStatuses(projectRoot string, paths runtime.Paths) ([]drift.Status, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return nil, err
	}
	if len(state.Entries) > 0 {
		return drift.InspectMountState(projectRoot, state, linkmode.Detect()), nil
	}

	links, err := workspace.FindMountedLinks(projectRoot, paths.Root)
	if err != nil {
		return nil, err
	}
	return drift.InspectLinks(links), nil
}

// checkMountHealth reports mounted files that are not what csaw put there.
//
// A file whose source has since changed is a different matter: the project
// still holds exactly what was mounted. Without a committed lock that is
// worth a warning, since nothing else says which version is wanted. With
// one that the mount matches (lockSettles), the lock is the answer and a
// newer source is only an update on offer.
func (r *Report) checkMountHealth(statuses []drift.Status, lockSettles bool) {
	if len(statuses) == 0 {
		r.add(Finding{
			ID:       "mount.none",
			Severity: SeverityWarn,
			Message:  "no active csaw context found",
			Detail:   "mount a profile with csaw use <profile>, or run csaw sync if the project has a lock",
		})
		return
	}

	flagged, behind := 0, 0
	for _, status := range statuses {
		if status.Healthy {
			continue
		}
		if status.SourceOnly() {
			behind++
			if lockSettles {
				continue
			}
			flagged++
			message := "the source has a newer version of this file; csaw update takes it"
			if status.Issue == drift.IssueMissingSource {
				message = "this file's source is gone; the mounted copy is intact"
			}
			r.add(Finding{
				ID:       "mount.stale",
				Severity: SeverityWarn,
				Message:  message,
				Source:   status.SourceName,
				Path:     status.RelativePath,
				Detail:   status.Issue,
			})
			continue
		}
		flagged++
		r.add(Finding{
			ID:       "mount.unhealthy",
			Severity: SeverityError,
			Message:  "mounted file needs attention",
			Source:   status.SourceName,
			Path:     status.RelativePath,
			Detail:   status.Issue,
		})
	}
	if flagged == 0 {
		finding := Finding{
			ID:       "mount.healthy",
			Severity: SeverityOK,
			Message:  fmt.Sprintf("%d mounted file(s) healthy", len(statuses)),
		}
		if behind > 0 {
			finding.Detail = fmt.Sprintf("%d have a newer version in their source; csaw update moves the project and its lock forward", behind)
		}
		r.add(finding)
	}
}

// checkCheckouts reports an active source whose checkout on this machine
// is a clone of another repository than the one the source is registered
// at. What is mounted from it came from that repository, whatever the lock
// and the allowlist say about the source's URL. csaw use, update, sync,
// and pull refuse such a checkout; one can still be there under files
// mounted earlier, or be pointed elsewhere by hand afterwards.
func (r *Report) checkCheckouts(paths runtime.Paths, statuses []drift.Status) {
	manager := sources.Manager{Paths: paths, Git: git.ExecGit{}}
	names := make([]string, 0)
	for name := range allSources(statuses) {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		source, err := manager.Get(name)
		if err != nil {
			continue
		}
		foreign := manager.ForeignCheckout(context.Background(), source)
		if foreign == nil {
			continue
		}
		r.add(Finding{
			ID:       "source.checkout.foreign",
			Severity: SeverityError,
			Message:  fmt.Sprintf("csaw's checkout of source %q is a clone of %s, not of %s, where the source is registered", name, foreign.Origin, foreign.URL),
			Source:   name,
			Detail:   fmt.Sprintf("what is mounted from %s cannot be traced to its registered repository; csaw pull %s replaces the checkout with a clone of that repository, or says what the checkout holds that is not pushed", name, name),
		})
	}
}

// checkMergedMCP reports the MCP servers csaw mcp sync merged into a
// tool's settings file. No mount record or lock lists them, so without
// this an audit passed over servers csaw itself had put there, and a
// policy that blocks MCP, or allows only some sources, said nothing. It
// returns each section as an active entry for the policy checks.
func (r *Report) checkMergedMCP(projectRoot string) []drift.Status {
	var active []drift.Status
	for _, merged := range mcpmerge.FindMerged(projectRoot) {
		rel := merged.Target.ProjectPath
		if merged.Err != nil {
			r.add(Finding{
				ID:       "mcp.merged.edited",
				Severity: SeverityWarn,
				Message:  fmt.Sprintf("%s has the start of a csaw-managed section and no end, so csaw cannot tell which MCP servers it holds", rel),
				Path:     rel,
				Kind:     string(mount.KindMCP),
			})
			continue
		}
		source := merged.Section.Source
		if source == "" {
			source = "unknown"
		}
		r.add(Finding{
			ID:       "mcp.merged",
			Severity: SeverityOK,
			Message:  fmt.Sprintf("%s merged into %s by csaw mcp sync", merged.Summary(), rel),
			Path:     rel,
			Source:   source,
			Kind:     string(mount.KindMCP),
			Detail:   strings.Join(merged.Section.Servers, ", "),
		})
		if merged.Section.Edited {
			r.add(Finding{
				ID:       "mcp.merged.edited",
				Severity: SeverityWarn,
				Message:  fmt.Sprintf("the csaw-managed section in %s was edited by hand, so it is not what source %q gave", rel, source),
				Path:     rel,
				Source:   source,
				Kind:     string(mount.KindMCP),
				Detail:   fmt.Sprintf("csaw mcp sync %s --from %s --apply --force writes the source's servers again; a server of your own goes outside the section", merged.Target.Name, source),
			})
		}
		active = append(active, drift.Status{Healthy: true, RelativePath: rel, SourceName: source, Merge: true})
	}
	return active
}

// checkSkills validates every mounted skill directory name and SKILL.md
// frontmatter name against the Agent Skills rules, catching hand-placed
// skills csaw did not mount as well as mounted ones.
func (r *Report) checkSkills(statuses []drift.Status) {
	for _, status := range statuses {
		rel := filepath.ToSlash(status.RelativePath)
		if filepath.Base(rel) != "SKILL.md" {
			continue
		}
		segments := strings.Split(rel, "/")
		if len(segments) < 3 || segments[len(segments)-3] != "skills" {
			continue
		}
		name := segments[len(segments)-2]
		if err := skills.Validate(name, status.FullPath); err != nil {
			r.add(Finding{
				ID:       "skill.invalid",
				Severity: SeverityWarn,
				Message:  "skill will be skipped by Claude Code and Codex",
				Kind:     string(mount.KindSkill),
				Path:     rel,
				Detail:   err.Error(),
			})
		}
	}
}

// checkLock compares .csaw/lock.yml with what is mounted now. It reports
// whether the lock settles what should be mounted: git tracks it and the
// mount matches it.
func (r *Report) checkLock(projectRoot string, state workspace.MountState, infos map[string]lock.SourceInfo, required bool, mounted int) (bool, error) {
	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return false, err
	}
	if !found {
		// With nothing mounted and no lock asked for, there is nothing to
		// say: mount.none already warns.
		if mounted == 0 && !required {
			return false, nil
		}
		severity := SeverityWarn
		detail := "run csaw use or csaw mount to write it, then commit it to pin the mounted context"
		if required {
			severity = SeverityError
			detail = "policy sets require_lock; " + detail
		}
		r.add(Finding{
			ID:       "lock.missing",
			Severity: severity,
			Message:  "no project lock found",
			Path:     lock.RelPath,
			Detail:   detail,
		})
		return false, nil
	}

	r.checkLockValid(locked)

	// Only a lock that others will read needs sources they can fetch.
	tracked := r.checkLockTracked(projectRoot, required)
	if tracked {
		r.checkLockShareable(locked)
	}

	if mounted == 0 {
		severity := SeverityWarn
		detail := "run csaw sync to mount what the lock describes"
		if required {
			severity = SeverityError
			detail = "policy sets require_lock; " + detail
		}
		r.add(Finding{
			ID:       "lock.unmounted",
			Severity: severity,
			Message:  "the project has a lock but nothing is mounted",
			Path:     lock.RelPath,
			Detail:   detail,
		})
		return false, nil
	}

	current, err := lock.FromStateToCompare(state, infos)
	if err != nil {
		return false, err
	}
	if diffs := lock.Diff(locked, current); len(diffs) > 0 {
		r.add(Finding{
			ID:       "lock.mismatch",
			Severity: SeverityError,
			Message:  fmt.Sprintf("mounted context differs from the lock in %d way(s)", len(diffs)),
			Path:     lock.RelPath,
			Detail:   strings.Join(diffs, "; ") + "; csaw sync restores the locked context, csaw update moves the lock forward",
		})
		return false, nil
	}
	match := Finding{
		ID:       "lock.match",
		Severity: SeverityOK,
		Message:  "mounted context matches the lock",
		Path:     lock.RelPath,
	}
	if state.HasPersonal() {
		// The lock was compared with everything but the personal files,
		// and the finding says so: personal.mounted and personal.covers
		// list them.
		match.Detail = "personal files are not in a lock and were left out of the comparison"
	}
	r.add(match)
	return tracked, nil
}

// checkPersonal says what in the project comes from a personal source. A
// lock describes none of it, so this is the one place it is listed. Such a
// file is held to the policy like any other: the rules about sources, kinds
// and paths look at every mounted file.
//
// A personal file beside the locked ones adds to what an agent reads. One
// mounted over a locked file replaces what the team wrote for that path on
// this machine, which is a warning: it is allowed, and a source that does
// not want it for a file protects the file.
func (r *Report) checkPersonal(state workspace.MountState) {
	mounted := map[string][]string{}
	covering := map[string][]string{}
	for _, entry := range state.Entries {
		if !entry.Personal {
			continue
		}
		mounted[entry.SourceName] = append(mounted[entry.SourceName], entry.RelativePath)
		if under, covered := state.CoveredAt(entry.RelativePath); covered {
			covering[entry.SourceName] = append(covering[entry.SourceName], fmt.Sprintf("%s (over %s)", entry.RelativePath, under.SourceName))
		}
	}
	names := make([]string, 0, len(mounted))
	for name := range mounted {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		paths := mounted[name]
		sort.Strings(paths)
		r.add(Finding{
			ID:       "personal.mounted",
			Severity: SeverityOK,
			Message:  fmt.Sprintf("%d mounted file(s) come from the personal source %s", len(paths), name),
			Source:   name,
			Detail:   "on this machine only, and not in the lock: " + firstFew(paths, 5),
		})
		covered := covering[name]
		if len(covered) == 0 {
			continue
		}
		sort.Strings(covered)
		r.add(Finding{
			ID:       "personal.covers",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("%d file(s) from the personal source %s are mounted over a file the lock describes", len(covered), name),
			Source:   name,
			Detail:   firstFew(covered, 5) + "; the lock still describes the file underneath, and csaw unmount brings it back. A source stops this for a file by listing it under protected in its csaw.yml",
		})
	}
}

// checkLockTracked reports whether git tracks the lock, and adds a finding
// when it does not and the policy requires one. An uncommitted lock is
// private to this machine: csaw rewrites it on every mount, so it always
// matches and proves nothing. When git cannot say (the project is not a
// git checkout, or git is not installed) and the policy requires the lock,
// the audit says the check did not run rather than passing over it.
func (r *Report) checkLockTracked(projectRoot string, required bool) bool {
	tracked, err := lock.Tracked(context.Background(), git.ExecGit{}, projectRoot)
	if err != nil {
		if required {
			r.add(Finding{
				ID:       "lock.tracking_unknown",
				Severity: SeverityWarn,
				Message:  "could not ask git whether the project lock is committed",
				Path:     lock.RelPath,
				Detail:   "policy sets require_lock; run the audit in a git checkout of the project, with git installed",
			})
		}
		return false
	}
	if !tracked && required {
		r.add(Finding{
			ID:       "lock.untracked",
			Severity: SeverityError,
			Message:  "the project lock is not committed",
			Path:     lock.RelPath,
			Detail:   "policy sets require_lock; commit it with git add -f " + lock.RelPath,
		})
	}
	return tracked
}

// checkLockValid reports a lock holding a value csaw sync refuses to act
// on: a source name that is not a name, a commit that is not a commit id,
// a URL or ref git would read as an option, a password in a URL, a path
// that leaves its directory, or a source no file comes from. In review,
// this is what catches a lock edited by hand to make csaw do something
// else.
func (r *Report) checkLockValid(locked lock.File) {
	if err := lock.Validate(locked); err != nil {
		r.add(Finding{
			ID:       "lock.invalid",
			Severity: SeverityError,
			Message:  "the lock holds a value csaw will not act on",
			Path:     lock.RelPath,
			Detail:   err.Error(),
		})
	}
}

// checkLockShareable warns about what would stop another machine from
// reproducing the lock with csaw sync.
func (r *Report) checkLockShareable(locked lock.File) {
	if len(locked.Tools) == 0 {
		r.add(Finding{
			ID:       "lock.tools_missing",
			Severity: SeverityWarn,
			Message:  "the lock does not record which tools it was written for",
			Path:     lock.RelPath,
			Detail:   "it was written by an earlier csaw; run csaw use once to rewrite it so csaw sync can reproduce it",
		})
	}
	for _, source := range locked.Sources {
		if sources.IsLocalURL(source.URL) {
			r.add(Finding{
				ID:       "lock.source.local_url",
				Severity: SeverityWarn,
				Message:  fmt.Sprintf("source %q is fetched from a path, which only exists on machines that share it", source.Name),
				Source:   source.Name,
				Path:     lock.RelPath,
				Detail:   source.URL,
			})
			continue
		}
		if source.URL != "" {
			continue
		}
		r.add(Finding{
			ID:       "lock.source.no_url",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("source %q has no remote URL, so other machines cannot fetch it", source.Name),
			Source:   source.Name,
			Path:     lock.RelPath,
			Detail:   "push the source to a git remote, or keep it out of a shared lock",
		})
	}
}

func (r *Report) checkRequiredSources(requirements []SourceRequirement, statuses []drift.Status, facts map[string]sourceFact) {
	active := healthySources(statuses)
	for _, requirement := range requirements {
		r.checkRequiredSource(requirement, active, facts)
	}
}

func (r *Report) checkRequiredSource(requirement SourceRequirement, active map[string]bool, facts map[string]sourceFact) {
	if !active[requirement.Name] {
		r.add(Finding{
			ID:       "source.required.missing",
			Severity: SeverityError,
			Message:  fmt.Sprintf("required source %q is not active", requirement.Name),
			Source:   requirement.Name,
		})
		return
	}

	r.add(Finding{
		ID:       "source.required.present",
		Severity: SeverityOK,
		Message:  fmt.Sprintf("required source %q is active", requirement.Name),
		Source:   requirement.Name,
	})

	fact, known := facts[requirement.Name]

	if requirement.URL != "" {
		switch {
		case !known || fact.URL == "":
			r.add(Finding{
				ID:       "source.required.metadata_missing",
				Severity: SeverityError,
				Message:  fmt.Sprintf("required source %q is active but its URL is not known", requirement.Name),
				Source:   requirement.Name,
				Detail:   "cannot verify required url",
			})
		case !sources.SameRepo(fact.URL, requirement.URL):
			r.add(Finding{
				ID:       "source.required.url_mismatch",
				Severity: SeverityError,
				Message:  fmt.Sprintf("required source %q URL does not match policy", requirement.Name),
				Source:   requirement.Name,
				Detail:   fmt.Sprintf("expected %s, configured %s", requirement.URL, fact.URL),
			})
		default:
			r.add(Finding{
				ID:       "source.required.url_match",
				Severity: SeverityOK,
				Message:  fmt.Sprintf("required source %q URL matches policy", requirement.Name),
				Source:   requirement.Name,
			})
		}
	}

	if requirement.Ref != "" {
		switch {
		case fact.Ref == "":
			r.add(Finding{
				ID:       "source.required.ref_mismatch",
				Severity: SeverityError,
				Message:  fmt.Sprintf("required source %q pin does not match policy", requirement.Name),
				Source:   requirement.Name,
				Detail:   fmt.Sprintf("expected %s, actual unpinned", requirement.Ref),
			})
		case fact.Ref != requirement.Ref:
			r.add(Finding{
				ID:       "source.required.ref_mismatch",
				Severity: SeverityError,
				Message:  fmt.Sprintf("required source %q pin does not match policy", requirement.Name),
				Source:   requirement.Name,
				Detail:   fmt.Sprintf("expected %s, actual %s", requirement.Ref, fact.Ref),
			})
		default:
			r.add(Finding{
				ID:       "source.required.ref_match",
				Severity: SeverityOK,
				Message:  fmt.Sprintf("required source %q pin matches policy", requirement.Name),
				Source:   requirement.Name,
			})
		}
	}
}

func (r *Report) checkBlockedSources(patterns []string, statuses []drift.Status) {
	if len(patterns) == 0 {
		return
	}

	active := allSources(statuses)
	blocked := make([]string, 0)
	for source := range active {
		if source == "" {
			continue
		}
		for _, pattern := range patterns {
			if sourceMatches(pattern, source) {
				blocked = append(blocked, source)
				r.add(Finding{
					ID:       "source.blocked.active",
					Severity: SeverityError,
					Message:  fmt.Sprintf("blocked source %q is active", source),
					Source:   source,
					Detail:   "matched " + pattern,
				})
				break
			}
		}
	}

	if len(blocked) == 0 {
		r.add(Finding{
			ID:       "source.blocked.clear",
			Severity: SeverityOK,
			Message:  "no blocked sources are active",
		})
	}
}

// checkAllowedSources reports every active source whose repository is not
// on the policy's allowlist. An empty allowlist allows everything.
func (r *Report) checkAllowedSources(patterns []string, statuses []drift.Status, facts map[string]sourceFact) {
	if len(patterns) == 0 {
		return
	}

	active := make([]string, 0)
	for source := range allSources(statuses) {
		active = append(active, source)
	}
	sort.Strings(active)

	unlisted := 0
	for _, source := range active {
		identity := SourceIdentity(source, facts[source].URL)
		if allowedSource(patterns, identity) {
			continue
		}
		unlisted++
		r.add(Finding{
			ID:       "source.allowed.unlisted",
			Severity: SeverityError,
			Message:  fmt.Sprintf("source %q is not on the allowlist", source),
			Source:   source,
			Detail:   identity + " matches no allowed_sources entry",
		})
	}

	if unlisted == 0 {
		r.add(Finding{
			ID:       "source.allowed.clear",
			Severity: SeverityOK,
			Message:  "every active source is on the allowlist",
		})
	}
}

// SourceIdentity is how allowed_sources names a source: its repository as
// "host/path" whatever form the URL was written in, or "local:<name>" when
// it has no remote URL.
func SourceIdentity(name string, url string) string {
	if url == "" {
		return "local:" + name
	}
	return sources.NormalizeRepoURL(url)
}

// allowedSourcePattern puts an allowlist entry in the form identities take.
func allowedSourcePattern(pattern string) string {
	if strings.HasPrefix(pattern, "local:") {
		return pattern
	}
	return sources.NormalizeRepoURL(pattern)
}

func allowedSource(patterns []string, identity string) bool {
	for _, pattern := range patterns {
		pattern = allowedSourcePattern(pattern)
		if pattern == identity {
			return true
		}
		if matched, err := doublestar.Match(pattern, identity); err == nil && matched {
			return true
		}
	}
	return false
}

func (r *Report) checkBlockedKinds(kinds []mount.Kind, statuses []drift.Status) {
	if len(kinds) == 0 {
		return
	}

	blocked := make(map[mount.Kind]bool, len(kinds))
	for _, kind := range kinds {
		blocked[kind] = true
	}

	// One finding per kind, as before, now saying where the kind is.
	var active []mount.Kind
	where := map[mount.Kind][]string{}
	for _, status := range statuses {
		if !inProject(status) {
			continue
		}
		kind := mount.KindOfProjectPath(status.RelativePath)
		if !blocked[kind] {
			continue
		}
		if len(where[kind]) == 0 {
			active = append(active, kind)
		}
		where[kind] = append(where[kind], status.RelativePath)
	}
	for _, kind := range active {
		r.add(Finding{
			ID:       "kind.blocked.active",
			Severity: SeverityError,
			Message:  fmt.Sprintf("blocked kind %q is active", mount.KindLabel(kind)),
			Kind:     string(kind),
			Detail:   firstFew(where[kind], 3),
		})
	}

	if len(active) == 0 {
		r.add(Finding{
			ID:       "kind.blocked.clear",
			Severity: SeverityOK,
			Message:  "no blocked kinds are active",
		})
	}
}

func (r *Report) checkBlockedPaths(patterns []string, statuses []drift.Status) {
	if len(patterns) == 0 {
		return
	}

	blocked := 0
	for _, status := range statuses {
		if !inProject(status) {
			continue
		}
		for _, pattern := range patterns {
			if blockedPathMatches(pattern, status.RelativePath) {
				blocked++
				r.add(Finding{
					ID:       "path.blocked.active",
					Severity: SeverityError,
					Message:  fmt.Sprintf("blocked path %q is active", status.RelativePath),
					Source:   status.SourceName,
					Path:     status.RelativePath,
					Detail:   "matched " + pattern,
				})
				break
			}
		}
	}

	// blocked_paths name where a file is mounted in the project. A pattern
	// written as the file is named in its source (rules/*.md for what is
	// mounted at .claude/rules/) matches nothing, and the policy would
	// pass in silence with the file it meant to block in place.
	for _, pattern := range patterns {
		if blocksAMountedPath(pattern, statuses) {
			continue
		}
		// One file in a source can be mounted in two places (a skill, for
		// Claude Code and for Codex), so every place is collected: naming
		// one of them would leave the other mounted.
		var meant []drift.Status
		for _, status := range statuses {
			inSource := mount.RegistryPathFor(status.RelativePath)
			if !inProject(status) || inSource == runtime.NormalizeRegistryPath(status.RelativePath) || !blockedPathMatches(pattern, inSource) {
				continue
			}
			meant = append(meant, status)
		}
		if len(meant) == 0 {
			continue
		}
		sort.Slice(meant, func(i, j int) bool { return meant[i].RelativePath < meant[j].RelativePath })
		mounted := make([]string, 0, len(meant))
		for _, status := range meant {
			mounted = append(mounted, status.RelativePath)
		}
		r.add(Finding{
			ID:       "path.blocked.source_form",
			Severity: SeverityWarn,
			Message:  fmt.Sprintf("blocked path %q blocks nothing: it matches %s as that file is named in its source, and blocked_paths are matched against where files are mounted", pattern, mount.RegistryPathFor(meant[0].RelativePath)),
			Source:   meant[0].SourceName,
			Path:     meant[0].RelativePath,
			Detail:   "to block what it names, write where it is mounted: " + firstFew(mounted, 4),
		})
	}

	if blocked == 0 {
		r.add(Finding{
			ID:       "path.blocked.clear",
			Severity: SeverityOK,
			Message:  "no blocked paths are active",
		})
	}
}

// firstFew joins up to limit items and says how many it left out.
func firstFew(items []string, limit int) string {
	if len(items) <= limit {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(items[:limit], ", "), len(items)-limit)
}

// blocksAMountedPath reports whether a blocked_paths entry matches any
// mounted file where it is mounted. It asks every file, not only the first
// entry that caught each one: two entries can catch the same file, and the
// second is not one that blocks nothing.
func blocksAMountedPath(pattern string, statuses []drift.Status) bool {
	for _, status := range statuses {
		if inProject(status) && blockedPathMatches(pattern, status.RelativePath) {
			return true
		}
	}
	return false
}

func (r *Report) checkRequiredKinds(kinds []mount.Kind, statuses []drift.Status) {
	if len(kinds) == 0 {
		return
	}

	active := healthyKinds(statuses)
	for _, kind := range kinds {
		if active[kind] {
			r.add(Finding{
				ID:       "kind.required.present",
				Severity: SeverityOK,
				Message:  fmt.Sprintf("required kind %q is active", mount.KindLabel(kind)),
				Kind:     string(kind),
			})
			continue
		}
		r.add(Finding{
			ID:       "kind.required.missing",
			Severity: SeverityError,
			Message:  fmt.Sprintf("required kind %q is not active", mount.KindLabel(kind)),
			Kind:     string(kind),
		})
	}
}

// inProject reports whether the project holds something at a mounted path,
// which is what a rule that blocks a kind or a path asks. A file edited
// since it was mounted, or one its source has moved ahead of, is still
// there. Counting only the healthy ones let a blocked path pass as clear
// from the day its source had a newer version of the file.
func inProject(status drift.Status) bool {
	return status.Issue != drift.IssueMissingFile && status.Issue != drift.IssueMissingLink
}

// asMounted reports whether the project holds exactly what csaw mounted at
// a path, which is what a rule that requires a kind or a source asks. A
// file its source has moved ahead of is that; one edited since is not.
func asMounted(status drift.Status) bool {
	return status.Healthy || status.SourceOnly()
}

// withoutLoneBridges drops every generated bridge whose source does not
// have its AGENTS.md mounted as csaw mounted it. A bridge holds nothing of
// its source: it loads the AGENTS.md beside it. With the project's own file
// there, or the source's edited, it is not that source's instructions, and
// it is no reason to call the source or the kind active.
func withoutLoneBridges(statuses []drift.Status) []drift.Status {
	loaded := make(map[string]bool)
	for _, status := range statuses {
		if status.RelativePath == mount.BridgedFile && !status.Generated && asMounted(status) {
			loaded[status.SourceName] = true
		}
	}
	kept := make([]drift.Status, 0, len(statuses))
	for _, status := range statuses {
		if status.Generated && !status.Merge && !loaded[status.SourceName] {
			continue
		}
		kept = append(kept, status)
	}
	return kept
}

func healthySources(statuses []drift.Status) map[string]bool {
	sources := make(map[string]bool)
	for _, status := range withoutLoneBridges(statuses) {
		if asMounted(status) && status.SourceName != "" {
			sources[status.SourceName] = true
		}
	}
	return sources
}

func allSources(statuses []drift.Status) map[string]bool {
	sources := make(map[string]bool)
	for _, status := range statuses {
		if status.SourceName != "" {
			sources[status.SourceName] = true
		}
	}
	return sources
}

func healthyKinds(statuses []drift.Status) map[mount.Kind]bool {
	kinds := make(map[mount.Kind]bool)
	for _, status := range withoutLoneBridges(statuses) {
		if asMounted(status) {
			kinds[mount.KindOfProjectPath(status.RelativePath)] = true
		}
	}
	return kinds
}

func sourceMatches(pattern, source string) bool {
	if pattern == source {
		return true
	}
	matched, err := path.Match(pattern, source)
	return err == nil && matched
}

func blockedPathMatches(pattern string, relPath string) bool {
	pattern = runtime.NormalizeRegistryPath(pattern)
	relPath = runtime.NormalizeRegistryPath(relPath)
	if pattern == relPath {
		return true
	}
	if !hasPathGlob(pattern) && strings.HasPrefix(relPath, pattern+"/") {
		return true
	}
	matched, err := doublestar.PathMatch(pattern, relPath)
	return err == nil && matched
}

func hasPathGlob(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[")
}

func (r *Report) add(finding Finding) {
	r.Findings = append(r.Findings, finding)
}

func (r Report) Failed(strict bool) bool {
	for _, finding := range r.Findings {
		if finding.Severity == SeverityError {
			return true
		}
		if strict && finding.Severity == SeverityWarn {
			return true
		}
	}
	return false
}

func (r Report) Counts() (ok int, warn int, fail int) {
	for _, finding := range r.Findings {
		switch finding.Severity {
		case SeverityOK:
			ok++
		case SeverityWarn:
			warn++
		case SeverityError:
			fail++
		}
	}
	return ok, warn, fail
}

func (r Report) FailureSummary(strict bool) string {
	_, warnings, errors := r.Counts()
	if errors > 0 {
		return fmt.Sprintf("audit found %d error(s)", errors)
	}
	if strict && warnings > 0 {
		return fmt.Sprintf("audit found %d warning(s) in strict mode", warnings)
	}
	return ""
}

func RenderText(report Report) string {
	var b strings.Builder

	b.WriteString(output.Bold("csaw audit"))
	b.WriteString("\n\n")
	writeLabel(&b, "project", report.ProjectRoot)
	if report.PolicyGiven {
		writeLabel(&b, "policy", report.PolicyPath+" (given with --policy, in place of the project's own)")
	} else if report.PolicyFound {
		writeLabel(&b, "policy", report.PolicyPath)
	} else {
		writeLabel(&b, "policy", output.Faint("not found"))
	}
	for _, path := range report.OrgPolicies {
		writeLabel(&b, "org policy", path+" (checked as well; the project cannot loosen it)")
	}
	if report.Subject == SubjectLock {
		writeLabel(&b, "checking", lock.RelPath+" (nothing mounted is inspected)")
		writeLabel(&b, "locked", fmt.Sprintf("%d", report.Mounted))
	} else {
		writeLabel(&b, "mounted", fmt.Sprintf("%d", report.Mounted))
	}
	if report.LockDigest != "" {
		writeLabel(&b, "lock digest", report.LockDigest)
	}
	if report.Budget != nil && report.Budget.Files+report.Budget.Unsized > 0 {
		writeLabel(&b, "context", budget.Describe(*report.Budget))
	}

	findings := append([]Finding(nil), report.Findings...)
	sort.SliceStable(findings, func(i, j int) bool {
		return severityRank(findings[i].Severity) > severityRank(findings[j].Severity)
	})

	if len(findings) > 0 {
		b.WriteString("\n")
		b.WriteString(output.Bold("Findings"))
		b.WriteString("\n")
		for _, finding := range findings {
			b.WriteString("  ")
			b.WriteString(symbolFor(finding.Severity))
			b.WriteString(" ")
			b.WriteString(finding.ID)
			b.WriteString(" ")
			if finding.Policy == PolicyOrg {
				b.WriteString(output.Faint("[organization policy] "))
			}
			b.WriteString(finding.Message)
			if finding.Path != "" {
				b.WriteString(" ")
				b.WriteString(output.Faint("[" + finding.Path + "]"))
			}
			if finding.Detail != "" {
				b.WriteString(" ")
				b.WriteString(output.Faint("(" + finding.Detail + ")"))
			}
			b.WriteString("\n")
		}
	}

	ok, warn, fail := report.Counts()
	b.WriteString("\n")
	writeLabel(&b, "summary", fmt.Sprintf("%d ok · %d warn · %d error", ok, warn, fail))
	return b.String()
}

func RenderJSON(report Report) ([]byte, error) {
	content, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(content, '\n'), nil
}

func writeLabel(b *strings.Builder, key, value string) {
	b.WriteString(fmt.Sprintf("%-12s %s\n", output.Faint(key+":"), value))
}

func severityRank(severity Severity) int {
	switch severity {
	case SeverityError:
		return 3
	case SeverityWarn:
		return 2
	case SeverityOK:
		return 1
	default:
		return 0
	}
}

func symbolFor(severity Severity) string {
	switch severity {
	case SeverityError:
		return output.SymbolErr
	case SeverityWarn:
		return output.SymbolWarn
	default:
		return output.SymbolOK
	}
}
