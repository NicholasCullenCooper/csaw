package profiles

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// teamCatalog makes a source named team with the given csaw.yml and
// returns what NewCatalogResolver makes of it.
func teamCatalog(t *testing.T, csawYml string) (*CatalogResolver, error) {
	t.Helper()
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	teamRoot := filepath.Join(root, "team")
	for _, dir := range []string{paths.Root, teamRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(teamRoot, runtime.ProfilesFile), []byte(csawYml), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewCatalogResolver(paths, []sources.CatalogSource{{Name: "team", Root: teamRoot}})
}

func TestAProfileFieldCsawDoesNotReadIsReportedAndTheProfileStillLoads(t *testing.T) {
	// "exclud" was meant to be "exclude". Without a word, the profile
	// mounts the file its author meant to leave out.
	resolver, err := teamCatalog(t, `
backend:
  include: [AGENTS.md, rules/**]
  exclud: [rules/private.md]
  later_field: true
frontend:
  include: [AGENTS.md]
`)
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}
	profile, err := resolver.Resolve("team/backend")
	if err != nil {
		t.Fatalf("Resolve() error = %v; a field csaw does not read should not stop the profile", err)
	}
	if len(profile.Include) != 2 {
		t.Fatalf("the fields csaw knows were not read: %+v", profile)
	}

	warnings := resolver.Warnings()
	if len(warnings) != 2 {
		t.Fatalf("Warnings() = %q, want one for each unknown field", warnings)
	}
	for i, field := range []string{"exclud", "later_field"} {
		for _, want := range []string{"profile backend", "source team's csaw.yml", `"` + field + `"`, "ignores it", "exclude"} {
			if !strings.Contains(warnings[i], want) {
				t.Errorf("warning %d does not say %q: %s", i, want, warnings[i])
			}
		}
	}
}

func TestAKeyOfTheCsawBlockThatCsawDoesNotReadIsReported(t *testing.T) {
	// "protect" was meant to be "protected": nothing is protected.
	resolver, err := teamCatalog(t, `
csaw:
  protect: [AGENTS.md]
backend:
  include: [AGENTS.md]
`)
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}
	if got := resolver.ProtectedPaths(); len(got) != 0 {
		t.Fatalf("ProtectedPaths() = %v; a misspelled key protects nothing", got)
	}
	warnings := resolver.Warnings()
	if len(warnings) != 1 {
		t.Fatalf("Warnings() = %q, want one", warnings)
	}
	for _, want := range []string{"csaw block", "source team's csaw.yml", `"protect"`, "protected"} {
		if !strings.Contains(warnings[0], want) {
			t.Errorf("warning does not say %q: %s", want, warnings[0])
		}
	}
}

func TestACleanCsawYmlHasNoWarnings(t *testing.T) {
	resolver, err := teamCatalog(t, `
csaw:
  protected: [AGENTS.md]
vendors:
  community:
    url: https://example.com/acme/skills
base: [AGENTS.md]
backend:
  description: Go backend work
  extends: base
  include: [rules/**]
  exclude: [rules/frontend-*.md]
  includeExperimental: false
  includeIgnored: false
`)
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}
	if warnings := resolver.Warnings(); len(warnings) != 0 {
		t.Fatalf("Warnings() = %q for a file that uses only what the reference lists", warnings)
	}
}

func TestProtectedReadsAListOrOnePathAndRefusesAnythingElse(t *testing.T) {
	read := map[string][]string{
		"csaw:\n  protected: [AGENTS.md, rules/security.md]\n": {"team/AGENTS.md", "team/rules/security.md"},
		// One path written without the list was read as no protection.
		"csaw:\n  protected: AGENTS.md\n": {"team/AGENTS.md"},
		"csaw:\n  protected: []\n":        nil,
		"csaw:\n":                         nil,
		"csaw: {}\n":                      nil,
	}
	for block, want := range read {
		resolver, err := teamCatalog(t, block+"backend:\n  include: [AGENTS.md]\n")
		if err != nil {
			t.Errorf("%q: NewCatalogResolver() error = %v", block, err)
			continue
		}
		var got []string
		for path := range resolver.ProtectedPaths() {
			got = append(got, path)
		}
		if len(got) != len(want) {
			t.Errorf("%q: protected = %v, want %v", block, got, want)
			continue
		}
		for _, path := range want {
			if !resolver.ProtectedPaths()[path] {
				t.Errorf("%q: %s is not protected", block, path)
			}
		}
	}

	// A shape csaw cannot read as a list of paths used to mean "nothing
	// is protected". It stops the source being read, and says why.
	refused := []string{
		"csaw:\n  protected: 5\n",
		"csaw:\n  protected: [AGENTS.md, 5]\n",
		"csaw:\n  protected: {AGENTS.md: true}\n",
		"csaw: [protected]\n",
		"csaw: protected\n",
	}
	for _, block := range refused {
		_, err := teamCatalog(t, block+"backend:\n  include: [AGENTS.md]\n")
		if err == nil {
			t.Errorf("%q was accepted, and protects nothing", block)
			continue
		}
		if !strings.Contains(err.Error(), "source team") || !strings.Contains(err.Error(), "csaw.yml") {
			t.Errorf("%q: the error does not name the source and the file: %v", block, err)
		}
	}
}

func TestFileResolverReportsWhatItDoesNotRead(t *testing.T) {
	file := filepath.Join(t.TempDir(), runtime.ProfilesFile)
	if err := os.WriteFile(file, []byte("csaw:\n  protect: [a]\nbackend:\n  include: [a]\n  exclud: [b]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	resolver, err := NewFileResolver(file)
	if err != nil {
		t.Fatalf("NewFileResolver() error = %v", err)
	}
	warnings := resolver.Warnings()
	if len(warnings) != 2 || !strings.Contains(warnings[0], `"protect"`) || !strings.Contains(warnings[1], `"exclud"`) {
		t.Fatalf("Warnings() = %q", warnings)
	}
	if want := (SourcePolicy{}); !reflect.DeepEqual(resolver.Policy(), want) {
		t.Fatalf("Policy() = %+v, want none", resolver.Policy())
	}
}

// "protected" written at the top of csaw.yml, not under the csaw key, is a
// profile of that name: the files listed are mounted by it and protected by
// nothing. Nothing said so.
func TestProtectedAtTheTopOfTheFileIsCalledOut(t *testing.T) {
	resolver, err := teamCatalog(t, `
protected:
  - AGENTS.md
backend:
  include: [AGENTS.md]
`)
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}
	if got := resolver.ProtectedPaths(); len(got) != 0 {
		t.Fatalf("ProtectedPaths() = %v; a list at the top of the file protects nothing", got)
	}
	warnings := resolver.Warnings()
	if len(warnings) != 1 {
		t.Fatalf("Warnings() = %q, want one", warnings)
	}
	for _, want := range []string{"source team's csaw.yml", `"protected" at the top of the file`, "protects nothing", "under the csaw key"} {
		if !strings.Contains(warnings[0], want) {
			t.Errorf("warning does not say %q: %s", want, warnings[0])
		}
	}
}
