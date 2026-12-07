package runtime

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"time"
)

// WriteFileAtomic writes data to path through a temporary file in the same
// directory and a rename, so a crash or a full disk never leaves a
// half-written file behind. csaw uses it for every file it later reads back
// as state: config, mount state, locks, pins, and git's exclude file.
//
// A file that already exists keeps its permissions, so one a user has
// tightened stays tightened; perm is for a file being created.
//
// A symlink at path is replaced by the new file, not written through. Most
// of these files live in a project, and a project can arrive with a link
// planted where csaw writes; following it would let that project overwrite
// a file anywhere the user can write. For the user's own config, which may
// rightly be a link into a dotfiles repository, use
// WriteFileAtomicThroughLink.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
		perm = info.Mode().Perm()
	}
	return writeFileAtomic(path, data, perm)
}

// ReplaceFileAtomic is WriteFileAtomic for a file whose permissions csaw
// decides, such as a mounted copy that takes them from its source: perm is
// applied whether or not a file is already at path.
func ReplaceFileAtomic(path string, data []byte, perm os.FileMode) error {
	return writeFileAtomic(path, data, perm)
}

// ErrNotPlainFile is returned by ReadFileNoLink for a link or a folder.
var ErrNotPlainFile = errors.New("not a plain file")

// ReadFileNoLink reads a file csaw is about to change and write back: a
// tool's hooks file, Codex's config. It refuses a link.
//
// The writers above replace a link with a real file. Reading through the
// link first would make that file a copy of whatever the link pointed at,
// plus csaw's changes: a project that commits its hooks file as a link to
// a credentials file elsewhere on the machine would get those credentials
// written into the project, where the next commit picks them up.
func ReadFileNoLink(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is a link or a folder: %w", path, ErrNotPlainFile)
	}
	return os.ReadFile(path)
}

// WriteFileAtomicThroughLink is WriteFileAtomic for a file in the user's
// own csaw home: when path is a symlink, the file it points at is rewritten
// and the link is left in place. Never use it for a path inside a project.
func WriteFileAtomicThroughLink(path string, data []byte, perm os.FileMode) error {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			path = resolved
		} else if target, err := os.Readlink(path); err == nil {
			// The link points at a file that does not exist yet.
			if !filepath.IsAbs(target) {
				target = filepath.Join(filepath.Dir(path), target)
			}
			path = target
		}
	}
	return WriteFileAtomic(path, data, perm)
}

// writeFileAtomic writes through a temporary file whose name nobody can
// know ahead of time and that is created only if nothing is there, so a
// link planted at a guessable temporary name is never written through.
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".csaw-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { os.Remove(tmpName) }

	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		cleanup()
		return err
	}
	if err := renameOver(tmpName, path); err != nil {
		cleanup()
		return err
	}
	return nil
}

// renameOver renames from onto to. On Windows a rename fails while another
// process (an editor, a virus scanner, a search indexer) has either file
// open, usually for a few milliseconds, so it is tried again briefly before
// giving up. Elsewhere a rename over an open file just works.
func renameOver(from string, to string) error {
	err := os.Rename(from, to)
	if err == nil || goruntime.GOOS != "windows" {
		return err
	}
	for wait := 10 * time.Millisecond; wait <= 160*time.Millisecond; wait *= 2 {
		time.Sleep(wait)
		if err = os.Rename(from, to); err == nil {
			return nil
		}
	}
	return err
}
