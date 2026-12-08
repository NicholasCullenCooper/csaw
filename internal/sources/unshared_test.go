package sources

import (
	"context"
	"os"
	"path/filepath"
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
