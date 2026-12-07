package fork

import (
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
}

// Fork copies a file from one source into another.
// qualifiedPath is "source/relative/path" (e.g., "team/agents/base.md").
// into is the target source name.
// protectedPaths is a map of qualified paths the source has marked as protected;
// forking a protected file is refused.
func Fork(qualifiedPath string, into string, catalog []sources.CatalogSource, protectedPaths map[string]bool) (Result, error) {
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

	if fromRoot == "" {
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
	fromPath := filepath.Join(fromRoot, filepath.FromSlash(relativePath))
	if _, err := os.Stat(fromPath); err != nil {
		return Result{}, fmt.Errorf("file not found: %s", fromPath)
	}
	if resolved, inside, err := workspace.RegularFileInside(fromRoot, fromPath); err != nil {
		return Result{}, fmt.Errorf("cannot fork %q: %w", qualifiedPath, err)
	} else if !inside {
		return Result{}, fmt.Errorf("cannot fork %q: it is a link to %s, outside source %q", qualifiedPath, resolved, sourceName)
	}

	intoPath, err := workspace.SourcePath(intoRoot, relativePath)
	if err != nil {
		return Result{}, err
	}
	if err := os.MkdirAll(filepath.Dir(intoPath), 0o755); err != nil {
		return Result{}, err
	}

	content, err := os.ReadFile(fromPath)
	if err != nil {
		return Result{}, err
	}
	if err := runtime.WriteFileAtomic(intoPath, content, 0o644); err != nil {
		return Result{}, err
	}

	return Result{
		FromSource:   sourceName,
		FromPath:     fromPath,
		IntoSource:   into,
		IntoPath:     intoPath,
		RelativePath: relativePath,
	}, nil
}
