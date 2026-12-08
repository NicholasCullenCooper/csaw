package workspace

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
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
	for _, part := range recordedParts(path) {
		if part == ".." {
			return false
		}
	}
	return true
}

func recordedParts(path string) []string {
	return strings.FieldsFunc(path, func(char rune) bool { return char == '/' || char == '\\' })
}

// TouchesGitDir reports whether any part of a recorded path names git's own
// directory. csaw places, replaces, and removes nothing there: a file under
// .git/hooks is a program git runs, and .git/config can name one.
//
// The match is on what a filesystem would open, not only on the spelling.
// Case is ignored, and so is everything Windows and older macOS volumes
// ignore in a name: trailing dots and spaces, a ":stream" suffix, the short
// name GIT~1, and the invisible characters HFS+ skips. These are the forms
// git itself refuses to check out.
func TouchesGitDir(path string) bool {
	for _, part := range recordedParts(path) {
		if isGitName(part) {
			return true
		}
	}
	return false
}

func isGitName(name string) bool {
	if stream := strings.IndexByte(name, ':'); stream >= 0 {
		name = name[:stream]
	}
	name = strings.Map(func(char rune) rune {
		if ignoredByHFS(char) {
			return -1
		}
		return char
	}, name)
	name = strings.TrimRight(name, ". ")
	return strings.EqualFold(name, ".git") || strings.EqualFold(name, "git~1")
}

func ignoredByHFS(char rune) bool {
	switch {
	case char >= 0x200c && char <= 0x200f, char >= 0x202a && char <= 0x202e, char >= 0x206a && char <= 0x206f, char == 0xfeff:
		return true
	}
	return false
}

// ProjectPath returns where a project-relative path is on disk, and refuses
// one csaw must not act on: a path with "..", an absolute path, a path
// through a directory that is a symlink to somewhere outside the project,
// and a path into git's own directory, however it is spelled or reached.
//
// Every path csaw acts on in a project goes through here, because the
// paths come from files that travel with the project (the mount state, the
// stash manifest, the lock) and the directories may have been committed as
// symlinks. The last component is not followed: csaw replaces or removes
// what is at the path itself, never what a link there points at.
func ProjectPath(projectRoot string, relativePath string) (string, error) {
	return containedPath(projectRoot, relativePath, "the project")
}

// SourcePath is ProjectPath for a path inside a source's directory. A
// source is someone's repository too: the names in its csaw.yml and
// vendor.lock.yaml and the links committed in it are no more to be taken
// on trust than a project's, so csaw's writes into a source (vendoring,
// promote, fork) are held to the same rule.
func SourcePath(sourceRoot string, relativePath string) (string, error) {
	return containedPath(sourceRoot, relativePath, "the source")
}

// OutputPath is ProjectPath for a folder csaw exports into. The folder is
// the user's choice, but it can be one that already exists and that
// someone else filled, such as a clone of the repository a marketplace is
// published from.
func OutputPath(outRoot string, relativePath string) (string, error) {
	return containedPath(outRoot, relativePath, "the output folder")
}

func containedPath(rootPath string, relativePath string, place string) (string, error) {
	if relativePath == "" {
		return "", fmt.Errorf("empty path inside %s", place)
	}
	if !InsideRel(relativePath) {
		return "", fmt.Errorf("%q is not a path inside %s", relativePath, place)
	}
	if TouchesGitDir(relativePath) {
		return "", inGitDir(relativePath)
	}
	if goruntime.GOOS == "windows" && strings.Contains(relativePath, ":") {
		// On NTFS "name:stream" is a second body of the file "name".
		return "", fmt.Errorf("%q holds a colon, which Windows does not read as part of a file name", relativePath)
	}
	target := filepath.Join(rootPath, filepath.FromSlash(relativePath))

	root, err := filepath.EvalSymlinks(rootPath)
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
			return "", fmt.Errorf("%s goes through %s, a link to %s outside %s; csaw only writes inside %s", relativePath, dir, resolved, place, place)
		}
		if leadsIntoGitDir(rootPath, root, resolved, target) {
			return "", inGitDir(relativePath)
		}
		return target, nil
	}
}

