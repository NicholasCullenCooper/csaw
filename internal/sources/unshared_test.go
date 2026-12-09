package sources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnsharedWorkOfACheckoutThatIsNotThere(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	if err := os.RemoveAll(source.CheckoutPath(manager.Paths)); err != nil {
		t.Fatal(err)
	}
	found, err := manager.UnsharedWork(context.Background(), source)
	if err != nil || found.Any() {
		t.Fatalf("UnsharedWork() = %+v, %v; a checkout that is not there holds nothing", found, err)
	}
}

func TestUnsharedWorkOfAFreshCheckoutIsNone(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	found, err := manager.UnsharedWork(context.Background(), source)
	if err != nil || found.Any() {
		t.Fatalf("UnsharedWork() = %+v, %v; a checkout as cloned holds nothing of its own", found, err)
	}
}

// Each kind of work that removing the checkout would destroy is counted,
// with the folder it is in.
func TestUnsharedWorkCountsEditsCommitsStashesAndPins(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)
	write := func(dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A project pins the source, and a file is edited in the pin's worktree.
	project := t.TempDir()
	worktree, err := manager.WorktreeCheckout(ctx, source, "main", project)
	if err != nil {
		t.Fatalf("WorktreeCheckout() error = %v", err)
	}
	write(worktree, "AGENTS.md", "edited in the pin")

	// A commit on the checked-out branch, one on a branch of its own, a
	// stash, and a new file not committed.
	write(checkout, "AGENTS.md", "committed here")
	realGit(t, checkout, "commit", "-q", "-am", "only here")
	realGit(t, checkout, "checkout", "-q", "-b", "side")
	write(checkout, "side.md", "side")
	realGit(t, checkout, "add", "-A")
	realGit(t, checkout, "commit", "-q", "-m", "on a branch")
	realGit(t, checkout, "checkout", "-q", "main")
	write(checkout, "AGENTS.md", "set aside")
	realGit(t, checkout, "stash", "-q")
	write(checkout, "new.md", "not committed")

	found, err := manager.UnsharedWork(ctx, source)
	if err != nil {
		t.Fatalf("UnsharedWork() error = %v", err)
	}
	if found.Unpushed != 2 || found.Uncommitted != 2 || found.Stashed != 1 {
		t.Errorf("UnsharedWork() = %+v, want 2 commits, 2 files (one in the checkout, one in the pin), 1 stash", found)
	}
	if len(found.Places) != 2 || found.Places[0] != checkout || found.Places[1] != worktree {
		t.Errorf("Places = %v, want the checkout and the pin's worktree", found.Places)
	}
	if got, want := found.String(), "2 commit(s) not pushed, 2 file(s) not committed, 1 stash(es)"; got != want {
		t.Errorf("String() = %q, want %q", got, want)
	}
	if got := manager.PinWorktrees(source); got != 1 {
		t.Errorf("PinWorktrees() = %d, want 1", got)
	}
}

