package workspace

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func managedEntries(t *testing.T, project string) []string {
	t.Helper()
	lines, err := ReadExclude(project)
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	for index := 0; index+1 < len(lines); index++ {
		if strings.TrimSpace(lines[index]) == "# csaw-managed" {
			entries = append(entries, strings.TrimSpace(lines[index+1]))
		}
	}
	return entries
}

// A worktree removed with files still mounted left its entries in the
// shared exclude file for good, and one of them then hid a file the user
// wrote at that path from git status in every checkout.
func TestDropUnusedExclusionsClearsWhatARemovedWorktreeLeft(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")

	exclude := excludePathOf(t, project)
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("# mine\nbuild/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// AGENTS.md is mounted in both, rules/go.md only in the linked
	// worktree; notes.md is a file of the user's hidden with csaw hide,
	// and *.log a pattern put there the same way.
	if err := os.WriteFile(filepath.Join(project, "notes.md"), []byte("scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{".csaw-stash", "AGENTS.md", "rules/go.md", "notes.md", "*.log"} {
		if _, err := AddExclusion(project, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := WriteMountState(project, MountState{Entries: []MountedStateEntry{
		{RelativePath: "AGENTS.md", SourceName: "reg", Mode: "copy"},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := WriteMountState(linked, MountState{Entries: []MountedStateEntry{
		{RelativePath: "AGENTS.md", SourceName: "reg", Mode: "copy"},
		{RelativePath: "rules/go.md", SourceName: "reg", Mode: "copy"},
	}}); err != nil {
		t.Fatal(err)
	}

	// While the linked worktree mounts it, every entry is in use.
	if dropped, err := DropUnusedExclusions(project); err != nil || len(dropped) != 0 {
		t.Fatalf("DropUnusedExclusions() with the worktree in place = %v, %v; want nothing dropped", dropped, err)
	}

	runGit(t, project, "worktree", "remove", "--force", linked)
	dropped, err := DropUnusedExclusions(project)
	if err != nil || !reflect.DeepEqual(dropped, []string{"rules/go.md"}) {
		t.Fatalf("DropUnusedExclusions() after the worktree was removed = %v, %v; want rules/go.md", dropped, err)
	}
	if got, want := managedEntries(t, project), []string{".csaw-stash", "AGENTS.md", "notes.md", "*.log"}; !reflect.DeepEqual(got, want) {
		t.Errorf("csaw-managed entries = %v, want %v", got, want)
	}
	content, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(content), "# mine\nbuild/\n") {
		t.Errorf("the user's own lines were changed:\n%s", content)
	}
	if strings.Contains(string(content), "\n\n\n") {
		t.Errorf("blank lines piled up where the entry was:\n%q", content)
	}

	// A second pass has nothing to do and leaves the file as it is.
	if again, err := DropUnusedExclusions(project); err != nil || len(again) != 0 {
		t.Errorf("a second DropUnusedExclusions() = %v, %v; want nothing", again, err)
	}
	if after, _ := os.ReadFile(exclude); string(after) != string(content) {
		t.Errorf("a pass with nothing to drop rewrote the file:\n%q\n%q", content, after)
	}
}

// A worktree whose folder is gone and that git still records may be on a
// drive that is not attached. Its mounts cannot be read, so nothing is
// dropped until git no longer records it.
func TestDropUnusedExclusionsWaitsWhileAWorktreeFolderIsMissing(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")
	if _, err := AddExclusion(project, "rules/go.md"); err != nil {
		t.Fatal(err)
	}
	if err := WriteMountState(linked, MountState{Entries: []MountedStateEntry{
		{RelativePath: "rules/go.md", SourceName: "reg", Mode: "copy"},
	}}); err != nil {
		t.Fatal(err)
	}

	if err := os.RemoveAll(linked); err != nil {
		t.Fatal(err)
	}
	if EveryWorktreePresent(project) {
		t.Fatal("EveryWorktreePresent() = true with a recorded worktree's folder gone")
	}
	if dropped, err := DropUnusedExclusions(project); err != nil || len(dropped) != 0 {
		t.Fatalf("DropUnusedExclusions() with a worktree's folder missing = %v, %v; want nothing dropped", dropped, err)
	}

	runGit(t, project, "worktree", "prune")
	if !EveryWorktreePresent(project) {
		t.Fatal("EveryWorktreePresent() = false after git worktree prune")
	}
	if dropped, err := DropUnusedExclusions(project); err != nil || !reflect.DeepEqual(dropped, []string{"rules/go.md"}) {
		t.Fatalf("DropUnusedExclusions() after git worktree prune = %v, %v; want rules/go.md", dropped, err)
	}
}

// What a checkout mounts is read from its mount state. One that cannot be
// read says nothing either way, so every entry stays.
func TestDropUnusedExclusionsKeepsEverythingWhenAMountStateCannotBeRead(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")
	if _, err := AddExclusion(project, "rules/go.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(mountStatePath(linked)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(mountStatePath(linked), []byte("{ not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dropped, err := DropUnusedExclusions(project); err != nil || len(dropped) != 0 {
		t.Fatalf("DropUnusedExclusions() beside an unreadable mount state = %v, %v; want nothing dropped", dropped, err)
	}

	// A file at the path in another checkout keeps the entry too, mounted
	// or not: the entry is what hides it there.
	if err := os.Remove(mountStatePath(linked)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(linked, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(linked, "rules", "go.md"), []byte("rule\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if dropped, err := DropUnusedExclusions(project); err != nil || len(dropped) != 0 {
		t.Fatalf("DropUnusedExclusions() with a file at the path in a worktree = %v, %v; want nothing dropped", dropped, err)
	}
}
