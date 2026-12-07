package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func TestInsideRel(t *testing.T) {
	inside := []string{"", "AGENTS.md", ".claude/rules/go.md", "a/b/c", "notes..md", "..hidden", "a/..b/c"}
	outside := []string{"..", "../x", "a/../../x", `a\..\..\x`, `..\x`, "/etc/passwd", `\\server\share\x`, `C:\Users\x`, "C:/Users/x", "a/b/.."}
	for _, path := range inside {
		if !InsideRel(path) {
			t.Errorf("InsideRel(%q) = false, want true", path)
		}
	}
	for _, path := range outside {
		if InsideRel(path) {
			t.Errorf("InsideRel(%q) = true, want false", path)
		}
	}
}

func TestProjectPathKeepsPathsInsideTheProject(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".claude", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"AGENTS.md", ".claude/rules/go.md", "not/yet/there/file.md"} {
		got, err := ProjectPath(project, rel)
		if err != nil {
			t.Fatalf("ProjectPath(%q) error = %v", rel, err)
		}
		if want := filepath.Join(project, filepath.FromSlash(rel)); got != want {
			t.Fatalf("ProjectPath(%q) = %q, want %q", rel, got, want)
		}
	}
	for _, rel := range []string{"", "../outside.txt", ".claude/../../outside.txt", "/etc/hosts", `C:\outside.txt`} {
		if _, err := ProjectPath(project, rel); err == nil {
			t.Errorf("ProjectPath(%q) = nil error, want it refused", rel)
		}
	}
}

// A project can be committed with a directory that is really a link to
// somewhere else (.claude pointing at a folder in the user's home). csaw
// must not place, rewrite, or remove files through it.
func TestProjectPathRefusesADirectoryThatLinksOutOfTheProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	outside := filepath.Join(root, "outside")
	inside := filepath.Join(project, "shared")
	for _, dir := range []string{project, outside, inside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(project, ".claude")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := os.Symlink(inside, filepath.Join(project, ".agents")); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{".claude/settings.local.json", ".claude/rules/go.md"} {
		_, err := ProjectPath(project, rel)
		if err == nil || !strings.Contains(err.Error(), "outside the project") {
			t.Errorf("ProjectPath(%q) = %v, want it refused as leading outside the project", rel, err)
		}
	}
	// A link that stays inside the project is the user's own arrangement.
	if _, err := ProjectPath(project, ".agents/skills/demo/SKILL.md"); err != nil {
		t.Errorf("a directory link that stays inside the project should be allowed: %v", err)
	}
	// What sits at the path itself is not followed: csaw replaces or
	// removes the link, never what it points at.
	if err := os.Symlink(filepath.Join(outside, "x"), filepath.Join(project, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectPath(project, "CLAUDE.md"); err != nil {
		t.Errorf("a link at the path itself is not a reason to refuse: %v", err)
	}
}

// The mount state and the stash manifest sit in the project, so they can
// arrive with a checkout or an archive. csaw deletes, rewrites, and
// restores the paths they list.
func TestStateFilesListingPathsOutsideTheProjectAreRefused(t *testing.T) {
	project := t.TempDir()
	stash := StashDir(project)
	if err := os.MkdirAll(stash, 0o755); err != nil {
		t.Fatal(err)
	}

	state := MountState{Entries: []MountedStateEntry{{RelativePath: "../other/victim.txt", SourceName: "team", Mode: "copy", ContentSHA256: "h"}}}
	content, _ := json.Marshal(state)
	if err := os.WriteFile(filepath.Join(stash, mountStateFileName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMountState(project); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("ReadMountState() = %v, want a refusal naming the path", err)
	}

	manifest := Manifest{"../other/victim.txt": ManifestEntry{}}
	content, _ = json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(stash, runtime.ManifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (FileStateStore{}).ReadManifest(project); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("ReadManifest() = %v, want a refusal naming the path", err)
	}
}

func TestStashAndRestoreRefuseToLeaveTheProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	other := filepath.Join(root, "other")
	for _, dir := range []string{project, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	victim := filepath.Join(other, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := FileStateStore{}

	if err := StashFile(store, project, "../other/victim.txt", ""); err == nil {
		t.Error("StashFile() accepted a path outside the project")
	}
	if _, err := StashModified(project, "../other/victim.txt"); err == nil {
		t.Error("StashModified() accepted a path outside the project")
	}
	if _, err := RestoreFile(store, project, "../other/victim.txt"); err == nil {
		t.Error("RestoreFile() accepted a path outside the project")
	}
	if got, err := os.ReadFile(victim); err != nil || string(got) != "keep me" {
		t.Fatalf("the file outside the project was touched: %q, %v", got, err)
	}

	// A stash directory that is itself a link out of the project.
	if err := os.Symlink(other, filepath.Join(project, runtime.StashDirName)); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StashFile(store, project, "AGENTS.md", ""); err == nil {
		t.Error("StashFile() wrote through a stash directory that links out of the project")
	}
	if err := WriteMountState(project, MountState{Entries: []MountedStateEntry{{RelativePath: "AGENTS.md"}}}); err == nil {
		t.Error("WriteMountState() wrote through a stash directory that links out of the project")
	}
	if entries, _ := os.ReadDir(other); len(entries) != 1 {
		t.Fatalf("something was written outside the project: %d entries in the other directory, want only victim.txt", len(entries))
	}
}
