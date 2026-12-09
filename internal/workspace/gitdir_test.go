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

// excludePathOf is ExcludePath for a checkout whose git directory csaw
// should accept.
func excludePathOf(t *testing.T, project string) string {
	t.Helper()
	path, err := ExcludePath(project)
	if err != nil {
		t.Fatalf("ExcludePath(%s): %v", project, err)
	}
	return path
}

func TestExcludePathInOrdinaryClone(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	want := filepath.Join(project, ".git", "info", "exclude")
	if got := excludePathOf(t, project); got != want {
		t.Fatalf("ExcludePath() = %s, want %s", got, want)
	}
	if _, ok := MainWorktree(project); ok {
		t.Fatal("an ordinary clone has no separate main worktree")
	}
}

func TestExcludePathWithoutGitFallsBackToConventionalPath(t *testing.T) {
	project := t.TempDir()
	want := filepath.Join(project, ".git", "info", "exclude")
	if got := excludePathOf(t, project); got != want {
		t.Fatalf("ExcludePath() = %s, want %s", got, want)
	}
}

func TestLinkedWorktreeSharesTheMainExcludeFile(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")

	if got := excludePathOf(t, linked); !samePath(got, filepath.Join(project, ".git", "info", "exclude")) {
		t.Fatalf("ExcludePath(linked) = %s, want the main checkout's exclude file", got)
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
	for _, want := range []string{"\n/AGENTS.md\n", "\n/.csaw-stash\n"} {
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
	// so the exclude file lives inside that directory. That directory
	// names the submodule back in core.worktree, as git writes it.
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
	writeGitDir(t, gitDir, "[core]\n\tbare = false\n\tworktree = ../../../sub\n")

	want := filepath.Join(gitDir, "info", "exclude")
	if got := excludePathOf(t, project); got != want {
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

// writeGitDir makes dir look like a git directory: a HEAD and a config.
func writeGitDir(t *testing.T, dir string, config string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"HEAD": "ref: refs/heads/main\n", "config": config} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// projectWithGitFile makes a directory whose .git is a file naming gitDir,
// the way an unpacked archive can carry one.
func projectWithGitFile(t *testing.T, project string, gitDir string) string {
	t.Helper()
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".git"), []byte("gitdir: "+filepath.ToSlash(gitDir)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return project
}

// A .git file is part of the project, so it can arrive in an archive naming
// any directory on the machine. csaw writes git's exclude file only in a
// git directory that is this checkout's own.
func TestExcludePathRefusesAGitDirectoryThatIsNotThisCheckouts(t *testing.T) {
	root := t.TempDir()

	plainDir := filepath.Join(root, "not-git")
	if err := os.MkdirAll(filepath.Join(plainDir, "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	someonesRepo := gitRepo(t, filepath.Join(root, "theirs"))
	bare := filepath.Join(root, "bare.git")
	writeGitDir(t, bare, "[core]\n\tbare = true\n")
	otherSubmodule := filepath.Join(root, "super", ".git", "modules", "lib")
	writeGitDir(t, otherSubmodule, "[core]\n\tworktree = ../../../lib\n")
	runGit(t, someonesRepo, "worktree", "add", "-q", filepath.Join(root, "their-worktree"), "-b", "feature")
	otherWorktree := filepath.Join(someonesRepo, ".git", "worktrees", "their-worktree")

	cases := []struct {
		name   string
		gitDir string
		want   string
	}{
		{"a directory that is not a git directory", plainDir, "not a git directory"},
		{"another checkout's .git", filepath.Join(someonesRepo, ".git"), "it is the git directory of"},
		{"a bare repository", bare, "bare repository"},
		{"a submodule's git directory", otherSubmodule, "core.worktree"},
		{"another worktree's git directory", otherWorktree, "does not name this checkout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := projectWithGitFile(t, filepath.Join(t.TempDir(), "unpacked"), tc.gitDir)
			_, err := ExcludePath(project)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExcludePath = %v, want a refusal saying %q", err, tc.want)
			}
			if _, err := AddExclusion(project, "AGENTS.md"); err == nil {
				t.Fatal("AddExclusion wrote to a git directory that is not this checkout's")
			}
			if _, ok := MainWorktree(project); ok {
				t.Fatal("MainWorktree trusted a git directory that is not this checkout's")
			}
			if others := OtherWorktrees(project); len(others) != 0 {
				t.Fatalf("OtherWorktrees trusted a git directory that is not this checkout's: %v", others)
			}
		})
	}

	if content, err := os.ReadFile(filepath.Join(someonesRepo, ".git", "info", "exclude")); err == nil && strings.Contains(string(content), "AGENTS.md") {
		t.Fatalf("another checkout's exclude file was written:\n%s", content)
	}
	if _, err := os.Stat(filepath.Join(plainDir, "info", "exclude")); err == nil {
		t.Fatal("an exclude file was created in a directory that is not a git directory")
	}
}

// A project cannot forge a worktree either: a git directory inside the
// project that claims to share someone else's is not inside theirs.
func TestExcludePathRefusesAForgedCommonDirectory(t *testing.T) {
	root := t.TempDir()
	someonesRepo := gitRepo(t, filepath.Join(root, "theirs"))
	project := filepath.Join(root, "unpacked")
	forged := filepath.Join(project, "meta")
	writeGitDir(t, forged, "[core]\n\tbare = false\n")
	projectWithGitFile(t, project, forged)
	for name, content := range map[string]string{
		"commondir": filepath.ToSlash(filepath.Join(someonesRepo, ".git")) + "\n",
		"gitdir":    filepath.ToSlash(filepath.Join(project, ".git")) + "\n",
	} {
		if err := os.WriteFile(filepath.Join(forged, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := ExcludePath(project); err == nil || !strings.Contains(err.Error(), "without being inside it") {
		t.Fatalf("ExcludePath = %v, want a refusal of the forged shared directory", err)
	}
}

// git init --separate-git-dir leaves nothing in the git directory that
// names the checkout, so csaw accepts one that could be its own.
func TestExcludePathAcceptsASeparateGitDirectory(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	project := filepath.Join(root, "work")
	gitDir := filepath.Join(root, "work.git")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, project, "init", "-q", "--separate-git-dir", gitDir)

	if got := excludePathOf(t, project); !samePath(filepath.Dir(filepath.Dir(got)), gitDir) {
		t.Fatalf("ExcludePath() = %s, want it inside %s", got, gitDir)
	}
	if _, err := AddExclusion(project, "AGENTS.md"); err != nil {
		t.Fatalf("AddExclusion with a separate git directory: %v", err)
	}
}

// A real submodule, made by git, keeps working.
func TestExcludePathAcceptsARealSubmodule(t *testing.T) {
	root := t.TempDir()
	library := gitRepo(t, filepath.Join(root, "library"))
	super := gitRepo(t, filepath.Join(root, "super"))
	runGit(t, super, "-c", "protocol.file.allow=always", "submodule", "add", "-q", library, "libs/library")
	submodule := filepath.Join(super, "libs", "library")

	got := excludePathOf(t, submodule)
	if !samePath(got, filepath.Join(super, ".git", "modules", "libs", "library", "info", "exclude")) {
		t.Fatalf("ExcludePath() = %s, want the submodule's own git directory", got)
	}
}

// A link inside the git directory does not carry the write elsewhere.
func TestExcludePathRefusesAnInfoDirectoryLinkedElsewhere(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	elsewhere := filepath.Join(root, "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	info := filepath.Join(project, ".git", "info")
	if err := os.RemoveAll(info); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, info); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	if _, err := AddExclusion(project, "AGENTS.md"); err == nil || !strings.Contains(err.Error(), "outside the project and its git directory") {
		t.Fatalf("AddExclusion = %v, want a refusal", err)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "exclude")); err == nil {
		t.Fatal("the exclude file was written through the link")
	}
}

func TestReadCoreConfig(t *testing.T) {
	cases := []struct {
		name     string
		config   string
		worktree string
		bare     bool
	}{
		{"as git writes a submodule", "[core]\n\tbare = false\n\tworktree = ../../../libs/sub\n[remote \"origin\"]\n\turl = x\n", "../../../libs/sub", false},
		{"bare", "[core]\n\tbare = true\n", "", true},
		{"a key with no value is true", "[core]\n\tbare\n", "", true},
		{"quoted, with a comment", "[CORE]\n  WorkTree = \"C:/work tree/app\" ; where it is\n", "C:/work tree/app", false},
		{"escaped backslashes", "[core]\n\tworktree = C:\\\\work\\\\app\n", `C:\work\app`, false},
		{"on the section line", "[core] bare = yes\n", "", true},
		{"another section's worktree is not core's", "[other]\n\tworktree = /x\n[core]\n\tbare = false\n", "", false},
		{"a subsection is not core", "[core \"x\"]\n\tworktree = /x\n", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config")
			if err := os.WriteFile(path, []byte(tc.config), 0o644); err != nil {
				t.Fatal(err)
			}
			worktree, bare := readCoreConfig(path)
			if worktree != tc.worktree || bare != tc.bare {
				t.Fatalf("readCoreConfig = (%q, %v), want (%q, %v)", worktree, bare, tc.worktree, tc.bare)
			}
		})
	}
	if worktree, bare := readCoreConfig(filepath.Join(t.TempDir(), "missing")); worktree != "" || bare {
		t.Fatal("a missing config has no worktree and is not bare")
	}
}
