package report

import (
	"crypto/sha256"
	"encoding/base64"
	"html"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/catalog"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
)

const (
	testHash   = "9f86d081884c7d659a2feac0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"
	testCommit = "c0ffee1234567890c0ffee1234567890c0ffee12"
)

// sample is a project with a team source mounted for both tools, a lock
// that matches, and a policy with limits the context is within.
func sample() Inputs {
	mounted := lock.File{
		Tools:    []string{"claude", "codex"},
		Profiles: []string{"team/backend"},
		Sources: []lock.SourceLock{
			{Name: "team", Kind: "remote", URL: "https://github.com/acme/context.git", RefRequested: "main", RefResolved: testCommit},
		},
		Entries: []lock.EntryLock{
			{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: testHash, Bytes: 4000},
			{Path: "CLAUDE.md", Source: "csaw", Mode: "generated", ContentSHA256: testHash, Bytes: 40},
			{Path: ".claude/rules/go.md", Source: "team", SourcePath: "rules/go.md", Mode: "copy", ContentSHA256: testHash, Bytes: 2000},
			{Path: ".claude/skills/review/SKILL.md", Source: "team", SourcePath: "skills/review/SKILL.md", Mode: "copy", ContentSHA256: testHash, Bytes: 8000},
			{Path: ".agents/skills/review/SKILL.md", Source: "team", SourcePath: "skills/review/SKILL.md", Mode: "copy", ContentSHA256: testHash, Bytes: 8000},
		},
	}
	context := budget.Of(mounted)
	var files []inspect.FileReport
	for _, entry := range mounted.Entries {
		kind := "skill"
		switch {
		case strings.HasSuffix(entry.Path, "rules/go.md"):
			kind = "rule"
		case !strings.Contains(entry.Path, "/"):
			kind = "instruction"
		}
		files = append(files, inspect.FileReport{Path: entry.Path, Source: entry.Source, Kind: kind, Needs: inspect.FileOK})
	}
	return Inputs{
		ProjectRoot: "/srv/work/payments-api",
		CsawHome:    "/srv/home/sam/.csaw",
		HomeDir:     "/srv/home/sam",
		Version:     "v9.9.9",
		Now:         time.Date(2026, 3, 4, 5, 6, 0, 0, time.UTC),
		Status: inspect.Report{
			ProjectRoot: "/srv/work/payments-api",
			CsawHome:    "/srv/home/sam/.csaw",
			Tools:       []string{"claude", "codex"},
			Profiles:    []string{"team/backend"},
			Sources: []inspect.SourceReport{
				{Name: "team", Kind: "remote", URL: "https://github.com/acme/context.git", Registered: true, Mounted: 4, Commit: testCommit, MountedCommit: testCommit},
			},
			Files:   files,
			Summary: inspect.Counts{Mounted: 5, OK: 5},
			Lock:    inspect.LockReport{Path: ".csaw/lock.yml", Present: true, Committed: true, State: inspect.LockMatch, Digest: "sha256:" + testHash},
			Budget:  &context,
		},
		Audit: audit.Report{
			PolicyFound: true,
			Findings: []audit.Finding{
				{ID: "policy.loaded", Severity: audit.SeverityOK, Message: "policy loaded", Path: "/srv/work/payments-api/.csaw/policy.yml"},
				{ID: "mount.healthy", Severity: audit.SeverityOK, Message: "every mounted file is healthy"},
			},
		},
		Limits:         audit.BudgetLimits{MaxContextTokens: 5000, MaxAlwaysTokens: 2000},
		Mounted:        mounted,
		OfferedSources: 1,
		Offered: []catalog.Match{
			{Item: catalog.Item{Source: "team", Kind: "skill", Name: "review", Description: "Review a change", Path: "skills/review/SKILL.md", Mount: "team/skills/review/**", Files: 1, Tokens: 2000, File: "/srv/home/sam/.csaw/sources/team/skills/review/SKILL.md"}},
			{Item: catalog.Item{Source: "team", Kind: "skill", Name: "deploy", Description: "Ship a build", Path: "skills/deploy/SKILL.md", Mount: "team/skills/deploy/**", Files: 2, Tokens: 700, File: "/srv/home/sam/.csaw/sources/team/skills/deploy/SKILL.md"}},
			{Item: catalog.Item{Source: "team", Kind: "agent", Name: "reviewer", Description: "Reads a change", Path: "agents/reviewer.md", Mount: "team/agents/reviewer.md", Files: 1, Tokens: 300}},
		},
	}
}

func render(t *testing.T, in Inputs) string {
	t.Helper()
	out, err := Render(Build(in))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	return string(out)
}

// between returns what stands between the first open and the close that
// follows it.
func between(t *testing.T, text string, open string, close string) string {
	t.Helper()
	start := strings.Index(text, open)
	if start < 0 {
		t.Fatalf("the page has no %s", open)
	}
	rest := text[start+len(open):]
	end := strings.Index(rest, close)
	if end < 0 {
		t.Fatalf("the page has no %s after %s", close, open)
	}
	return rest[:end]
}

// markup is the page without the text of its style and its script, which
// are csaw's own and hold characters that look like tags.
func markup(t *testing.T, page string) string {
	t.Helper()
	style := between(t, page, "<style>", "</style>")
	script := between(t, page, "<script>", "</script>")
	page = strings.Replace(page, style, "", 1)
	return strings.Replace(page, script, "", 1)
}

var (
	tagPattern  = regexp.MustCompile(`<([a-zA-Z][a-zA-Z0-9]*)([^>]*)>`)
	attrPattern = regexp.MustCompile(`([^\s"=/]+)(?:="([^"]*)")?`)
)

// attributes lists every attribute of every tag in a page's markup.
func attributes(t *testing.T, page string) [][3]string {
	t.Helper()
	var out [][3]string
	for _, tag := range tagPattern.FindAllStringSubmatch(markup(t, page), -1) {
		for _, attr := range attrPattern.FindAllStringSubmatch(tag[2], -1) {
			out = append(out, [3]string{strings.ToLower(tag[1]), strings.ToLower(attr[1]), attr[2]})
		}
	}
	return out
}

