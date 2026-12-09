package workspace

import (
	"errors"
	"fmt"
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
//
// That file is the one thing csaw writes outside a project: a linked
// worktree, a submodule, and a checkout made with --separate-git-dir keep
// their git directory elsewhere. The .git file that says where is part of
// the project, so it is not taken on trust. ExcludePath fails when the
// directory it names cannot be this checkout's, and when the file would
// land outside both the project and that directory.
func ExcludePath(projectRoot string) (string, error) {
	layout, err := trustedGitLayout(projectRoot)
	if err != nil {
		return "", err
	}
	path := filepath.Join(layout.CommonDir, "info", "exclude")

	at := resolveExisting(filepath.Dir(path))
	if !runtime.PathStartsWith(at, resolveExisting(layout.CommonDir)) && !runtime.PathStartsWith(at, resolveExisting(projectRoot)) {
		return "", fmt.Errorf("git's exclude file for this checkout would be written in %s, which is outside the project and its git directory; csaw will not write there", at)
	}
	return path, nil
}

// trustedGitLayout is resolveGitLayout for callers that go on to read or
// write in the git directory. A git directory inside the project needs no
// checking: whatever it is, csaw stays in the project. One outside has to
// be this checkout's own.
func trustedGitLayout(projectRoot string) (gitLayout, error) {
	layout := resolveGitLayout(projectRoot)
	common := resolveExisting(layout.CommonDir)
	if runtime.PathStartsWith(common, resolveExisting(projectRoot)) {
		return layout, nil
	}

	gitDir := resolveExisting(layout.GitDir)
	if !runtime.PathsEqual(gitDir, common) {
		// A linked worktree. Its own git directory sits inside the
		// shared one and names the worktree back; nothing in the
		// project can forge either.
		if !runtime.PathStartsWith(gitDir, common) {
			return layout, notThisCheckouts(projectRoot, gitDir, fmt.Sprintf("it claims to share %s without being inside it", common))
		}
		if back, ok := worktreeNamedBy(gitDir); !ok || !samePath(back, projectRoot) {
			return layout, notThisCheckouts(projectRoot, gitDir, "it does not name this checkout as its worktree")
		}
		return layout, nil
	}
	if reason := whyNotOwnGitDir(projectRoot, gitDir); reason != "" {
		return layout, notThisCheckouts(projectRoot, gitDir, reason)
	}
	return layout, nil
}

func notThisCheckouts(projectRoot string, gitDir string, reason string) error {
	return fmt.Errorf("%s names %s as its git directory, but %s. csaw hides what it mounts by writing info/exclude in the git directory, and will not write to one that is not this checkout's. If you moved a worktree, run git worktree repair",
		filepath.Join(projectRoot, ".git"), gitDir, reason)
}

// whyNotOwnGitDir checks a git directory outside the project against what
// git records about the checkout it serves, and returns why it cannot be
// this one's, or "" when it can.
//
// A worktree's git directory names its checkout in a "gitdir" file and a
// submodule's names it in core.worktree; those must match. A directory made
// with git init --separate-git-dir records nothing, so it is accepted
// unless it is plainly someone else's: not a git directory at all, a bare
// repository, or the .git of another checkout.
func whyNotOwnGitDir(projectRoot string, gitDir string) string {
	if back, ok := worktreeNamedBy(gitDir); ok {
		if samePath(back, projectRoot) {
			return ""
		}
		return fmt.Sprintf("it is the git directory of the worktree at %s", back)
	}

	worktree, bare := readCoreConfig(filepath.Join(gitDir, "config"))
	if worktree != "" {
		if !filepath.IsAbs(worktree) {
			worktree = filepath.Join(gitDir, worktree)
		}
		if samePath(worktree, projectRoot) {
			return ""
		}
		return fmt.Sprintf("its core.worktree is %s", filepath.Clean(worktree))
	}

	if info, err := os.Stat(filepath.Join(gitDir, "HEAD")); err != nil || !info.Mode().IsRegular() {
		return "it is not a git directory"
	}
	if bare {
		return "it is a bare repository, which has no checkout"
	}
	if strings.EqualFold(filepath.Base(gitDir), ".git") {
		return fmt.Sprintf("it is the git directory of %s", filepath.Dir(gitDir))
	}
	return ""
}

// worktreeNamedBy reads the "gitdir" file git keeps in a linked worktree's
// git directory. The file holds the path of that worktree's .git file; the
// worktree is its parent.
func worktreeNamedBy(gitDir string) (string, bool) {
	content, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
	if err != nil {
		return "", false
	}
	dotGit := strings.TrimSpace(runtime.StripBOM(string(content)))
	if dotGit == "" {
		return "", false
	}
	if !filepath.IsAbs(dotGit) {
		dotGit = filepath.Join(gitDir, dotGit)
	}
	return filepath.Dir(filepath.Clean(dotGit)), true
}

// readCoreConfig reads core.worktree and core.bare from a git config file.
// It is not a full parser: it knows sections, comments, and quoted values,
// which is what git writes for these two keys. Includes are not followed.
func readCoreConfig(path string) (worktree string, bare bool) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	section := ""
	for _, line := range strings.Split(runtime.StripBOM(string(content)), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			end := strings.IndexByte(line, ']')
			if end < 0 {
				section = ""
				continue
			}
			section = strings.ToLower(strings.TrimSpace(line[1:end]))
			line = strings.TrimSpace(line[end+1:]) // git allows "[core] bare = true"
		}
		if section != "core" || line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		key, value, hasValue := strings.Cut(line, "=")
		value = gitConfigValue(value)
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "worktree":
			worktree = value
		case "bare":
			// A key with no value is true.
			switch strings.ToLower(value) {
			case "true", "yes", "on", "1":
				bare = true
			default:
				bare = !hasValue
			}
		}
	}
	return worktree, bare
}

