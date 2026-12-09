package git

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
)

type Git interface {
	Run(ctx context.Context, cwd string, args ...string) (string, error)
}

// CloneArgs is the git command csaw uses for every clone it makes. It turns
// off line-ending conversion in the clone, so a repository's files are the
// same bytes on every platform and hash the same in every lock. Git for
// Windows otherwise checks text files out with CRLF, and a hash recorded on
// macOS or Linux would never match there. A .gitattributes in the
// repository that asks for particular line endings still applies, equally
// everywhere. The "--" keeps a URL that begins with a dash from being read
// as an option.
func CloneArgs(url string, dir string) []string {
	return []string{"clone", "-c", "core.autocrlf=false", "-c", "core.eol=lf", "--", url, dir}
}

type ExecGit struct{}

func (ExecGit) Run(ctx context.Context, cwd string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	if cwd != "" {
		cmd.Dir = cwd
	}

	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	output := strings.TrimSpace(stdout.String())
	if err != nil {
		// Go's own words for this are `exec: "git": executable file not
		// found in $PATH`, which reads as a fault in csaw.
		if errors.Is(err, exec.ErrNotFound) {
			return output, &execError{message: "git was not found on this machine's PATH. csaw runs git for everything it does with a source: install git, then run this again"}
		}
		message := strings.TrimSpace(stderr.String())
		if message == "" {
			message = err.Error()
		}
		return output, &execError{message: message}
	}

	return output, nil
}

type execError struct {
	message string
}

func (e *execError) Error() string {
	return e.message
}
