package lock

import (
	"fmt"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// Validate checks that a lock holds nothing csaw should refuse to act on.
// A lock is read from the project, which may be a branch someone else
// wrote: its source names decide where csaw clones to, and its URLs, refs,
// and commits are handed to git. Each is checked here before any of that
// happens, and `csaw audit` reports a failure as lock.invalid.
func Validate(file File) error {
	described := make(map[string]bool, len(file.Sources))
	for _, source := range file.Sources {
		if err := sources.ValidName(source.Name); err != nil {
			return err
		}
		if described[source.Name] {
			return fmt.Errorf("source %s is described twice", source.Name)
		}
		described[source.Name] = true

		if source.URL != "" {
			if err := sources.ValidCloneURL(source.URL); err != nil {
				return fmt.Errorf("source %s: %w", source.Name, err)
			}
			if sources.URLHasPassword(source.URL) {
				return fmt.Errorf("source %s: its URL holds a password, which a committed lock would publish; take it out of the URL and change the password", source.Name)
			}
		}
		if err := sources.ValidRef(source.RefRequested); err != nil {
			return fmt.Errorf("source %s: %w", source.Name, err)
		}
		if source.RefResolved != "" && !sources.IsCommitID(source.RefResolved) {
			return fmt.Errorf("source %s: ref_resolved %q is not a full commit id", source.Name, source.RefResolved)
		}
	}

	used := make(map[string]bool, len(file.Sources))
	for _, entry := range file.Entries {
		used[entry.Source] = true
		for _, path := range []string{entry.Path, entry.SourcePath} {
			if !insidePath(path) {
				return fmt.Errorf("entry path %q leaves the directory it belongs in", path)
			}
		}
	}
	for _, source := range file.Sources {
		// A source no file comes from would still be cloned by csaw sync,
		// and no policy check would have looked at it.
		if !used[source.Name] {
			return fmt.Errorf("source %s is described but no file comes from it", source.Name)
		}
	}
	return nil
}

// insidePath reports whether a path recorded in a lock is relative and
// stays below where it starts. Lock paths are written with forward slashes
// on every platform; a backslash is treated as a separator too, so the
// check holds on Windows.
func insidePath(path string) bool {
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
