package runtime

import (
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
// tightened stays tightened; perm is for a file being created. When path is
// a symlink (a config file kept in a dotfiles repository, say) the file it
// points at is rewritten and the link is left in place.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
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
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		perm = info.Mode().Perm()
	}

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
