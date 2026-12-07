package mount

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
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
	resolved, err := filepath.EvalSymlinks(fullPath)
	if err != nil {
		return fmt.Errorf("%s: source file is not readable: %w", label, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return fmt.Errorf("%s: source file is not readable: %w", label, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file, so csaw cannot mount it", label)
	}

	root, ok := sourceRootOf(fullPath, sourceRel)
	if !ok {
		// Nothing says where the source begins (a record written
		// before csaw kept that), so only a file that is no link is
		// taken.
		if link, err := os.Lstat(fullPath); err != nil || !link.Mode().IsRegular() {
			return fmt.Errorf("%s is a link, and csaw cannot tell whether it stays inside its source. Mount again with csaw use <profile>", label)
		}
		return nil
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("%s: source file is not readable: %w", label, err)
	}
	if !runtime.PathStartsWith(resolved, resolvedRoot) {
		return fmt.Errorf("%s is a link to %s, outside its source. csaw mounts only files that are inside the source: copy the file into the source, or add the directory it is in as a source of its own", label, resolved)
	}
	return nil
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
