package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// gitRepo creates a repository with one commit and returns its root.
func gitRepo(t *testing.T, dir string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("readme\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=csaw test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=csaw test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestExcludePathInOrdinaryClone(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	want := filepath.Join(project, ".git", "info", "exclude")
	if got := ExcludePath(project); got != want {
		t.Fatalf("ExcludePath() = %s, want %s", got, want)
	}
	if _, ok := MainWorktree(project); ok {
		t.Fatal("an ordinary clone has no separate main worktree")
	}
}

func TestExcludePathWithoutGitFallsBackToConventionalPath(t *testing.T) {
	project := t.TempDir()
	want := filepath.Join(project, ".git", "info", "exclude")
	if got := ExcludePath(project); got != want {
		t.Fatalf("ExcludePath() = %s, want %s", got, want)
	}
}

func TestLinkedWorktreeSharesTheMainExcludeFile(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")

	if !samePath(ExcludePath(linked), filepath.Join(project, ".git", "info", "exclude")) {
		t.Fatalf("ExcludePath(linked) = %s, want the main checkout's exclude file", ExcludePath(linked))
	}

	// Writing through the linked worktree must work (.git is a file there)
	// and git must honor the entry in that worktree.
	if _, err := AddExclusion(linked, "AGENTS.md"); err != nil {
		t.Fatalf("AddExclusion in a linked worktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(linked, "AGENTS.md"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if status := runGit(t, linked, "status", "--porcelain"); status != "" {
		t.Fatalf("git status in linked worktree = %q, want clean", status)
	}

	main, ok := MainWorktree(linked)
	if !ok || !samePath(main, project) {
		t.Fatalf("MainWorktree(linked) = %q, %v; want %s", main, ok, project)
	}
}

func TestOtherWorktreesListsSiblingsButNotSelf(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	one := filepath.Join(root, "one")
	two := filepath.Join(root, "two")
	runGit(t, project, "worktree", "add", "-q", one, "-b", "one")
	runGit(t, project, "worktree", "add", "-q", two, "-b", "two")

	resolveAll := func(paths []string) []string {
		out := make([]string, 0, len(paths))
		for _, path := range paths {
			out = append(out, resolvePath(path))
		}
		sort.Strings(out)
		return out
	}

	got := resolveAll(OtherWorktrees(one))
	want := resolveAll([]string{project, two})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OtherWorktrees(one) = %v, want %v", got, want)
	}

	got = resolveAll(OtherWorktrees(project))
	want = resolveAll([]string{one, two})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OtherWorktrees(project) = %v, want %v", got, want)
	}

	// A worktree whose directory was deleted by hand is not listed.
	if err := os.RemoveAll(two); err != nil {
		t.Fatal(err)
	}
	got = resolveAll(OtherWorktrees(project))
	want = resolveAll([]string{one})
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("OtherWorktrees(project) after removing a worktree = %v, want %v", got, want)
	}
}

func TestReleaseExclusionKeepsEntriesASiblingWorktreeStillMounts(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")

	// Both checkouts mount AGENTS.md; only the main one mounts rules/go.md.
	for _, path := range []string{"AGENTS.md", "rules/go.md", ".csaw-stash"} {
		if _, err := AddExclusion(project, path); err != nil {
			t.Fatal(err)
		}
	}
	mainState := MountState{Entries: []MountedStateEntry{
		{RelativePath: "AGENTS.md", SourceName: "reg", Mode: "copy"},
		{RelativePath: "rules/go.md", SourceName: "reg", Mode: "copy"},
	}}
	linkedState := MountState{Entries: []MountedStateEntry{
		{RelativePath: "AGENTS.md", SourceName: "reg", Mode: "copy"},
	}}
	if err := WriteMountState(project, mainState); err != nil {
		t.Fatal(err)
	}
	if err := WriteMountState(linked, linkedState); err != nil {
		t.Fatal(err)
	}

	// The main checkout unmounts everything.
	removed, err := ReleaseExclusion(project, "AGENTS.md")
	if err != nil || removed {
		t.Fatalf("ReleaseExclusion(AGENTS.md) = %v, %v; want kept for the linked worktree", removed, err)
	}
	removed, err = ReleaseExclusion(project, "rules/go.md")
	if err != nil || !removed {
		t.Fatalf("ReleaseExclusion(rules/go.md) = %v, %v; want removed", removed, err)
	}
	// The linked worktree still has its stash directory.
	removed, err = ReleaseExclusion(project, ".csaw-stash")
	if err != nil || removed {
		t.Fatalf("ReleaseExclusion(.csaw-stash) = %v, %v; want kept", removed, err)
	}

	lines, err := ReadExclude(linked)
	if err != nil {
		t.Fatal(err)
	}
	joined := "\n" + strings.Join(lines, "\n") + "\n"
	for _, want := range []string{"\nAGENTS.md\n", "\n.csaw-stash\n"} {
		if !strings.Contains(joined, want) {
			t.Errorf("exclude file lost %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "\nrules/go.md\n") {
		t.Errorf("exclude file kept rules/go.md, which nothing mounts:\n%s", joined)
	}

	// Once the linked worktree lets go too, the entry is removed.
	if err := WriteMountState(linked, MountState{}); err != nil {
		t.Fatal(err)
	}
	removed, err = ReleaseExclusion(project, "AGENTS.md")
	if err != nil || !removed {
		t.Fatalf("ReleaseExclusion(AGENTS.md) after the sibling unmounted = %v, %v; want removed", removed, err)
	}
}

func TestSubmoduleStyleGitFileResolvesItsOwnGitDir(t *testing.T) {
	// A submodule's .git file names a git directory that has no commondir,
	// so the exclude file lives inside that directory.
	root := t.TempDir()
	gitDir := filepath.Join(root, "super", ".git", "modules", "sub")
	project := filepath.Join(root, "super", "sub")
	for _, dir := range []string{gitDir, project} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, ".git"), []byte("gitdir: ../.git/modules/sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	want := filepath.Join(gitDir, "info", "exclude")
	if got := ExcludePath(project); got != want {
		t.Fatalf("ExcludePath() = %s, want %s", got, want)
	}
	if _, err := AddExclusion(project, "AGENTS.md"); err != nil {
		t.Fatalf("AddExclusion in a submodule layout: %v", err)
	}
	if _, err := os.Stat(want); err != nil {
		t.Fatalf("exclude file was not written at %s: %v", want, err)
	}
	if _, ok := MainWorktree(project); ok {
		t.Fatal("a submodule has no main worktree to inherit from")
	}
}

func TestIsGitIgnoredDoesNotCountCsawsOwnExcludeEntryInAWorktree(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")

	if _, err := AddExclusion(linked, "AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	if IsGitIgnored(linked, "AGENTS.md") {
		t.Fatal("an entry in git's exclude file is csaw's own and must not count as ignored elsewhere")
	}

	// A .gitignore rule does count.
	if err := os.WriteFile(filepath.Join(linked, ".gitignore"), []byte("build/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !IsGitIgnored(linked, "build/out.txt") {
		t.Fatal("a path matched by .gitignore should count as ignored")
	}
	file, pattern := GitIgnoreSource(linked, "build/out.txt")
	if file != ".gitignore" || pattern != "build/" {
		t.Fatalf("GitIgnoreSource() = %q, %q; want .gitignore, build/", file, pattern)
	}
}
