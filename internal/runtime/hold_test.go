package runtime

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAcquireLockKeepsASecondHolderOutUntilRelease(t *testing.T) {
	path := filepath.Join(t.TempDir(), "csaw.lock")
	first, err := AcquireLock(path, time.Second, nil)
	if err != nil {
		t.Fatalf("AcquireLock() error = %v", err)
	}

	told := 0
	if _, err := AcquireLock(path, 150*time.Millisecond, func() { told++ }); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("a second AcquireLock() = %v, want ErrLockBusy", err)
	}
	if told != 1 {
		t.Fatalf("the waiting notice was given %d times, want once", told)
	}

	first.Release()
	first.Release() // a second call does nothing
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the lock file is still there after release: %v", err)
	}

	second, err := AcquireLock(path, time.Second, func() { t.Error("nobody holds it; there is nothing to wait for") })
	if err != nil {
		t.Fatalf("AcquireLock() after release error = %v", err)
	}
	second.Release()
}

// The one waiting gets the lock when the holder lets go, though the holder
// removes the lock file as it does.
func TestAcquireLockWaitsForTheHolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "csaw.lock")
	first, err := AcquireLock(path, time.Second, nil)
	if err != nil {
		t.Fatalf("AcquireLock() error = %v", err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		first.Release()
	}()

	second, err := AcquireLock(path, 10*time.Second, nil)
	if err != nil {
		t.Fatalf("the waiting AcquireLock() error = %v", err)
	}
	// It holds the file that is at the path now, so a third is kept out.
	if _, err := AcquireLock(path, 100*time.Millisecond, nil); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("a third AcquireLock() = %v, want ErrLockBusy", err)
	}
	second.Release()
}

func TestAcquireLockSaysWhenItCannotLockAtAll(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-folder", "csaw.lock")
	if _, err := AcquireLock(missing, time.Second, nil); !errors.Is(err, ErrLockUnavailable) {
		t.Fatalf("AcquireLock() in a folder that is not there = %v, want ErrLockUnavailable", err)
	}
}

// TestHelperHoldLock is not a test: run with CSAW_TEST_HOLD_LOCK set, it is
// the other process in TestAKilledHolderKeepsNobodyOut.
func TestHelperHoldLock(t *testing.T) {
	path := os.Getenv("CSAW_TEST_HOLD_LOCK")
	if path == "" {
		t.Skip("a helper for another test")
	}
	if _, err := AcquireLock(path, 5*time.Second, nil); err != nil {
		t.Fatalf("AcquireLock() error = %v", err)
	}
	os.Stdout.WriteString("held\n")
	time.Sleep(time.Minute) // until killed
}

// The lock is the operating system's, not the file's: a csaw that is
// killed while it holds the lock leaves the file and keeps nobody out.
func TestAKilledHolderKeepsNobodyOut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "csaw.lock")
	helper := exec.Command(os.Args[0], "-test.run", "^TestHelperHoldLock$")
	helper.Env = append(os.Environ(), "CSAW_TEST_HOLD_LOCK="+path)
	stdout, err := helper.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := helper.Start(); err != nil {
		t.Fatalf("start the helper: %v", err)
	}
	killed := false
	defer func() {
		if !killed {
			_ = helper.Process.Kill()
			_ = helper.Wait()
		}
	}()
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || line != "held\n" {
		t.Fatalf("the helper did not take the lock: %q, %v", line, err)
	}

	if _, err := AcquireLock(path, 200*time.Millisecond, nil); !errors.Is(err, ErrLockBusy) {
		t.Fatalf("AcquireLock() while another process holds it = %v, want ErrLockBusy", err)
	}

	if err := helper.Process.Kill(); err != nil {
		t.Fatalf("kill the helper: %v", err)
	}
	_ = helper.Wait()
	killed = true
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("the test needs the killed process's lock file left behind: %v", err)
	}

	hold, err := AcquireLock(path, 10*time.Second, nil)
	if err != nil {
		t.Fatalf("AcquireLock() after the holder was killed error = %v", err)
	}
	hold.Release()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("the lock file a killed process left is still there after the next release: %v", err)
	}
}

// failingOpens makes the next opens of a lock file fail with an error of
// the passing kind, as Windows does while the last holder's file is being
// removed. It returns how many opens were asked for.
func failingOpens(t *testing.T, failures int) *int {
	t.Helper()
	passing := errors.New("the file is on its way out")
	open, isPassing, retryFor := openLockFile, passingOpenError, openRetryFor
	t.Cleanup(func() { openLockFile, passingOpenError, openRetryFor = open, isPassing, retryFor })

	asked := 0
	openLockFile = func(path string) (*os.File, error) {
		asked++
		if failures < 0 || asked <= failures {
			return nil, passing
		}
		return open(path)
	}
	passingOpenError = func(err error) bool { return errors.Is(err, passing) }
	return &asked
}

func TestAcquireLockTriesAgainWhenTheFileCannotBeOpenedForAMoment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "csaw.lock")
	asked := failingOpens(t, 3)

	hold, err := AcquireLock(path, time.Second, func() { t.Error("said it was waiting for a holder when nobody held the lock") })
	if err != nil {
		t.Fatalf("AcquireLock gave up on a failure that passes: %v", err)
	}
	hold.Release()
	if *asked != 4 {
		t.Fatalf("the file was opened %d times, want 4", *asked)
	}
}

func TestAcquireLockGivesUpWhenTheFileNeverOpens(t *testing.T) {
	path := filepath.Join(t.TempDir(), "csaw.lock")
	failingOpens(t, -1)
	openRetryFor = 60 * time.Millisecond

	started := time.Now()
	_, err := AcquireLock(path, time.Minute, nil)
	if !errors.Is(err, ErrLockUnavailable) {
		t.Fatalf("AcquireLock = %v, want ErrLockUnavailable", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("AcquireLock kept trying for %s", took)
	}
}
