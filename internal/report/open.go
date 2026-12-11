package report

import (
	"fmt"
	"os/exec"
	"runtime"
	"time"
)

// OpenerCommand is the program that opens a file the way the system would
// if someone double-clicked it, and the arguments to give it. For an HTML
// file that is the browser.
//
// The file's path is one argument to a program csaw runs directly. No shell
// reads it, so a path with a space or an ampersand in it is only a path.
func OpenerCommand(goos string, path string) (string, []string, error) {
	switch goos {
	case "darwin":
		return "open", []string{path}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", path}, nil
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly", "solaris", "illumos":
		return "xdg-open", []string{path}, nil
	}
	return "", nil, fmt.Errorf("csaw does not know how to open a file on %s", goos)
}

// openWait is how long Open waits to hear that the opener failed. The
// openers hand the file to the browser and exit at once; one that is still
// running after this long is taken to be the browser itself.
const openWait = 2 * time.Second

// Open opens the file at path with the system's opener. It reports an
// error when the opener is not there to run or says it could not open the
// file. It does not wait for the browser.
func Open(path string) error {
	name, args, err := OpenerCommand(runtime.GOOS, path)
	if err != nil {
		return err
	}
	return start(name, args, openWait)
}

// start runs a program and waits up to wait for it to fail. A program
// that ends without an error, or is still running when the wait is over,
// has done what was asked of it.
func start(name string, args []string, wait time.Duration) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("run %s: %w", name, err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	case <-time.After(wait):
	}
	return nil
}
