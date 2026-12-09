//go:build windows

package runtime

import (
	"errors"
	"os"
	"syscall"
	"unsafe"
)

// removeLockWhileHeld is false here: Windows will not remove a file that
// is open. The file is removed after it is closed, which fails, harmlessly,
// when another process has opened it in the meantime.
const removeLockWhileHeld = false

var procLockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

const (
	lockfileFailImmediately = 0x1
	lockfileExclusiveLock   = 0x2

	errorAccessDenied     syscall.Errno = 5
	errorSharingViolation syscall.Errno = 32
	errorLockViolation    syscall.Errno = 33
	errorIOPending        syscall.Errno = 997
)

// transientOpenError reports whether a lock file that could not be opened
// may open a moment later. Windows refuses to open a file another process
// is removing until that process has let go of it, and refuses one that is
// open in a way that does not share; both pass. A folder that cannot be
// written gives the first of these too, and goes on giving it.
func transientOpenError(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == errorAccessDenied || errno == errorSharingViolation
}

// tryLockFile takes an exclusive lock on f without waiting. busy is true
// when another process holds it. Any other failure means the file system
// cannot lock at all.
func tryLockFile(f *os.File) (busy bool, err error) {
	var overlapped syscall.Overlapped
	ok, _, callErr := procLockFileEx.Call(
		f.Fd(),
		lockfileExclusiveLock|lockfileFailImmediately,
		0,
		1, 0, // one byte at offset zero: the file is empty, and that is allowed
		uintptr(unsafe.Pointer(&overlapped)),
	)
	if ok != 0 {
		return false, nil
	}
	if errors.Is(callErr, errorLockViolation) || errors.Is(callErr, errorIOPending) {
		return true, nil
	}
	return false, callErr
}
