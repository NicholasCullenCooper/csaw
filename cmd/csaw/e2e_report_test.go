package main

import (
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
)

// No test starts a browser. Every page a command under test would have
// opened is noted here instead, for the test to look at.
var pagesOpenedInTests []string

func init() {
	openReport = func(path string) error {
		pagesOpenedInTests = append(pagesOpenedInTests, path)
		return nil
	}
}

// atATerminal makes csaw report take the run for a person's, or not, until
// the test ends, and forgets the pages opened before it.
func atATerminal(t *testing.T, yes bool) {
	t.Helper()
	was := reportAtTerminal
	reportAtTerminal = func() bool { return yes }
	pagesOpenedInTests = nil
	t.Cleanup(func() {
		reportAtTerminal = was
		pagesOpenedInTests = nil
	})
}

// reportProject is a project with a team source mounted for both tools
// and a committed lock. The source has more than the profile mounts: a
// skill the page should offer, whose description was written to break out
// of the page it is shown on.
func reportProject(env *e2eEnv) (work string) {
	env.t.Helper()
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":                    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/code-review/**\n    - .mcp.json\n",
		"AGENTS.md":                   "# Team instructions\n" + strings.Repeat("Keep the change small and say why.\n", 40),
		"rules/go.md":                 strings.Repeat("Wrap an error with what was being done.\n", 12),
		"rules/sql.md":                strings.Repeat("Every migration can be rolled back.\n", 9),
		"skills/code-review/SKILL.md": "---\nname: code-review\ndescription: Review a change before it is merged\n---\n\n" + strings.Repeat("Read the diff before the summary.\n", 30),
		"skills/code-review/notes.md": strings.Repeat("Name the risk plainly.\n", 7),
		"skills/deploy/SKILL.md":      "---\nname: deploy\ndescription: \"</script><script>alert(1)</script> <img src=x onerror=alert(2)>\"\n---\n\n1. Run make image.\n",
		".mcp.json":                   `{"mcpServers":{"db":{"command":"db-mcp"}}}` + "\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	writeProjectFile(env.t, env, ".csaw/policy.yml", "require_lock: true\nmax_context_tokens: 100000\nmax_always_tokens: 100000\n")
	env.commitLock()
	return work
}

func (e *e2eEnv) reportPage(args ...string) string {
	e.t.Helper()
	target := filepath.Join(filepath.Dir(e.projectDir), "page.html")
	e.run(append([]string{"report", "--no-open", "--out", target}, args...)...)
	content, err := os.ReadFile(target)
	if err != nil {
		e.t.Fatalf("csaw report did not write its page: %v", err)
	}
	return string(content)
}

var (
	tilePattern    = regexp.MustCompile(`(?s)<span class="tile-value">([\d,]+)</span>\s*<span class="tile-label">.*?</svg>(\w+)</span>`)
	fileRowPattern = regexp.MustCompile(`<li class="file" data-path="([^"]*)" data-kind="([^"]*)" data-source="([^"]*)" data-state="([^"]*)" data-tokens="(-?\d+)"`)
	copyPattern    = regexp.MustCompile(`data-copy="([^"]*)"`)
)

