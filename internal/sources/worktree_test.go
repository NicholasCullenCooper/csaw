package sources

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

// realGit runs git in dir with a fixed identity, failing the test on error.
func realGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=csaw test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=csaw test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// remoteFixture builds a bare remote with one commit on main and returns a
// manager whose "team" source is cloned from it, plus the working copy used
// to push more commits.
func remoteFixture(t *testing.T) (Manager, Source, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	realGit(t, work, "init", "-q")
	realGit(t, work, "checkout", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, work, "add", "-A")
	realGit(t, work, "commit", "-q", "-m", "seed")
	bare := filepath.Join(root, "team.git")
	realGit(t, root, "clone", "-q", "--bare", work, bare)
	realGit(t, work, "remote", "add", "origin", bare)

	manager := Manager{Paths: runtime.BuildPaths(filepath.Join(root, ".csaw")), Git: git.ExecGit{}}
	source := Source{Name: "team", Kind: KindRemote, URL: "file://" + filepath.ToSlash(bare)}
	if err := manager.Add(source); err != nil {
		t.Fatal(err)
	}
	if err := manager.Pull(context.Background(), "team", false); err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	return manager, source, work
}

func TestPinWorktreeDoesNotMakeTheCheckoutLookDirty(t *testing.T) {
	manager, source, work := remoteFixture(t)
	ctx := context.Background()
	project := t.TempDir()
	checkout := source.CheckoutPath(manager.Paths)

	if _, err := manager.WorktreeCheckout(ctx, source, "main", project); err != nil {
		t.Fatalf("WorktreeCheckout() error = %v", err)
	}

	if status := realGit(t, checkout, "status", "--porcelain"); status != "" {
		t.Fatalf("a pin worktree must not show as a change in the checkout, got:\n%s", status)
	}
	dirty, err := manager.DirtyFiles(ctx, "team")
	if err != nil || len(dirty) != 0 {
		t.Fatalf("DirtyFiles() = %v, %v; want none", dirty, err)
	}

	// The checkout can still be updated while a project pins it.
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, work, "commit", "-q", "-am", "v2")
	realGit(t, work, "push", "-q", "origin", "main")
	if err := manager.Pull(ctx, "team", false); err != nil {
		t.Fatalf("Pull() with a pin worktree present: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(checkout, "AGENTS.md")); string(got) != "v2" {
		t.Fatalf("checkout AGENTS.md = %q after pull, want v2", got)
	}

	// And push has nothing to commit: the worktree is not content.
	if err := manager.Push(ctx, "team", ""); err != ErrNothingToPush {
		t.Fatalf("Push() error = %v, want ErrNothingToPush", err)
	}
}

func TestPullRepairsACheckoutPinnedByAnEarlierVersion(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)

	// An earlier csaw created the worktree without hiding it.
	worktree := manager.WorktreePath(source, t.TempDir())
	realGit(t, checkout, "worktree", "add", "-q", "--detach", worktree, "HEAD")
	if status := realGit(t, checkout, "status", "--porcelain"); status == "" {
		t.Skip("this git does not report nested worktrees as untracked")
	}

	if err := manager.Pull(ctx, "team", false); err != nil {
		t.Fatalf("Pull() should not be blocked by csaw's own worktrees: %v", err)
	}
}

func TestIgnoreWorktreesDirIsIdempotent(t *testing.T) {
	checkout := t.TempDir()
	exclude := filepath.Join(checkout, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(exclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exclude, []byte("# git's own comment\n*.swp"), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := ignoreWorktreesDir(checkout); err != nil {
			t.Fatalf("ignoreWorktreesDir() error = %v", err)
		}
	}
	got, _ := os.ReadFile(exclude)
	if want := "# git's own comment\n*.swp\n/.worktrees/\n"; string(got) != want {
		t.Fatalf("exclude = %q, want %q", got, want)
	}
}

// commitAndPush changes AGENTS.md in the working copy, pushes, and returns
// the new commit.
func commitAndPush(t *testing.T, work string, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, work, "commit", "-q", "-am", content)
	realGit(t, work, "push", "-q", "origin", "main")
	return realGit(t, work, "rev-parse", "HEAD")
}

