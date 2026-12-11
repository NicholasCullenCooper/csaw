package report

import (
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
)

const laterCommit = "5ca1ab1e5ca1ab1e5ca1ab1e5ca1ab1e5ca1ab1e"

// compared is what csaw lock diff works out about two locks, as the command
// hands it to the page. A nil lock is one that is not there.
func compared(before *lock.File, after *lock.File) LockDiff {
	diff := LockDiff{From: "HEAD", To: "the working tree", Default: true, BudgetWords: "The context moved, in the words csaw lock diff prints."}
	var was, now lock.File
	if before != nil {
		was, diff.BeforeFound = *before, true
		diff.DigestBefore = lock.Digest(was)
		context := budget.Of(was)
		diff.BudgetBefore = &context
	}
	if after != nil {
		now, diff.AfterFound = *after, true
		diff.DigestAfter = lock.Digest(now)
		context := budget.Of(now)
		diff.BudgetAfter = &context
		diff.Files, diff.Sources = len(now.Entries), len(now.Sources)
	}
	diff.Changes = lock.Compare(was, now)
	return diff
}

// moved is the sample's lock after a change that does one of everything: a
// source moves to another commit and another joins, a file grows, one
// arrives, one goes, and a tool is dropped: six changes.
func moved() (before lock.File, after lock.File) {
	before = sample().Mounted
	after = lock.File{
		Tools:    []string{"claude"},
		Profiles: before.Profiles,
		Sources: []lock.SourceLock{
			{Name: "team", Kind: "remote", URL: "https://github.com/acme/context.git", RefRequested: "main", RefResolved: laterCommit},
			{Name: "security", Kind: "remote", URL: "https://github.com/acme/security.git", RefRequested: "v2", RefResolved: testCommit},
		},
		Entries: []lock.EntryLock{
			{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: testHash, Bytes: 4000},
			{Path: "CLAUDE.md", Source: "csaw", Mode: "generated", ContentSHA256: testHash, Bytes: 40},
			{Path: ".claude/rules/go.md", Source: "team", SourcePath: "rules/go.md", Mode: "copy", ContentSHA256: strings.Repeat("ab", 32), Bytes: 6000},
			{Path: ".claude/rules/secrets.md", Source: "security", SourcePath: "rules/secrets.md", Mode: "copy", ContentSHA256: testHash, Bytes: 1200},
			{Path: ".claude/skills/review/SKILL.md", Source: "team", SourcePath: "skills/review/SKILL.md", Mode: "copy", ContentSHA256: testHash, Bytes: 8000},
		},
	}
	return before, after
}

var (
	tagsPattern      = regexp.MustCompile(`<[^>]*>`)
	moveWordsPattern = regexp.MustCompile(`(?s)<p class="move-words">(.*?)</p>`)
	navLinkPattern   = regexp.MustCompile(`<a href="#([a-z]+)">`)
	sectionPattern   = regexp.MustCompile(`<section id="([a-z]+)"`)
	anchorPattern    = regexp.MustCompile(`href="#(finding-\d+)"`)
)

// shownText is a piece of the page as a reader sees it: no tags, and every
// character as it was before it was escaped.
func shownText(fragment string) string {
	return html.UnescapeString(tagsPattern.ReplaceAllString(fragment, ""))
}

// section is one section of a rendered page.
func section(t *testing.T, page string, id string) string {
	t.Helper()
	return between(t, page, `<section id="`+id+`"`, "</section>")
}

