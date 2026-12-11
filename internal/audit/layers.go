package audit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
)

// OrgPolicyEnv names a second organization policy file. It is read as well
// as the one at SystemPolicyPath, never in its place: a pipeline sets it to
// a file from a repository the organization owns.
const OrgPolicyEnv = "CSAW_ORG_POLICY"

// PolicyOrg marks a finding that comes from an organization policy.
const PolicyOrg = "org"

// SystemPolicyPath is where an organization keeps the policy every project
// on the machine is held to, somewhere only an administrator can write.
// Empty turns the lookup off; tests set it.
var SystemPolicyPath = defaultSystemPolicyPath()

func defaultSystemPolicyPath() string {
	if goruntime.GOOS == "windows" {
		base := os.Getenv("ProgramData")
		if base == "" {
			return ""
		}
		return filepath.Join(base, "csaw", "policy.yml")
	}
	return "/etc/csaw/policy.yml"
}

// orgPolicy is one organization policy that was found and read.
type orgPolicy struct {
	Policy Policy
	Path   string
	// FromEnv is true for the policy CSAW_ORG_POLICY names, and false for
	// the one at SystemPolicyPath.
	FromEnv bool
}

// OrgPolicy is one organization policy in force on this machine, for a
// command that shows the rules beside what the audit found.
type OrgPolicy struct {
	// Path is the file the policy was read from.
	Path   string
	Policy Policy
	// FromEnv is true for the policy CSAW_ORG_POLICY names, and false for
	// the one every project on the machine is held to.
	FromEnv bool
}

// OrgPolicies reads the organization policies in force on this machine, in
// the order an audit checks them and lists them in Report.OrgPolicies. It
// reads the files as an audit does, and checks nothing.
func OrgPolicies() ([]OrgPolicy, error) {
	policies, err := loadOrgPolicies()
	if err != nil {
		return nil, err
	}
	out := make([]OrgPolicy, 0, len(policies))
	for _, policy := range policies {
		out = append(out, OrgPolicy{Path: policy.Path, Policy: policy.Policy, FromEnv: policy.FromEnv})
	}
	return out, nil
}

// loadOrgPolicies reads the organization's policies: the one at
// SystemPolicyPath if it is there, and the one CSAW_ORG_POLICY names if
// the variable is set. A policy that is named and cannot be read stops the
// audit: rules that could not be loaded are not rules that passed.
func loadOrgPolicies() ([]orgPolicy, error) {
	var found []orgPolicy
	seen := map[string]bool{}
	read := func(path string, mustExist bool, origin string) error {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if seen[absolute] {
			return nil
		}
		// Followed if it is a link: the file is the administrator's, and
		// configuration management often puts a link there.
		content, err := os.ReadFile(absolute)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && !mustExist {
				return nil
			}
			return fmt.Errorf("the organization policy %s cannot be read (%s): %w", absolute, origin, err)
		}
		policy, err := parsePolicy(content)
		if err != nil {
			return fmt.Errorf("the organization policy %s (%s): %w", absolute, origin, err)
		}
		seen[absolute] = true
		found = append(found, orgPolicy{Policy: policy, Path: absolute, FromEnv: mustExist})
		return nil
	}
	if SystemPolicyPath != "" {
		if err := read(SystemPolicyPath, false, "the machine's own"); err != nil {
			return nil, err
		}
	}
	if named := strings.TrimSpace(os.Getenv(OrgPolicyEnv)); named != "" {
		if err := read(named, true, "named by "+OrgPolicyEnv); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// OrgPolicyPaths lists the organization policies in force on this machine,
// for commands that want to say so.
func OrgPolicyPaths() ([]string, error) {
	policies, err := loadOrgPolicies()
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(policies))
	for _, policy := range policies {
		paths = append(paths, policy.Path)
	}
	return paths, nil
}

// BudgetLimits is the context a project may mount: the tightest limit its
// own policy and the organization's policies set. Zero is no limit.
type BudgetLimits struct {
	// MaxContextTokens limits everything mounted. ContextFromOrg is true
	// when the limit in force is an organization policy's.
	MaxContextTokens int64
	ContextFromOrg   bool
	// MaxAlwaysTokens limits the part read at the start of every session.
	MaxAlwaysTokens int64
	AlwaysFromOrg   bool
}

// LimitsFor reads the context limits a project is held to, for a command
// that shows the budget beside them. It reads the policies as an audit
// does, and checks nothing.
func LimitsFor(projectRoot string) (BudgetLimits, error) {
	policy, _, _, err := LoadPolicy(projectRoot)
	if err != nil {
		return BudgetLimits{}, err
	}
	orgs, err := loadOrgPolicies()
	if err != nil {
		return BudgetLimits{}, err
	}
	limits := BudgetLimits{MaxContextTokens: policy.MaxContextTokens, MaxAlwaysTokens: policy.MaxAlwaysTokens}
	for _, org := range orgs {
		if limit := org.Policy.MaxContextTokens; limit > 0 && (limits.MaxContextTokens == 0 || limit < limits.MaxContextTokens) {
			limits.MaxContextTokens, limits.ContextFromOrg = limit, true
		}
		if limit := org.Policy.MaxAlwaysTokens; limit > 0 && (limits.MaxAlwaysTokens == 0 || limit < limits.MaxAlwaysTokens) {
			limits.MaxAlwaysTokens, limits.AlwaysFromOrg = limit, true
		}
	}
	return limits, nil
}

