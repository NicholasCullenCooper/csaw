package main

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
)

var (
	moveWordsPattern   = regexp.MustCompile(`(?s)<p class="move-words">(.*?)</p>`)
	tagsPattern        = regexp.MustCompile(`<[^>]*>`)
	ruleLinkPattern    = regexp.MustCompile(`<a href="#(finding-\d+)"><code>([^<]*)</code>`)
	findingHeadPattern = regexp.MustCompile(`<li class="finding tone-\w+" id="(finding-\d+)">(?s:.*?)<code class="finding-id">([^<]*)</code>`)
	ruleStatePattern   = regexp.MustCompile(`<span class="rule-state"><svg[^>]*><use[^>]*/></svg>([^<]*)</span>`)
)

// pageSection is one section of a report page.
func pageSection(t *testing.T, page string, id string) string {
	t.Helper()
	start := strings.Index(page, `<section id="`+id+`"`)
	if start < 0 {
		t.Fatalf("the page has no section %s", id)
	}
	end := strings.Index(page[start:], "</section>")
	if end < 0 {
		t.Fatalf("the section %s does not end", id)
	}
	return page[start : start+end]
}

// asRead is a piece of a page as a reader sees it.
func asRead(fragment string) string {
	return html.UnescapeString(tagsPattern.ReplaceAllString(fragment, ""))
}

// lockChangesOnPage lists the changes a page's section on the lock names,
// one line for each.
func lockChangesOnPage(t *testing.T, page string) []string {
	t.Helper()
	var lines []string
	for _, match := range moveWordsPattern.FindAllStringSubmatch(pageSection(t, page, "changes"), -1) {
		lines = append(lines, asRead(match[1]))
	}
	return lines
}

// agreeWithLockDiff fails unless a page says of the lock what csaw lock diff
// says with the same arguments: every line, in its order, the line about
// the context, and the two digests.
func (e *e2eEnv) agreeWithLockDiff(page string, sourceURL string, args ...string) {
	e.t.Helper()
	printed := e.run(append([]string{"lock", "diff"}, args...)...)
	doc, err := e.jsonRun(append([]string{"lock", "diff"}, args...)...)
	if err != nil {
		e.t.Fatalf("lock diff --json: %v", err)
	}
	words := strs(at(doc, "words"))
	if len(words) == 0 {
		e.t.Fatalf("csaw lock diff %v names no change, so the test proves nothing:\n%s", args, printed)
	}
	// A page names no folder of the machine it was written on, and the
	// sources here are fetched from one.
	var want []string
	for _, line := range words {
		if !strings.Contains(printed, "  - "+line+"\n") {
			e.t.Errorf("csaw lock diff prints no line %q:\n%s", line, printed)
		}
		want = append(want, strings.ReplaceAll(line, sourceURL, "<a local folder>"))
	}
	got := lockChangesOnPage(e.t, page)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		e.t.Errorf("the page lists\n%s\nand csaw lock diff %v says\n%s", strings.Join(got, "\n"), args, strings.Join(want, "\n"))
	}

	section := pageSection(e.t, page, "changes")
	read := asRead(section)
	if count := fmt.Sprintf("the lock changes in %d way", len(words)); !strings.Contains(read, count) {
		e.t.Errorf("the page does not say %q", count)
	}
	context := ""
	for _, line := range strings.Split(printed, "\n") {
		if strings.HasPrefix(line, "The context ") {
			context = line
		}
	}
	if context == "" || !strings.Contains(read, context) {
		e.t.Errorf("the page does not say of the context what csaw lock diff does: %q", context)
	}
	for _, key := range []string{"digest_before", "digest_after"} {
		if digest, _ := at(doc, key).(string); digest != "" && !strings.Contains(section, digest) {
			e.t.Errorf("the page lacks the %s %s", key, digest)
		}
	}
	// The change in tokens the page draws is the one between the two
	// budgets csaw lock diff gives.
	before, _ := at(doc, "budget_before", "tokens").(float64)
	after, _ := at(doc, "budget_after", "tokens").(float64)
	if delta := int64(after - before); delta > 0 && !strings.Contains(html.UnescapeString(section), fmt.Sprintf(`<span class="delta-number">+%s</span>`, thousands(delta))) {
		e.t.Errorf("the page does not draw the context growing by %d tokens", delta)
	}
}

