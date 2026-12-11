package report

import (
	"fmt"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// The policy section lists each rule the project is held to: what it says,
// which policy set it, and whether the project meets it.
//
// The page works none of that out. Whether a rule is met is what csaw audit
// found: every rule a policy can hold leaves a finding with an id of its own
// (kind.blocked.active, budget.within), and a rule is read off the findings
// that are about it. A rule that is not met links to those findings.

// Rules is the policy section.
type Rules struct {
	// Present is false when no policy holds the project to anything.
	Present bool
	Tone    string
	// Summary counts the rules in words, and Unmet is how many are not met.
	Summary string
	Unmet   int
	Sets    []RuleSet
	// NoProject is true when an organization policy holds the project and
	// it has none of its own.
	NoProject bool
	// Fixes is the command that starts a policy, where the project has none.
	Fixes []Fix
}

// RuleSet is the rules of one policy.
type RuleSet struct {
	// Title names the policy, and Where the file it was read from, as the
	// page may show it.
	Title string
	Where string
	// Note says where an organization policy comes from.
	Note string
	// Org is true for an organization policy.
	Org   bool
	Rules []Rule
	// Summary counts the set's rules in words.
	Summary string
	// Unset lists the keys the policy leaves out.
	Unset []string
}

// Rule is one rule of a policy.
type Rule struct {
	// Key is the policy file's key the rule comes from.
	Key string
	// Tone and Word are whether the project meets it.
	Tone string
	Word string
	// Says is the rule in words, with the policy's own values set apart.
	Says []Part
	// InForce is true for a limit that is the tightest of those set, where
	// more than one policy sets it.
	InForce bool
	// Notes say more about the rule: that another policy's limit is the
	// one in force, that a pattern matches nothing.
	Notes []string
	// Meter draws how the context stands to a limit.
	Meter *Meter
	// Findings link to what the audit found about the rule, and More counts
	// those not linked.
	Findings []FindingLink
	More     int
}

// Part is a piece of a sentence. Code is true for a value taken from a
// policy, which the page sets in its code face.
type Part struct {
	Text string
	Code bool
}

// FindingLink leads to a finding in the Findings section.
type FindingLink struct {
	Anchor string
	ID     string
	// About names the file or source the finding is about, to tell two
	// findings with one id apart.
	About string
}

// Meter is a small bar: how much of a limit the context takes.
type Meter struct {
	Fill string
	Over bool
	Text string
}

// Words for whether a rule is met.
const (
	ruleMet       = "Met"
	ruleUnmet     = "Not met"
	ruleUnchecked = "Not checked"
	ruleIdle      = "Blocks nothing"
	ruleUnknown   = "Not a rule"
)

// policyKeys are the keys a policy can hold, in the order the page lists
// their rules.
var policyKeys = []string{"required_sources", "allowed_sources", "blocked_sources", "required_kinds", "blocked_kinds", "blocked_paths", "require_lock", "max_context_tokens", "max_always_tokens"}

// findingAnchor is the id of a finding on the page, by its place in the
// audit's list.
func findingAnchor(index int) string {
	return fmt.Sprintf("finding-%d", index+1)
}

func code(value string) Part {
	return Part{Text: value, Code: true}
}

// says joins plain words and values into a sentence.
func says(pieces ...any) []Part {
	var out []Part
	for _, piece := range pieces {
		switch typed := piece.(type) {
		case Part:
			out = append(out, typed)
		case string:
			out = append(out, Part{Text: typed})
		}
	}
	return out
}

// onThisMachine reports whether a value a policy holds is written as a path
// on a filesystem, which a page does not show.
func onThisMachine(value string) bool {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "file://") || strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~") || strings.HasPrefix(value, `\\`) {
		return true
	}
	return len(value) > 2 && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

// repository writes a repository a policy names: without credentials, and
// with a stand-in for one that is a folder on this machine.
func repository(scrub scrubber, value string) Part {
	if onThisMachine(value) {
		return code(localFolderName)
	}
	return code(scrub.clean(sources.ShareableURL(value)))
}

