package workspace

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

// gitLayout locates the git directories behind a project checkout.
//
// In an ordinary clone .git is a directory and both fields name it. In a
// linked worktree or a submodule .git is a file that names the checkout's
// real git directory. Linked worktrees also share a common directory with
// the main checkout, and git reads info/exclude from there, so every
// worktree of a repository shares one exclude file.
type gitLayout struct {
	// GitDir is this checkout's own git directory.
	GitDir string
	// CommonDir is the repository's shared git directory. It equals GitDir
	// except in a linked worktree.
	CommonDir string
}

// resolveGitLayout reads the layout from disk without running git. A project
// with no .git at all is treated as an ordinary clone, so callers that
// create info/exclude get the conventional path.
func resolveGitLayout(projectRoot string) gitLayout {
	dotGit := filepath.Join(projectRoot, ".git")
	layout := gitLayout{GitDir: dotGit, CommonDir: dotGit}

	info, err := os.Lstat(dotGit)
	if err != nil || info.IsDir() {
		return layout
	}

	content, err := os.ReadFile(dotGit)
	if err != nil {
		return layout
	}
	gitDir, ok := parseGitDirFile(string(content))
	if !ok {
		return layout
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(projectRoot, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	layout.GitDir = gitDir
	layout.CommonDir = gitDir

	if common, err := os.ReadFile(filepath.Join(gitDir, "commondir")); err == nil {
		commonDir := strings.TrimSpace(string(common))
		if commonDir != "" {
			if !filepath.IsAbs(commonDir) {
				commonDir = filepath.Join(gitDir, commonDir)
			}
			layout.CommonDir = filepath.Clean(commonDir)
		}
	}
	return layout
}

// parseGitDirFile extracts the path from a .git file ("gitdir: <path>").
func parseGitDirFile(content string) (string, bool) {
	for _, line := range strings.Split(runtime.StripBOM(content), "\n") {
		line = strings.TrimSpace(line)
		if rest, ok := strings.CutPrefix(line, "gitdir:"); ok {
			rest = strings.TrimSpace(rest)
			return rest, rest != ""
		}
	}
	return "", false
}

// ExcludePath returns the info/exclude file git reads for this checkout.
func ExcludePath(projectRoot string) string {
	return filepath.Join(resolveGitLayout(projectRoot).CommonDir, "info", "exclude")
}

// MainWorktree returns the main checkout of the repository projectRoot
// belongs to, when projectRoot is a linked worktree. ok is false for an
// ordinary clone, a submodule, and a bare repository's worktree.
func MainWorktree(projectRoot string) (string, bool) {
	layout := resolveGitLayout(projectRoot)
	if layout.GitDir == layout.CommonDir {
		return "", false
	}
	main, ok := mainWorktreeOf(layout.CommonDir)
	if !ok || samePath(main, projectRoot) {
		return "", false
	}
	return main, true
}

// OtherWorktrees lists every other checkout that shares this repository's
// exclude file: the main checkout and each linked worktree, minus
// projectRoot itself. Worktrees whose directory is gone are skipped.
func OtherWorktrees(projectRoot string) []string {
	layout := resolveGitLayout(projectRoot)

	var roots []string
	if main, ok := mainWorktreeOf(layout.CommonDir); ok {
		roots = append(roots, main)
	}
	entries, err := os.ReadDir(filepath.Join(layout.CommonDir, "worktrees"))
	if err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			adminDir := filepath.Join(layout.CommonDir, "worktrees", entry.Name())
			content, err := os.ReadFile(filepath.Join(adminDir, "gitdir"))
			if err != nil {
				continue
			}
			// The file names the worktree's .git file; its parent is the root.
			dotGit := strings.TrimSpace(string(content))
			if dotGit == "" {
				continue
			}
			if !filepath.IsAbs(dotGit) {
				dotGit = filepath.Join(adminDir, dotGit)
			}
			roots = append(roots, filepath.Dir(filepath.Clean(dotGit)))
		}
	}

	var others []string
	for _, root := range roots {
		if samePath(root, projectRoot) {
			continue
		}
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			continue
		}
		others = append(others, root)
	}
	return others
}

// mainWorktreeOf returns the checkout whose .git directory is commonDir.
// A bare repository has none.
func mainWorktreeOf(commonDir string) (string, bool) {
	if filepath.Base(commonDir) != ".git" {
		return "", false
	}
	root := filepath.Dir(commonDir)
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return "", false
	}
	return root, true
}

// samePath compares two directories after resolving symlinks, so a path
// reached through a symlinked parent (macOS /tmp, for one) still matches the
// resolved path git records.
func samePath(left string, right string) bool {
	return runtime.PathsEqual(resolvePath(left), resolvePath(right))
}

func resolvePath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}