func TestE2EReportWritesAPageWithTheNumbersStatusGives(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	// One file edited, so that not every count is "fine".
	writeProjectFile(t, env, ".claude/rules/go.md", "edited in the project\n")

	status, err := env.jsonRun("status")
	if err != nil {
		t.Fatalf("status --json: %v", err)
	}
	before := env.snapshot()
	target := filepath.Join(filepath.Dir(env.projectDir), "out", "context.html")
	out := env.run("report", "--no-open", "--out", target)
	if !strings.Contains(out, "wrote "+target) {
		t.Errorf("csaw report said %q, want it to name %s", out, target)
	}
	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("csaw report did not write %s: %v", target, err)
	}
	page := string(content)

	// It wrote the page and changed nothing else: not the project, not a
	// source, not csaw's home.
	after := env.snapshot()
	delete(after, "out/")
	delete(after, "out/context.html")
	for path, was := range before {
		if after[path] != was {
			t.Errorf("csaw report changed %s", path)
		}
		delete(after, path)
	}
	for path := range after {
		t.Errorf("csaw report added %s", path)
	}

	// The counts of files by state are the ones csaw status gives.
	number := func(keys ...string) int64 {
		value, _ := at(status, keys...).(float64)
		return int64(value)
	}
	tiles := map[string]string{}
	for _, found := range tilePattern.FindAllStringSubmatch(page, -1) {
		tiles[found[2]] = found[1]
	}
	for label, key := range map[string]string{"Fine": "ok", "Behind": "behind", "Edited": "edited", "Missing": "repairable", "Broken": "broken"} {
		if want := budget.Thousands(number("summary", key)); tiles[label] != want {
			t.Errorf("the page counts %s files as %q, csaw status as %s", label, tiles[label], want)
		}
	}
	if number("summary", "edited") != 1 || number("summary", "ok") < 5 {
		t.Fatalf("the project is not the one this test means to report on: %v", at(status, "summary"))
	}

	// The budget is the one csaw status gives.
	tokens, always := number("budget", "tokens"), number("budget", "always_tokens")
	if tokens < 500 || always < 100 || always >= tokens {
		t.Fatalf("the budget is not one worth checking: %v", at(status, "budget"))
	}
	for what, want := range map[string]string{
		"total":  `<span class="hero-number">` + budget.Thousands(tokens) + `</span>`,
		"always": `<strong>` + budget.Thousands(always) + `</strong> read at the start of every session`,
		"rest":   `<strong>` + budget.Thousands(tokens-always) + `</strong> read when they are used`,
		"files":  fmt.Sprintf("tokens in %d files", number("budget", "files")),
		"digest": at(status, "lock", "digest").(string),
		"limit":  html.EscapeString("of the 100,000 tokens that the project's policy allows"),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks the %s as csaw status gives it: %q", what, want)
		}
	}
	for _, kind := range at(status, "budget", "by_kind").([]any) {
		want := `<td class="num">` + budget.Thousands(int64(at(kind, "tokens").(float64))) + `</td>`
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks the %v tokens of kind %v", at(kind, "tokens"), at(kind, "kind"))
		}
	}

	// Every mounted file is listed, with the size the lock records for it.
	locked, found, err := lock.Read(env.projectDir)
	if err != nil || !found {
		t.Fatalf("lock.Read: %v, found %v", err, found)
	}
	rows := map[string][]string{}
	for _, found := range fileRowPattern.FindAllStringSubmatch(page, -1) {
		rows[html.UnescapeString(found[1])] = found
	}
	if len(rows) != len(locked.Entries) || int64(len(rows)) != number("summary", "mounted") {
		t.Fatalf("the page lists %d files; the lock has %d and csaw status counts %d", len(rows), len(locked.Entries), number("summary", "mounted"))
	}
	for _, entry := range locked.Entries {
		row := rows[entry.Path]
		if row == nil {
			t.Errorf("the page does not list %s", entry.Path)
			continue
		}
		wantState := "ok"
		wantTokens := fmt.Sprint(budget.Tokens(entry.Bytes))
		if entry.Path == ".claude/rules/go.md" {
			wantState = "edited"
		}
		if row[4] != wantState || row[5] != wantTokens || (entry.SourcePath != "" && row[3] != "team") {
			t.Errorf("%s is listed as %s, %s tokens, from %q; want %s, %s tokens, from team", entry.Path, row[4], row[5], row[3], wantState, wantTokens)
		}
		if !strings.Contains(page, entry.ContentSHA256) {
			t.Errorf("the page lacks the hash of %s", entry.Path)
		}
	}
	commit := gitOutput(t, filepath.Join(env.csawHome, "sources", "team"), "rev-parse", "HEAD")
	if !strings.Contains(page, commit) {
		t.Errorf("the page lacks the commit the files came from, %s", commit)
	}

	// The audit's finding, with the command that goes with it.
	for _, want := range []string{"mount.unhealthy", `data-copy="csaw diff .claude/rules/go.md"`, "1 file needs a look"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}

	// What the source holds that is not mounted, and how to mount it.
	if !strings.Contains(page, `data-copy="csaw mount paths &#34;team/skills/deploy/**&#34; --keep"`) {
		t.Error("the page does not offer the skill that is not mounted")
	}
	if strings.Contains(page, `team/skills/code-review/**`) {
		t.Error("the page offers a skill that is mounted")
	}
}

