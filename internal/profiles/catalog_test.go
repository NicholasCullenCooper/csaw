package profiles

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

func TestCatalogResolverCrossSourceExtends(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))

	acmeRoot := filepath.Join(root, "acme")
	if err := os.MkdirAll(acmeRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.MkdirAll(paths.Root, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	if err := os.WriteFile(filepath.Join(acmeRoot, runtime.ProfilesFile), []byte(`
backend:
  include:
    - agents/go.md
`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(paths.Root, runtime.ProfilesFile), []byte(`
default:
  extends: acme/backend
  include:
    - personal/skills/debug/**
`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	resolver, err := NewCatalogResolver(paths, []sources.CatalogSource{{Name: "acme", Root: acmeRoot}})
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}

	profile, err := resolver.Resolve("default")
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	if got, want := len(profile.Include), 2; got != want {
		t.Fatalf("len(Include) = %d, want %d (%v)", got, want, profile.Include)
	}
	if profile.Include[0] != "acme/agents/go.md" {
		t.Fatalf("first include = %q, want acme-qualified include", profile.Include[0])
	}
}

func TestCatalogResolverProtectedPaths(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))

	teamRoot := filepath.Join(root, "team")
	if err := os.MkdirAll(teamRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.Root, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(teamRoot, runtime.ProfilesFile), []byte(`
csaw:
  protected:
    - AGENTS.md
    - rules/security.md

backend:
  include:
    - AGENTS.md
    - rules/**
`), 0o644); err != nil {
		t.Fatal(err)
	}

	resolver, err := NewCatalogResolver(paths, []sources.CatalogSource{{Name: "team", Root: teamRoot}})
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}

	// csaw: block should not appear as a profile
	if _, err := resolver.Resolve("team/csaw"); err == nil {
		t.Fatal("csaw: block should not be treated as a profile")
	}

	protected := resolver.ProtectedPaths()
	if !protected["team/AGENTS.md"] {
		t.Errorf("expected team/AGENTS.md to be protected, got: %v", protected)
	}
	if !protected["team/rules/security.md"] {
		t.Errorf("expected team/rules/security.md to be protected, got: %v", protected)
	}

	// Still resolves profiles normally
	profile, err := resolver.Resolve("team/backend")
	if err != nil {
		t.Fatalf("Resolve(team/backend) error = %v", err)
	}
	if len(profile.Include) == 0 {
		t.Fatal("expected profile to have includes")
	}
}