// assertInert fails if a page has a tag a project could have opened, or an
// attribute that runs or loads something: what the page's own hostile-text
// test checks, for a page built with other inputs.
func assertInert(t *testing.T, page string) {
	t.Helper()
	lower := strings.ToLower(page)
	for tag, want := range map[string]int{"<script": 1, "</script": 1, "<style": 1, "</style": 1} {
		if got := strings.Count(lower, tag); got != want {
			t.Errorf("the page has %d of %s, want %d", got, tag, want)
		}
	}
	body := strings.ToLower(markup(t, page))
	for _, tag := range []string{"<img", "<iframe", "<object", "<embed", "<link", "<base", "<form", "<audio", "<video", "<source", "<a href=\"javascript", "<foreignobject"} {
		if strings.Contains(body, tag) {
			t.Errorf("the page has a %s tag", tag)
		}
	}
	for _, attr := range attributes(t, page) {
		tag, name, value := attr[0], attr[1], html.UnescapeString(attr[2])
		switch {
		case strings.HasPrefix(name, "on"):
			t.Errorf("<%s> has the event handler %s", tag, name)
		case name == "style", name == "src", name == "srcdoc", name == "srcset", name == "action", name == "formaction", name == "xlink:href", name == "background", name == "poster":
			t.Errorf("<%s> has a %s attribute", tag, name)
		case name == "href" && !strings.HasPrefix(value, "#"):
			t.Errorf("<%s href=%q> leaves the page", tag, value)
		}
	}
}

// assertEscaped fails if any planted text is in the page as it was written,
// or did not reach it at all.
func assertEscaped(t *testing.T, page string, planted []string) {
	t.Helper()
	shown := html.UnescapeString(page)
	for _, text := range planted {
		if strings.ContainsAny(text, `<>"'`) && strings.Contains(page, text) {
			t.Errorf("the page holds %q as it was written, unescaped", text)
		}
		if !strings.Contains(shown, text) {
			t.Errorf("%q did not reach the page, so the test proves nothing about it", text)
		}
	}
}