// anyRequiresLock reports whether the project's policy or one of the
// organization's asks for a committed lock.
func anyRequiresLock(project Policy, orgs []orgPolicy) bool {
	if project.RequireLock {
		return true
	}
	for _, org := range orgs {
		if org.Policy.RequireLock {
			return true
		}
	}
	return false
}

// checkOrgPolicies holds the same context to each organization policy. The
// rules of each are checked on their own and every finding is kept, so a
// project's policy can add to what the organization asks and can take
// nothing away: what either forbids is forbidden.
func (r *Report) checkOrgPolicies(orgs []orgPolicy, statuses []drift.Status, facts map[string]sourceFact, context budget.Report) {
	for index, org := range orgs {
		r.OrgPolicies = append(r.OrgPolicies, org.Path)
		layer := Report{}
		layer.add(Finding{
			ID:       "policy.loaded",
			Severity: SeverityOK,
			Message:  "organization policy loaded",
			Path:     org.Path,
			Detail:   "checked as well as the project's own policy; the project cannot loosen it",
		})
		for _, key := range org.Policy.UnknownKeys {
			layer.add(Finding{
				ID:       "policy.unknown_key",
				Severity: SeverityWarn,
				Message:  fmt.Sprintf("policy key %q is not one csaw checks", key),
				Path:     org.Path,
				Detail:   "known keys: " + strings.Join(policyKeys, ", "),
			})
		}
		if org.Policy.setsNoRules() {
			layer.add(Finding{
				ID:       "policy.empty",
				Severity: SeverityWarn,
				Message:  "the organization policy sets no rules, so nothing is checked against it",
				Path:     org.Path,
				Detail:   "set at least one of: " + strings.Join(policyKeys, ", "),
			})
		}
		layer.checkPolicy(org.Policy, statuses, facts)
		layer.checkBudget(org.Policy, context)
		for _, finding := range layer.Findings {
			finding.Policy = PolicyOrg
			finding.Layer = index + 1
			r.add(finding)
		}
	}
}

// checkBudget holds the context to the policy's limits. The numbers are
// csaw's fixed estimate, a token for every four bytes, so the same lock
// gives the same answer on every machine.
func (r *Report) checkBudget(policy Policy, context budget.Report) {
	if policy.MaxContextTokens == 0 && policy.MaxAlwaysTokens == 0 {
		return
	}
	if !context.Known() {
		r.add(Finding{
			ID:       "budget.unknown",
			Severity: SeverityError,
			Message:  fmt.Sprintf("the size of %d mounted file(s) is not recorded, so the context limit cannot be checked", context.Unsized),
			Path:     lock.RelPath,
			Detail:   "the lock was written before csaw recorded sizes; csaw update writes them, then commit the lock",
		})
		return
	}
	check := func(limit int64, have int64, exceeded string, within string, what string) {
		if limit == 0 {
			return
		}
		if have > limit {
			r.add(Finding{
				ID:       exceeded,
				Severity: SeverityError,
				Message:  fmt.Sprintf("%s is about %d tokens, over the limit of %d", what, have, limit),
				Detail:   largestKinds(context) + "; csaw status shows the budget, and a smaller profile or fewer rules brings it down",
			})
			return
		}
		r.add(Finding{
			ID:       within,
			Severity: SeverityOK,
			Message:  fmt.Sprintf("%s is about %d tokens, within the limit of %d", what, have, limit),
		})
	}
	check(policy.MaxContextTokens, context.Tokens, "budget.exceeded", "budget.within", "the mounted context")
	check(policy.MaxAlwaysTokens, context.AlwaysTokens, "budget.always.exceeded", "budget.always.within", "the context read at the start of every session (instructions and rules)")
}

// largestKinds says where a budget goes, biggest first.
func largestKinds(context budget.Report) string {
	kinds := append([]budget.KindCount(nil), context.ByKind...)
	sort.SliceStable(kinds, func(i, j int) bool { return kinds[i].Tokens > kinds[j].Tokens })
	parts := make([]string, 0, len(kinds))
	for _, kind := range kinds {
		parts = append(parts, fmt.Sprintf("%s %d", kind.Kind, kind.Tokens))
	}
	return "by kind: " + strings.Join(parts, ", ")
}

// checkDigest compares the lock with a digest written down somewhere the
// project cannot write: a CI variable, an approval record. A pull request
// can change the lock and the policy together; it cannot change this.
func (r *Report) checkDigest(expected string, locked lock.File, found bool) {
	if expected == "" {
		return
	}
	if !found {
		r.add(Finding{
			ID:       "lock.digest.mismatch",
			Severity: SeverityError,
			Message:  "there is no lock to compare with the expected digest",
			Path:     lock.RelPath,
			Detail:   "expected " + expected,
		})
		return
	}
	have := lock.Digest(locked)
	if have != expected {
		r.add(Finding{
			ID:       "lock.digest.mismatch",
			Severity: SeverityError,
			Message:  "the lock is not the one that was expected",
			Path:     lock.RelPath,
			Detail:   "its digest is " + have + " and " + expected + " was expected; csaw lock diff says what changed, and the expected digest is updated wherever it is kept once the change is approved",
		})
		return
	}
	r.add(Finding{
		ID:       "lock.digest.match",
		Severity: SeverityOK,
		Message:  "the lock has the expected digest",
		Path:     lock.RelPath,
	})
}