func TestE2EReportShowsNoPathOfThisMachine(t *testing.T) {
	env := newE2EEnv(t)
	home, _ := toolHomes(t)
	reportProject(env)
	// A local source as well: a folder that exists on this machine only.
	personal := env.createRegistry("personal", map[string]string{
		"csaw.yml":       "mine:\n  include:\n    - rules/**\n",
		"rules/style.md": "short sentences\n",
	})
	env.run("source", "add", "personal", personal)
	env.run("use", "personal/mine", "--keep", "--tools", "claude,codex")
	// An organization policy, named by its full path in the audit.
	org := filepath.Join(filepath.Dir(env.projectDir), "org", "policy.yml")
	writeFile(t, org, "max_context_tokens: 200000\n")
	t.Setenv("CSAW_ORG_POLICY", org)

	page := env.reportPage()
	root := filepath.Dir(env.projectDir)
	local := []string{root, env.projectDir, env.csawHome, personal, org, filepath.Dir(home)}
	for _, path := range local {
		spelled := []string{path, filepath.ToSlash(path)}
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			spelled = append(spelled, resolved, filepath.ToSlash(resolved))
		}
		for _, text := range spelled {
			for _, form := range []string{text, html.EscapeString(text)} {
				if at := strings.Index(page, form); at >= 0 {
					t.Fatalf("the page holds the local path %s: …%s…", form, page[max(0, at-100):min(len(page), at+len(form)+60)])
				}
			}
		}
	}
	if strings.Contains(page, "file://") {
		t.Error("the page holds a file:// address")
	}
	// The project by its folder's name, and both sources by theirs.
	for _, want := range []string{"<title>project · csaw report</title>", "<h1>project</h1>", ">personal<", ">team<"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestE2EReportShowsWhatASourceWroteAsText(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	page := env.reportPage()

	if !strings.Contains(page, "&lt;/script&gt;&lt;script&gt;alert(1)&lt;/script&gt; &lt;img src=x onerror=alert(2)&gt;") {
		t.Fatal("the skill's description is not on the page as text, so the test proves nothing")
	}
	lower := strings.ToLower(page)
	if strings.Count(lower, "<script") != 1 || strings.Count(lower, "</script>") != 1 || strings.Contains(lower, "<img") {
		t.Fatalf("a description written to break out of the page did: %d scripts, an image tag %v",
			strings.Count(lower, "<script"), strings.Contains(lower, "<img"))
	}
}

func TestE2EReportJSONNamesTheFileItWroteAndOpensNothing(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	// Even a run that looks like a person's does not open a browser for
	// a program that asked for JSON.
	atATerminal(t, true)

	doc, err := env.jsonRun("report")
	if err != nil {
		t.Fatalf("report --json: %v", err)
	}
	if at(doc, "ok") != true || at(doc, "command") != "csaw report" || at(doc, "dry_run") != false {
		t.Fatalf("report --json = %v", doc)
	}
	written, _ := at(doc, "result", "report").(string)
	if !filepath.IsAbs(written) || filepath.Dir(written) != filepath.Join(env.csawHome, "reports") || !strings.HasPrefix(filepath.Base(written), "project-") || filepath.Ext(written) != ".html" {
		t.Fatalf("result.report = %q, want one file for the project under %s", written, filepath.Join(env.csawHome, "reports"))
	}
	info, err := os.Stat(written)
	if err != nil {
		t.Fatalf("the file csaw report names is not there: %v", err)
	}
	if at(doc, "result", "bytes") != float64(info.Size()) || at(doc, "result", "opened") != false {
		t.Errorf("result = %v, want bytes %d and opened false", at(doc, "result"), info.Size())
	}
	if len(pagesOpenedInTests) != 0 {
		t.Errorf("csaw report --json opened %v", pagesOpenedInTests)
	}

	// The same file on the next run, written over, with nothing left
	// beside it.
	again, err := env.jsonRun("report", "--no-open")
	if err != nil || at(again, "result", "report") != written {
		t.Fatalf("a second run wrote %v, want %s again (%v)", at(again, "result", "report"), written, err)
	}
	entries, err := os.ReadDir(filepath.Dir(written))
	if err != nil || len(entries) != 1 {
		t.Errorf("csaw's reports folder holds %d files, want the one page (%v)", len(entries), err)
	}

	// --out is named as it was resolved.
	target := filepath.Join(filepath.Dir(env.projectDir), "elsewhere.html")
	doc, err = env.jsonRun("report", "--out", target)
	if err != nil || at(doc, "result", "report") != target {
		t.Fatalf("report --out --json = %v, %v", doc, err)
	}
	if len(pagesOpenedInTests) != 0 {
		t.Errorf("csaw report --out --json opened %v", pagesOpenedInTests)
	}
}

func TestE2EReportOpensThePageOnlyForAPersonAtATerminal(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	target := filepath.Join(filepath.Dir(env.projectDir), "page.html")

	cases := []struct {
		name     string
		terminal bool
		args     []string
		opens    bool
		says     string
	}{
		{name: "a person at a terminal", terminal: true, args: []string{"report", "--out", target}, opens: true},
		{name: "a person who said not to", terminal: true, args: []string{"report", "--out", target, "--no-open"}},
		{name: "no terminal", terminal: false, args: []string{"report", "--out", target}, says: "not opened"},
		{name: "no terminal, and told not to", terminal: false, args: []string{"report", "--out", target, "--no-open"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			atATerminal(t, tc.terminal)
			out := env.run(tc.args...)
			if tc.opens != (len(pagesOpenedInTests) == 1) {
				t.Fatalf("opened %v, want a page opened: %v", pagesOpenedInTests, tc.opens)
			}
			if tc.opens && pagesOpenedInTests[0] != target {
				t.Errorf("opened %q, want %q", pagesOpenedInTests[0], target)
			}
			if tc.says != "" && !strings.Contains(out, tc.says) {
				t.Errorf("csaw report said %q, want %q in it", out, tc.says)
			}
			if tc.says == "" && strings.Contains(out, "not opened") {
				t.Errorf("csaw report said %q, with nothing to explain", out)
			}
		})
	}

	// The tests' own stand-in for a terminal aside: a test run has none,
	// so the command as it ships opens nothing here.
	pagesOpenedInTests = nil
	env.run("report", "--out", target)
	if len(pagesOpenedInTests) != 0 {
		t.Errorf("csaw report with its input on a pipe opened %v", pagesOpenedInTests)
	}
}

func TestE2EReportStillWritesThePageWhenItCannotBeOpened(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	atATerminal(t, true)
	was := openReport
	openReport = func(string) error { return errors.New("no browser on this machine") }
	t.Cleanup(func() { openReport = was })

	target := filepath.Join(filepath.Dir(env.projectDir), "page.html")
	var out string
	said := printed(t, func() { out = env.run("report", "--out", target) })
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("the page was not written: %v", err)
	}
	if all := out + said; !strings.Contains(all, "wrote "+target) || !strings.Contains(all, "no browser on this machine") {
		t.Errorf("csaw report said %q and %q, want the file and why it was not opened", out, said)
	}
}

