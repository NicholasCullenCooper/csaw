//go:build !windows

package runtime

import (
	"errors"
	"os"
	"syscall"
)

// processRunning reports whether a process with this id exists. When it
// cannot tell, it says yes: a temporary file is then left where it is.
func processRunning(pid int) bool {
	process, err := os.FindProcess(pid)
	if err != nil {
		return true
	}
	defer process.Release()
	err = process.Signal(syscall.Signal(0))
	if err == nil {
		return true
	}
	return !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH)
}
