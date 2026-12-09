package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

// shortPatience makes a command that finds the repository held give up
// soon, for the length of one test.
func shortPatience(t *testing.T, d time.Duration) {
	t.Helper()
	before := RepositoryPatience
	RepositoryPatience = d
	t.Cleanup(func() { RepositoryPatience = before })
}

func TestHoldRepositoryKeepsASecondCommandOutUntilRelease(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	path, ok := RepositoryLockPath(project)
	if !ok {
		t.Fatal("a git checkout should have a place for its lock")
	}
	if want := filepath.Join(project, ".git", "info", "csaw.lock"); path != want {
		t.Fatalf("lock path = %s, want %s", path, want)
	}

	// Another csaw process is stood in for by a lock taken directly.
	other, err := runtime.AcquireLock(path, time.Second, nil)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	shortPatience(t, 200*time.Millisecond)

	said := 0
	release, err := HoldRepository(project, func() { said++ })
	if err == nil {
		release()
		t.Fatal("HoldRepository got the repository while another command held it")
	}
	if !strings.Contains(err.Error(), "another csaw command") || !strings.Contains(err.Error(), "200ms") {
		t.Fatalf("error does not say what happened and how long it waited: %v", err)
	}
	if said != 1 {
		t.Fatalf("the wait was announced %d times, want once", said)
	}

	other.Release()
	said = 0
	release, err = HoldRepository(project, func() { said++ })
	if err != nil {
		t.Fatalf("HoldRepository after the other let go: %v", err)
	}
	if said != 0 {
		t.Fatal("a wait was announced when nothing was held")
	}
	release()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the lock file is still there after release: %v", err)
	}
}

func TestHoldRepositoryIsOneLockForEveryWorktree(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	linked := filepath.Join(root, "linked")
	runGit(t, project, "worktree", "add", "-q", linked, "-b", "feature")

	mainPath, ok := RepositoryLockPath(project)
	if !ok {
		t.Fatal("no lock path for the main checkout")
	}
	linkedPath, ok := RepositoryLockPath(linked)
	if !ok {
		t.Fatal("no lock path for the linked worktree")
	}
	if !runtime.PathsEqual(resolveExisting(filepath.Dir(mainPath)), resolveExisting(filepath.Dir(linkedPath))) {
		t.Fatalf("the worktrees lock in different places: %s and %s", mainPath, linkedPath)
	}

	// Held from the main checkout by another process, the linked
	// worktree has to wait.
	other, err := runtime.AcquireLock(mainPath, time.Second, nil)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer other.Release()
	shortPatience(t, 150*time.Millisecond)
	if release, err := HoldRepository(linked, nil); err == nil {
		release()
		t.Fatal("a linked worktree got the repository while the main checkout's command held it")
	}
}

func TestHoldRepositoryWaitsForTheOtherCommand(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	path, _ := RepositoryLockPath(project)
	other, err := runtime.AcquireLock(path, time.Second, nil)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	go func() {
		time.Sleep(150 * time.Millisecond)
		other.Release()
	}()

	shortPatience(t, 10*time.Second)
	started := time.Now()
	release, err := HoldRepository(project, nil)
	if err != nil {
		t.Fatalf("HoldRepository did not wait for the other command: %v", err)
	}
	release()
	if waited := time.Since(started); waited < 100*time.Millisecond {
		t.Fatalf("HoldRepository came back after %s, before the other command let go", waited)
	}
}

func TestHoldRepositoryTwiceInOneProcessDoesNotWaitForItself(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	shortPatience(t, 200*time.Millisecond)

	outer, err := HoldRepository(project, nil)
	if err != nil {
		t.Fatalf("HoldRepository: %v", err)
	}
	inner, err := HoldRepository(project, func() { t.Error("the second hold waited for the first") })
	if err != nil {
		t.Fatalf("a second hold in the same process failed: %v", err)
	}
	inner()

	// The inner release let nothing go: the repository is still held.
	path, _ := RepositoryLockPath(project)
	if got, err := runtime.AcquireLock(path, 0, nil); err == nil {
		got.Release()
		t.Fatal("releasing the inner hold let go of the repository")
	}
	outer()
	got, err := runtime.AcquireLock(path, time.Second, nil)
	if err != nil {
		t.Fatalf("the repository is still held after the outer release: %v", err)
	}
	got.Release()
}

func TestHoldRepositoryMakesNoGitDirectory(t *testing.T) {
	folder := t.TempDir()
	if _, ok := RepositoryLockPath(folder); ok {
		t.Fatal("a folder with no git directory was given a lock path")
	}
	release, err := HoldRepository(folder, func() { t.Error("waited where there is nothing to hold") })
	if err != nil {
		t.Fatalf("HoldRepository: %v", err)
	}
	release()
	if entries, _ := os.ReadDir(folder); len(entries) != 0 {
		t.Fatalf("HoldRepository left something in a folder that is not a checkout: %v", entries)
	}
}

func TestHoldRepositoryMakesTheInfoFolderGitLeftOut(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	info := filepath.Join(project, ".git", "info")
	if err := os.RemoveAll(info); err != nil {
		t.Fatal(err)
	}
	release, err := HoldRepository(project, nil)
	if err != nil {
		t.Fatalf("HoldRepository: %v", err)
	}
	if _, err := os.Stat(filepath.Join(info, "csaw.lock")); err != nil {
		t.Fatalf("the repository is not held where git left info/ out: %v", err)
	}
	release()
}

func TestHoldRepositoryLeavesAloneWhatIsNotAPlainFile(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	inTheWay := filepath.Join(project, ".git", "info", "csaw.lock")
	if err := os.MkdirAll(filepath.Join(inTheWay, "kept"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, ok := RepositoryLockPath(project); ok {
		t.Fatal("a folder where the lock file goes was accepted as the lock")
	}
	release, err := HoldRepository(project, nil)
	if err != nil {
		t.Fatalf("HoldRepository: %v", err)
	}
	release()
	if _, err := os.Stat(filepath.Join(inTheWay, "kept")); err != nil {
		t.Fatalf("what was in the way of the lock file was changed: %v", err)
	}
}

func TestHoldRepositoryDoesNotOpenALinkLeftWhereTheLockGoes(t *testing.T) {
	root := t.TempDir()
	project := gitRepo(t, filepath.Join(root, "project"))
	elsewhere := filepath.Join(root, "elsewhere.txt")
	if err := os.WriteFile(elsewhere, []byte("not csaw's\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(project, ".git", "info", "csaw.lock")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}
	release, err := HoldRepository(project, nil)
	if err != nil {
		t.Fatalf("HoldRepository: %v", err)
	}
	release()
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("the link was removed: %v", err)
	}
	if got, err := os.ReadFile(elsewhere); err != nil || string(got) != "not csaw's\n" {
		t.Fatalf("the file the link names was changed: %q, %v", got, err)
	}
}

func TestPlainDuration(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{5 * time.Minute, "5 minutes"},
		{time.Minute, "minute"},
		{90 * time.Second, "1m30s"},
		{200 * time.Millisecond, "200ms"},
	}
	for _, c := range cases {
		if got := plainDuration(c.d); got != c.want {
			t.Errorf("plainDuration(%s) = %q, want %q", c.d, got, c.want)
		}
	}
}