// A repository with no commit has no HEAD to ask about, and what is in it
// is still counted.
func TestUnsharedWorkInACheckoutWithNoCommit(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	checkout := source.CheckoutPath(manager.Paths)
	if err := os.RemoveAll(checkout); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(checkout, 0o755); err != nil {
		t.Fatal(err)
	}
	realGit(t, checkout, "init", "-q")

	found, err := manager.UnsharedWork(context.Background(), source)
	if err != nil || found.Any() {
		t.Fatalf("UnsharedWork() = %+v, %v; an empty repository holds nothing", found, err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	found, err = manager.UnsharedWork(context.Background(), source)
	if err != nil || found.Uncommitted != 1 {
		t.Fatalf("UnsharedWork() = %+v, %v; want the one file not committed", found, err)
	}
}

// A machine that reaches its repositories through a mirror has git rewrite
// the URL (url.<base>.insteadOf). The checkout is still this source's: the
// URL it was cloned with is the one compared.
func TestForeignCheckoutGoesByTheURLTheCheckoutWasClonedWith(t *testing.T) {
	manager, source, _ := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)
	if foreign := manager.ForeignCheckout(ctx, source); foreign != nil {
		t.Fatalf("a fresh clone of the source's URL was called another repository's: %v", foreign)
	}

	realGit(t, checkout, "config", "url.https://mirror.example.com/.insteadOf", "file://")
	if rewritten := realGit(t, checkout, "remote", "get-url", "origin"); !strings.HasPrefix(rewritten, "https://mirror.example.com/") {
		t.Fatalf("the fixture should rewrite the URL, got %s", rewritten)
	}
	if foreign := manager.ForeignCheckout(ctx, source); foreign != nil {
		t.Fatalf("a checkout reached through a mirror was called another repository's: %v", foreign)
	}

	// Registered under another URL, the same folder is another's.
	moved := source
	moved.URL = "https://git.example.com/org/elsewhere.git"
	foreign := manager.ForeignCheckout(ctx, moved)
	if foreign == nil {
		t.Fatal("a checkout cloned from one repository was taken for a source registered as another")
	}
	if foreign.Holds.Any() || foreign.LookErr != nil {
		t.Errorf("a fresh clone holds nothing of its own: %+v, %v", foreign.Holds, foreign.LookErr)
	}
	if !strings.Contains(foreign.Error(), "It holds nothing of its own") {
		t.Errorf("message = %q", foreign.Error())
	}
}

// A pull into a folder cloned from another repository replaces it when
// everything in it is on its own remote, and leaves it when something is
// not.
func TestPullReplacesACheckoutOfAnotherRepositoryOnlyWhenItHoldsNothing(t *testing.T) {
	manager, source, work := remoteFixture(t)
	ctx := context.Background()
	checkout := source.CheckoutPath(manager.Paths)

	// A second repository, and the source registered as that one.
	other := filepath.Join(filepath.Dir(work), "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	realGit(t, other, "init", "-q")
	realGit(t, other, "checkout", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(other, "AGENTS.md"), []byte("the other repository"), 0o644); err != nil {
		t.Fatal(err)
	}
	realGit(t, other, "add", "-A")
	realGit(t, other, "commit", "-q", "-m", "seed")
	bare := filepath.Join(filepath.Dir(work), "other.git")
	realGit(t, filepath.Dir(work), "clone", "-q", "--bare", other, bare)
	if err := manager.Remove(source.Name); err != nil {
		t.Fatal(err)
	}
	moved := Source{Name: source.Name, Kind: KindRemote, URL: "file://" + filepath.ToSlash(bare)}
	if err := manager.Add(moved); err != nil {
		t.Fatal(err)
	}

	// Holding an edit, the folder stays and the pull says why.
	if err := os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := manager.Pull(ctx, source.Name, false)
	var foreign *ForeignCheckoutError
	if !errors.As(err, &foreign) {
		t.Fatalf("Pull() error = %v, want a ForeignCheckoutError", err)
	}
	if foreign.Holds.Uncommitted != 1 {
		t.Errorf("Holds = %+v, want one uncommitted file", foreign.Holds)
	}
	if content, _ := os.ReadFile(filepath.Join(checkout, "AGENTS.md")); string(content) != "edited" {
		t.Errorf("the edit was lost: %q", content)
	}

	// With the edit gone there is nothing to lose, and the pull clones.
	realGit(t, checkout, "checkout", "-q", "--", "AGENTS.md")
	if err := manager.Pull(ctx, source.Name, false); err != nil {
		t.Fatalf("Pull() error = %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(checkout, "AGENTS.md")); string(content) != "the other repository" {
		t.Errorf("AGENTS.md = %q, want the registered repository's", content)
	}
	if foreign := manager.ForeignCheckout(ctx, moved); foreign != nil {
		t.Errorf("after the pull the checkout is still another's: %v", foreign)
	}
}
