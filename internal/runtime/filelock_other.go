//go:build !windows

package runtime

import (
	"errors"
	"os"
	"syscall"
)

// removeLockWhileHeld says the lock file is removed before the lock on it
// is let go, so nobody can take a lock on a file that is about to vanish
// without noticing: they check, once they hold it, that the path still
// names the file they locked.
const removeLockWhileHeld = true

// tryLockFile takes an exclusive lock on f without waiting. busy is true
// when another process holds it. Any other failure means the file system
// cannot lock at all, as some network mounts cannot.
func tryLockFile(f *os.File) (busy bool, err error) {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case err == nil:
			return false, nil
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK), errors.Is(err, syscall.EAGAIN):
			return true, nil
		default:
			return false, err
		}
	}
}

// transientOpenError reports whether a lock file that could not be opened
// may open a moment later. Here a file can be opened while it is being
// removed, so no failure is of that kind.
func transientOpenError(error) bool { return false }