// layer is one policy and the findings the audit made against it.
type layer struct {
	// index is 0 for the project's own policy, and for an organization
	// policy its place among them, counted from 1.
	index  int
	policy audit.Policy
	set    RuleSet
}

// ruleBuilder reads rules off an audit's findings.
type ruleBuilder struct {
	findings []audit.Finding
	scrub    scrubber
}

// about lists the findings of a layer that match, by their place in the
// audit's list.
func (b ruleBuilder) about(layer int, match func(audit.Finding) bool) []int {
	var out []int
	for index, finding := range b.findings {
		if finding.Layer == layer && match(finding) {
			out = append(out, index)
		}
	}
	return out
}

func (b ruleBuilder) any(layer int, ids ...string) bool {
	return len(b.about(layer, func(finding audit.Finding) bool { return oneOf(finding.ID, ids...) })) > 0
}

func oneOf(value string, among ...string) bool {
	for _, each := range among {
		if value == each {
			return true
		}
	}
	return false
}

// link makes the links to findings: the first few, and a count of the rest.
// Only a finding that is open has a place on the page to lead to: one that
// passed is folded away.
func (b ruleBuilder) link(rule *Rule, indexes []int) {
	const shown = 3
	for _, index := range indexes {
		finding := b.findings[index]
		if finding.Severity != audit.SeverityError && finding.Severity != audit.SeverityWarn {
			continue
		}
		if len(rule.Findings) == shown {
			rule.More++
			continue
		}
		about := finding.Path
		if about == "" || about == ".csaw/lock.yml" {
			about = finding.Source
		}
		rule.Findings = append(rule.Findings, FindingLink{Anchor: findingAnchor(index), ID: finding.ID, About: b.scrub.clean(about)})
	}
}

// judge decides a rule from the findings about it: those that say it is
// broken, those that warn about it, and whether the audit said it holds.
func (b ruleBuilder) judge(rule Rule, broken []int, warned []int, holds bool, warnWord string) Rule {
	switch {
	case len(broken) > 0:
		rule.Tone, rule.Word = toneBad, ruleUnmet
		b.link(&rule, append(append([]int(nil), broken...), warned...))
	case len(warned) > 0:
		rule.Tone, rule.Word = toneWarn, warnWord
		b.link(&rule, warned)
	case holds:
		rule.Tone, rule.Word = toneGood, ruleMet
	default:
		rule.Tone, rule.Word = toneQuiet, ruleUnchecked
		rule.Notes = append(rule.Notes, "The audit said nothing about this rule.")
	}
	return rule
}