func thousands(number int64) string {
	text := fmt.Sprint(number)
	for at := len(text) - 3; at > 0; at -= 3 {
		text = text[:at] + "," + text[at:]
	}
	return text
}

func TestE2EReportLockChangesAgreeWithLockDiff(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	work, url, lockedCommit := env.teamProject()

	// Committed and untouched: nothing to list.
	quiet := env.reportPage()
	if section := pageSection(t, quiet, "changes"); !strings.Contains(section, "Nothing changed in the lock") || strings.Contains(section, `class="moves"`) {
		t.Fatalf("the page of an unchanged lock says:\n%s", asRead(section))
	}

	newCommit := env.pushSource(work, map[string]string{
		"rules/go.md":  "rule v2, with a good deal more to say than the first one had",
		"rules/new.md": "added later",
	}, "newer rules")
	if err := os.Remove(filepath.Join(work, "skills", "demo", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	newCommit = env.pushSource(work, nil, "the demo skill goes")
	env.run("pull", "team")
	env.run("update")
	env.run("use", "team/backend", "--tools", "claude")

	// Against the last commit, as csaw lock diff compares with no
	// arguments.
	page := env.reportPage()
	env.agreeWithLockDiff(page, url)
	section := pageSection(t, page, "changes")
	for _, want := range []string{
		"From <code>HEAD</code> to the working tree",
		"source <code class=\"wrapping\">team</code> moves from commit " + lockedCommit[:12] + " to " + newCommit[:12],
		"<code class=\"wrapping\">.claude/rules/new.md</code> is added, from team",
		"<code class=\"wrapping\">.claude/rules/go.md</code> changes",
		"is removed (it came from team)",
		"tool <code class=\"wrapping\">codex</code> is removed",
		`data-copy="csaw lock diff"`,
	} {
		if !strings.Contains(section, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
	if doc, err := env.jsonRun("report", "--no-open"); err != nil || at(doc, "result", "compared_with") != "HEAD" {
		t.Errorf("report --json = %v (%v), want compared_with HEAD", at(doc, "result"), err)
	}

	// Committed, the default comparison is quiet again, and --compare
	// counts from the revision it names.
	env.commitLock()
	if section := pageSection(t, env.reportPage(), "changes"); !strings.Contains(section, "Nothing changed in the lock") || !strings.Contains(section, "csaw report --compare") {
		t.Errorf("after the commit the page says:\n%s", asRead(section))
	}
	page = env.reportPage("--compare", "HEAD~1")
	env.agreeWithLockDiff(page, url, "HEAD~1")
	// HEAD~1 is shown, and is not offered as a command to paste: a tilde
	// is not safe in every shell the page promises.
	if section := pageSection(t, page, "changes"); !strings.Contains(section, "From <code>HEAD~1</code> to the working tree") || strings.Contains(section, `data-copy="csaw lock diff`) {
		t.Errorf("the page compared with HEAD~1 says:\n%s", asRead(section))
	}
	// A tag, a branch and a commit name the same lock.
	runGit(t, env.projectDir, "tag", "before-the-change", "HEAD~1")
	runGit(t, env.projectDir, "branch", "review-base", "HEAD~1")
	for _, revision := range []string{"before-the-change", "review-base", gitOutput(t, env.projectDir, "rev-parse", "HEAD~1")} {
		page := env.reportPage("--compare", revision)
		env.agreeWithLockDiff(page, url, revision)
		if section := pageSection(t, page, "changes"); !strings.Contains(section, `data-copy="csaw lock diff `+revision+`"`) {
			t.Errorf("the page compared with %s does not offer csaw lock diff %s to copy", revision, revision)
		}
	}
	// A branch can be named to break a page or a shell. It is compared
	// with like any other, shown as text, and never offered for pasting.
	hostile := `review';alert(1)&$(id)`
	runGit(t, env.projectDir, "branch", hostile, "HEAD~1")
	page = env.reportPage("--compare", hostile)
	env.agreeWithLockDiff(page, url, hostile)
	if strings.Contains(page, hostile) || !strings.Contains(html.UnescapeString(page), "From <code>"+hostile+"</code> to the working tree") {
		t.Error("a branch with a hostile name is not shown as text")
	}
	if section := pageSection(t, page, "changes"); strings.Contains(section, `data-copy="csaw lock diff`) {
		t.Error("a branch with a hostile name is offered as a command to paste")
	}

	target := filepath.Join(filepath.Dir(env.projectDir), "compared.html")
	doc, err := env.jsonRun("report", "--out", target, "--compare", "review-base")
	if err != nil || at(doc, "result", "compared_with") != "review-base" || at(doc, "result", "report") != target {
		t.Errorf("report --compare --json = %v (%v)", at(doc, "result"), err)
	}

	// A revision with no lock is read as an empty one, as csaw lock diff
	// reads it: everything is new, and the page says why.
	first := gitOutput(t, env.projectDir, "rev-list", "--max-parents=0", "HEAD")
	page = env.reportPage("--compare", first)
	env.agreeWithLockDiff(page, url, first)
	if section := pageSection(t, page, "changes"); !strings.Contains(section, "There is no lock to compare with there") || !strings.Contains(asRead(section), "source team is added") {
		t.Errorf("the page compared with a revision that has no lock says:\n%s", asRead(section))
	}
	if strings.Contains(page, filepath.ToSlash(filepath.Dir(env.projectDir))) {
		t.Error("the page names a folder of this machine")
	}

	// A revision git does not know is the caller's mistake, as it is for
	// csaw lock diff, and no page is written for it.
	for _, bad := range []string{"no-such-branch", "--upload-pack=x"} {
		unwritten := filepath.Join(filepath.Dir(env.projectDir), "unwritten.html")
		if _, err := env.runAllowError("report", "--no-open", "--out", unwritten, "--compare="+bad); exitCode(err) != 2 {
			t.Errorf("--compare %s: exit %d (%v), want 2", bad, exitCode(err), err)
		}
		if _, err := os.Stat(unwritten); err == nil {
			t.Errorf("--compare %s wrote a page", bad)
		}
	}
}

func TestE2EReportLockChangesQuietCases(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)

	// Nothing mounted and nothing committed: no lock anywhere.
	if section := pageSection(t, env.reportPage(), "changes"); !strings.Contains(section, "This project has no lock") {
		t.Errorf("a project with no lock:\n%s", asRead(section))
	}

	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude")

	// Mounted, and the lock is not committed yet: everything is new, and
	// the page says what to do about it.
	page := env.reportPage()
	section := pageSection(t, page, "changes")
	for _, want := range []string{"No lock is committed yet", "The last commit has no .csaw/lock.yml", `data-copy="git add -f .csaw/lock.yml"`, "is added"} {
		if !strings.Contains(asRead(section), want) && !strings.Contains(section, want) {
			t.Errorf("a lock that is not committed yet lacks %q:\n%s", want, asRead(section))
		}
	}
	env.agreeWithLockDiff(page, url)

	// The same lock in a folder git knows nothing of.
	if err := os.RemoveAll(filepath.Join(env.projectDir, ".git")); err != nil {
		t.Fatal(err)
	}
	section = pageSection(t, env.reportPage(), "changes")
	if !strings.Contains(section, "The project is not a git repository") || strings.Contains(section, `class="moves"`) {
		t.Errorf("a project that is not in git:\n%s", asRead(section))
	}
	if !strings.Contains(asRead(section), "from 1 source") {
		t.Errorf("the page does not say what the lock holds:\n%s", asRead(section))
	}
	// Named or not, there is no revision to read there.
	if _, err := env.runAllowError("report", "--no-open", "--compare", "main"); exitCode(err) != 2 {
		t.Errorf("--compare in a folder that is not a repository: exit %d (%v), want 2", exitCode(err), err)
	}
}

func TestE2EReportListsEachRuleOfEachPolicy(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	writeProjectFile(t, env, ".csaw/policy.yml", strings.Join([]string{
		"require_lock: true",
		"required_sources:",
		"  - name: team",
		"  - name: security",
		"allowed_sources:",
		"  - github.com/acme/*",
		"blocked_sources:",
		"  - '*-experimental'",
		"required_kinds:",
		"  - instructions",
		"  - agents",
		"blocked_kinds:",
		"  - hooks",
		"blocked_paths:",
		"  - .claude/skills/code-review/**",
		"  - rules/**",
		"max_context_tokens: 100000",
		"max_always_tokens: 50",
		"review_window_days: 30",
		"",
	}, "\n"))
	org := filepath.Join(filepath.Dir(env.projectDir), "org", "policy.yml")
	writeFile(t, org, "blocked_kinds:\n  - mcp\nmax_context_tokens: 60000\nmax_always_tokens: 90000\n")
	t.Setenv(audit.OrgPolicyEnv, org)
	env.commitLock()

	found, _ := env.jsonRun("audit")
	type finding struct{ id, severity, policy string }
	var open []finding
	list, _ := at(found, "findings").([]any)
	for _, each := range list {
		id, _ := at(each, "id").(string)
		severity, _ := at(each, "severity").(string)
		policy, _ := at(each, "policy").(string)
		if severity == "error" || severity == "warn" {
			open = append(open, finding{id, severity, policy})
		}
	}
	if len(open) < 8 {
		t.Fatalf("the audit found %d things to fix, want a policy that is partly unmet: %v", len(open), open)
	}

	page := env.reportPage()
	section := pageSection(t, page, "policy")

	// Every link from a rule leads to the finding it names.
	onPage := map[string]string{}
	for _, match := range findingHeadPattern.FindAllStringSubmatch(page, -1) {
		onPage[match[1]] = match[2]
	}
	linked := map[string]int{}
	for _, match := range ruleLinkPattern.FindAllStringSubmatch(section, -1) {
		if onPage[match[1]] != match[2] {
			t.Errorf("a rule links to %s as %s, and that finding is %q", match[1], match[2], onPage[match[1]])
		}
		linked[match[2]]++
	}
	// And every finding a rule of a policy left has a rule that links to
	// it: nothing the audit holds against the project is missing here.
	want := map[string]int{}
	for _, each := range open {
		switch each.id {
		case "source.required.missing", "source.allowed.unlisted", "kind.required.missing", "kind.blocked.active", "path.blocked.active", "path.blocked.source_form", "budget.always.exceeded", "policy.unknown_key":
			want[each.id]++
		}
	}
	for _, id := range []string{"source.required.missing", "source.allowed.unlisted", "kind.required.missing", "kind.blocked.active", "path.blocked.active", "path.blocked.source_form", "budget.always.exceeded", "policy.unknown_key"} {
		if want[id] == 0 {
			t.Errorf("the audit made no %s, so the test proves nothing about it", id)
		}
		if linked[id] == 0 {
			t.Errorf("no rule links to the audit's %s", id)
		}
	}

	var words []string
	for _, match := range ruleStatePattern.FindAllStringSubmatch(section, -1) {
		words = append(words, match[1])
	}
	// The project's thirteen rules in the order the page lists them, then
	// the organization's three.
	wantWords := []string{
		"Met", "Not met", // required_sources: team, security
		"Not met",        // allowed_sources
		"Met",            // blocked_sources
		"Met", "Not met", // required_kinds: instructions, agents
		"Met",                       // blocked_kinds: hooks
		"Not met", "Blocks nothing", // blocked_paths
		"Met",        // require_lock
		"Met",        // max_context_tokens
		"Not met",    // max_always_tokens
		"Not a rule", // review_window_days
		"Not met",    // the organization's blocked_kinds: mcp
		"Met", "Met", // and its two limits
	}
	if strings.Join(words, "; ") != strings.Join(wantWords, "; ") {
		t.Errorf("the rules are\n%s\nwant\n%s", strings.Join(words, "; "), strings.Join(wantWords, "; "))
	}

	read := asRead(section)
	for _, want := range []string{
		"16 rules from 2 policies: 8 met, 6 not met, 2 to look at",
		"The project's policy", ".csaw/policy.yml",
		"Organization policy", "named by CSAW_ORG_POLICY",
		"Source security must be mounted.",
		"Context may come only from github.com/acme/*.",
		"Nothing may be mounted at rules/**.",
		"All the mounted context may be at most 100,000 tokens.",
		"Looser than the 60,000 tokens the organization policy allows, which is the limit in force.",
		"The context read at the start of every session may be at most 50 tokens. the limit in force",
		"Looser than the 50 tokens the project's policy allows, which is the limit in force.",
		"review_window_days is not a key csaw knows",
	} {
		if !strings.Contains(read, want) {
			t.Errorf("the section does not say %q", want)
		}
	}
	if strings.Contains(page, filepath.ToSlash(filepath.Dir(org))) || strings.Contains(page, filepath.ToSlash(filepath.Dir(env.projectDir))) {
		t.Error("the page names a folder of this machine")
	}
	if link := pageNavLink(t, page, "policy"); !strings.Contains(link, ">6<") {
		t.Errorf("the navigation link to the policy is %q, want it to count the 6 rules not met", link)
	}
}

func pageNavLink(t *testing.T, page string, id string) string {
	t.Helper()
	open := `<a href="#` + id + `">`
	start := strings.Index(page, open)
	if start < 0 {
		t.Fatalf("the page has no link to %s", id)
	}
	rest := page[start+len(open):]
	return rest[:strings.Index(rest, "</a>")]
}

func TestE2EReportInvitesAPolicyWhereThereIsNone(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	if err := os.Remove(filepath.Join(env.projectDir, ".csaw", "policy.yml")); err != nil {
		t.Fatal(err)
	}

	page := env.reportPage()
	section := pageSection(t, page, "policy")
	for _, want := range []string{"No policy holds this project to anything yet", `data-copy="csaw audit --init"`} {
		if !strings.Contains(section, want) {
			t.Errorf("the invitation lacks %q:\n%s", want, asRead(section))
		}
	}
	if strings.Contains(section, `class="ruleset"`) || strings.Contains(section, "<table") {
		t.Error("a project with no policy is shown a list of rules")
	}
	if link := pageNavLink(t, page, "policy"); link != "Policy" {
		t.Errorf("the navigation link to the policy is %q", link)
	}

	// The command the invitation gives is one csaw has, and after it the
	// section lists the policy it wrote: one that sets no rules yet.
	env.run("audit", "--init")
	section = pageSection(t, env.reportPage(), "policy")
	if !strings.Contains(section, "This policy sets no rules") || strings.Contains(section, "No policy holds this project") {
		t.Errorf("after csaw audit --init the section says:\n%s", asRead(section))
	}

	// An organization policy alone holds the project too.
	if err := os.Remove(filepath.Join(env.projectDir, ".csaw", "policy.yml")); err != nil {
		t.Fatal(err)
	}
	org := filepath.Join(filepath.Dir(env.projectDir), "org", "policy.yml")
	writeFile(t, org, "require_lock: true\nblocked_kinds:\n  - hooks\n")
	t.Setenv(audit.OrgPolicyEnv, org)
	section = pageSection(t, env.reportPage(), "policy")
	read := asRead(section)
	for _, want := range []string{"Organization policy", "all 2 rules met", "The project has no policy of its own", "The lock must be committed to git, and what is mounted must match it."} {
		if !strings.Contains(read, want) {
			t.Errorf("under an organization policy alone the section does not say %q:\n%s", want, read)
		}
	}
}