// words splits a command the page offers the way a shell would: on
// spaces, with double quotes around a word that holds one.
func words(t *testing.T, command string) []string {
	t.Helper()
	var out []string
	var word strings.Builder
	quoted, any := false, false
	for _, char := range command {
		switch {
		case char == '"':
			quoted, any = !quoted, true
		case char == ' ' && !quoted:
			if any {
				out = append(out, word.String())
				word.Reset()
				any = false
			}
		default:
			word.WriteRune(char)
			any = true
		}
	}
	if quoted {
		t.Fatalf("the command %q has a quote that never closes", command)
	}
	if any {
		out = append(out, word.String())
	}
	return out
}

func TestE2EReportOffersOnlyCommandsCsawHas(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)

	offered := map[string]bool{}
	collect := func() {
		t.Helper()
		for _, found := range copyPattern.FindAllStringSubmatch(env.reportPage(), -1) {
			offered[html.UnescapeString(found[1])] = true
		}
	}

	// In order, then drifted in several ways, then against a stricter
	// policy, then with the lock gone, then with nothing mounted.
	collect()
	writeProjectFile(t, env, ".claude/rules/go.md", "edited in the project\n")
	if err := os.Remove(filepath.Join(env.projectDir, ".claude", "rules", "sql.md")); err != nil {
		t.Fatal(err)
	}
	collect()
	writeProjectFile(t, env, ".csaw/policy.yml", "require_lock: true\nblocked_kinds:\n  - mcp\nblocked_sources:\n  - team\nblocked_paths:\n  - AGENTS.md\nmax_context_tokens: 10\n")
	collect()
	if err := os.Remove(filepath.Join(env.projectDir, ".csaw", "lock.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(env.projectDir, ".csaw", "policy.yml")); err != nil {
		t.Fatal(err)
	}
	collect()
	env.run("unmount")
	collect()

	for _, want := range []string{
		"csaw check", "csaw update", "csaw diff .claude/rules/go.md", "csaw unmount .mcp.json", `csaw unmount "team/**"`, "csaw unmount AGENTS.md",
		"csaw use team/backend", "csaw audit --init", "csaw profile list", `csaw mount paths "team/skills/deploy/**" --keep`,
	} {
		if !offered[want] {
			t.Errorf("no page offered %q; the pages offered %v", want, keysOf(offered))
		}
	}

	for command := range offered {
		args := words(t, command)
		switch {
		case strings.HasPrefix(command, "sha256:"), len(args) == 1 && len(args[0]) == 64:
			// A digest or a hash to copy, not a command.
			continue
		case args[0] == "git":
			if command != "git add -f .csaw/lock.yml" {
				t.Errorf("the page offers the git command %q", command)
			}
			continue
		case args[0] != "csaw":
			t.Errorf("the page offers %q, which is not a csaw command", command)
			continue
		}
		root := newRootCommand()
		found, rest, err := root.Find(args[1:])
		if err != nil || found == root {
			t.Errorf("the page offers %q, and csaw has no such command (%v)", command, err)
			continue
		}
		if err := found.ParseFlags(rest); err != nil {
			t.Errorf("the page offers %q, and %s does not take that: %v", command, found.CommandPath(), err)
			continue
		}
		if err := found.ValidateArgs(found.Flags().Args()); err != nil {
			t.Errorf("the page offers %q, and %s does not take those arguments: %v", command, found.CommandPath(), err)
		}
	}
}