func TestEnsureCommitFetchesACommitTheCheckoutLacks(t *testing.T) {
	manager, source, work := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)
	newer := commitAndPush(t, work, "v2")

	if err := manager.EnsureCommit(ctx, checkout, newer); err != nil {
		t.Fatalf("EnsureCommit() error = %v", err)
	}
	if got := realGit(t, checkout, "cat-file", "-t", newer); got != "commit" {
		t.Fatalf("commit %s should be in the checkout after EnsureCommit", newer)
	}
	// Fetching does not move the checkout.
	if got, _ := os.ReadFile(filepath.Join(checkout, "AGENTS.md")); string(got) != "v1" {
		t.Fatalf("EnsureCommit moved the checkout: AGENTS.md = %q", got)
	}

	// The remote answers and does not have the commit: say that, rather
	// than passing on git's "not our ref".
	err := manager.EnsureCommit(ctx, checkout, "0123456789012345678901234567890123456789")
	var unavailable *CommitUnavailable
	if !errors.As(err, &unavailable) || unavailable.FetchErr != nil {
		t.Fatalf("EnsureCommit(unknown) error = %v, want CommitUnavailable with the remote reachable", err)
	}
	if message := err.Error(); !strings.Contains(message, "0123456789012345678901234567890123456789") || !strings.Contains(message, "never pushed") {
		t.Fatalf("EnsureCommit(unknown) error = %q, want one naming the commit and the likely cause", message)
	}
}

func TestEnsureCommitSaysWhenTheRemoteCannotBeReached(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)
	realGit(t, checkout, "remote", "set-url", "origin", "file://"+filepath.ToSlash(filepath.Join(t.TempDir(), "gone.git")))

	err := manager.EnsureCommit(ctx, checkout, "0123456789012345678901234567890123456789")
	var unavailable *CommitUnavailable
	if !errors.As(err, &unavailable) || unavailable.FetchErr == nil {
		t.Fatalf("EnsureCommit() error = %v, want CommitUnavailable carrying the fetch failure", err)
	}
	if !strings.Contains(err.Error(), "fetching from the remote failed") {
		t.Fatalf("EnsureCommit() error = %q, want it to say fetching failed", err)
	}
}

func TestFastForwardToOnlyMovesACleanCheckoutThatIsBehind(t *testing.T) {
	manager, source, work := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)
	first := manager.Head(ctx, checkout)
	second := commitAndPush(t, work, "v2")
	third := commitAndPush(t, work, "v3")
	if err := manager.EnsureCommit(ctx, checkout, third); err != nil {
		t.Fatal(err)
	}

	// Local changes block the move.
	if err := os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("local edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if manager.FastForwardTo(ctx, checkout, second) {
		t.Fatal("FastForwardTo() moved a checkout with local changes")
	}
	realGit(t, checkout, "checkout", "-q", "--", "AGENTS.md")

	// Behind: moves to exactly the commit asked for, not to the tip.
	if !manager.FastForwardTo(ctx, checkout, second) {
		t.Fatal("FastForwardTo() should move a clean checkout that is behind")
	}
	if got := manager.Head(ctx, checkout); got != second {
		t.Fatalf("HEAD = %s, want %s", got, second)
	}

	// Ahead: never moves backwards.
	if manager.FastForwardTo(ctx, checkout, first) {
		t.Fatal("FastForwardTo() must not move a checkout backwards")
	}
	if got := manager.Head(ctx, checkout); got != second {
		t.Fatalf("HEAD = %s after a refused move, want %s", got, second)
	}

	// Already there counts as success.
	if !manager.FastForwardTo(ctx, checkout, second) {
		t.Fatal("FastForwardTo() to the current commit should report true")
	}
}