// rulesOf lists the rules of one policy, each judged by the audit's
// findings against that policy.
func (b ruleBuilder) rulesOf(at int, policy audit.Policy, context *auditBudget) []Rule {
	var rules []Rule
	has := func(ids ...string) func(audit.Finding) bool {
		return func(finding audit.Finding) bool { return oneOf(finding.ID, ids...) }
	}

	for _, required := range policy.RequiredSources {
		sentence := says("Source ", code(b.scrub.clean(required.Name)), " must be mounted")
		if required.URL != "" {
			sentence = append(sentence, says(", from ", repository(b.scrub, required.URL))...)
		}
		if required.Ref != "" {
			sentence = append(sentence, says(", pinned to ", code(b.scrub.clean(required.Ref)))...)
		}
		sentence = append(sentence, Part{Text: "."})
		named := func(ids ...string) []int {
			return b.about(at, func(finding audit.Finding) bool { return finding.Source == required.Name && oneOf(finding.ID, ids...) })
		}
		broken := named("source.required.missing", "source.required.metadata_missing", "source.required.url_mismatch", "source.required.ref_mismatch")
		holds := len(named("source.required.present")) > 0
		rules = append(rules, b.judge(Rule{Key: "required_sources", Says: sentence}, broken, nil, holds, ""))
	}

	if len(policy.AllowedSources) > 0 {
		sentence := says("Context may come only from ")
		for index, entry := range policy.AllowedSources {
			if index > 0 {
				sentence = append(sentence, Part{Text: listJoin(index, len(policy.AllowedSources))})
			}
			if strings.HasPrefix(entry, "local:") {
				sentence = append(sentence, code(b.scrub.clean(entry)))
				continue
			}
			sentence = append(sentence, repository(b.scrub, entry))
		}
		sentence = append(sentence, Part{Text: "."})
		rules = append(rules, b.judge(Rule{Key: "allowed_sources", Says: sentence},
			b.about(at, has("source.allowed.unlisted")), nil, b.any(at, "source.allowed.clear"), ""))
	}

	for _, pattern := range policy.BlockedSources {
		broken := b.about(at, func(finding audit.Finding) bool {
			return finding.ID == "source.blocked.active" && finding.Detail == "matched "+pattern
		})
		rules = append(rules, b.judge(Rule{Key: "blocked_sources", Says: says("No source named ", code(b.scrub.clean(pattern)), " may be mounted.")},
			broken, nil, b.any(at, "source.blocked.clear", "source.blocked.active"), ""))
	}

	for _, kind := range policy.RequiredKinds {
		of := func(id string) []int {
			return b.about(at, func(finding audit.Finding) bool { return finding.ID == id && finding.Kind == string(kind) })
		}
		rules = append(rules, b.judge(Rule{Key: "required_kinds", Says: says("At least one file of kind ", code(mount.KindLabel(kind)), " must be mounted.")},
			of("kind.required.missing"), nil, len(of("kind.required.present")) > 0, ""))
	}

	for _, kind := range policy.BlockedKinds {
		broken := b.about(at, func(finding audit.Finding) bool {
			return finding.ID == "kind.blocked.active" && finding.Kind == string(kind)
		})
		rules = append(rules, b.judge(Rule{Key: "blocked_kinds", Says: says("No file of kind ", code(mount.KindLabel(kind)), " may be mounted.")},
			broken, nil, b.any(at, "kind.blocked.clear", "kind.blocked.active"), ""))
	}

	for _, pattern := range policy.BlockedPaths {
		broken := b.about(at, func(finding audit.Finding) bool {
			return finding.ID == "path.blocked.active" && finding.Detail == "matched "+pattern
		})
		// A pattern written as a file is named in its source matches no
		// mounted path, and the audit warns that it blocks nothing.
		idle := b.about(at, func(finding audit.Finding) bool {
			return finding.ID == "path.blocked.source_form" && strings.HasPrefix(finding.Message, fmt.Sprintf("blocked path %q ", pattern))
		})
		rule := Rule{Key: "blocked_paths", Says: says("Nothing may be mounted at ", code(b.scrub.clean(pattern)), ".")}
		if len(idle) > 0 && len(broken) == 0 {
			rule.Notes = append(rule.Notes, "It matches a file as that file is named in its source, not where it is mounted, so nothing is blocked by it.")
		}
		rules = append(rules, b.judge(rule, broken, idle, b.any(at, "path.blocked.clear", "path.blocked.active"), ruleIdle))
	}

	if policy.RequireLock {
		// The lock is checked once for every policy that asks for it, and
		// those findings belong to no one policy.
		broken := b.about(0, func(finding audit.Finding) bool {
			return finding.Severity == audit.SeverityError && oneOf(finding.ID, "lock.missing", "lock.untracked", "lock.unmounted", "lock.mismatch")
		})
		unknown := b.about(0, has("lock.tracking_unknown"))
		rule := Rule{Key: "require_lock", Says: says("The lock must be committed to git, and what is mounted must match it.")}
		if len(unknown) > 0 && len(broken) == 0 {
			rule.Notes = append(rule.Notes, "Git could not be asked whether the lock is committed.")
		}
		rules = append(rules, b.judge(rule, broken, unknown, b.any(0, "lock.match"), ruleUnchecked))
	}

	limit := func(key string, most int64, what string, have int64, over string, within string) {
		if most <= 0 {
			return
		}
		rule := Rule{Key: key, Says: says(what+" may be at most ", code(tokens(most)), " tokens.")}
		unknown := b.about(at, has("budget.unknown"))
		if len(unknown) > 0 {
			rule.Notes = append(rule.Notes, "A file's size is not on record, so the limit cannot be checked.")
		} else if context != nil {
			meter := Meter{Fill: percent(float64(min(have, most)), float64(most)), Over: have > most, Text: fmt.Sprintf("%s of %s tokens", tokens(have), tokens(most))}
			rule.Meter = &meter
		}
		judged := b.judge(rule, b.about(at, has(over)), unknown, b.any(at, within), ruleUnchecked)
		if len(unknown) > 0 {
			// A limit that cannot be checked is an error to the audit.
			judged.Tone = toneBad
		}
		rules = append(rules, judged)
	}
	var total, always int64
	if context != nil {
		total, always = context.tokens, context.always
	}
	limit("max_context_tokens", policy.MaxContextTokens, "All the mounted context", total, "budget.exceeded", "budget.within")
	limit("max_always_tokens", policy.MaxAlwaysTokens, "The context read at the start of every session", always, "budget.always.exceeded", "budget.always.within")

	for _, key := range policy.UnknownKeys {
		warned := b.about(at, func(finding audit.Finding) bool {
			return finding.ID == "policy.unknown_key" && finding.Message == fmt.Sprintf("policy key %q is not one csaw checks", key)
		})
		rule := Rule{Key: b.scrub.clean(key), Says: says(code(b.scrub.clean(key)), " is not a key csaw knows, so nothing is checked for it. A misspelled rule ends up here.")}
		judged := b.judge(rule, nil, warned, false, ruleUnknown)
		if len(warned) == 0 {
			judged.Tone, judged.Word, judged.Notes = toneWarn, ruleUnknown, nil
		}
		rules = append(rules, judged)
	}
	return rules
}