// hostile is text written to break out of the page: to close the script,
// to open a tag, to close an attribute and add a handler.
var hostile = []string{
	`</script><script>alert(1)</script>`,
	`<img src=x onerror=alert(1)>`,
	`" onerror="alert(1)" x="`,
	`' onmouseover='alert(1)`,
	`</style><style>*{display:none}</style>`,
	`<!-- --><svg onload=alert(1)>`,
	`javascript:alert(1)`,
	"`${alert(1)}`",
}

// hostileInputs puts hostile text in every place a project or a source
// writes: names of files, sources, profiles and tools, what a finding
// says, a skill's name and description, a ref, a difference from the lock.
//
// It returns what it planted, and which of those the page shows whole: a
// few are shortened or mapped to a word of csaw's own on the way (a commit
// to its first characters, an unknown kind to "other").
func hostileInputs() (in Inputs, planted []string, shown map[string]bool) {
	in = sample()
	shown = map[string]bool{}
	next := 0
	plant := func(where string) string {
		text := hostile[next%len(hostile)] + where
		next++
		planted = append(planted, text)
		shown[text] = true
		return text
	}
	// lost plants text that the page does not show whole.
	lost := func(where string) string {
		text := plant(where)
		delete(shown, text)
		return text
	}

	path := plant("-path")
	source := plant("-source")
	in.Mounted.Tools = append(in.Mounted.Tools, plant("-tool"))
	in.Status.Tools = in.Mounted.Tools
	in.Mounted.Profiles = []string{plant("-profile")}
	in.Status.Profiles = in.Mounted.Profiles
	in.Mounted.Sources = append(in.Mounted.Sources, lock.SourceLock{Name: source, URL: lost("-url"), RefRequested: plant("-ref"), RefResolved: plant("-commit")})
	in.Mounted.Entries = append(in.Mounted.Entries, lock.EntryLock{Path: path, Source: source, SourcePath: plant("-sourcepath"), Mode: plant("-mode"), ContentSHA256: plant("-hash"), Bytes: 400})
	in.Status.Files = append(in.Status.Files, inspect.FileReport{Path: path, Source: source, Kind: lost("-kind"), Needs: plant("-needs"), Detail: plant("-detail")})
	in.Status.Sources = append(in.Status.Sources, inspect.SourceReport{Name: source, Registered: true, URL: in.Mounted.Sources[1].URL, Pin: lost("-pin"), Unreadable: plant("-unreadable"), Commit: lost("-checkout"), Uncommitted: 2})
	in.Status.Summary.Mounted++
	in.Status.Summary.Broken++
	in.Status.Lock.State = inspect.LockDiffers
	in.Status.Lock.Digest = plant("-digest")
	in.Status.Lock.Differences = []string{plant("-difference")}
	context := budget.Of(in.Mounted)
	in.Status.Budget = &context
	in.Audit.Findings = append(in.Audit.Findings,
		audit.Finding{ID: plant("-id"), Severity: audit.SeverityError, Message: plant("-message"), Detail: plant("-finding-detail"), Path: plant("-finding-path"), Source: plant("-finding-source"), Kind: plant("-finding-kind")},
		audit.Finding{ID: "path.blocked.active", Severity: audit.SeverityError, Message: "blocked", Path: path},
		audit.Finding{ID: "source.blocked.active", Severity: audit.SeverityWarn, Message: "blocked", Source: source},
	)
	in.Offered = append(in.Offered, catalog.Match{Item: catalog.Item{
		Source: plant("-offer-source"), Kind: "skill", Name: plant("-name"), Description: plant("-description"),
		Path: "skills/x/SKILL.md", Mount: plant("-mount"), Files: 3, Tokens: 10,
	}})
	in.Version = plant("-version")
	in.ProjectRoot = "/srv/work/" + lost("-project")
	return in, planted, shown
}