func TestWorktreeAtChecksOutAnExactCommit(t *testing.T) {
	manager, source, work := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)
	first := manager.Head(ctx, checkout)
	second := commitAndPush(t, work, "v2")
	if err := manager.EnsureCommit(ctx, checkout, second); err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()

	worktree, err := manager.WorktreeAt(ctx, source, first, project)
	if err != nil {
		t.Fatalf("WorktreeAt() error = %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(worktree, "AGENTS.md")); string(got) != "v1" {
		t.Fatalf("worktree AGENTS.md = %q, want v1", got)
	}
	// The same project's worktree is moved, not duplicated.
	again, err := manager.WorktreeAt(ctx, source, second, project)
	if err != nil || again != worktree {
		t.Fatalf("WorktreeAt() = %q, %v; want the same worktree %q", again, err, worktree)
	}
	if got, _ := os.ReadFile(filepath.Join(worktree, "AGENTS.md")); string(got) != "v2" {
		t.Fatalf("worktree AGENTS.md = %q, want v2", got)
	}
	if status := realGit(t, checkout, "status", "--porcelain"); status != "" {
		t.Fatalf("the worktree must not show as a change in the checkout:\n%s", status)
	}

	// A worktree directory deleted by hand does not block recreating it.
	if err := os.RemoveAll(worktree); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.WorktreeAt(ctx, source, first, project); err != nil {
		t.Fatalf("WorktreeAt() after the directory was deleted: %v", err)
	}
}

func TestCommitPublished(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)

	if !manager.CommitPublished(ctx, checkout, manager.Head(ctx, checkout)) {
		t.Fatal("a commit cloned from the remote is published")
	}
	if err := os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("local"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, checkout, "commit", "-q", "-am", "local only")
	if manager.CommitPublished(ctx, checkout, manager.Head(ctx, checkout)) {
		t.Fatal("a commit that was never pushed is not published")
	}
}

func TestRemoteURL(t *testing.T) {
	manager, source, work := remoteFixture(t)
	ctx := context.Background()

	if got := manager.RemoteURL(ctx, source); got != source.URL {
		t.Fatalf("RemoteURL(remote) = %q, want %q", got, source.URL)
	}
	// A local working copy of a shared repository is fetchable from its origin.
	local := Source{Name: "mine", Kind: KindLocal, Path: work}
	if got := manager.RemoteURL(ctx, local); !strings.HasSuffix(filepath.ToSlash(got), "/team.git") {
		t.Fatalf("RemoteURL(local clone) = %q, want its origin", got)
	}
	// A plain directory is not.
	if got := manager.RemoteURL(ctx, Source{Name: "notes", Kind: KindLocal, Path: t.TempDir()}); got != "" {
		t.Fatalf("RemoteURL(plain directory) = %q, want empty", got)
	}
}

