package workspace

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// checkIgnoreLine matches one line of `git check-ignore -v`:
// "<source>:<linenum>:<pattern>\t<pathname>". The source may itself hold a
// colon (a Windows drive letter), so the line number anchors the split.
var checkIgnoreLine = regexp.MustCompile(`^(.+?):(\d+):(.*)\t`)

// IsGitIgnored reports whether something other than csaw already hides
// relativePath from git: a .gitignore in the project, or the user's global
// ignore file. An entry in git's info/exclude does not count, because that
// is where csaw writes its own entries. It returns false on any error (not
// a git repository, say) so callers default to adding an exclude entry.
func IsGitIgnored(projectRoot string, relativePath string) bool {
	source, _, ok := checkIgnore(projectRoot, relativePath)
	if !ok {
		return false
	}
	return !isExcludeFile(projectRoot, source)
}

// GitIgnoreSource returns which file and pattern is causing a path to be
// ignored, for use in user-facing messages. Returns empty strings if the
// path is not ignored or on error.
func GitIgnoreSource(projectRoot string, relativePath string) (file string, pattern string) {
	source, pattern, ok := checkIgnore(projectRoot, relativePath)
	if !ok {
		return "", ""
	}
	return source, pattern
}

// checkIgnore runs `git check-ignore -v` and returns the file and pattern
// that ignore relativePath. ok is false when the path is not ignored.
func checkIgnore(projectRoot string, relativePath string) (source string, pattern string, ok bool) {
	cmd := exec.Command("git", "check-ignore", "-v", relativePath)
	cmd.Dir = projectRoot

	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	// Exit code 1 means not ignored; any other failure is treated the same.
	if err := cmd.Run(); err != nil {
		return "", "", false
	}

	match := checkIgnoreLine.FindStringSubmatch(strings.TrimRight(stdout.String(), "\r\n"))
	if match == nil {
		return "", "", false
	}
	return match[1], strings.TrimSpace(match[3]), true
}

// isExcludeFile reports whether source, as git printed it, is this
// checkout's info/exclude file. In a linked worktree or a submodule that
// file lives outside the project's .git path, so the resolved location is
// compared as well as the conventional suffix.
func isExcludeFile(projectRoot string, source string) bool {
	if strings.HasSuffix(filepath.ToSlash(source), ".git/info/exclude") {
		return true
	}
	candidate := source
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(projectRoot, candidate)
	}
	excludePath, err := ExcludePath(projectRoot)
	return err == nil && samePath(candidate, excludePath)
}
