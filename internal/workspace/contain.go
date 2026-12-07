package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

// InsideRel reports whether a recorded path is relative and stays below
// where it starts: not absolute, no drive letter, no ".." segment. Recorded
// paths use forward slashes on every platform; a backslash is treated as a
// separator too, so the check holds on Windows. The empty path is inside.
func InsideRel(path string) bool {
	if path == "" {
		return true
	}
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, `\`) {
		return false
	}
	if len(path) >= 2 && path[1] == ':' {
		return false
	}
	for _, part := range strings.FieldsFunc(path, func(char rune) bool { return char == '/' || char == '\\' }) {
		if part == ".." {
			return false
		}
	}
	return true
}

// ProjectPath returns where a project-relative path is on disk, and refuses
// one that would take a write or a delete out of the project: a path with
// "..", an absolute path, or a path through a directory that is a symlink
// to somewhere outside the project.
//
// Every path csaw acts on in a project goes through here, because the
// paths come from files that travel with the project (the mount state, the
// stash manifest, the lock) and the directories may have been committed as
// symlinks. The last component is not followed: csaw replaces or removes
// what is at the path itself, never what a link there points at.
func ProjectPath(projectRoot string, relativePath string) (string, error) {
	if relativePath == "" {
		return "", errors.New("empty project path")
	}
	if !InsideRel(relativePath) {
		return "", fmt.Errorf("%q is not a path inside the project", relativePath)
	}
	target := filepath.Join(projectRoot, filepath.FromSlash(relativePath))

	root, err := filepath.EvalSymlinks(projectRoot)
	if err != nil {
		return "", err
	}
	// Check the deepest directory on the way that already exists. What is
	// below it does not exist yet and will be created as real directories.
	for dir := filepath.Dir(target); ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); err != nil {
			// A plain file where a directory is wanted is not there
			// either, as far as containment goes; creating the
			// directory will fail on it later and say so.
			if (errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)) && dir != filepath.Dir(dir) {
				continue
			}
			return "", err
		}
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return "", fmt.Errorf("%s: cannot tell where %s leads: %w", relativePath, dir, err)
		}
		if !runtime.PathStartsWith(resolved, root) {
			return "", fmt.Errorf("%s goes through %s, a link to %s outside the project; csaw only writes inside the project", relativePath, dir, resolved)
		}
		return target, nil
	}
}