// listJoin is what stands between two items of a list in a sentence: a
// comma, and "or" before the last.
func listJoin(index int, length int) string {
	switch {
	case index < length-1:
		return ", "
	case length == 2:
		return " or "
	}
	return ", or "
}

// auditBudget is the context the audit held to the limits.
type auditBudget struct {
	tokens int64
	always int64
}

// unsetKeys lists the keys a policy leaves out.
func unsetKeys(policy audit.Policy) []string {
	set := map[string]bool{
		"required_sources":   len(policy.RequiredSources) > 0,
		"allowed_sources":    len(policy.AllowedSources) > 0,
		"blocked_sources":    len(policy.BlockedSources) > 0,
		"required_kinds":     len(policy.RequiredKinds) > 0,
		"blocked_kinds":      len(policy.BlockedKinds) > 0,
		"blocked_paths":      len(policy.BlockedPaths) > 0,
		"require_lock":       policy.RequireLock,
		"max_context_tokens": policy.MaxContextTokens > 0,
		"max_always_tokens":  policy.MaxAlwaysTokens > 0,
	}
	var out []string
	for _, key := range policyKeys {
		if !set[key] {
			out = append(out, key)
		}
	}
	return out
}

func policies(number int) string {
	if number == 1 {
		return "1 policy"
	}
	return fmt.Sprintf("%d policies", number)
}