// Regression: csaw vendor add writes a top-level "vendors:" block into
// csaw.yml. It is not a profile and must not break profile resolution.
func TestCatalogResolverIgnoresVendorsBlock(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	teamRoot := filepath.Join(root, "team")
	if err := os.MkdirAll(teamRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(teamRoot, runtime.ProfilesFile), []byte(`
csaw:
  protected:
    - AGENTS.md
vendors:
  community:
    url: https://example.com/skills.git
    include:
      - skills/**
default:
  include:
    - AGENTS.md
`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	resolver, err := NewCatalogResolver(paths, []sources.CatalogSource{{Name: "team", Root: teamRoot}})
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}
	all, err := resolver.All()
	if err != nil {
		t.Fatalf("All() error = %v", err)
	}
	if _, ok := all["team/vendors"]; ok {
		t.Fatal("vendors must not be treated as a profile")
	}
	if _, ok := all["team/default"]; !ok {
		t.Fatalf("default profile missing: %v", all)
	}
	if !resolver.ProtectedPaths()["team/AGENTS.md"] {
		t.Fatal("protected paths should still be read from the csaw block")
	}
}

// A source's csaw.yml is written by whoever can push to the source. One
// committed as a link to a file elsewhere must not be read as profiles;
// the user's own csaw.yml in csaw's home may be a link, as dotfiles are.
func TestCatalogResolverReadsOnlyASourcesOwnProfilesFile(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	teamRoot := filepath.Join(root, "team")
	dotfiles := filepath.Join(root, "dotfiles")
	for _, dir := range []string{paths.Root, teamRoot, dotfiles} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	outside := filepath.Join(root, "outside.yml")
	if err := os.WriteFile(outside, []byte("secret-profile:\n  include:\n    - a.md\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(teamRoot, runtime.ProfilesFile)); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	catalog := []sources.CatalogSource{{Name: "team", Root: teamRoot}}

	if _, err := NewCatalogResolver(paths, catalog); err == nil || !strings.Contains(err.Error(), "csaw reads a source's own files only") {
		t.Fatalf("NewCatalogResolver() = %v, want the linked csaw.yml refused", err)
	}

	// A link that stays inside the source is the source's own file.
	if err := os.Remove(filepath.Join(teamRoot, runtime.ProfilesFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(teamRoot, "profiles.yml"), []byte("backend:\n  include:\n    - rules/go.md\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("profiles.yml", filepath.Join(teamRoot, runtime.ProfilesFile)); err != nil {
		t.Fatal(err)
	}
	// The user's own file, kept in a dotfiles folder and linked into place.
	if err := os.WriteFile(filepath.Join(dotfiles, "csaw.yml"), []byte("mine:\n  extends: team/backend\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dotfiles, "csaw.yml"), filepath.Join(paths.Root, runtime.ProfilesFile)); err != nil {
		t.Fatal(err)
	}
	resolver, err := NewCatalogResolver(paths, catalog)
	if err != nil {
		t.Fatalf("NewCatalogResolver() = %v", err)
	}
	for _, name := range []string{"team/backend", "mine"} {
		if _, err := resolver.Resolve(name); err != nil {
			t.Fatalf("Resolve(%q) = %v", name, err)
		}
	}
}

// An unknown profile is usually a source that is not registered yet or a
// mistyped name, so the error says what there is to choose from.
func TestCatalogResolverSaysWhatExistsWhenAProfileIsUnknown(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	teamRoot := filepath.Join(root, "team")
	for _, dir := range []string{paths.Root, teamRoot} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	empty, err := NewCatalogResolver(paths, nil)
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}
	if _, err := empty.Resolve("team/backend"); err == nil || !strings.Contains(err.Error(), "csaw source add") {
		t.Errorf("with no sources the error should say how to register one, got: %v", err)
	}

	if err := os.WriteFile(filepath.Join(teamRoot, runtime.ProfilesFile), []byte("backend:\n  include:\n    - rules/go.md\nfrontend:\n  extends: missing\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	resolver, err := NewCatalogResolver(paths, []sources.CatalogSource{{Name: "team", Root: teamRoot}})
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}

	cases := []struct {
		name string
		want []string
	}{
		{"team/backnd", []string{"unknown profile team/backnd", "Source team has", "team/backend"}},
		{"tem/backend", []string{"unknown profile tem/backend", "no registered source named tem", "team/backend"}},
		{"nope", []string{"unknown profile nope", "Profiles here", "team/backend"}},
	}
	for _, tc := range cases {
		_, err := resolver.Resolve(tc.name)
		if err == nil {
			t.Errorf("Resolve(%q) should fail", tc.name)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("Resolve(%q) = %v, want it to mention %q", tc.name, err, want)
			}
		}
	}

	// The short form still resolves when only one source has the name.
	if profile, err := resolver.Resolve("backend"); err != nil || profile.Name != "team/backend" {
		t.Errorf("Resolve(backend) = %v, %v", profile.Name, err)
	}
	// A profile that exists and extends one that does not is a different
	// mistake: the error names the profile that holds the line and the
	// parent it asks for, does not call the profile itself unknown, and
	// offers the source's other profiles as what the parent may have meant.
	_, err = resolver.Resolve("team/frontend")
	if err == nil || !strings.Contains(err.Error(), "profile team/frontend extends team/missing") || strings.Contains(err.Error(), "unknown profile") {
		t.Errorf("Resolve(team/frontend) = %v, want the profile and its missing parent named", err)
	}
	if err != nil && (!strings.Contains(err.Error(), "Source team has: team/backend") || strings.Contains(err.Error(), "team/backend, team/frontend")) {
		t.Errorf("Resolve(team/frontend) = %v, want the other profiles of the source offered, without the profile itself", err)
	}
}

// One profile that cannot be resolved failed every command that lists
// profiles, with an error that named neither the profile nor the source:
// "profile cycle detected", or "unknown profile team/bse" for a name nobody
// had asked for.
func TestCatalogResolverListsTheProfilesThatResolveAndSaysWhyTheOthersDoNot(t *testing.T) {
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	teamRoot := filepath.Join(t.TempDir(), "team")
	if err := os.MkdirAll(teamRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := `base:
  include: [AGENTS.md]
go:
  extends: base
  include: [rules/go.md]
web:
  extends: base
  include: [rules/web.md]
full:
  extends: [go, web]
loop-a:
  extends: loop-b
loop-b:
  extends: loop-a
typo:
  extends: bse
over-typo:
  extends: typo
`
	if err := os.WriteFile(filepath.Join(teamRoot, runtime.ProfilesFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	resolver, err := NewCatalogResolver(paths, []sources.CatalogSource{{Name: "team", Root: teamRoot}})
	if err != nil {
		t.Fatalf("NewCatalogResolver() error = %v", err)
	}

	all, err := resolver.All()
	if err != nil {
		t.Fatalf("All() error = %v", err)
	}
	for _, name := range []string{"team/base", "team/go", "team/web", "team/full"} {
		if _, ok := all[name]; !ok {
			t.Errorf("All() leaves out %s, which resolves: %v", name, SortedNames(all))
		}
	}
	// Two parents that share a parent are not a cycle.
	if got := all["team/full"].Include; len(got) != 3 {
		t.Errorf("team/full includes %v, want AGENTS.md once and both rules", got)
	}

	broken := resolver.Broken()
	want := map[string]string{
		"team/loop-a":    "profile cycle: team/loop-a extends team/loop-b extends team/loop-a",
		"team/loop-b":    "profile cycle: team/loop-b extends team/loop-a extends team/loop-b",
		"team/typo":      "profile team/typo extends team/bse, and there is no profile of that name",
		"team/over-typo": "profile team/typo extends team/bse, and there is no profile of that name",
	}
	if len(broken) != len(want) {
		t.Errorf("Broken() = %v, want %d profiles", broken, len(want))
	}
	for name, message := range want {
		if _, listed := all[name]; listed {
			t.Errorf("All() lists %s, which cannot be resolved", name)
		}
		if broken[name] == nil || !strings.Contains(broken[name].Error(), message) {
			t.Errorf("Broken()[%s] = %v, want %q", name, broken[name], message)
		}
	}
	if _, err := resolver.Resolve("team/over-typo"); err == nil || !strings.Contains(err.Error(), want["team/over-typo"]) {
		t.Errorf("Resolve(team/over-typo) = %v, want the profile that holds the mistake named", err)
	}
}
