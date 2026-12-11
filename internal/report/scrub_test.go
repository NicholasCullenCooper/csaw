package report

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScrubberTakesLocalPathsOut(t *testing.T) {
	scrub := newScrubber("/srv/work/payments-api", "/srv/home/sam/.csaw", "/srv/home/sam",
		[]string{"/etc/csaw/policy.yml"}, []string{"/opt/context/team", "file:///opt/mirror/team.git"})
	cases := map[string]string{
		// Below the project: shown from its root. The root alone: by name.
		"/srv/work/payments-api/.csaw/policy.yml":      ".csaw/policy.yml",
		"cannot read /srv/work/payments-api/AGENTS.md": "cannot read AGENTS.md",
		"in /srv/work/payments-api":                    "in payments-api",
		"/srv/work/payments-api.":                      "payments-api.",
		// csaw's home, before the home folder it is in.
		"/srv/home/sam/.csaw/sources/team/rules/go.md": csawHomeName + "/sources/team/rules/go.md",
		"/srv/home/sam/notes.md":                       "~/notes.md",
		"/etc/csaw/policy.yml":                         orgPolicyName,
		"/opt/context/team/skills":                     localFolderName + "/skills",
		"file:///opt/mirror/team.git":                  localFolderName,
		"/opt/mirror/team.git":                         localFolderName,
		// Another folder whose name only starts the same is left alone.
		"/srv/work/payments-api-v2/x": "/srv/work/payments-api-v2/x",
		"/srv/home/samantha/x":        "/srv/home/samantha/x",
		"/opt/context/team2":          "/opt/context/team2",
		// Nothing local in it: as it is.
		"https://github.com/acme/context.git": "https://github.com/acme/context.git",
		"team/skills/review/**":               "team/skills/review/**",
		"":                                    "",
	}
	for text, want := range cases {
		if got := scrub.clean(text); got != want {
			t.Errorf("clean(%q) = %q, want %q", text, got, want)
		}
	}
	// Twice in one text, and cleaning again changes nothing.
	text := "/srv/work/payments-api/a and /srv/work/payments-api/b, see /srv/home/sam/.csaw"
	once := scrub.clean(text)
	if once != "a and b, see "+csawHomeName || scrub.clean(once) != once {
		t.Errorf("clean = %q, then %q", once, scrub.clean(once))
	}
	if got := scrub.cleanAll([]string{"/srv/home/sam/a", "b"}); len(got) != 2 || got[0] != "~/a" || got[1] != "b" {
		t.Errorf("cleanAll = %q", got)
	}
}

func TestScrubberTakesWindowsPathsOut(t *testing.T) {
	scrub := newScrubber(`C:\Users\sam\work\payments-api`, `C:\Users\sam\.csaw`, `C:\Users\sam`, nil, []string{`D:\context\team`})
	cases := map[string]string{
		`C:\Users\sam\work\payments-api\.csaw\policy.yml`: `.csaw\policy.yml`,
		`C:\Users\sam\.csaw\sources\team`:                 csawHomeName + `\sources\team`,
		`C:\Users\sam\notes.md`:                           `~\notes.md`,
		`D:\context\team\rules`:                           localFolderName + `\rules`,
		`C:\Users\samantha\x`:                             `C:\Users\samantha\x`,
	}
	for text, want := range cases {
		if got := scrub.clean(text); got != want {
			t.Errorf("clean(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestScrubberLeavesOrdinaryWordsAlone(t *testing.T) {
	// A home of "/" or a root too short to be a path would be taken out of
	// every URL and every sentence.
	scrub := newScrubber("/a", "/", "", nil, []string{"", "  ", "/x"})
	if got := scrub.clean("https://example.com/a/b and /x/y"); got != "https://example.com/a/b and /x/y" {
		t.Fatalf("clean = %q", got)
	}
	if len(scrub.local()) != 0 {
		t.Fatalf("a scrubber of short paths takes out %q", scrub.local())
	}
}

func TestScrubberKnowsAFolderByItsLinkAndByWhereTheLinkLeads(t *testing.T) {
	// A temporary folder on macOS is reached through a link, and git and
	// csaw may name it either way.
	real := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(real); err == nil {
		real = resolved
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("cannot make a link here: %v", err)
	}
	scrub := newScrubber(link, "", "", nil, nil)
	for _, spelled := range []string{link, real} {
		got := scrub.clean(filepath.Join(spelled, "AGENTS.md"))
		if got != "AGENTS.md" {
			t.Errorf("clean(%q) = %q, want AGENTS.md", filepath.Join(spelled, "AGENTS.md"), got)
		}
	}
}

func TestCleanEveryReachesEveryText(t *testing.T) {
	type inner struct {
		Text  string
		Texts []string
	}
	type outer struct {
		Text   string
		Number int
		Flag   bool
		One    inner
		Many   []inner
		Ptr    *inner
		Nil    *inner
		hidden string
	}
	scrub := newScrubber("/srv/work/app", "", "/srv/home/sam", nil, nil)
	value := outer{
		Text: "/srv/home/sam/a", Number: 7, Flag: true,
		One:    inner{Text: "/srv/work/app/b", Texts: []string{"/srv/home/sam/c", "d"}},
		Many:   []inner{{Text: "/srv/home/sam/e"}, {Texts: []string{"/srv/work/app"}}},
		Ptr:    &inner{Text: "/srv/home/sam/f"},
		hidden: "/srv/home/sam/g",
	}
	scrub.cleanEvery(reflect.ValueOf(&value))
	want := outer{
		Text: "~/a", Number: 7, Flag: true,
		One:    inner{Text: "b", Texts: []string{"~/c", "d"}},
		Many:   []inner{{Text: "~/e"}, {Texts: []string{"app"}}},
		Ptr:    &inner{Text: "~/f"},
		hidden: "/srv/home/sam/g",
	}
	if !reflect.DeepEqual(value, want) {
		t.Fatalf("cleanEvery left %+v (ptr %+v), want %+v", value, value.Ptr, want)
	}
}

func TestEveryTextOfABuiltPageIsClean(t *testing.T) {
	in := sample()
	in.LocalPaths = []string{"/opt/context/personal"}
	page := Build(in)
	scrub := newScrubber(in.ProjectRoot, in.CsawHome, in.HomeDir, in.Audit.OrgPolicies, in.LocalPaths)
	var walk func(value reflect.Value, path string)
	walk = func(value reflect.Value, path string) {
		switch value.Kind() {
		case reflect.Struct:
			for index := 0; index < value.NumField(); index++ {
				walk(value.Field(index), path+"."+value.Type().Field(index).Name)
			}
		case reflect.Slice:
			for index := 0; index < value.Len(); index++ {
				walk(value.Index(index), path)
			}
		case reflect.Pointer:
			if !value.IsNil() {
				walk(value.Elem(), path)
			}
		case reflect.String:
			for _, local := range scrub.local() {
				if strings.Contains(value.String(), local) {
					t.Errorf("%s = %q holds the local path %q", path, value.String(), local)
				}
			}
		}
	}
	walk(reflect.ValueOf(page), "Page")
}
