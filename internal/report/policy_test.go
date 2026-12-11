package report

import (
	"fmt"
	"html"
	"reflect"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
)

// held is the sample project under a policy that holds one rule of every
// kind twice over, once met and once not, with the findings csaw audit makes
// for each.
func held() Inputs {
	in := sample()
	in.Audit.PolicyPath = "/srv/work/payments-api/.csaw/policy.yml"
	in.Policy = audit.Policy{
		RequiredSources: []audit.SourceRequirement{
			{Name: "team"},
			{Name: "security", URL: "https://github.com/acme/security.git", Ref: "v2"},
		},
		AllowedSources:   []string{"github.com/acme/*", "local:notes"},
		BlockedSources:   []string{"*-experimental", "scratch"},
		RequiredKinds:    []mount.Kind{mount.KindInstruction, mount.KindAgent},
		BlockedKinds:     []mount.Kind{mount.KindHook, mount.KindMCP},
		BlockedPaths:     []string{".claude/commands/**", "rules/**"},
		RequireLock:      true,
		MaxContextTokens: 5000,
		MaxAlwaysTokens:  1000,
		UnknownKeys:      []string{"review_window_days"},
	}
	in.Limits = audit.BudgetLimits{MaxContextTokens: 5000, MaxAlwaysTokens: 1000}
	context := budget.Of(in.Mounted)
	in.Audit.Budget = &context
	in.Audit.Findings = []audit.Finding{
		{ID: "policy.loaded", Severity: audit.SeverityOK, Message: "project policy loaded"},
		{ID: "policy.unknown_key", Severity: audit.SeverityWarn, Message: `policy key "review_window_days" is not one csaw checks`, Path: "/srv/work/payments-api/.csaw/policy.yml"},
		{ID: "lock.match", Severity: audit.SeverityOK, Message: "mounted context matches the lock"},
		{ID: "source.required.present", Severity: audit.SeverityOK, Message: `required source "team" is active`, Source: "team"},
		{ID: "source.required.missing", Severity: audit.SeverityError, Message: `required source "security" is not active`, Source: "security"},
		{ID: "source.blocked.active", Severity: audit.SeverityError, Message: `blocked source "scratch" is active`, Source: "scratch", Detail: "matched scratch"},
		{ID: "source.allowed.unlisted", Severity: audit.SeverityError, Message: `source "scratch" is not on the allowlist`, Source: "scratch"},
		{ID: "kind.blocked.active", Severity: audit.SeverityError, Message: "blocked kind mcp is active", Kind: "mcp", Path: ".mcp.json"},
		{ID: "path.blocked.active", Severity: audit.SeverityError, Message: "blocked path is mounted", Path: ".claude/commands/ship.md", Detail: "matched .claude/commands/**"},
		{ID: "path.blocked.source_form", Severity: audit.SeverityWarn, Message: `blocked path "rules/**" blocks nothing: it matches rules/go.md as it is named in its source`},
		{ID: "kind.required.present", Severity: audit.SeverityOK, Message: `required kind "instructions" is active`, Kind: "instruction"},
		{ID: "kind.required.missing", Severity: audit.SeverityError, Message: `required kind "agents" is not active`, Kind: "agent"},
		{ID: "budget.within", Severity: audit.SeverityOK, Message: "the mounted context is within the limit"},
		{ID: "budget.always.exceeded", Severity: audit.SeverityError, Message: "the context read at the start of every session is over the limit"},
	}
	return in
}

func sentence(rule Rule) string {
	var out strings.Builder
	for _, part := range rule.Says {
		out.WriteString(part.Text)
	}
	return out.String()
}

