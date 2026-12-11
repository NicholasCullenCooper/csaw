package fork

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type Result struct {
	FromSource   string
	FromPath     string
	IntoSource   string
	IntoPath     string
	RelativePath string
	// Unchanged is true when the target source already held the same
	// file, so nothing was written.
	Unchanged bool
}

// Fork copies a file from one source into another.
// qualifiedPath is "source/relative/path" (e.g., "team/agents/base.md").
// into is the target source name.
// protectedPaths is a map of qualified paths the source has marked as protected;
// forking a protected file is refused.
//
// A file the target source already has at that path is never written
// over: it is the reader's own, possibly an earlier fork with their edits
// in it and not yet committed. The same bytes are left as they are and
// reported as Unchanged; different ones stop the fork.
func Fork(qualifiedPath string, into string, catalog []sources.CatalogSource, protectedPaths map[string]bool) (Result, error) {
	return forkFile(qualifiedPath, into, catalog, protectedPaths, nil, false, false)
}

// Check is Fork without the write: it answers whether the fork would go
// through, and what it would write where.
func Check(qualifiedPath string, into string, catalog []sources.CatalogSource, protectedPaths map[string]bool) (Result, error) {
	return forkFile(qualifiedPath, into, catalog, protectedPaths, nil, false, true)
}

// CheckContent is ForkContent without the write.
func CheckContent(qualifiedPath string, into string, catalog []sources.CatalogSource, protectedPaths map[string]bool, content []byte) (Result, error) {
	return forkFile(qualifiedPath, into, catalog, protectedPaths, content, true, true)
}

// ForkContent is Fork with the file's bytes given rather than read from the
// source: the copy mounted in a project, with the edits made to it there.
// The source need not hold the file any more, or be registered.
func ForkContent(qualifiedPath string, into string, catalog []sources.CatalogSource, protectedPaths map[string]bool, content []byte) (Result, error) {
	return forkFile(qualifiedPath, into, catalog, protectedPaths, content, true, false)
}

func forkFile(qualifiedPath string, into string, catalog []sources.CatalogSource, protectedPaths map[string]bool, given []byte, mounted bool, checkOnly bool) (Result, error) {
	parts := strings.SplitN(qualifiedPath, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return Result{}, fmt.Errorf("invalid qualified path %q: expected source/path", qualifiedPath)
	}
	sourceName, relativePath := parts[0], parts[1]

	if sourceName == into {
		return Result{}, fmt.Errorf("source and target are the same: %s", sourceName)
	}

	if protectedPaths[qualifiedPath] {
		return Result{}, fmt.Errorf("cannot fork %q: source %q marks this file as protected", qualifiedPath, sourceName)
	}

	var fromRoot, intoRoot string
	for _, entry := range catalog {
		if entry.Name == sourceName {
			fromRoot = entry.Root
		}
		if entry.Name == into {
			intoRoot = entry.Root
		}
	}

	if fromRoot == "" && !mounted {
		return Result{}, fmt.Errorf("source %q not found", sourceName)
	}
	if intoRoot == "" {
		return Result{}, fmt.Errorf("target source %q not found", into)
	}

	// The path is typed by the user, but both ends are repositories other
	// people can push to. The file must be a file of the source it is
	// forked from, not a link to somewhere else on this machine, and the
	// copy must land inside the target source.
	if !workspace.InsideRel(relativePath) || workspace.TouchesGitDir(relativePath) {
		return Result{}, fmt.Errorf("invalid qualified path %q: %q is not a path inside a source", qualifiedPath, relativePath)
	}
	fromPath := ""
	content := given
	if !mounted {
		fromPath = filepath.Join(fromRoot, filepath.FromSlash(relativePath))
		if _, err := os.Stat(fromPath); err != nil {
			return Result{}, fmt.Errorf("file not found: %s", fromPath)
		}
		if resolved, inside, err := workspace.RegularFileInside(fromRoot, fromPath); err != nil {
			return Result{}, fmt.Errorf("cannot fork %q: %w", qualifiedPath, err)
		} else if !inside {
			return Result{}, fmt.Errorf("cannot fork %q: it is a link to %s, outside source %q", qualifiedPath, resolved, sourceName)
		}
		read, err := os.ReadFile(fromPath)
		if err != nil {
			return Result{}, err
		}
		content = read
	}

	intoPath, err := workspace.SourcePath(intoRoot, relativePath)
	if err != nil {
		return Result{}, err
	}
	result := Result{
		FromSource:   sourceName,
		FromPath:     fromPath,
		IntoSource:   into,
		IntoPath:     intoPath,
		RelativePath: relativePath,
	}
	switch have, err := runtime.ReadFileNoLink(intoPath); {
	case err == nil && bytes.Equal(have, content):
		result.Unchanged = true
		return result, nil
	case err == nil:
		return Result{}, fmt.Errorf("source %q already has %s, and it is not the same file. csaw fork does not write over a file of yours: compare it with %s, and if you want this one in its place remove %s and fork again", into, relativePath, qualifiedPath, intoPath)
	case !errors.Is(err, os.ErrNotExist):
		return Result{}, fmt.Errorf("source %q has something at %s that csaw will not write over: %w", into, relativePath, err)
	}
	if checkOnly {
		return result, nil
	}
	if err := os.MkdirAll(filepath.Dir(intoPath), 0o755); err != nil {
		return Result{}, err
	}
	if err := runtime.WriteFileAtomic(intoPath, content, 0o644); err != nil {
		return Result{}, err
	}
	return result, nil
}