func keysOf(set map[string]bool) []string {
	var out []string
	for key := range set {
		out = append(out, key)
	}
	return out
}

func TestE2EReportOfAProjectWithNothingMounted(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	page := env.reportPage()
	for _, want := range []string{
		"Nothing is mounted in this project",
		"no source is registered on this machine yet",
		"Nothing is mounted, so there is no context to count.",
		"No source is registered on this machine.",
		"No source on this machine can be read",
		"policy.missing",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page of an empty project lacks %q", want)
		}
	}
	// Nothing was made in the project to write it.
	entries, err := os.ReadDir(env.projectDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != ".git" {
			t.Errorf("csaw report left %s in a project it only read", entry.Name())
		}
	}
}

func TestE2EReportOfALockThatIsNotMounted(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	reportProject(env)
	digest := strings.TrimSpace(env.run("lock", "digest"))
	env.teammate("teammate", env.projectDir)

	page := env.reportPage()
	for _, want := range []string{
		"The lock is not mounted on this machine",
		`data-copy="csaw sync"`,
		"Files in the lock",
		`data-state="unmounted"`,
		"Not registered on this machine. csaw sync offers to register it.",
		"once the lock is mounted",
		digest,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page of a lock that is not mounted lacks %q", want)
		}
	}
	// What the lock describes is listed, with its sizes, though no file
	// of it is here.
	locked, _, err := lock.Read(filepath.Join(filepath.Dir(env.csawHome), "project"))
	if err != nil || len(locked.Entries) == 0 {
		t.Fatalf("the teammate's lock: %v, %d entries", err, len(locked.Entries))
	}
	if got := len(fileRowPattern.FindAllString(page, -1)); got != len(locked.Entries) {
		t.Errorf("the page lists %d files, the lock %d", got, len(locked.Entries))
	}
	if strings.Contains(page, `data-tokens="-1"`) {
		t.Error("the page does not know the size of a file the lock gives the size of")
	}
}