func TestRulesListEveryRuleAndWhetherItIsMet(t *testing.T) {
	in := held()
	built := Build(in)
	rules := built.Rules
	if !rules.Present || len(rules.Sets) != 1 {
		t.Fatalf("Present %v with %d sets, want the project's policy alone", rules.Present, len(rules.Sets))
	}
	set := rules.Sets[0]
	if set.Title != "The project's policy" || set.Where != ".csaw/policy.yml" || set.Org || len(set.Unset) != 0 {
		t.Errorf("the set is %q at %q, org %v, leaving out %v", set.Title, set.Where, set.Org, set.Unset)
	}

	always := budget.Of(in.Mounted).AlwaysTokens
	want := []struct {
		key, word, says string
		finding         string
	}{
		{"required_sources", ruleMet, "Source team must be mounted.", ""},
		{"required_sources", ruleUnmet, "Source security must be mounted, from https://github.com/acme/security.git, pinned to v2.", "source.required.missing"},
		{"allowed_sources", ruleUnmet, "Context may come only from github.com/acme/* or local:notes.", "source.allowed.unlisted"},
		{"blocked_sources", ruleMet, "No source named *-experimental may be mounted.", ""},
		{"blocked_sources", ruleUnmet, "No source named scratch may be mounted.", "source.blocked.active"},
		{"required_kinds", ruleMet, "At least one file of kind instructions must be mounted.", ""},
		{"required_kinds", ruleUnmet, "At least one file of kind agents must be mounted.", "kind.required.missing"},
		{"blocked_kinds", ruleMet, "No file of kind hooks may be mounted.", ""},
		{"blocked_kinds", ruleUnmet, "No file of kind mcp may be mounted.", "kind.blocked.active"},
		{"blocked_paths", ruleUnmet, "Nothing may be mounted at .claude/commands/**.", "path.blocked.active"},
		{"blocked_paths", ruleIdle, "Nothing may be mounted at rules/**.", "path.blocked.source_form"},
		{"require_lock", ruleMet, "The lock must be committed to git, and what is mounted must match it.", ""},
		{"max_context_tokens", ruleMet, "All the mounted context may be at most 5,000 tokens.", ""},
		{"max_always_tokens", ruleUnmet, "The context read at the start of every session may be at most 1,000 tokens.", "budget.always.exceeded"},
		{"review_window_days", ruleUnknown, "review_window_days is not a key csaw knows, so nothing is checked for it. A misspelled rule ends up here.", "policy.unknown_key"},
	}
	if len(set.Rules) != len(want) {
		t.Fatalf("%d rules, want %d: %+v", len(set.Rules), len(want), set.Rules)
	}
	open := map[string]Finding{}
	for _, finding := range built.Findings.Open {
		open[finding.Anchor] = finding
	}
	for index, rule := range set.Rules {
		expect := want[index]
		if rule.Key != expect.key || rule.Word != expect.word || sentence(rule) != expect.says {
			t.Errorf("rule %d is %s %q %q, want %s %q %q", index, rule.Key, rule.Word, sentence(rule), expect.key, expect.word, expect.says)
		}
		// A rule that is met links nowhere; one that is not links to the
		// finding that says so, which is among the open findings.
		if expect.finding == "" {
			if len(rule.Findings) != 0 || rule.Tone != toneGood {
				t.Errorf("rule %d (%s) is met, in tone %q with links %+v", index, rule.Key, rule.Tone, rule.Findings)
			}
			continue
		}
		if len(rule.Findings) != 1 || rule.Findings[0].ID != expect.finding {
			t.Errorf("rule %d (%s) links to %+v, want %s", index, rule.Key, rule.Findings, expect.finding)
			continue
		}
		if target, ok := open[rule.Findings[0].Anchor]; !ok || target.ID != expect.finding {
			t.Errorf("rule %d (%s) links to %s, where the page has %+v", index, rule.Key, rule.Findings[0].Anchor, target)
		}
	}

	if rules.Summary != "15 rules from 1 policy: 6 met, 7 not met, 2 to look at" || rules.Unmet != 7 || rules.Tone != toneBad || set.Summary != "6 of 15 rules met" {
		t.Errorf("Summary %q, Unmet %d, Tone %q, the set %q", rules.Summary, rules.Unmet, rules.Tone, set.Summary)
	}

	// A limit draws how the context stands to it.
	context, session := set.Rules[12], set.Rules[13]
	if context.Meter == nil || context.Meter.Over || context.Meter.Text != fmt.Sprintf("%s of 5,000 tokens", tokens(budget.Of(in.Mounted).Tokens)) {
		t.Errorf("the meter of the whole context is %+v", context.Meter)
	}
	if session.Meter == nil || !session.Meter.Over || session.Meter.Text != fmt.Sprintf("%s of 1,000 tokens", tokens(always)) {
		t.Errorf("the meter of the context read every session is %+v", session.Meter)
	}
	if context.InForce || session.InForce {
		t.Error("a limit only one policy sets is marked as the one in force, which says nothing")
	}
	if idle := set.Rules[10]; idle.Tone != toneWarn || len(idle.Notes) != 1 || !strings.Contains(idle.Notes[0], "nothing is blocked by it") {
		t.Errorf("the pattern that blocks nothing is %+v", idle)
	}

	// The page: every link leads to a finding that is on it, once.
	page := render(t, in)
	part := section(t, page, "policy")
	links := anchorPattern.FindAllStringSubmatch(part, -1)
	if len(links) != 9 {
		t.Errorf("the section has %d links to findings, want 9", len(links))
	}
	for _, link := range links {
		if got := strings.Count(page, `id="`+link[1]+`"`); got != 1 {
			t.Errorf("%d elements have the id %s, want 1", got, link[1])
		}
	}
	for _, expect := range want {
		if !strings.Contains(shownText(part), expect.says) {
			t.Errorf("the section does not say %q", expect.says)
		}
	}
	for _, wantText := range []string{"The project&#39;s policy", ".csaw/policy.yml", "15 rules from 1 policy: 6 met, 7 not met, 2 to look at", ruleIdle, ruleUnknown} {
		if !strings.Contains(part, wantText) {
			t.Errorf("the section lacks %q", wantText)
		}
	}
	if link := between(t, page, `<a href="#policy">`, "</a>"); !strings.Contains(link, `tone-bad">7<`) {
		t.Errorf("the navigation link is %q, want it to count the 7 rules not met", link)
	}
	if strings.Contains(page, "/srv/work") {
		t.Error("a local path reached the page")
	}
}