func TestHostileTextIsShownAsTextAndRunsNothing(t *testing.T) {
	in, planted, shown := hostileInputs()
	page := render(t, in)

	// None of it is in the page as it was written: text with a character
	// that means something to HTML has it escaped wherever it lands. And
	// it did land, or the test would prove nothing.
	reached := 0
	for _, text := range planted {
		if strings.ContainsAny(text, `<>"'`) && strings.Contains(page, text) {
			t.Errorf("the page holds %q as it was written, unescaped", text)
		}
		if !shown[text] {
			continue
		}
		if !strings.Contains(html.UnescapeString(page), text) {
			t.Errorf("%q did not reach the page, so the test proves nothing about it", text)
		}
		reached++
	}
	if reached < 20 {
		t.Fatalf("only %d hostile texts reached the page", reached)
	}

	// One script and one style: csaw's own.
	lower := strings.ToLower(page)
	for tag, want := range map[string]int{"<script": 1, "</script": 1, "<style": 1, "</style": 1} {
		if got := strings.Count(lower, tag); got != want {
			t.Errorf("the page has %d of %s, want %d", got, tag, want)
		}
	}
	if got := between(t, page, "<script>", "</script>"); got != pageJS {
		t.Error("the page's script is not the one csaw embeds")
	}
	if got := between(t, page, "<style>", "</style>"); got != pageCSS {
		t.Error("the page's style is not the one csaw embeds")
	}

	// No tag a project could have opened, and no attribute that runs or
	// loads something.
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

func TestHostileNamesNeverBecomeCommands(t *testing.T) {
	in, _, _ := hostileInputs()
	page := Build(in)

	var commands []string
	collect := func(fixes []Fix) {
		for _, fix := range fixes {
			commands = append(commands, fix.Command)
		}
	}
	collect(page.Verdict.Fixes)
	for _, finding := range append(page.Findings.Open, page.Findings.Passed...) {
		collect(finding.Fixes)
	}
	for _, group := range page.Available.Groups {
		for _, offer := range group.Items {
			if offer.Command != "" {
				commands = append(commands, offer.Command)
			}
		}
	}
	if len(commands) == 0 {
		t.Fatal("the page offers no command at all, so the test proves nothing")
	}
	for _, command := range commands {
		if strings.ContainsAny(command, "<>;|&$`'\\\n") || strings.Contains(command, "alert") {
			t.Errorf("the page offers a command made from hostile text: %q", command)
		}
	}
	// The hostile offer is still listed, with its path as text.
	found := false
	for _, group := range page.Available.Groups {
		for _, offer := range group.Items {
			if strings.Contains(offer.Name, "-name") {
				found = true
				if offer.Command != "" || !strings.Contains(offer.Pattern, "-mount") {
					t.Errorf("the hostile offer = %+v, want its pattern and no command", offer)
				}
			}
		}
	}
	if !found {
		t.Error("the hostile offer is not on the page")
	}
}

func TestThePolicyNamesThePagesOwnStyleAndScript(t *testing.T) {
	page := render(t, sample())
	policy := html.UnescapeString(between(t, page, `<meta http-equiv="Content-Security-Policy" content="`, `"`))
	if policy != ContentSecurityPolicy() {
		t.Fatalf("the page's policy = %q, want %q", policy, ContentSecurityPolicy())
	}
	hashOf := func(text string) string {
		sum := sha256.Sum256([]byte(text))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	// The hashes are of the text as it stands in the page, which is what
	// a browser hashes.
	style := "style-src " + hashOf(between(t, page, "<style>", "</style>"))
	script := "script-src " + hashOf(between(t, page, "<script>", "</script>"))
	directives := map[string]bool{}
	for _, directive := range strings.Split(policy, ";") {
		directives[strings.TrimSpace(directive)] = true
	}
	for _, want := range []string{"default-src 'none'", style, script, "base-uri 'none'", "form-action 'none'"} {
		if !directives[want] {
			t.Errorf("the policy %q lacks %q", policy, want)
		}
	}
	if len(directives) != 5 {
		t.Errorf("the policy has %d directives, want the 5 above and no other: %q", len(directives), policy)
	}
	for _, loose := range []string{"unsafe-inline", "unsafe-eval", "http:", "https:", "data:", "*"} {
		if strings.Contains(policy, loose) {
			t.Errorf("the policy allows %s: %q", loose, policy)
		}
	}
	// The policy comes before anything it governs.
	if strings.Index(page, "Content-Security-Policy") > strings.Index(page, "<style>") {
		t.Error("the policy is written after the style it governs")
	}
}

func TestThePageLoadsNothing(t *testing.T) {
	// The style and the script as csaw embeds them.
	for name, text := range map[string]string{"page.css": pageCSS, "page.js": pageJS} {
		lower := strings.ToLower(text)
		for _, bad := range []string{"</script", "</style", "<!--", "http://", "https://", "//cdn", "@import", "url(", "@font-face"} {
			if strings.Contains(lower, bad) {
				t.Errorf("%s holds %q", name, bad)
			}
		}
	}
	for _, call := range []string{"fetch(", "XMLHttpRequest", "WebSocket", "EventSource", "sendBeacon", "import(", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(", "new Function", "setAttribute(\"style\"", "localStorage", "document.cookie"} {
		if strings.Contains(pageJS, call) {
			t.Errorf("page.js uses %s", call)
		}
	}
	// The template writes no style attribute and no handler: the policy
	// would refuse them, and the page would lose its looks without a word.
	for _, bad := range []string{" style=", " onclick=", " onload=", " onerror=", "javascript:"} {
		if strings.Contains(pageHTML, bad) {
			t.Errorf("page.html.tmpl holds %q", bad)
		}
	}
	// And a rendered page names no address to load from.
	page := render(t, sample())
	for _, attr := range attributes(t, page) {
		if value := attr[2]; strings.Contains(value, "://") && attr[1] != "content" {
			t.Errorf("<%s %s=%q> names an address", attr[0], attr[1], value)
		}
	}
}

func TestNoLocalPathReachesThePage(t *testing.T) {
	in := sample()
	in.LocalPaths = []string{"/opt/context/personal", "file:///opt/context/team.git"}
	in.Audit.OrgPolicies = []string{"/etc/csaw/policy.yml"}
	in.Audit.Findings = append(in.Audit.Findings,
		audit.Finding{ID: "policy.org.loaded", Severity: audit.SeverityOK, Message: "organization policy loaded from /etc/csaw/policy.yml", Path: "/etc/csaw/policy.yml", Policy: audit.PolicyOrg},
		audit.Finding{ID: "lock.source.local_url", Severity: audit.SeverityWarn, Message: `source "personal" is fetched from a path`, Detail: "/opt/context/personal", Source: "personal"},
		audit.Finding{ID: "mount.unhealthy", Severity: audit.SeverityError, Message: "cannot read /srv/work/payments-api/.claude/rules/go.md", Path: "/srv/work/payments-api/.claude/rules/go.md", Detail: "open /srv/home/sam/.csaw/sources/team/rules/go.md: no such file"},
	)
	in.Status.Sources = append(in.Status.Sources,
		inspect.SourceReport{Name: "personal", Kind: "local", Registered: true, Unreadable: "the folder /opt/context/personal is gone"},
		inspect.SourceReport{Name: "mirror", Kind: "remote", URL: "file:///opt/context/team.git", Registered: true, ForeignOrigin: "/srv/home/sam/elsewhere"},
	)
	in.Mounted.Sources = append(in.Mounted.Sources, lock.SourceLock{Name: "mirror", URL: "/opt/context/team.git"})
	in.Status.Lock.State = inspect.LockDiffers
	in.Status.Lock.Differences = []string{"source team: url /opt/context/team.git, lock has https://github.com/acme/context.git"}
	in.Offered[1].Description = "Read /srv/home/sam/notes.md first, then /srv/work/payments-api/README.md"

	page := render(t, in)
	for _, local := range []string{"/srv/work", "/srv/home", "/opt/context", "/etc/csaw", "file://"} {
		if at := strings.Index(page, local); at >= 0 {
			from, to := max(0, at-80), min(len(page), at+80)
			t.Errorf("the page holds the local path %s: …%s…", local, page[from:to])
		}
	}
	// What stands in for them, and the project by its folder's name.
	for _, want := range []string{"<title>payments-api · csaw report</title>", html.EscapeString(orgPolicyName), html.EscapeString(localFolderName), ".claude/rules/go.md", "~/notes.md"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestBuildCleansEveryFieldOfThePage(t *testing.T) {
	// A field nobody remembered to clean: the version csaw prints.
	in := sample()
	in.Version = "built in /srv/home/sam/go/src/csaw"
	if page := Build(in); strings.Contains(page.Version, "/srv/home") || !strings.Contains(page.Version, "~/go/src/csaw") {
		t.Fatalf("Version = %q, want the home folder taken out", page.Version)
	}
}

func TestVerdict(t *testing.T) {
	cases := []struct {
		name     string
		change   func(*Inputs)
		tone     string
		headline string
		fix      string
		chips    []string
	}{
		{
			name: "the mount matches a committed lock", change: func(*Inputs) {},
			tone: toneGood, headline: "The mount matches the lock",
		},
		{
			name: "behind a source, with the lock settled",
			change: func(in *Inputs) {
				in.Status.Files[2].Needs, in.Status.Files[2].Detail = inspect.FileBehind, drift.IssueStale
				in.Status.Summary.OK, in.Status.Summary.Behind = 4, 1
			},
			tone: toneGood, headline: "The mount matches the lock", chips: []string{"1 file has a newer version in its source"},
		},
		{
			name: "an edited file",
			change: func(in *Inputs) {
				in.Status.Files[2].Needs, in.Status.Files[2].Detail = inspect.FileEdited, drift.IssueModifiedLocally
				in.Status.Summary.OK, in.Status.Summary.Edited = 4, 1
			},
			tone: toneWarn, headline: "1 file needs a look", fix: "csaw check",
		},
		{
			name: "a broken file and a failing audit",
			change: func(in *Inputs) {
				in.Status.Summary.OK, in.Status.Summary.Broken, in.Status.Summary.Edited = 3, 1, 1
				in.Audit.Findings = append(in.Audit.Findings, audit.Finding{ID: "mount.unhealthy", Severity: audit.SeverityError, Message: "x"})
			},
			tone: toneBad, headline: "2 files need a look", fix: "csaw check", chips: []string{"the audit found 1 error"},
		},
		{
			name: "a failing audit and healthy files",
			change: func(in *Inputs) {
				in.Audit.Findings = append(in.Audit.Findings,
					audit.Finding{ID: "budget.exceeded", Severity: audit.SeverityError, Message: "x"},
					audit.Finding{ID: "kind.blocked.active", Severity: audit.SeverityError, Message: "y"})
			},
			tone: toneBad, headline: "The audit found 2 errors",
		},
		{
			name: "the mount differs from the lock",
			change: func(in *Inputs) {
				in.Status.Lock.State = inspect.LockDiffers
				in.Status.Lock.Differences = []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
			},
			tone: toneBad, headline: "The mount differs from the lock in 10 ways", fix: "csaw sync",
		},
		{
			name: "mounted with no lock",
			change: func(in *Inputs) {
				in.Status.Lock = inspect.LockReport{State: inspect.LockNone}
			},
			tone: toneWarn, headline: "Mounted, with no lock to hold it to", fix: "csaw use team/backend", chips: nil,
		},
		{
			name: "a lock that is not mounted",
			change: func(in *Inputs) {
				in.FromLock = true
				in.Status.Files, in.Status.Tools, in.Status.Profiles = nil, nil, nil
				in.Status.Summary = inspect.Counts{}
				in.Status.Lock.State = inspect.LockUnmounted
			},
			tone: toneWarn, headline: "The lock is not mounted on this machine", fix: "csaw sync",
		},
		{
			name: "nothing mounted, sources registered",
			change: func(in *Inputs) {
				in.Mounted = lock.File{}
				in.Status.Files, in.Status.Tools, in.Status.Profiles, in.Status.Budget = nil, nil, nil, nil
				in.Status.Summary = inspect.Counts{}
				in.Status.Lock = inspect.LockReport{State: inspect.LockNone}
			},
			tone: toneQuiet, headline: "Nothing is mounted in this project", fix: "csaw profile list",
		},
		{
			name: "nothing mounted, no sources",
			change: func(in *Inputs) {
				in.Mounted = lock.File{}
				in.Status.Files, in.Status.Tools, in.Status.Profiles, in.Status.Budget, in.Status.Sources = nil, nil, nil, nil, nil
				in.Status.Summary = inspect.Counts{}
				in.Status.Lock = inspect.LockReport{State: inspect.LockNone}
				in.Offered, in.OfferedSources = nil, 0
			},
			tone: toneQuiet, headline: "Nothing is mounted in this project",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := sample()
			tc.change(&in)
			page := Build(in)
			verdict := page.Verdict
			if verdict.Tone != tc.tone || verdict.Headline != tc.headline {
				t.Errorf("verdict = %s %q, want %s %q", verdict.Tone, verdict.Headline, tc.tone, tc.headline)
			}
			fix := ""
			if len(verdict.Fixes) > 0 {
				fix = verdict.Fixes[0].Command
			}
			if fix != tc.fix {
				t.Errorf("first fix = %q, want %q", fix, tc.fix)
			}
			for _, chip := range tc.chips {
				if !strings.Contains(strings.Join(verdict.Attention, "|"), chip) {
					t.Errorf("attention = %q, want %q among it", verdict.Attention, chip)
				}
			}
			// Every case renders.
			if _, err := Render(page); err != nil {
				t.Errorf("Render: %v", err)
			}
		})
	}
}

func TestVerdictListsTheFirstDifferencesAndCountsTheRest(t *testing.T) {
	in := sample()
	in.Status.Lock.State = inspect.LockDiffers
	for index := 0; index < 11; index++ {
		in.Status.Lock.Differences = append(in.Status.Lock.Differences, strings.Repeat("d", index+1))
	}
	verdict := Build(in).Verdict
	if len(verdict.Differences) != 8 || verdict.More != 3 {
		t.Fatalf("differences shown = %d and %d more, want 8 and 3", len(verdict.Differences), verdict.More)
	}
}

func TestVerdictNumbersAndFacts(t *testing.T) {
	in := sample()
	in.Status.Summary = inspect.Counts{Mounted: 1234, OK: 1230, Behind: 1, Edited: 1, Repairable: 1, Broken: 1}
	verdict := Build(in).Verdict
	want := map[string]string{"Fine": "1,230", "Behind": "1", "Edited": "1", "Missing": "1", "Broken": "1"}
	for _, tile := range verdict.Tiles {
		if want[tile.Label] != tile.Value {
			t.Errorf("tile %s = %s, want %s", tile.Label, tile.Value, want[tile.Label])
		}
		if !tile.Link {
			t.Errorf("tile %s has files and no link to them", tile.Label)
		}
		delete(want, tile.Label)
	}
	if len(want) != 0 {
		t.Errorf("tiles missing: %v", want)
	}
	facts := map[string]string{}
	for _, fact := range verdict.Facts {
		facts[fact.Label] = fact.Value
	}
	for label, value := range map[string]string{
		"Lock": "committed", "Lock digest": "sha256:" + testHash, "Tools": "Claude Code, Codex",
		"Profile": "team/backend", "Source": "team",
	} {
		if facts[label] != value {
			t.Errorf("fact %s = %q, want %q", label, facts[label], value)
		}
	}

	// A count of none is quiet and leads nowhere.
	in.Status.Summary = inspect.Counts{Mounted: 5, OK: 5}
	for _, tile := range Build(in).Verdict.Tiles {
		if tile.Label != "Fine" && (tile.Tone != toneQuiet || tile.Link || tile.Value != "0") {
			t.Errorf("empty tile %+v, want it quiet and unlinked", tile)
		}
	}
}

func TestBudget(t *testing.T) {
	// sample: AGENTS.md 1,000 and CLAUDE.md 10 are instructions, the rule
	// 500, and the skill 2,000 once though it is mounted twice.
	in := sample()
	got := Build(in).Budget
	if !got.Present || got.Unknown || got.Tokens != "3,510" || got.Always != "1,510" || got.Rest != "2,000" || got.Files != "4 files" {
		t.Fatalf("budget = %+v", got)
	}
	rows := map[string]KindRow{}
	for _, row := range got.Rows {
		rows[row.Label] = row
	}
	if rows["Instructions"].Tokens != "1,010" || !rows["Instructions"].Always || rows["Rules"].Tokens != "500" || !rows["Rules"].Always ||
		rows["Skills"].Tokens != "2,000" || rows["Skills"].Always || rows["Skills"].Share != "57%" || rows["Skills"].Files != "1" {
		t.Errorf("rows = %+v", got.Rows)
	}
	// Within a limit of 5,000: the bar is as wide as the limit, with room
	// left, and the context takes 3,510 of it.
	if !got.HasTrack || got.FillW != "70.200%" || got.AlwaysW != "30.200%" || got.TotalTick != "100.000%" || got.AlwaysTick != "40.000%" {
		t.Errorf("bar = fill %s, always %s, ticks %s and %s, track %v", got.FillW, got.AlwaysW, got.TotalTick, got.AlwaysTick, got.HasTrack)
	}
	if got.TotalOver != nil || got.AlwaysOver != nil {
		t.Error("a context within its limits is marked as over one")
	}
	if len(got.Segments) != 3 || got.Segments[0].X != "0.000%" || got.Segments[0].W != "20.200%" || got.Segments[1].X != "20.200%" || got.Segments[2].W != "40.000%" {
		t.Errorf("segments = %+v", got.Segments)
	}
	if len(got.Limits) != 2 || got.Limits[0].Word != "Within" || got.Limits[1].Word != "Within" || got.NoLimit != "" {
		t.Errorf("limits = %+v, no limit = %q", got.Limits, got.NoLimit)
	}

	// Over both limits, one of them an organization's.
	in.Limits = audit.BudgetLimits{MaxContextTokens: 3000, MaxAlwaysTokens: 1000, AlwaysFromOrg: true}
	got = Build(in).Budget
	if got.HasTrack || got.FillW != "100.000%" || got.TotalOver == nil || got.TotalOver.W != "14.530%" || got.AlwaysOver == nil || got.AlwaysOver.X != "28.490%" {
		t.Errorf("over: fill %s, track %v, total over %+v, always over %+v", got.FillW, got.HasTrack, got.TotalOver, got.AlwaysOver)
	}
	if len(got.Limits) != 2 || got.Limits[0].Word != "Over" || !strings.Contains(got.Limits[0].Text, "510 over the 3,000 that the project's policy allows") ||
		!strings.Contains(got.Limits[1].Text, "510 over the 1,000 that an organization policy allows") {
		t.Errorf("limits = %+v", got.Limits)
	}

	// No limit at all.
	in.Limits = audit.BudgetLimits{}
	got = Build(in).Budget
	if got.NoLimit == "" || len(got.Limits) != 0 || got.TotalTick != "" || got.AlwaysTick != "" || got.HasTrack {
		t.Errorf("no limit: %+v", got)
	}
	in.Audit.PolicyFound = false
	if got := Build(in).Budget; !strings.HasPrefix(got.NoLimit, "No policy limits") {
		t.Errorf("no policy: %q", got.NoLimit)
	}
}

func TestBudgetOfALockWithNoSizes(t *testing.T) {
	in := sample()
	for index := range in.Mounted.Entries {
		in.Mounted.Entries[index].Bytes = 0
	}
	context := budget.Of(in.Mounted)
	in.Status.Budget = &context
	page := Build(in)
	if !page.Budget.Present || !page.Budget.Unknown || page.Budget.Unsized != "4 files" {
		t.Fatalf("budget = %+v, want it present and unknown", page.Budget)
	}
	if len(page.Budget.Limits) != 1 || page.Budget.Limits[0].Word != "Not checked" {
		t.Errorf("limits = %+v, want the one that says they cannot be checked", page.Budget.Limits)
	}
	// With no size anywhere the drawing goes by files.
	if !page.Flow.Present || !page.Flow.ByFiles || page.Flow.Sources[0].Sub != "3 files" {
		t.Errorf("flow = present %v, by files %v, sources %+v", page.Flow.Present, page.Flow.ByFiles, page.Flow.Sources)
	}
	for _, file := range page.Files.Rows {
		if file.Tokens != "–" || file.TokenCount != -1 {
			t.Errorf("file %s has tokens %q with no size on record", file.Path, file.Tokens)
		}
	}
	html := render(t, in)
	if !strings.Contains(html, "is not recorded, so the budget is not known") {
		t.Error("the page does not say the budget is unknown")
	}
}

func TestFiles(t *testing.T) {
	in := sample()
	in.Status.Files[2].Needs, in.Status.Files[2].Detail, in.Status.Files[2].TrackedByGit = inspect.FileEdited, drift.IssueModifiedLocally, true
	files := Build(in).Files
	if len(files.Rows) != 5 || files.Count != "5 files" || files.Twice != 1 || files.FromLock {
		t.Fatalf("files = %d rows, count %q, twice %d", len(files.Rows), files.Count, files.Twice)
	}
	rows := map[string]File{}
	for _, row := range files.Rows {
		rows[row.Path] = row
	}
	agents := rows["AGENTS.md"]
	if agents.Tokens != "1,000" || agents.TokenCount != 1000 || agents.Kind != "instruction" || agents.Hash != testHash || agents.SourcePath != "AGENTS.md" ||
		agents.Commit != testCommit || agents.Ref != "main" || agents.Mode != "a copy" || agents.ReadBy != "Claude Code, Codex" || agents.State != inspect.FileOK {
		t.Errorf("AGENTS.md = %+v", agents)
	}
	if bridge := rows["CLAUDE.md"]; bridge.Mode != "written by csaw" || bridge.SourcePath != "" || bridge.ReadBy != "Claude Code" || bridge.Tokens != "10" {
		t.Errorf("CLAUDE.md = %+v", bridge)
	}
	rule := rows[".claude/rules/go.md"]
	if rule.State != inspect.FileEdited || rule.StateLabel != "Edited" || rule.Tone != toneWarn || !strings.Contains(rule.Why, "edited in the project") || !rule.Tracked || rule.ReadBy != "Claude Code" {
		t.Errorf("the edited rule = %+v", rule)
	}
	if skill := rows[".agents/skills/review/SKILL.md"]; skill.ReadBy != "Codex" || skill.Tokens != "2,000" {
		t.Errorf("the skill mounted for Codex = %+v", skill)
	}
	if !strings.Contains(rule.Search, ".claude/rules/go.md") || !strings.Contains(rule.Search, "team") || !strings.Contains(rule.Search, "edited") || rule.Search != strings.ToLower(rule.Search) {
		t.Errorf("search text = %q", rule.Search)
	}
	if len(files.Kinds) != 3 || files.Kinds[0] != (Option{Key: "instruction", Label: "Instructions"}) || len(files.Sources) != 2 ||
		len(files.States) != 2 || files.States[1] != (Option{Key: inspect.FileEdited, Label: "Edited"}) {
		t.Errorf("filters = kinds %v, sources %v, states %v", files.Kinds, files.Sources, files.States)
	}
}

func TestFilesOfALockThatIsNotMounted(t *testing.T) {
	in := sample()
	in.FromLock = true
	in.Status.Files, in.Status.Tools = nil, nil
	in.Status.Summary = inspect.Counts{}
	in.Status.Lock.State = inspect.LockUnmounted
	page := Build(in)
	if !page.Files.FromLock || len(page.Files.Rows) != 5 {
		t.Fatalf("files = %+v", page.Files)
	}
	for _, row := range page.Files.Rows {
		if row.State != stateUnmounted || row.StateLabel != "Not mounted" || row.Tone != toneQuiet {
			t.Errorf("%s = %s %q, want it shown as not mounted", row.Path, row.State, row.StateLabel)
		}
	}
	// The tools are the lock's, since nothing here says otherwise.
	if rule := page.Files.Rows[2]; rule.ReadBy != "Claude Code" || rule.Tokens != "500" {
		t.Errorf("the rule = %+v", rule)
	}
	if len(page.Verdict.Tiles) != 0 {
		t.Error("a lock that is not mounted has no files to count by state")
	}
	html := render(t, in)
	for _, want := range []string{"Files in the lock", "once the lock is mounted", "The lock is not mounted on this machine"} {
		if !strings.Contains(html, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

func TestFlowAndSources(t *testing.T) {
	in := sample()
	in.Status.Sources = append(in.Status.Sources, inspect.SourceReport{Name: "personal", Kind: "local", Registered: true})
	page := Build(in)
	flow := page.Flow
	if !flow.Present || flow.ByFiles || len(flow.Sources) != 2 || len(flow.Kinds) != 3 || len(flow.Tools) != 2 {
		t.Fatalf("flow = %d sources, %d kinds, %d tools", len(flow.Sources), len(flow.Kinds), len(flow.Tools))
	}
	// The team gives everything but the 10 tokens csaw wrote itself.
	if team := flow.Sources[0]; team.Full != "team" || team.Sub != "3,500 tokens" || team.Commit != "c0ffee1" {
		t.Errorf("first source = %+v", team)
	}
	// Claude Code reads all of it; Codex AGENTS.md and the skill.
	if claude, codex := flow.Tools[0], flow.Tools[1]; claude.Full != "Claude Code" || claude.Sub != "3,510 tokens" || codex.Full != "Codex" || codex.Sub != "3,000 tokens" {
		t.Errorf("tools = %+v", flow.Tools)
	}
	if skills := flow.Kinds[2]; skills.Full != "Skills" || skills.Filter != "skill" || skills.Class != "k-skill" || skills.Sub != "2,000 tokens" {
		t.Errorf("skills = %+v", skills)
	}
	if len(flow.Left) != 4 || len(flow.Right) != 5 {
		t.Errorf("bands = %d left and %d right, want 4 and 5", len(flow.Left), len(flow.Right))
	}

	if len(page.Sources) != 2 {
		t.Fatalf("source rows = %+v", page.Sources)
	}
	team, personal := page.Sources[0], page.Sources[1]
	if team.Name != "team" || !team.Used || team.Where != "https://github.com/acme/context.git" || team.Ref != "main" || team.Commit != testCommit || team.CommitShort != "c0ffee123456" || team.Files != "3" || team.Tokens != "3,500" {
		t.Errorf("team = %+v", team)
	}
	if personal.Used || personal.Where != "a folder on this machine" || personal.Files != "0" {
		t.Errorf("personal = %+v", personal)
	}
}

func TestSourceNotes(t *testing.T) {
	in := sample()
	in.Status.Sources[0].Commit = "feedface00000000000000000000000000000000"
	in.Status.Sources[0].Uncommitted = 2
	in.Status.Sources[0].ForeignOrigin = "https://example.com/other.git"
	in.Status.Sources[0].Registered = false
	notes := strings.Join(Build(in).Sources[0].Notes, " | ")
	for _, want := range []string{"No longer registered", "moved on to feedfac", "2 files with uncommitted changes", "clone of another repository"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes = %q, want %q among them", notes, want)
		}
	}
}

func TestFindings(t *testing.T) {
	in := sample()
	in.Audit.Findings = []audit.Finding{
		{ID: "policy.loaded", Severity: audit.SeverityOK, Message: "policy loaded"},
		{ID: "lock.untracked", Severity: audit.SeverityWarn, Message: "the lock is not committed"},
		{ID: "mount.unhealthy", Severity: audit.SeverityError, Message: "mounted file needs attention", Path: ".claude/rules/go.md", Source: "team", Detail: drift.IssueModifiedLocally},
		{ID: "budget.exceeded", Severity: audit.SeverityError, Message: "over", Policy: audit.PolicyOrg},
	}
	got := Build(in).Findings
	if got.Errors != 2 || got.Warnings != 1 || len(got.Passed) != 1 || got.Tone != toneBad || got.Summary != "2 errors · 1 warning · 1 check passed" {
		t.Fatalf("findings = %+v", got)
	}
	// Errors first, then warnings, each in the audit's order.
	ids := []string{got.Open[0].ID, got.Open[1].ID, got.Open[2].ID}
	if strings.Join(ids, ",") != "mount.unhealthy,budget.exceeded,lock.untracked" {
		t.Errorf("order = %v", ids)
	}
	unhealthy := got.Open[0]
	if unhealthy.Severity != "Error" || unhealthy.Tone != toneBad || len(unhealthy.Fixes) != 1 || unhealthy.Fixes[0].Command != "csaw diff .claude/rules/go.md" ||
		!strings.Contains(unhealthy.Detail, "edited in the project") || !strings.HasSuffix(unhealthy.Detail, "(modified-locally)") {
		t.Errorf("the unhealthy finding = %+v", unhealthy)
	}
	if !got.Open[1].Org || len(got.Open[1].Fixes) != 0 {
		t.Errorf("the organization's finding = %+v", got.Open[1])
	}
	if got.Open[2].Fixes[0].Command != "git add -f .csaw/lock.yml" {
		t.Errorf("the lock finding's fix = %+v", got.Open[2].Fixes)
	}

	in.Audit.Findings = in.Audit.Findings[:1]
	if clean := Build(in).Findings; clean.Tone != toneGood || len(clean.Open) != 0 {
		t.Errorf("a clean audit = %+v", clean)
	}
	if page := render(t, in); !strings.Contains(page, "The audit found nothing wrong.") {
		t.Error("the page does not say the audit is clean")
	}
}

func TestAvailableLeavesOutWhatIsMounted(t *testing.T) {
	in := sample()
	in.Offered = append(in.Offered,
		catalog.Match{Item: catalog.Item{Source: "team", Kind: "rule", Name: "go", Path: "rules/go.md", Mount: "team/rules/go.md", Tokens: 500}},
		catalog.Match{Item: catalog.Item{Source: "team", Kind: "rule", Name: "sql", Path: "rules/sql.md", Mount: "team/rules/sql.md", Tokens: 90}},
		catalog.Match{Item: catalog.Item{Source: "other", Kind: "skill", Name: "review", Path: "skills/review/SKILL.md", Mount: "other/skills/review/**", Tokens: 5}},
	)
	got := Build(in).Available
	// The review skill and the go rule are mounted from team; a skill of
	// the same name in another source is not.
	if got.Total != 4 || got.Count != "4 items" || got.Sources != 1 || len(got.Groups) != 3 {
		t.Fatalf("available = %+v", got)
	}
	// Skills first.
	skills := got.Groups[0]
	if skills.Label != "Skills" || skills.Count != 2 || !skills.Open || skills.Items[0].Name != "deploy" || skills.Items[1].Source != "other" {
		t.Errorf("skills = %+v", skills)
	}
	deploy := skills.Items[0]
	if deploy.Command != `csaw mount paths "team/skills/deploy/**" --keep` || deploy.Files != "2 files" || deploy.Tokens != "700" || deploy.Description != "Ship a build" {
		t.Errorf("deploy = %+v", deploy)
	}
	if got.Groups[1].Label != "Agents" || got.Groups[2].Label != "Rules" || got.Groups[2].Items[0].Command != "csaw mount paths team/rules/sql.md --keep" {
		t.Errorf("groups = %+v", got.Groups)
	}
}

func TestAvailableEmptyCases(t *testing.T) {
	in := sample()
	in.Offered, in.OfferedSources = nil, 0
	if page := render(t, in); !strings.Contains(page, "No source on this machine can be read") {
		t.Error("with no source to read, the page does not say so")
	}
	in = sample()
	in.Offered = in.Offered[:1]
	if page := render(t, in); !strings.Contains(page, "Everything the sources on this machine hold is mounted here.") {
		t.Error("with everything mounted, the page does not say so")
	}
	// A long list opens at its first kind only.
	in = sample()
	for index := 0; index < 30; index++ {
		name := "extra" + strings.Repeat("x", index)
		in.Offered = append(in.Offered, catalog.Match{Item: catalog.Item{Source: "team", Kind: "rule", Name: name, Path: "rules/" + name + ".md", Mount: "team/rules/" + name + ".md"}})
	}
	groups := Build(in).Available.Groups
	if !groups[0].Open || groups[len(groups)-1].Open {
		t.Errorf("a long list should open at its first kind only: %v then %v", groups[0].Open, groups[len(groups)-1].Open)
	}
}

func TestNothingMountedRendersItsEmptyCases(t *testing.T) {
	in := sample()
	in.Mounted = lock.File{}
	in.Status = inspect.Report{Lock: inspect.LockReport{State: inspect.LockNone}}
	in.Audit = audit.Report{Findings: []audit.Finding{{ID: "policy.missing", Severity: audit.SeverityWarn, Message: "no project policy found"}}}
	in.Limits = audit.BudgetLimits{}
	in.Offered, in.OfferedSources = nil, 0
	page := render(t, in)
	for _, want := range []string{
		"Nothing is mounted in this project",
		"no source is registered on this machine yet",
		"Nothing is mounted, so there is no context to count.",
		"Nothing is mounted, so there is nothing to draw.",
		"No source is registered on this machine.",
		"csaw audit --init",
		"Nothing is mounted in this project.",
		"No source on this machine can be read",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
	if strings.Contains(page, `id="file-list"`) || strings.Contains(page, `id="flow-drawing"`) {
		t.Error("the page draws a list or a flow of nothing")
	}
}

func TestSmallHelpers(t *testing.T) {
	if got := count(1, "file") + ", " + count(0, "file") + ", " + count(1234, "file"); got != "1 file, 0 files, 1,234 files" {
		t.Errorf("count = %q", got)
	}
	if got := percent(1, 3) + " " + percent(5, 0); got != "33.333% 0%" {
		t.Errorf("percent = %q", got)
	}
	if got := cut("a-very-long-source-name-indeed", 10); got != "a-very-lo…" || cut("short", 10) != "short" {
		t.Errorf("cut = %q", got)
	}
	if short("abcdef", 3) != "abc" || short("ab", 3) != "ab" {
		t.Error("short does not shorten")
	}
	if toolName("claude") != "Claude Code" || toolName("codex") != "Codex" || toolName("mystery") != "mystery" {
		t.Errorf("tool names = %q, %q, %q", toolName("claude"), toolName("codex"), toolName("mystery"))
	}
	if kindOf("skill").plural != "Skills" || kindOf("nonsense").label != "other" {
		t.Error("kindOf does not fall back to other")
	}
	if stateWords("") != "" || stateWords("something-new") != "something-new" || !strings.Contains(stateWords(drift.IssueMissingFile), "csaw update") {
		t.Error("stateWords does not pass an unknown state through")
	}
	if modeWords("copy") != "a copy" || modeWords("odd") != "odd" {
		t.Error("modeWords does not pass an unknown mode through")
	}
}

func TestReaders(t *testing.T) {
	tools := []string{"claude", "codex"}
	bridged := map[string]bool{"claude": true}
	cases := map[string]string{
		"AGENTS.md":                      "claude,codex",
		"CLAUDE.md":                      "claude",
		".claude/rules/go.md":            "claude",
		".claude/skills/x/SKILL.md":      "claude",
		".agents/skills/x/SKILL.md":      "codex",
		".claude/agents/reviewer.md":     "claude",
		".mcp.json":                      "claude",
		".claude/settings.local.json":    "claude",
		".codex/hooks.json":              "codex",
		"docs/notes.md":                  "",
		".claude/skills-other/x/file.md": "",
	}
	for path, want := range cases {
		if got := strings.Join(readers(path, tools, bridged), ","); got != want {
			t.Errorf("readers(%s) = %q, want %q", path, got, want)
		}
	}
	// Without the bridge file, Claude Code does not read AGENTS.md.
	if got := strings.Join(readers("AGENTS.md", tools, nil), ","); got != "codex" {
		t.Errorf("readers(AGENTS.md) with no bridge = %q, want codex", got)
	}
}

func TestNoCredentialInAURLReachesThePage(t *testing.T) {
	// A config written by hand can hold a token where a user name goes.
	// The lock never does, and neither does the page.
	in := sample()
	in.Status.Sources[0].URL = "https://ghp_SECRETTOKEN@github.com/acme/context.git"
	in.Status.Sources[0].ForeignOrigin = "https://someone:hunter2@example.com/other.git"
	in.Status.Sources = append(in.Status.Sources, inspect.SourceReport{Name: "mirror", Kind: "remote", Registered: true, URL: "ssh://git:s3cret@example.com/acme/mirror.git"})
	in.Mounted.Sources[0].URL = "https://ghp_SECRETTOKEN@github.com/acme/context.git"
	page := render(t, in)
	for _, secret := range []string{"ghp_SECRETTOKEN", "hunter2", "s3cret", "someone"} {
		if strings.Contains(page, secret) {
			t.Errorf("the page holds the credential %q", secret)
		}
	}
	for _, want := range []string{"https://github.com/acme/context.git", "ssh://git@example.com/acme/mirror.git"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks the address %q", want)
		}
	}
}