func TestE2EReportOutHasToBeAFile(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	folder := filepath.Join(filepath.Dir(env.projectDir), "pages")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := env.runAllowError("report", "--no-open", "--out", folder)
	if err == nil || exitCode(err) != 2 || !strings.Contains(err.Error(), "is a folder") {
		t.Fatalf("report --out <folder> = %v (exit %d), want a usage error", err, exitCode(err))
	}
	// A relative path is taken from where csaw was run, and its folders
	// are made.
	out := env.run("report", "--no-open", "-o", filepath.Join("reports", "today", "context.html"))
	written := filepath.Join(env.projectDir, "reports", "today", "context.html")
	if resolved, err := filepath.EvalSymlinks(written); err != nil || !strings.Contains(out, "context.html") {
		t.Fatalf("report -o <relative path> wrote nothing at %s (%v, %v): %q", written, resolved, err, out)
	}
}

func TestE2EReportReplacesALinkAndDoesNotWriteThroughIt(t *testing.T) {
	env := newE2EEnv(t)
	toolHomes(t)
	root := filepath.Dir(env.projectDir)
	victim := filepath.Join(root, "victim.txt")
	writeFile(t, victim, "leave me alone")
	target := filepath.Join(root, "page.html")
	if err := os.Symlink(victim, target); err != nil {
		t.Skipf("cannot make a link here: %v", err)
	}
	env.run("report", "--no-open", "--out", target)
	if content, _ := os.ReadFile(victim); string(content) != "leave me alone" {
		t.Fatalf("csaw report wrote through a link, into %s", victim)
	}
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the page at %s is not a plain file (%v)", target, err)
	}
}

func TestReportFileName(t *testing.T) {
	a := reportFileName(filepath.Join(string(filepath.Separator), "work", "payments-api"))
	b := reportFileName(filepath.Join(string(filepath.Separator), "other", "payments-api"))
	if !strings.HasPrefix(a, "payments-api-") || !strings.HasSuffix(a, ".html") || len(a) != len("payments-api-")+12+len(".html") {
		t.Errorf("reportFileName = %q", a)
	}
	if a == b {
		t.Errorf("two projects whose folders share a name get the same file, %q", a)
	}
	if a != reportFileName(filepath.Join(string(filepath.Separator), "work", "payments-api")) {
		t.Error("the same project gets another file the next time")
	}
	// A name csaw would not want in a file name is made plain.
	odd := reportFileName(filepath.Join(string(filepath.Separator), "work", `my "project" <1>`))
	if strings.ContainsAny(odd, ` "<>`) || !strings.HasPrefix(odd, "my--project---1-") {
		t.Errorf("reportFileName of an odd folder = %q", odd)
	}
	if dots := reportFileName(filepath.Join(string(filepath.Separator), "work", "...")); !strings.HasPrefix(dots, "project-") {
		t.Errorf("reportFileName of a folder of dots = %q", dots)
	}
	if long := reportFileName(filepath.Join(string(filepath.Separator), "work", strings.Repeat("x", 300))); len(long) > 80 {
		t.Errorf("reportFileName of a long folder is %d long", len(long))
	}
}