// Every key a policy can hold has a rule on the page. A key csaw audit
// learns and the page does not would be a rule the page leaves out without
// a word.
func TestRulesCoverEveryKeyAPolicyCanHold(t *testing.T) {
	var keys []string
	kind := reflect.TypeOf(audit.Policy{})
	for index := 0; index < kind.NumField(); index++ {
		name, _, _ := strings.Cut(kind.Field(index).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	if len(keys) != len(policyKeys) {
		t.Fatalf("a policy holds %v, and the page knows %v", keys, policyKeys)
	}
	known := map[string]bool{}
	for _, key := range policyKeys {
		known[key] = true
	}
	shown := map[string]bool{}
	for _, rule := range Build(held()).Rules.Sets[0].Rules {
		shown[rule.Key] = true
	}
	for _, key := range keys {
		if !known[key] {
			t.Errorf("the page does not know the policy key %s", key)
		}
		if !shown[key] {
			t.Errorf("a policy that sets %s has no rule for it on the page", key)
		}
	}
	// A policy that leaves everything out is told what it could say.
	if unset := unsetKeys(audit.Policy{}); strings.Join(unset, " ") != strings.Join(policyKeys, " ") {
		t.Errorf("an empty policy leaves out %v, want every key", unset)
	}
}

func TestRulesSayWhichLimitIsInForce(t *testing.T) {
	in := sample()
	in.Policy = audit.Policy{MaxContextTokens: 9000, MaxAlwaysTokens: 800}
	in.OrgPolicies = []audit.OrgPolicy{{Path: "/etc/csaw/policy.yml", Policy: audit.Policy{MaxContextTokens: 6000, MaxAlwaysTokens: 4000}}}
	in.Limits = audit.BudgetLimits{MaxContextTokens: 6000, ContextFromOrg: true, MaxAlwaysTokens: 800}
	context := budget.Of(in.Mounted)
	in.Audit.Budget = &context
	in.Audit.Findings = []audit.Finding{
		{ID: "budget.within", Severity: audit.SeverityOK},
		{ID: "budget.always.exceeded", Severity: audit.SeverityError, Message: "over the limit"},
		{ID: "budget.within", Severity: audit.SeverityOK, Policy: audit.PolicyOrg, Layer: 1},
		{ID: "budget.always.within", Severity: audit.SeverityOK, Policy: audit.PolicyOrg, Layer: 1},
	}

	rules := Build(in).Rules
	if len(rules.Sets) != 2 || rules.Sets[1].Title != "Organization policy" || !rules.Sets[1].Org || rules.Sets[1].Where != orgPolicyName || rules.Sets[1].Note != "on this machine, for every project" {
		t.Fatalf("the sets are %+v", rules.Sets)
	}
	project, org := rules.Sets[0].Rules, rules.Sets[1].Rules
	if len(project) != 2 || len(org) != 2 {
		t.Fatalf("%d and %d rules, want 2 and 2", len(project), len(org))
	}
	// The whole context: the organization's 6,000 is tighter than 9,000.
	if project[0].InForce || len(project[0].Notes) != 1 || project[0].Notes[0] != "Looser than the 6,000 tokens the organization policy allows, which is the limit in force." {
		t.Errorf("the project's limit on the context is %+v", project[0])
	}
	if !org[0].InForce || len(org[0].Notes) != 0 {
		t.Errorf("the organization's limit on the context is %+v", org[0])
	}
	// Every session: the project's 800 is tighter than 4,000.
	if !project[1].InForce || project[1].Word != ruleUnmet {
		t.Errorf("the project's limit on every session is %+v", project[1])
	}
	if org[1].InForce || org[1].Word != ruleMet || len(org[1].Notes) != 1 || org[1].Notes[0] != "Looser than the 800 tokens the project's policy allows, which is the limit in force." {
		t.Errorf("the organization's limit on every session is %+v", org[1])
	}
	if rules.Summary != "4 rules from 2 policies: 3 met, 1 not met" {
		t.Errorf("Summary = %q", rules.Summary)
	}
	part := section(t, render(t, in), "policy")
	if got := strings.Count(part, "the limit in force</span>"); got != 2 {
		t.Errorf("the page marks %d limits as in force, want 2", got)
	}
	if strings.Contains(part, "/etc/csaw") {
		t.Error("the page names where the organization policy is")
	}

	// Two policies that set the same limit.
	in.Policy.MaxContextTokens = 6000
	in.Limits.ContextFromOrg = false
	rules = Build(in).Rules
	if same := rules.Sets[1].Rules[0]; same.InForce || len(same.Notes) != 1 || same.Notes[0] != "The same limit as the project's policy sets." {
		t.Errorf("an organization limit equal to the project's is %+v", same)
	}
	if !rules.Sets[0].Rules[0].InForce {
		t.Error("the project's limit is not marked as the one in force")
	}
}

func TestRulesOfEachOrganizationPolicyAreJudgedByItsOwnFindings(t *testing.T) {
	in := sample()
	in.Audit.PolicyFound = false
	in.Policy = audit.Policy{}
	in.OrgPolicies = []audit.OrgPolicy{
		{Path: "/etc/csaw/policy.yml", Policy: audit.Policy{BlockedKinds: []mount.Kind{mount.KindHook}, RequireLock: true}},
		{Path: "/srv/home/sam/org.yml", FromEnv: true, Policy: audit.Policy{BlockedKinds: []mount.Kind{mount.KindHook, mount.KindMCP}}},
	}
	in.Audit.Findings = []audit.Finding{
		{ID: "lock.untracked", Severity: audit.SeverityError, Message: "the lock is not committed", Path: ".csaw/lock.yml"},
		{ID: "kind.blocked.clear", Severity: audit.SeverityOK, Policy: audit.PolicyOrg, Layer: 1},
		{ID: "kind.blocked.active", Severity: audit.SeverityError, Message: "blocked kind mcp is active", Kind: "mcp", Path: ".mcp.json", Policy: audit.PolicyOrg, Layer: 2},
	}

	rules := Build(in).Rules
	if !rules.Present || !rules.NoProject || len(rules.Sets) != 2 {
		t.Fatalf("Present %v, NoProject %v, %d sets", rules.Present, rules.NoProject, len(rules.Sets))
	}
	if len(rules.Fixes) != 1 || rules.Fixes[0].Command != "csaw audit --init" {
		t.Errorf("a project with no policy of its own is offered %+v", rules.Fixes)
	}
	first, second := rules.Sets[0], rules.Sets[1]
	if first.Title != "Organization policy 1" || second.Title != "Organization policy 2" || first.Note != "on this machine, for every project" || second.Note != "named by CSAW_ORG_POLICY" {
		t.Errorf("the sets are %q (%s) and %q (%s)", first.Title, first.Note, second.Title, second.Note)
	}
	words := func(set RuleSet) string {
		var out []string
		for _, rule := range set.Rules {
			out = append(out, rule.Key+": "+rule.Word)
		}
		return strings.Join(out, "; ")
	}
	// The lock is checked once, for whichever policy asks, and the mcp
	// file breaks the second policy's rule and not the first's.
	if got := words(first); got != "blocked_kinds: Met; require_lock: Not met" {
		t.Errorf("the first organization policy: %s", got)
	}
	if got := words(second); got != "blocked_kinds: Met; blocked_kinds: Not met" {
		t.Errorf("the second organization policy: %s", got)
	}
	if strings.Join(first.Unset, " ") != "required_sources allowed_sources blocked_sources required_kinds blocked_paths max_context_tokens max_always_tokens" {
		t.Errorf("the first leaves out %v", first.Unset)
	}

	page := render(t, in)
	part := section(t, page, "policy")
	for _, want := range []string{"Organization policy 1", "Organization policy 2", "named by CSAW_ORG_POLICY", "The project has no policy of its own", `data-copy="csaw audit --init"`, html.EscapeString(orgPolicyName)} {
		if !strings.Contains(part, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
	for _, local := range []string{"/etc/csaw", "/srv/home", "org.yml"} {
		if strings.Contains(page, local) {
			t.Errorf("the page names %s", local)
		}
	}
}

func TestNoPolicyIsAnInvitation(t *testing.T) {
	in := sample()
	in.Audit.PolicyFound = false
	in.Policy = audit.Policy{}
	in.Limits = audit.BudgetLimits{}
	in.Audit.Findings = []audit.Finding{{ID: "policy.missing", Severity: audit.SeverityWarn, Message: "no policy"}}

	rules := Build(in).Rules
	if rules.Present || len(rules.Sets) != 0 || rules.Unmet != 0 || rules.NoProject {
		t.Fatalf("Rules = %+v, want none", rules)
	}
	if len(rules.Fixes) != 1 || rules.Fixes[0].Command != "csaw audit --init" {
		t.Fatalf("the invitation offers %+v, want csaw audit --init", rules.Fixes)
	}
	page := render(t, in)
	part := section(t, page, "policy")
	for _, want := range []string{"No policy holds this project to anything yet", `data-copy="csaw audit --init"`, "writes a starter policy to fill in", "Where context may come from."} {
		if !strings.Contains(part, want) {
			t.Errorf("the invitation lacks %q", want)
		}
	}
	// An invitation, not an empty table.
	for _, absent := range []string{`class="ruleset"`, `class="rules"`, "<table", "0 rules"} {
		if strings.Contains(part, absent) {
			t.Errorf("the invitation holds %q", absent)
		}
	}
	if link := between(t, page, `<a href="#policy">`, "</a>"); link != "Policy" {
		t.Errorf("the navigation link is %q, want the word alone", link)
	}
}

func TestAPolicyWithNoRulesSaysSo(t *testing.T) {
	in := sample()
	in.Policy = audit.Policy{}
	in.Limits = audit.BudgetLimits{}
	in.Audit.Findings = []audit.Finding{{ID: "policy.empty", Severity: audit.SeverityWarn, Message: "the policy sets no rules"}}

	rules := Build(in).Rules
	if !rules.Present || len(rules.Sets) != 1 || len(rules.Sets[0].Rules) != 0 || rules.Sets[0].Summary != "no rules" || rules.Summary != "no rules in 1 policy" || rules.Tone != toneWarn {
		t.Fatalf("Rules = %+v", rules)
	}
	part := section(t, render(t, in), "policy")
	if !strings.Contains(part, "This policy sets no rules") {
		t.Error("the page does not say that the policy sets no rules")
	}
}

func TestRulesTheAuditCouldNotCheck(t *testing.T) {
	in := sample()
	in.Policy = audit.Policy{RequireLock: true, MaxContextTokens: 5000, BlockedKinds: []mount.Kind{mount.KindHook}}
	in.Limits = audit.BudgetLimits{MaxContextTokens: 5000}
	in.Audit.Budget = nil
	in.Audit.Findings = []audit.Finding{
		{ID: "lock.match", Severity: audit.SeverityOK},
		{ID: "lock.tracking_unknown", Severity: audit.SeverityWarn, Message: "git could not say whether the lock is committed", Path: ".csaw/lock.yml"},
		{ID: "budget.unknown", Severity: audit.SeverityError, Message: "a file's size is not on record"},
	}

	rules := Build(in).Rules.Sets[0].Rules
	if len(rules) != 3 {
		t.Fatalf("%d rules, want 3", len(rules))
	}
	// Nothing was said about the blocked kind: not met, not broken.
	if kind := rules[0]; kind.Word != ruleUnchecked || kind.Tone != toneQuiet || len(kind.Notes) != 1 || len(kind.Findings) != 0 {
		t.Errorf("a rule the audit said nothing about is %+v", kind)
	}
	if locked := rules[1]; locked.Word != ruleUnchecked || locked.Tone != toneWarn || len(locked.Findings) != 1 || locked.Findings[0].ID != "lock.tracking_unknown" {
		t.Errorf("a lock git could not be asked about is %+v", locked)
	}
	// A limit that cannot be checked is an error to the audit, and is
	// drawn as one, with no bar that would have to guess.
	if limit := rules[2]; limit.Word != ruleUnchecked || limit.Tone != toneBad || limit.Meter != nil || len(limit.Findings) != 1 || limit.Findings[0].ID != "budget.unknown" {
		t.Errorf("a limit that cannot be checked is %+v", limit)
	}
}

func TestARuleLinksToItsFirstFindingsAndCountsTheRest(t *testing.T) {
	in := sample()
	in.Policy = audit.Policy{BlockedKinds: []mount.Kind{mount.KindMCP}}
	in.Audit.Findings = nil
	for index := 0; index < 5; index++ {
		in.Audit.Findings = append(in.Audit.Findings, audit.Finding{ID: "kind.blocked.active", Severity: audit.SeverityError, Message: "blocked", Kind: "mcp", Path: fmt.Sprintf(".claude/mcp/%d.json", index)})
	}
	built := Build(in)
	rule := built.Rules.Sets[0].Rules[0]
	if len(rule.Findings) != 3 || rule.More != 2 || rule.Findings[0].About != ".claude/mcp/0.json" || rule.Findings[2].Anchor != "finding-3" {
		t.Fatalf("the rule links to %+v and counts %d more", rule.Findings, rule.More)
	}
	if part := section(t, render(t, in), "policy"); !strings.Contains(part, "and 2 more") {
		t.Error("the page does not count the findings it does not link to")
	}
}

func TestHostilePolicyValuesAreShownAsTextAndRunNothing(t *testing.T) {
	name, ref, allowed, blocked, path, key, local := hostile[0]+"-name", hostile[1]+"-ref", hostile[2]+"-allowed", hostile[3]+"-blocked", hostile[4]+"-path", hostile[5]+"-key", "local:"+hostile[6]+"-local"
	in := sample()
	in.Policy = audit.Policy{
		RequiredSources: []audit.SourceRequirement{
			{Name: name, URL: "https://sam:hunter2@example.com/acme/context.git", Ref: ref},
			{Name: "mirror", URL: "/opt/context/team.git"},
			{Name: "shared", URL: `C:\Users\sam\context`},
		},
		AllowedSources:   []string{allowed, "file:///opt/context/other.git", local},
		BlockedSources:   []string{blocked},
		RequiredKinds:    []mount.Kind{mount.Kind(hostile[7] + "-kind")},
		BlockedKinds:     []mount.Kind{mount.Kind(hostile[0] + "-blockedkind")},
		BlockedPaths:     []string{path, "/srv/home/sam/private/**"},
		MaxContextTokens: 5000,
		UnknownKeys:      []string{key},
	}
	in.OrgPolicies = []audit.OrgPolicy{{Path: "/etc/csaw/policy.yml", Policy: audit.Policy{BlockedSources: []string{hostile[1] + "-orgblocked"}}}}
	in.Audit.Findings = []audit.Finding{
		{ID: "source.required.missing", Severity: audit.SeverityError, Message: "required source is not active", Source: name},
		{ID: "policy.unknown_key", Severity: audit.SeverityWarn, Message: fmt.Sprintf("policy key %q is not one csaw checks", key), Path: "/srv/work/payments-api/.csaw/policy.yml"},
		{ID: "path.blocked.active", Severity: audit.SeverityError, Message: "blocked", Path: path, Detail: "matched " + path},
		{ID: "source.blocked.active", Severity: audit.SeverityError, Message: "blocked", Source: hostile[2] + "-orgsource", Detail: "matched " + hostile[1] + "-orgblocked", Policy: audit.PolicyOrg, Layer: 1},
	}

	page := render(t, in)
	assertEscaped(t, page, []string{name, ref, allowed, blocked, path, key, local, hostile[1] + "-orgblocked"})
	assertInert(t, page)
	for _, secret := range []string{"hunter2", "/opt/context", `C:\Users`, "/srv/home", "/srv/work", "/etc/csaw", "file://"} {
		if strings.Contains(html.UnescapeString(page), secret) {
			t.Errorf("the page holds %q", secret)
		}
	}
	part := section(t, page, "policy")
	for _, want := range []string{"example.com/acme/context", html.EscapeString(localFolderName), "~/private/**"} {
		if !strings.Contains(part, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
	// The rule each hostile value broke still links to its finding.
	rules := Build(in).Rules
	if first := rules.Sets[0].Rules[0]; first.Word != ruleUnmet || len(first.Findings) != 1 {
		t.Errorf("the required source with a hostile name is %+v", first)
	}
	if org := rules.Sets[1].Rules[0]; org.Word != ruleUnmet || len(org.Findings) != 1 {
		t.Errorf("the organization's blocked source is %+v", org)
	}
	// The one command the section may offer is csaw's own.
	for _, command := range copyPattern.FindAllStringSubmatch(part, -1) {
		t.Errorf("the section offers %q to copy", html.UnescapeString(command[1]))
	}
}

func TestOnThisMachine(t *testing.T) {
	for value, want := range map[string]bool{
		"/opt/context":                    true,
		"file:///opt/context":             true,
		"~/context":                       true,
		`C:\Users\sam\context`:            true,
		"D:/context":                      true,
		`\\server\share\context`:          true,
		"github.com/acme/*":               false,
		"https://github.com/acme/context": false,
		"git@github.com:acme/context.git": false,
		"local:notes":                     false,
		"":                                false,
	} {
		if got := onThisMachine(value); got != want {
			t.Errorf("onThisMachine(%q) = %v, want %v", value, got, want)
		}
	}
}

// The project's policy file is named from the project's root, and written
// the one way on every system: a page made on Windows says .csaw/policy.yml
// as the documentation does.
func TestThePolicyFileIsNamedTheSameOnEverySystem(t *testing.T) {
	in := held()
	in.ProjectRoot = `C:\work\payments-api`
	in.Status.ProjectRoot = in.ProjectRoot
	in.Audit.PolicyPath = `C:\work\payments-api\.csaw\policy.yml`

	set := Build(in).Rules.Sets[0]
	if set.Where != ".csaw/policy.yml" {
		t.Errorf("the policy is at %q, want .csaw/policy.yml", set.Where)
	}
	if part := section(t, render(t, in), "policy"); !strings.Contains(part, `<code class="ruleset-where">.csaw/policy.yml</code>`) || strings.Contains(part, `C:\work`) {
		t.Errorf("the section does not name the policy file from the project's root")
	}
}