func TestLockChangesSayWhatLockDiffSays(t *testing.T) {
	before, after := moved()
	in := sample()
	in.LockChanges = compared(&before, &after)
	words := in.LockChanges.Changes.Words()
	if len(words) != 6 {
		t.Fatalf("the two locks differ in %d ways, want 6: %q", len(words), words)
	}

	changes := Build(in).Changes
	if !changes.Listed || changes.Notice != nil {
		t.Fatalf("Listed = %v, Notice = %+v, want the changes listed with nothing said first", changes.Listed, changes.Notice)
	}
	if changes.Count != 6 || changes.Ways != "6 ways" || changes.From != "HEAD" || !changes.FromIsRevision || changes.To != "the working tree" {
		t.Errorf("Count %d, Ways %q, From %q, To %q", changes.Count, changes.Ways, changes.From, changes.To)
	}

	// Every row is a line csaw lock diff prints, whole and in its order.
	var rows []string
	for _, group := range [][]ChangeRow{changes.Sources, changes.Files, changes.Tools} {
		for _, row := range group {
			rows = append(rows, row.Before+row.Name+row.After)
			if row.Name == "" || row.Word == "" {
				t.Errorf("the row %+v names nothing, or has no word for its change", row)
			}
		}
	}
	if strings.Join(rows, "\n") != strings.Join(words, "\n") {
		t.Errorf("the rows are\n%s\nand csaw lock diff says\n%s", strings.Join(rows, "\n"), strings.Join(words, "\n"))
	}
	if len(changes.Sources) != 2 || len(changes.Files) != 3 || len(changes.Tools) != 1 {
		t.Fatalf("%d sources, %d files, %d tools, want 2, 3 and 1", len(changes.Sources), len(changes.Files), len(changes.Tools))
	}

	var stats []string
	for _, stat := range changes.Stats {
		stats = append(stats, stat.Value+" "+stat.Label)
	}
	if got, want := strings.Join(stats, "; "), "2 sources changed; +1 file added; −1 file removed; 1 file changed; −1 tool removed"; got != want {
		t.Errorf("the counts are %q, want %q", got, want)
	}

	// The source that moved shows the two commits it moved between.
	team := changes.Sources[1]
	if changes.Sources[0].Name == "team" {
		team = changes.Sources[0]
	}
	if team.Change != lock.ChangeChanged || len(team.Steps) != 1 {
		t.Fatalf("team = %+v, want it changed with one step", team)
	}
	if step := team.Steps[0]; step.Label != "commit" || step.Was != testCommit[:12] || step.Now != laterCommit[:12] || step.WasFull != testCommit || step.NowFull != laterCommit {
		t.Errorf("the step is %+v", step)
	}

	// Each file says how its size moved, by the estimate the budget uses.
	sizes := map[string]string{}
	for _, row := range changes.Files {
		sizes[row.Name] = row.Tokens + " " + row.Kind
	}
	for path, want := range map[string]string{
		".claude/rules/go.md":            "+1,000 rule",
		".claude/rules/secrets.md":       "+300 rule",
		".agents/skills/review/SKILL.md": "−2,000 skill",
	} {
		if sizes[path] != want {
			t.Errorf("%s is shown as %q, want %q", path, sizes[path], want)
		}
	}

	// The context: two bars on one scale, and the kinds that moved.
	context := changes.Budget
	was, now := budget.Of(before), budget.Of(after)
	if !context.Compared || context.Delta != signed(now.Tokens-was.Tokens) || context.Grows != "grows" || context.Words != in.LockChanges.BudgetWords {
		t.Errorf("the context is %+v", context)
	}
	if len(context.Bars) != 2 || context.Bars[0].Label != "Before" || context.Bars[1].Label != "After" || context.Bars[0].Tokens != tokens(was.Tokens) || context.Bars[1].Tokens != tokens(now.Tokens) {
		t.Errorf("the bars are %+v", context.Bars)
	}
	if len(context.Kinds) != 1 || context.Kinds[0].Label != "Rules" || context.Kinds[0].Delta != "+1,300" {
		t.Errorf("the kinds that moved are %+v, want the rules alone: a skill mounted for two tools is counted once", context.Kinds)
	}

	if changes.DigestBefore != lock.Digest(before) || changes.DigestAfter != lock.Digest(after) || changes.DigestBefore == changes.DigestAfter {
		t.Errorf("the digests are %q and %q", changes.DigestBefore, changes.DigestAfter)
	}
	if changes.Command != "csaw lock diff" || !changes.FilesOpen || changes.FilesLabel != "3 files" {
		t.Errorf("Command %q, FilesOpen %v, FilesLabel %q", changes.Command, changes.FilesOpen, changes.FilesLabel)
	}

	// And the page a reader gets says the same lines, the two digests, and
	// the command that prints them in a terminal.
	page := render(t, in)
	part := section(t, page, "changes")
	var shown []string
	for _, match := range moveWordsPattern.FindAllStringSubmatch(part, -1) {
		shown = append(shown, shownText(match[1]))
	}
	if strings.Join(shown, "\n") != strings.Join(words, "\n") {
		t.Errorf("the page lists\n%s\nand csaw lock diff says\n%s", strings.Join(shown, "\n"), strings.Join(words, "\n"))
	}
	for _, want := range []string{
		"From <code>HEAD</code> to the working tree, the lock changes in 6 ways.",
		in.LockChanges.BudgetWords,
		changes.DigestBefore, changes.DigestAfter,
		`data-copy="csaw lock diff"`,
		`data-copy="` + changes.DigestAfter + `"`,
		`<details class="fold" open>`,
		testCommit[:12], laterCommit[:12],
	} {
		if !strings.Contains(part, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
	if strings.Contains(part, `class="notice`) {
		t.Error("the section opens with a notice though there are only changes to list")
	}
}

func TestLockChangesQuietCases(t *testing.T) {
	_, held := moved()
	other, _ := moved()
	named := func(diff LockDiff, revision string) LockDiff {
		diff.From, diff.Default = revision, false
		return diff
	}
	cases := []struct {
		name     string
		diff     LockDiff
		headline string
		tone     string
		detail   []string
		listed   bool
		command  string
		fix      string
		hint     bool
	}{
		{
			name:     "nothing changed since the last commit",
			diff:     compared(&held, &held),
			headline: "Nothing changed in the lock", tone: toneGood,
			detail:  []string{"The lock is the same in HEAD and the working tree: nothing that is mounted changes."},
			command: "csaw lock diff", hint: true,
		},
		{
			name:     "nothing changed against a revision that was named",
			diff:     named(compared(&held, &held), "origin/main"),
			headline: "Nothing changed in the lock", tone: toneGood,
			detail:  []string{"The lock is the same in origin/main and the working tree"},
			command: "csaw lock diff origin/main",
		},
		{
			name:     "no lock is committed yet",
			diff:     compared(nil, &held),
			headline: "No lock is committed yet", tone: toneInfo,
			detail: []string{"The last commit has no .csaw/lock.yml", "5 files from 2 sources", "private to this machine"},
			listed: true, command: "csaw lock diff", fix: "git add -f .csaw/lock.yml",
		},
		{
			name:     "nothing at all is committed yet",
			diff:     func() LockDiff { diff := compared(nil, &held); diff.NoCommit = true; return diff }(),
			headline: "No lock is committed yet", tone: toneInfo,
			detail: []string{"Nothing is committed in this repository yet", "5 files from 2 sources"},
			listed: true, command: "csaw lock diff", fix: "git add -f .csaw/lock.yml",
		},
		{
			name:     "the project is not a git repository",
			diff:     func() LockDiff { diff := compared(nil, &held); diff.NoGit = true; return diff }(),
			headline: "The project is not a git repository", tone: toneQuiet,
			detail: []string{"git holds nothing here", "5 files from 2 sources"},
		},
		{
			name:     "the revision that was named has no lock",
			diff:     named(compared(nil, &held), "v1.0"),
			headline: "There is no lock to compare with there", tone: toneInfo,
			detail: []string{"There is no .csaw/lock.yml in v1.0.", "read as an empty lock", "5 files from 2 sources"},
			listed: true, command: "csaw lock diff v1.0",
		},
		{
			name:     "there is no lock anywhere",
			diff:     compared(nil, nil),
			headline: "This project has no lock", tone: toneQuiet,
			detail: []string{"csaw use writes one"},
		},
		{
			name:     "the working tree has lost its lock",
			diff:     compared(&other, nil),
			headline: "The working tree has no lock", tone: toneWarn,
			detail: []string{"There is a lock in HEAD", "is removed"},
			listed: true, command: "csaw lock diff",
		},
		{
			name: "the committed lock cannot be read",
			diff: LockDiff{From: "HEAD", To: "the working tree", Default: true, AfterFound: true, DigestBefore: "sha256:stale",
				Unreadable: ".csaw/lock.yml at HEAD: yaml: line 3: could not find expected ':' in /srv/work/payments-api"},
			headline: "The lock to compare with could not be read", tone: toneWarn,
			detail: []string{"yaml: line 3", "in payments-api."},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := sample()
			in.LockChanges = tc.diff
			built := Build(in)
			changes := built.Changes
			if changes.Notice == nil {
				t.Fatal("the section says nothing first")
			}
			if changes.Notice.Headline != tc.headline || changes.Notice.Tone != tc.tone {
				t.Errorf("the notice is %q in tone %q, want %q in %q", changes.Notice.Headline, changes.Notice.Tone, tc.headline, tc.tone)
			}
			for _, want := range tc.detail {
				if !strings.Contains(changes.Notice.Detail, want) {
					t.Errorf("the notice says %q, which lacks %q", changes.Notice.Detail, want)
				}
			}
			if changes.Listed != tc.listed || changes.Command != tc.command || changes.Hint != tc.hint {
				t.Errorf("Listed %v, Command %q, Hint %v; want %v, %q, %v", changes.Listed, changes.Command, changes.Hint, tc.listed, tc.command, tc.hint)
			}
			fix := ""
			if len(changes.Fixes) > 0 {
				fix = changes.Fixes[0].Command
			}
			if fix != tc.fix {
				t.Errorf("the notice offers %q, want %q", fix, tc.fix)
			}
			if tc.listed && changes.Count != len(tc.diff.Changes.Words()) {
				t.Errorf("Count = %d, and csaw lock diff has %d lines", changes.Count, len(tc.diff.Changes.Words()))
			}
			// A lock that is all new is listed folded: the reader has just
			// been told that everything in it is new.
			if tc.listed && !tc.diff.BeforeFound && changes.FilesOpen {
				t.Error("the files of a lock that is all new are listed open")
			}

			page := render(t, in)
			part := section(t, page, "changes")
			if !strings.Contains(part, html.EscapeString(tc.headline)) {
				t.Errorf("the page lacks %q", tc.headline)
			}
			if lists := strings.Contains(part, `class="moves"`); lists != tc.listed {
				t.Errorf("the page lists changes: %v, want %v", lists, tc.listed)
			}
			if strings.Contains(part, "sha256:stale") {
				t.Error("the page shows a digest for a lock that could not be read")
			}
			if hinted := strings.Contains(part, "csaw report --compare"); hinted != tc.hint {
				t.Errorf("the page says how to compare with another revision: %v, want %v", hinted, tc.hint)
			}
			// The badge in the navigation counts changes, and says nothing
			// when there are none to list.
			link := between(t, page, `<a href="#changes">`, "</a>")
			if badged := strings.Contains(link, "badge"); badged != tc.listed {
				t.Errorf("the navigation link is %q", link)
			}
			if strings.Contains(page, "/srv/work") {
				t.Error("a local path reached the page")
			}
		})
	}
}

func TestLockChangesAreSecondInThePageAndInItsNavigation(t *testing.T) {
	before, after := moved()
	in := sample()
	in.LockChanges = compared(&before, &after)
	page := render(t, in)

	var links []string
	for _, match := range navLinkPattern.FindAllStringSubmatch(between(t, page, `<nav class="sections"`, "</nav>"), -1) {
		links = append(links, match[1])
	}
	var sections []string
	for _, match := range sectionPattern.FindAllStringSubmatch(page, -1) {
		sections = append(sections, match[1])
	}
	want := "verdict changes budget flow policy findings files available"
	if got := strings.Join(links, " "); got != want {
		t.Errorf("the navigation leads to %q, want %q", got, want)
	}
	if got := strings.Join(sections, " "); got != want {
		t.Errorf("the sections are %q, want %q", got, want)
	}
	if link := between(t, page, `<a href="#changes">`, "</a>"); !strings.Contains(link, ">6<") {
		t.Errorf("the link to the changes is %q, want it to count 6", link)
	}
}

func TestHostileLockChangesAreShownAsTextAndRunNothing(t *testing.T) {
	before, after := moved()
	source, path, ref, tool, revision := hostile[0]+"-source", hostile[1]+"-path", hostile[2]+"-ref", hostile[3]+"-tool", hostile[4]+"-revision"
	// A source that joins, a file from it, a tool, and a source that
	// starts to follow a ref: every name a lock holds.
	after.Sources[0].RefRequested = ref
	after.Sources = append(after.Sources, lock.SourceLock{Name: source, Kind: "remote", URL: "https://sam:hunter2@example.com/acme/" + hostile[5], RefRequested: hostile[6] + "-newref", RefResolved: hostile[7] + "-commit"})
	after.Entries = append(after.Entries, lock.EntryLock{Path: path, Source: source, SourcePath: hostile[5] + "-sourcepath", Mode: "copy", ContentSHA256: testHash, Bytes: 400})
	after.Tools = append(after.Tools, tool)

	in := sample()
	in.LockChanges = compared(&before, &after)
	in.LockChanges.From, in.LockChanges.Default = revision, false

	page := render(t, in)
	assertEscaped(t, page, []string{source, path, ref, tool, revision})
	assertInert(t, page)
	if strings.Contains(page, "hunter2") {
		t.Error("a password in a source's URL reached the page")
	}

	// The revision is shown and never offered as a command to paste, and
	// no command is made of anything else a lock holds.
	changes := Build(in).Changes
	if changes.Command != "" {
		t.Errorf("the page offers %q to copy", changes.Command)
	}
	for _, command := range copyPattern.FindAllStringSubmatch(section(t, page, "changes"), -1) {
		if text := html.UnescapeString(command[1]); strings.ContainsAny(text, "<>;|&$`'\\\n") || strings.Contains(text, "alert") {
			t.Errorf("the page offers a command made from hostile text: %q", text)
		}
	}
}

var copyPattern = regexp.MustCompile(`data-copy="([^"]*)"`)

func TestLockChangesNameNoLocalPath(t *testing.T) {
	before, after := moved()
	before.Sources[0].URL = "file:///opt/context/team.git"
	after.Sources = append(after.Sources, lock.SourceLock{Name: "personal", Kind: "local", URL: "/opt/context/personal"})
	after.Entries = append(after.Entries, lock.EntryLock{Path: ".claude/rules/mine.md", Source: "personal", SourcePath: "rules/mine.md", Mode: "symlink", ContentSHA256: testHash, Bytes: 80})

	in := sample()
	in.LocalPaths = []string{"file:///opt/context/team.git", "/opt/context/team.git", "/opt/context/personal", "/srv/work/payments-api/old/lock.yml"}
	in.LockChanges = compared(&before, &after)
	// Compared with a lock file, which is somewhere on this machine.
	in.LockChanges.From, in.LockChanges.Default, in.LockChanges.FromFile = "/srv/work/payments-api/old/lock.yml", false, true

	changes := Build(in).Changes
	if changes.From != "the lock file lock.yml" || changes.FromIsRevision || changes.Command != "" {
		t.Errorf("From %q, FromIsRevision %v, Command %q; want the file by its name alone and no command", changes.From, changes.FromIsRevision, changes.Command)
	}
	page := render(t, in)
	for _, local := range []string{"/opt/context", "/srv/work", "file://"} {
		if at := strings.Index(page, local); at >= 0 {
			t.Errorf("the page holds the local path %s: …%s…", local, page[max(0, at-80):min(len(page), at+80)])
		}
	}
	part := section(t, page, "changes")
	for _, want := range []string{"From the lock file lock.yml to the working tree", html.EscapeString(localFolderName), "personal"} {
		if !strings.Contains(part, want) {
			t.Errorf("the section lacks %q", want)
		}
	}
}

func TestLockChangesWithNoSizesOnRecordDrawNoBars(t *testing.T) {
	before, after := moved()
	// A lock written before sizes were recorded.
	for index := range before.Entries {
		before.Entries[index].Bytes = 0
	}
	in := sample()
	in.LockChanges = compared(&before, &after)
	in.LockChanges.BudgetWords = "The context cannot be compared: one of the two locks does not record file sizes."

	changes := Build(in).Changes
	if changes.Budget.Compared || len(changes.Budget.Bars) != 0 || changes.Budget.Delta != "" {
		t.Errorf("the context is %+v, want nothing drawn", changes.Budget)
	}
	part := section(t, render(t, in), "changes")
	if !strings.Contains(part, "The context cannot be compared") || strings.Contains(part, `class="delta"`) {
		t.Error("the section should say the context cannot be compared, and draw nothing")
	}
	// A file whose size was not on record says nothing of how it moved.
	for _, row := range changes.Files {
		if row.Name == ".claude/rules/go.md" && row.Tokens != "" {
			t.Errorf("go.md is shown as %q though its size before is not on record", row.Tokens)
		}
	}
}

func TestSigned(t *testing.T) {
	for number, want := range map[int64]string{1500: "+1,500", -1500: "−1,500", 0: "±0"} {
		if got := signed(number); got != want {
			t.Errorf("signed(%d) = %q, want %q", number, got, want)
		}
	}
}