// RegularFileInside follows fullPath through any links and reports where
// it leads and whether that is a plain file inside root. A file in root's
// own .git directory does not count as inside: it is git's, and its config
// can hold a credential.
//
// csaw reads through this before it copies or links a file out of a
// directory someone else filled: a source, a vendored repository, a
// project being adopted. A link there can point at any file the user can
// read.
func RegularFileInside(root string, fullPath string) (resolved string, inside bool, err error) {
	resolved, err = filepath.EvalSymlinks(fullPath)
	if err != nil {
		return "", false, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", false, err
	}
	if !info.Mode().IsRegular() {
		return resolved, false, fmt.Errorf("%s is not a file", fullPath)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", false, err
	}
	relative, ok := relativeInside(resolvedRoot, resolved)
	if !ok || TouchesGitDir(filepath.ToSlash(relative)) {
		return resolved, false, nil
	}
	return resolved, true, nil
}

// relativeInside gives the path of file below root, and whether it is below
// it at all. Both are paths with no links left in them.
//
// The spelling is compared first. When it differs, the directories above
// the file are compared with root as the disk knows them: on a disk that
// does not tell upper case from lower (the usual one on macOS and Windows),
// a source registered as ~/Work/Team and a record that says ~/work/team
// name one directory, and a file in it is in the source. On a disk that
// does tell them apart the two are different directories and nothing
// changes.
func relativeInside(root string, file string) (string, bool) {
	if runtime.PathStartsWith(file, root) {
		relative, err := filepath.Rel(root, file)
		return relative, err == nil
	}
	rootInfo, err := os.Stat(root)
	if err != nil {
		return "", false
	}
	relative := filepath.Base(file)
	for dir := filepath.Dir(file); ; {
		if info, err := os.Stat(dir); err == nil && os.SameFile(rootInfo, info) {
			return relative, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		relative = filepath.Join(filepath.Base(dir), relative)
		dir = parent
	}
}

// ReadFileInside reads a file that belongs to root: a plain file there,
// or a link that leads to one. It is how csaw reads a source's own
// configuration (csaw.yml, .csawignore, vendor.lock.yaml). Those are
// parsed, and some are written back, so a link to a file elsewhere would
// have that file's content read as configuration and, on the next write,
// saved into the source.
func ReadFileInside(root string, fullPath string) ([]byte, error) {
	resolved, inside, err := RegularFileInside(root, fullPath)
	if err != nil {
		return nil, err
	}
	if !inside {
		return nil, fmt.Errorf("%s is a link to %s, outside %s. csaw reads a source's own files only; replace the link with a real file", fullPath, resolved, root)
	}
	return os.ReadFile(resolved)
}

func inGitDir(relativePath string) error {
	return fmt.Errorf("%q is inside git's own directory; csaw does not place, change, or remove anything there", relativePath)
}

// leadsIntoGitDir reports whether a path that passed the spelling check
// still ends up in the project's git directory: through a link, through a
// name the filesystem treats as ".git" that TouchesGitDir does not know, or
// because .git is a file naming a directory elsewhere in the project. It
// compares what is on disk, not names: resolved is the deepest directory on
// the way that exists, and each directory from there up to the project root
// is checked against the git directories.
func leadsIntoGitDir(projectRoot string, root string, resolved string, target string) bool {
	layout := resolveGitLayout(projectRoot)
	var gitDirs []os.FileInfo
	for _, dir := range []string{filepath.Join(projectRoot, ".git"), layout.GitDir, layout.CommonDir} {
		if info, err := os.Stat(dir); err == nil {
			gitDirs = append(gitDirs, info)
		}
	}
	if dotGit, err := os.Lstat(filepath.Join(projectRoot, ".git")); err == nil {
		gitDirs = append(gitDirs, dotGit)
	}
	if len(gitDirs) == 0 {
		return false
	}
	isGitDir := func(info os.FileInfo) bool {
		for _, gitDir := range gitDirs {
			if os.SameFile(info, gitDir) {
				return true
			}
		}
		return false
	}

	if info, err := os.Lstat(target); err == nil && isGitDir(info) {
		return true
	}
	for dir := resolved; !runtime.PathsEqual(dir, root) && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && isGitDir(info) {
			return true
		}
	}
	return false
}