func buildRules(in Inputs, scrub scrubber) Rules {
	out := Rules{}
	if !in.Audit.PolicyFound && len(in.OrgPolicies) == 0 {
		out.Tone = toneQuiet
		out.Fixes = one("csaw audit --init", "writes a starter policy to fill in")
		return out
	}
	out.Present = true
	builder := ruleBuilder{findings: in.Audit.Findings, scrub: scrub}
	var context *auditBudget
	if in.Audit.Budget != nil && in.Audit.Budget.Known() {
		context = &auditBudget{tokens: in.Audit.Budget.Tokens, always: in.Audit.Budget.AlwaysTokens}
	}

	var layers []layer
	if in.Audit.PolicyFound {
		// The file is named from the project's root, and written the one
		// way on every system, as a lock writes a path.
		where := strings.ReplaceAll(scrub.clean(in.Audit.PolicyPath), `\`, "/")
		if where == "" {
			where = ".csaw/policy.yml"
		}
		layers = append(layers, layer{index: 0, policy: in.Policy, set: RuleSet{Title: "The project's policy", Where: where}})
	} else {
		out.NoProject = true
		out.Fixes = one("csaw audit --init", "writes a starter policy to fill in")
	}
	for index, org := range in.OrgPolicies {
		set := RuleSet{Title: "Organization policy", Where: orgPolicyName, Org: true, Note: "on this machine, for every project"}
		if len(in.OrgPolicies) > 1 {
			set.Title = fmt.Sprintf("Organization policy %d", index+1)
		}
		if org.FromEnv {
			set.Note = "named by " + audit.OrgPolicyEnv
		}
		layers = append(layers, layer{index: index + 1, policy: org.Policy, set: set})
	}

	for at := range layers {
		layers[at].set.Rules = builder.rulesOf(layers[at].index, layers[at].policy, context)
		layers[at].set.Unset = unsetKeys(layers[at].policy)
	}

	// Each policy's limit is checked on its own, so all of them hold. Where
	// more than one sets a limit, the tightest is the one that decides, and
	// the page says which that is.
	inForce := func(key string, most int64, fromOrg bool, of func(audit.Policy) int64) {
		setters, holder := 0, -1
		for at, each := range layers {
			value := of(each.policy)
			if value <= 0 {
				continue
			}
			setters++
			if holder < 0 && value == most && each.set.Org == fromOrg {
				holder = at
			}
		}
		if setters < 2 || holder < 0 {
			return
		}
		name := "the project's policy"
		if layers[holder].set.Org {
			name = "the organization policy"
			if len(in.OrgPolicies) > 1 {
				name = strings.ToLower(layers[holder].set.Title)
			}
		}
		for at := range layers {
			for index := range layers[at].set.Rules {
				rule := &layers[at].set.Rules[index]
				if rule.Key != key {
					continue
				}
				switch value := of(layers[at].policy); {
				case at == holder:
					rule.InForce = true
				case value == most:
					rule.Notes = append(rule.Notes, fmt.Sprintf("The same limit as %s sets.", name))
				default:
					rule.Notes = append(rule.Notes, fmt.Sprintf("Looser than the %s tokens %s allows, which is the limit in force.", tokens(most), name))
				}
			}
		}
	}
	inForce("max_context_tokens", in.Limits.MaxContextTokens, in.Limits.ContextFromOrg, func(policy audit.Policy) int64 { return policy.MaxContextTokens })
	inForce("max_always_tokens", in.Limits.MaxAlwaysTokens, in.Limits.AlwaysFromOrg, func(policy audit.Policy) int64 { return policy.MaxAlwaysTokens })

	total, met, unmet, look := 0, 0, 0, 0
	for _, each := range layers {
		setMet := 0
		for _, rule := range each.set.Rules {
			total++
			switch rule.Word {
			case ruleMet:
				met++
				setMet++
			case ruleUnmet:
				unmet++
			default:
				look++
			}
		}
		set := each.set
		switch {
		case len(set.Rules) == 0:
			set.Summary = "no rules"
		case setMet == len(set.Rules):
			set.Summary = "all " + count(len(set.Rules), "rule") + " met"
			if len(set.Rules) == 1 {
				set.Summary = "its 1 rule is met"
			}
		default:
			set.Summary = fmt.Sprintf("%d of %s met", setMet, count(len(set.Rules), "rule"))
		}
		out.Sets = append(out.Sets, set)
	}
	out.Unmet = unmet
	parts := []string{fmt.Sprintf("%d met", met)}
	if unmet > 0 {
		parts = append(parts, fmt.Sprintf("%d not met", unmet))
	}
	if look > 0 {
		parts = append(parts, fmt.Sprintf("%d to look at", look))
	}
	out.Summary = fmt.Sprintf("%s from %s: %s", count(total, "rule"), policies(len(layers)), strings.Join(parts, ", "))
	if total == 0 {
		out.Summary = fmt.Sprintf("no rules in %s", policies(len(layers)))
	}
	switch {
	case unmet > 0:
		out.Tone = toneBad
	case look > 0 || total == 0:
		out.Tone = toneWarn
	default:
		out.Tone = toneGood
	}
	return out
}