// gitConfigValue undoes git's quoting of a config value: surrounding
// whitespace and a trailing comment are dropped, double quotes group, and a
// backslash escapes the next character.
func gitConfigValue(raw string) string {
	var value strings.Builder
	quoted := false
	kept := 0 // length up to the last character that was not trailing space
	chars := []rune(strings.TrimSpace(raw))
	for index := 0; index < len(chars); index++ {
		char := chars[index]
		switch {
		case char == '\\' && index+1 < len(chars):
			index++
			switch chars[index] {
			case 'n':
				value.WriteRune('\n')
			case 't':
				value.WriteRune('\t')
			default:
				value.WriteRune(chars[index])
			}
			kept = value.Len()
		case char == '"':
			quoted = !quoted
			kept = value.Len()
		case !quoted && (char == '#' || char == ';'):
			return value.String()[:kept]
		default:
			value.WriteRune(char)
			if quoted || (char != ' ' && char != '\t') {
				kept = value.Len()
			}
		}
	}
	return value.String()[:kept]
}

// resolveExisting resolves the symlinks in a path that may not exist yet:
// the part that exists is resolved, and the rest is kept as written.
func resolveExisting(path string) string {
	path = filepath.Clean(path)
	rest := ""
	for dir := path; ; dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(resolved, rest)
		}
		if dir == filepath.Dir(dir) {
			return path
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// MainWorktree returns the main checkout of the repository projectRoot
// belongs to, when projectRoot is a linked worktree. ok is false for an
// ordinary clone, a submodule, and a bare repository's worktree.
func MainWorktree(projectRoot string) (string, bool) {
	layout, err := trustedGitLayout(projectRoot)
	if err != nil || layout.GitDir == layout.CommonDir {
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
	layout, err := trustedGitLayout(projectRoot)
	if err != nil {
		return nil
	}

	roots, _ := worktreeRoots(layout.CommonDir)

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

// worktreeRoots lists the checkouts git records for the repository whose
// shared git directory is commonDir: the main checkout, when there is one,
// and the folder of each linked worktree, whether or not that folder is
// there now. readable is false when a linked worktree's record could not
// be read, so the list may be short.
func worktreeRoots(commonDir string) (roots []string, readable bool) {
	readable = true
	if main, ok := mainWorktreeOf(commonDir); ok {
		roots = append(roots, main)
	}
	entries, err := os.ReadDir(filepath.Join(commonDir, "worktrees"))
	if err != nil {
		return roots, errors.Is(err, os.ErrNotExist)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		adminDir := filepath.Join(commonDir, "worktrees", entry.Name())
		content, err := os.ReadFile(filepath.Join(adminDir, "gitdir"))
		if err != nil {
			readable = false
			continue
		}
		// The file names the worktree's .git file; its parent is the root.
		dotGit := strings.TrimSpace(string(content))
		if dotGit == "" {
			readable = false
			continue
		}
		if !filepath.IsAbs(dotGit) {
			dotGit = filepath.Join(adminDir, dotGit)
		}
		roots = append(roots, filepath.Dir(filepath.Clean(dotGit)))
	}
	return roots, readable
}

// EveryWorktreePresent reports whether each checkout git records for
// projectRoot's repository is on disk now. A worktree on a drive that is
// not attached, or one deleted by hand and not yet pruned, makes it false:
// what such a worktree has mounted cannot be read.
func EveryWorktreePresent(projectRoot string) bool {
	layout, err := trustedGitLayout(projectRoot)
	if err != nil {
		return false
	}
	roots, readable := worktreeRoots(layout.CommonDir)
	if !readable {
		return false
	}
	for _, root := range roots {
		if info, err := os.Stat(root); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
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
