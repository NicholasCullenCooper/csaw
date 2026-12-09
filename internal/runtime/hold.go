package runtime

import (
	"errors"
	"os"
	"time"
)

// ErrLockBusy is returned when another process still holds a lock after
// the time the caller was willing to wait.
var ErrLockBusy = errors.New("held by another process")

// ErrLockUnavailable is returned when a lock cannot be taken for a reason
// other than someone holding it: the file cannot be made, or the file
// system cannot lock.
var ErrLockUnavailable = errors.New("locking is not available here")

// lockPoll is how often a waiting process looks again.
const lockPoll = 50 * time.Millisecond

// A lock file that cannot be opened for a reason that passes (see
// transientOpenError) is tried again every openRetryPause, for up to
// openRetryFor.
const openRetryPause = 10 * time.Millisecond

var openRetryFor = 2 * time.Second

// openLockFile and passingOpenError are variables so that a test can
// stand in for a system whose open fails for a moment.
var (
	openLockFile = func(path string) (*os.File, error) {
		return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	}
	passingOpenError = transientOpenError
)

// Hold is a lock on a file, held by this process until Release. The
// operating system keeps the lock, not the file's existence: when the
// process ends, however it ends, the lock is gone, so a csaw that was
// killed never keeps another one out.
type Hold struct {
	file *os.File
	path string
}

// AcquireLock takes the lock file at path, making it if need be, and waits
// up to patience for another process to let it go. waiting, if set, is
// called once when the wait begins. Release removes the file; a process
// that ends without it leaves the file behind, unlocked, for the next
// one to take.
func AcquireLock(path string, patience time.Duration, waiting func()) (*Hold, error) {
	deadline := time.Now().Add(patience)
	told := false
	var openFailedAt time.Time
	for {
		file, err := openLockFile(path)
		if err != nil {
			// Where a file being removed cannot be opened until the
			// last process lets go of it, the holder before this one
			// on its way out looks like this for a moment.
			if passingOpenError(err) {
				if openFailedAt.IsZero() {
					openFailedAt = time.Now()
				}
				if time.Since(openFailedAt) < openRetryFor {
					time.Sleep(openRetryPause)
					continue
				}
			}
			return nil, errors.Join(ErrLockUnavailable, err)
		}
		openFailedAt = time.Time{}
		busy, err := tryLockFile(file)
		if err != nil {
			_ = file.Close()
			return nil, errors.Join(ErrLockUnavailable, err)
		}
		if !busy {
			// The holder before this one may have removed the file on
			// its way out. A lock on a file that is gone keeps nobody
			// out, so it is taken again on the one that is there now.
			if stillAt(file, path) {
				return &Hold{file: file, path: path}, nil
			}
			_ = file.Close()
			continue
		}
		_ = file.Close()
		if !told && waiting != nil {
			waiting()
		}
		told = true
		if !time.Now().Before(deadline) {
			return nil, ErrLockBusy
		}
		time.Sleep(lockPoll)
	}
}

// stillAt reports whether path names the file that is open as file.
func stillAt(file *os.File, path string) bool {
	open, err := file.Stat()
	if err != nil {
		return false
	}
	there, err := os.Stat(path)
	if err != nil {
		return false
	}
	return os.SameFile(open, there)
}

// Release lets the lock go and removes its file. It is safe to call on a
// nil Hold and more than once.
func (h *Hold) Release() {
	if h == nil || h.file == nil {
		return
	}
	if removeLockWhileHeld {
		_ = os.Remove(h.path)
	}
	_ = h.file.Close()
	if !removeLockWhileHeld {
		_ = os.Remove(h.path)
	}
	h.file = nil
}