// A machine set up the way Git for Windows sets itself up converts line
// endings on checkout. A source cloned there must still hold the same bytes
// as everywhere else, or no lock written elsewhere would match.
func TestClonedSourceKeepsLineEndingsWhateverTheMachineDefaults(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[core]\n\tautocrlf = true\n\teol = crlf\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	root := t.TempDir()
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	const content = "line one\nline two\n"
	realGit(t, work, "init", "-q")
	realGit(t, work, "checkout", "-q", "-b", "main")
	// Stored with LF in the repository, as a source written on macOS or
	// Linux would be.
	realGit(t, work, "config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, work, "add", "-A")
	realGit(t, work, "commit", "-q", "-m", "seed")
	bare := filepath.Join(root, "team.git")
	realGit(t, root, "clone", "-q", "--bare", work, bare)

	manager := Manager{Paths: runtime.BuildPaths(filepath.Join(root, ".csaw")), Git: git.ExecGit{}}
	source := Source{Name: "team", Kind: KindRemote, URL: "file://" + filepath.ToSlash(bare)}
	if err := manager.Add(source); err != nil {
		t.Fatal(err)
	}
	if err := manager.Pull(context.Background(), "team", false); err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	checkout := source.CheckoutPath(manager.Paths)
	got, err := os.ReadFile(filepath.Join(checkout, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("cloned file = %q, want the repository's bytes %q", got, content)
	}

	// A checkout of an exact commit beside it, as csaw sync and csaw pin
	// make, follows the same rule.
	head := manager.Head(context.Background(), checkout)
	worktree, err := manager.WorktreeAt(context.Background(), source, head, filepath.Join(root, "project"))
	if err != nil {
		t.Fatalf("WorktreeAt() error = %v", err)
	}
	got, err = os.ReadFile(filepath.Join(worktree, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != content {
		t.Fatalf("worktree file = %q, want the repository's bytes %q", got, content)
	}
}

// A checkout this machine keeps on a tag, or on a branch other than the
// one a commit is on, is shared by every project that uses the source.
// Moving it to that commit would leave it somewhere `git pull` never
// could, and change what those projects read.
func TestFastForwardToLeavesACheckoutThatFollowsAnotherRefAlone(t *testing.T) {
	manager, source, work := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)
	first := manager.Head(ctx, checkout)

	realGit(t, work, "tag", "v1.0")
	realGit(t, work, "push", "-q", "origin", "v1.0")
	realGit(t, work, "branch", "stable")
	realGit(t, work, "push", "-q", "origin", "stable")
	second := commitAndPush(t, work, "v2")
	if err := manager.EnsureCommit(ctx, checkout, second); err != nil {
		t.Fatal(err)
	}

	// Detached at a tag.
	realGit(t, checkout, "checkout", "-q", "v1.0")
	if manager.FastForwardTo(ctx, checkout, second) {
		t.Fatal("FastForwardTo() moved a checkout that sits on a tag")
	}
	if got := manager.Head(ctx, checkout); got != first {
		t.Fatalf("HEAD = %s after a refused move, want the tag's commit %s", got, first)
	}

	// On a branch whose upstream does not have the commit.
	realGit(t, checkout, "checkout", "-q", "stable")
	if manager.FastForwardTo(ctx, checkout, second) {
		t.Fatal("FastForwardTo() moved branch stable to a commit that is only on main")
	}
	if got := realGit(t, checkout, "rev-parse", "stable"); got != first {
		t.Fatalf("stable = %s, want it left at %s", got, first)
	}
	if got := realGit(t, checkout, "rev-list", "--count", "origin/stable..stable"); got != "0" {
		t.Fatalf("stable is %s commit(s) ahead of origin/stable, want 0", got)
	}

	// Back on main, behind, the move is the one a pull would make.
	realGit(t, checkout, "checkout", "-q", "main")
	if !manager.FastForwardTo(ctx, checkout, second) {
		t.Fatal("FastForwardTo() should move main forward to a commit on origin/main")
	}

	// Nothing that is not a commit id reaches git.
	if manager.FastForwardTo(ctx, checkout, "--upload-pack=x") {
		t.Fatal("FastForwardTo() accepted something that is not a commit id")
	}
	if err := manager.EnsureCommit(ctx, checkout, "--upload-pack=x"); err == nil {
		t.Fatal("EnsureCommit() accepted something that is not a commit id")
	}
	if _, err := manager.WorktreeAt(ctx, source, "main", t.TempDir()); err == nil {
		t.Fatal("WorktreeAt() accepted a ref where it needs a commit id")
	}
	if _, err := manager.WorktreeCheckout(ctx, source, "--detach", t.TempDir()); err == nil {
		t.Fatal("WorktreeCheckout() accepted a ref git would read as an option")
	}
}

// A source that is a folder inside a larger repository (dotfiles/ai, say)
// has no remote of its own. The larger repository's origin would send a
// teammate to the wrong place.
func TestRemoteURLIsEmptyForAFolderInsideALargerRepository(t *testing.T) {
	manager, _, work := remoteFixture(t)
	ctx := context.Background()
	nested := filepath.Join(work, "ai")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	if !manager.IsRepoRoot(ctx, work) {
		t.Fatal("IsRepoRoot(top of a repository) = false")
	}
	if manager.IsRepoRoot(ctx, nested) {
		t.Fatal("IsRepoRoot(folder inside a repository) = true")
	}
	if manager.IsRepoRoot(ctx, t.TempDir()) {
		t.Fatal("IsRepoRoot(plain directory) = true")
	}
	if got := manager.RemoteURL(ctx, Source{Name: "ai", Kind: KindLocal, Path: nested}); got != "" {
		t.Fatalf("RemoteURL(folder inside a repository) = %q, want empty", got)
	}
}

func TestHasLocalChanges(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)

	if manager.HasLocalChanges(ctx, checkout) {
		t.Fatal("a fresh clone has no local changes")
	}
	// A pin worktree inside the checkout is csaw's own and does not count.
	if _, err := manager.WorktreeCheckout(ctx, source, "main", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if manager.HasLocalChanges(ctx, checkout) {
		t.Fatal("a pin worktree should not count as a local change")
	}
	if err := os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("edited here"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !manager.HasLocalChanges(ctx, checkout) {
		t.Fatal("an edited file is a local change")
	}
}

// A working copy checked out by a git that converts line endings holds
// different bytes than the commit does elsewhere. csaw cannot stop that in
// a directory it did not clone, so it has to be able to see it.
func TestConvertedLineEndingsFindsFilesGitCheckedOutWithCRLF(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[core]\n\tautocrlf = false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	work := t.TempDir()
	realGit(t, work, "init", "-q")
	files := map[string]string{
		"AGENTS.md":      "one\ntwo\n",
		"rules/go.md":    "one\ntwo\n",
		"notes/keep.txt": "one\ntwo\n",
		".gitattributes": "*.txt text eol=crlf\n",
	}
	for rel, content := range files {
		path := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	realGit(t, work, "add", "-A")
	realGit(t, work, "commit", "-q", "-m", "seed")

	manager := Manager{Git: git.ExecGit{}}
	ctx := context.Background()
	all := []string{"AGENTS.md", "rules/go.md", "notes/keep.txt"}
	if got := manager.ConvertedLineEndings(ctx, work, []string{"AGENTS.md", "rules/go.md"}); len(got) != 0 {
		t.Fatalf("with conversion off, ConvertedLineEndings() = %v, want none", got)
	}

	// Check the files out again the way Git for Windows would.
	realGit(t, work, "config", "core.autocrlf", "true")
	for _, rel := range all {
		if err := os.Remove(filepath.Join(work, filepath.FromSlash(rel))); err != nil {
			t.Fatal(err)
		}
	}
	realGit(t, work, "checkout", "-q", "--", ".")
	if content, _ := os.ReadFile(filepath.Join(work, "AGENTS.md")); string(content) != "one\r\ntwo\r\n" {
		t.Fatalf("fixture: AGENTS.md = %q, want CRLF line endings", content)
	}

	got := manager.ConvertedLineEndings(ctx, work, all)
	want := []string{"AGENTS.md", "rules/go.md"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ConvertedLineEndings() = %v, want %v (keep.txt is CRLF because .gitattributes says so, on every machine)", got, want)
	}
	// Only the files asked about are reported.
	if got := manager.ConvertedLineEndings(ctx, work, []string{"rules/go.md"}); strings.Join(got, ",") != "rules/go.md" {
		t.Fatalf("ConvertedLineEndings(one file) = %v", got)
	}
}

// A pin's worktree folder deleted by hand stopped csaw use and csaw pin
// with git's "missing but already registered worktree": git keeps the
// worktree on its list until it is pruned.
func TestWorktreeCheckoutAfterItsFolderWasDeleted(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	ctx := context.Background()
	project := t.TempDir()

	worktree, err := manager.WorktreeCheckout(ctx, source, "main", project)
	if err != nil {
		t.Fatalf("WorktreeCheckout() error = %v", err)
	}
	if err := os.RemoveAll(worktree); err != nil {
		t.Fatal(err)
	}
	again, err := manager.WorktreeCheckout(ctx, source, "main", project)
	if err != nil {
		t.Fatalf("WorktreeCheckout() after the folder was deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(again, "AGENTS.md")); err != nil {
		t.Fatalf("the worktree should be there again: %v", err)
	}
}
