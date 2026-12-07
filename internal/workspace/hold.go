package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

// repositoryLockName is the lock file's name, beside git's exclude file.
const repositoryLockName = "csaw.lock"

// RepositoryPatience is how long a command waits for another csaw command
// that is changing mounts in the same repository.
var RepositoryPatience = 5 * time.Minute

var (
	heldMu sync.Mutex
	held   = map[string]bool{}
)

// RepositoryLockPath returns where the lock for projectRoot's repository
// is kept: beside git's exclude file, which every worktree of the
// repository shares. ok is false when there is no such place: the project
// has no git directory, or has one csaw will not write to.
func RepositoryLockPath(projectRoot string) (path string, ok bool) {
	excludePath, err := ExcludePath(projectRoot)
	if err != nil {
		return "", false
	}
	dir := filepath.Dir(excludePath)
	// The git directory has to be there already: csaw does not make one.
	if info, err := os.Stat(filepath.Dir(dir)); err != nil || !info.IsDir() {
		return "", false
	}
	path = filepath.Join(dir, repositoryLockName)
	// Something there that is not a plain file is not csaw's to open.
	if info, err := os.Lstat(path); err == nil && !info.Mode().IsRegular() {
		return "", false
	}
	return path, true
}

// HoldRepository keeps other csaw commands from changing mounts in this
// repository until release is called: in this checkout, and in every other
// worktree of it. It waits for one that is already at it; waiting, if set,
// is called once when that wait begins.
//
// Two things need it. Each command reads the mount state, changes it, and
// writes it back, so two at once in one checkout lose what the first
// recorded. And every worktree shares one exclude file, where a line is
// kept while another worktree still mounts that path: two worktrees
// unmounting at once each see the other still mounted, and the line
// outlives both.
//
// Where there is nothing to lock (no git directory, or a file system that
// cannot lock), it holds nothing and the command goes on as it would
// have. A second call in one process, while the first is held, holds
// nothing more.
//
// The lock is the operating system's, on a file that is removed when the
// command ends. A csaw that is killed lets go of the lock at that moment
// and leaves the file, which the next command takes and removes: a
// stopped command never keeps the next one out.
func HoldRepository(projectRoot string, waiting func()) (release func(), err error) {
	nothing := func() {}
	path, ok := RepositoryLockPath(projectRoot)
	if !ok {
		return nothing, nil
	}
	heldMu.Lock()
	already := held[path]
	heldMu.Unlock()
	if already {
		return nothing, nil
	}
	// git makes info/ with a repository, but a template can leave it out.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nothing, nil
	}

	hold, err := runtime.AcquireLock(path, RepositoryPatience, waiting)
	switch {
	case errors.Is(err, runtime.ErrLockBusy):
		return nil, fmt.Errorf("another csaw command in this repository had not finished after the %s this one waited; it may be waiting for an answer in another terminal. Run this again once it is done", plainDuration(RepositoryPatience))
	case err != nil:
		return nothing, nil
	}
	heldMu.Lock()
	held[path] = true
	heldMu.Unlock()
	return func() {
		heldMu.Lock()
		delete(held, path)
		heldMu.Unlock()
		hold.Release()
	}, nil
}

// plainDuration writes a whole number of minutes as words and anything
// else as Go does.
func plainDuration(d time.Duration) string {
	if d >= time.Minute && d%time.Minute == 0 {
		if d == time.Minute {
			return "minute"
		}
		return fmt.Sprintf("%d minutes", d/time.Minute)
	}
	return d.String()
}
