package mount

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// CheckSourceFile reports whether a file csaw is about to read from a
// source is a plain file that is really inside that source.
//
// A source is a git repository, and a repository can hold a link to
// anywhere: "rules/notes.md" pointing at a key in the reader's home
// directory. Read through, its content would be copied into the project,
// where the AI tool takes it for context. A link that stays inside its
// source (CLAUDE.md pointing at AGENTS.md) is the author's own arrangement
// and is read as the file it points at.
//
// fullPath is where the file is on disk and sourceRel is its path inside
// the source; the source's directory is what is left of fullPath without
// sourceRel. label names the file in the error.
func CheckSourceFile(label string, fullPath string, sourceRel string) error {
	root, ok := sourceRootOf(fullPath, sourceRel)
	if !ok {
		// Nothing says where the source begins (a record written
		// before csaw kept that), so only a file that is no link is
		// taken.
		link, err := os.Lstat(fullPath)
		if err != nil {
			return fmt.Errorf("%s: source file is not readable: %w", label, err)
		}
		switch {
		case link.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%s is a link, and csaw cannot tell whether it stays inside its source. Mount again with csaw use <profile>", label)
		case !link.Mode().IsRegular():
			return fmt.Errorf("%s is not a file, so csaw cannot mount it", label)
		}
		return nil
	}

	if workspace.TouchesGitDir(runtime.NormalizeRegistryPath(sourceRel)) {
		return fmt.Errorf("%s is one of git's own files and not the source's, so csaw does not mount it", label)
	}
	resolved, inside, err := workspace.RegularFileInside(root, fullPath)
	switch {
	case err != nil && resolved != "":
		return fmt.Errorf("%s is not a file, so csaw cannot mount it", label)
	case err != nil:
		return fmt.Errorf("%s: source file is not readable: %w", label, err)
	case !inside:
		return fmt.Errorf("%s is a link to %s, outside its source. csaw mounts only files that are inside the source: copy the file into the source, or add the directory it is in as a source of its own", label, resolved)
	}
	return nil
}

// CheckRecordedSource reports whether a source file a mount record names
// may be read: a plain file inside one of roots, the directories that hold
// the sources registered on this machine.
//
// The record is a file in the project (.csaw-stash/mount-state.json), and
// a project can come from somewhere else with one already in it: an
// unpacked archive, a folder copied from another machine. Such a record can
// name any file its reader is able to open as the source of a mounted
// path, and a command that takes the file again from its source would copy
// it into the project. CheckSourceFile does not see that, because it takes
// the source's directory from the same record. A file in a source's .git
// directory is not inside the source, as for RegularFileInside.
func CheckRecordedSource(roots []string, relativePath string, fullPath string) error {
	for _, root := range roots {
		if root == "" {
			continue
		}
		if _, inside, err := workspace.RegularFileInside(root, fullPath); err == nil && inside {
			return nil
		}
	}
	return fmt.Errorf("%s is on record as mounted from %s, which is not a file in a source registered on this machine, so csaw will not read it. If the source was removed or moved, mount again with csaw use <profile>. If this folder came with its .csaw-stash from somewhere else, that record is not this machine's: csaw unmount takes the mount out", relativePath, fullPath)
}

// recordedIn is CheckRecordedSource for one mount record, as repair takes
// it. A record with no source path (generated content) has nothing to
// read.
func recordedIn(roots []string) func(workspace.MountedStateEntry) error {
	return func(entry workspace.MountedStateEntry) error {
		if entry.SourcePath == "" {
			return nil
		}
		return CheckRecordedSource(roots, entry.RelativePath, entry.SourcePath)
	}
}

// sourceRootOf returns the directory fullPath is in once sourceRel is taken
// off its end.
func sourceRootOf(fullPath string, sourceRel string) (string, bool) {
	rel := filepath.FromSlash(runtime.NormalizeRegistryPath(sourceRel))
	if rel == "" {
		return "", false
	}
	clean := filepath.Clean(fullPath)
	suffix := string(filepath.Separator) + rel
	if !strings.HasSuffix(clean, suffix) {
		return "", false
	}
	return strings.TrimSuffix(clean, suffix), true
}
