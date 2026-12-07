package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A source is a repository, and a repository can hold a link to anywhere.
// csaw reads a source's files, not whatever those files point at.
func TestCheckSourceFile(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "source")
	outside := filepath.Join(base, "home", "secret.txt")
	for path, content := range map[string]string{
		filepath.Join(source, "AGENTS.md"):   "instructions",
		filepath.Join(source, "rules/go.md"): "rule",
		outside:                              "a private key",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	links := map[string]string{
		"CLAUDE.md":         "AGENTS.md",                                     // inside, the author's own arrangement
		"rules/alias.md":    "go.md",                                         // inside
		"rules/keys.md":     filepath.Join("..", "..", "home", "secret.txt"), // out of the source, relative
		"rules/absolute.md": outside,                                         // out of the source, absolute
		"rules/dangling.md": "nothing-here.md",
		"shared":            "rules", // a link to a directory
	}
	for rel, target := range links {
		if err := os.Symlink(target, filepath.Join(source, filepath.FromSlash(rel))); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
	}
	// The source itself reached through a link, as a local source may be.
	linkedSource := filepath.Join(base, "linked-source")
	if err := os.Symlink(source, linkedSource); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		rel  string
		root string
		want string // "" when the file may be mounted
	}{
		{"AGENTS.md", source, ""},
		{"rules/go.md", source, ""},
		{"CLAUDE.md", source, ""},
		{"rules/alias.md", source, ""},
		{"rules/go.md", linkedSource, ""},
		{"CLAUDE.md", linkedSource, ""},
		{"rules/keys.md", source, "outside its source"},
		{"rules/absolute.md", source, "outside its source"},
		{"rules/keys.md", linkedSource, "outside its source"},
		{"rules/dangling.md", source, "not readable"},
		{"rules/missing.md", source, "not readable"},
		{"shared", source, "not a file"},
	}
	for _, tc := range cases {
		err := CheckSourceFile("team/"+tc.rel, filepath.Join(tc.root, filepath.FromSlash(tc.rel)), tc.rel)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("CheckSourceFile(%s in %s) = %v, want it accepted", tc.rel, filepath.Base(tc.root), err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("CheckSourceFile(%s in %s) = %v, want an error containing %q", tc.rel, filepath.Base(tc.root), err, tc.want)
		}
	}

	// A record that does not say where the file is inside its source: a
	// plain file is still fine, a link is not taken on trust.
	if err := CheckSourceFile("team/AGENTS.md", filepath.Join(source, "AGENTS.md"), ""); err != nil {
		t.Errorf("a plain file with no recorded source path should be accepted: %v", err)
	}
	if err := CheckSourceFile("team/CLAUDE.md", filepath.Join(source, "CLAUDE.md"), ""); err == nil {
		t.Error("a link with no recorded source path should be refused")
	}
}

func TestValidateTargetsRefusesASourceLinkThatLeavesItsSource(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	source := filepath.Join(base, "source")
	secret := filepath.Join(base, "secret.txt")
	for _, dir := range []string{project, filepath.Join(source, "rules")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(secret, []byte("a private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(source, "rules", "keys.md")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	entries := []SourceEntry{{SourceName: "team", RelativePath: ".claude/rules/keys.md", QualifiedPath: "team/rules/keys.md", FullPath: link, SourceRel: "rules/keys.md"}}
	err := ValidateTargets(project, entries)
	if err == nil || !strings.Contains(err.Error(), "outside its source") {
		t.Fatalf("ValidateTargets() = %v, want the link refused", err)
	}
}

// .csawignore is the source's own file like any other it holds.
func TestReadIgnorePatternsReadsOnlyTheSourcesOwnFile(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "source")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if patterns, err := ReadIgnorePatterns(root); err != nil || patterns != nil {
		t.Fatalf("no .csawignore: %v, %v", patterns, err)
	}
	outside := filepath.Join(base, "notes.txt")
	if err := os.WriteFile(outside, []byte("not patterns\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, ".csawignore")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if patterns, err := ReadIgnorePatterns(root); err == nil {
		t.Fatalf("a .csawignore linked out of the source was read: %v", patterns)
	}
}
