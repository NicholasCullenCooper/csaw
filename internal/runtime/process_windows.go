package runtime

import (
	"errors"
	"syscall"
)

// processRunning reports whether a process with this id exists. When it
// cannot tell, it says yes: a temporary file is then left where it is.
//
// Opening the process is not enough on Windows: a process that has ended
// can still be opened for as long as anything holds a handle to it, so its
// exit code is what says whether it is still running.
func processRunning(pid int) bool {
	const queryLimitedInformation = 0x1000
	const stillActive = 259
	handle, err := syscall.OpenProcess(queryLimitedInformation, false, uint32(pid))
	if err != nil {
		// Not allowed to look means it is there; anything else, that
		// no process has this id.
		return errors.Is(err, syscall.ERROR_ACCESS_DENIED)
	}
	defer syscall.CloseHandle(handle)
	var code uint32
	if err := syscall.GetExitCodeProcess(handle, &code); err != nil {
		return true
	}
	return code == stillActive
}
