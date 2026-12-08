package sources

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// NormalizeRepoURL reduces a git remote URL to "host/path", so the SSH and
// HTTPS forms of one repository compare equal:
//
//	git@github.com:acme/ai-team.git        -> github.com/acme/ai-team
//	https://github.com/acme/ai-team        -> github.com/acme/ai-team
//	ssh://git@github.com:22/acme/ai-team/  -> github.com/acme/ai-team
//
// The scheme, user, port, a trailing slash, and a trailing ".git" are
// dropped, and the host is lowercased. file:// URLs and plain paths name a
// directory, so they keep their path as written (including ".git", which is
// part of a bare repository's directory name).
func NormalizeRepoURL(raw string) string {
	url := strings.TrimSpace(raw)
	if url == "" {
		return ""
	}

	if rest, ok := strings.CutPrefix(url, "file://"); ok {
		return "file://" + cleanRepoPath(rest)
	}

	if scheme, rest, ok := strings.Cut(url, "://"); ok && scheme != "" {
		authority, path, _ := strings.Cut(rest, "/")
		return joinHostPath(authority, path)
	}

	// scp-like syntax: [user@]host:path. A Windows drive letter also has a
	// colon in second place, and a path with a slash before the colon is
	// just a path.
	if colon := strings.Index(url, ":"); colon > 0 && !isWindowsDrivePath(url) && !strings.ContainsAny(url[:colon], `/\`) {
		return joinHostPath(url[:colon], strings.TrimPrefix(url[colon+1:], "/"))
	}

	return cleanRepoPath(url)
}

// SameRepo reports whether two remote URLs name the same repository. Two
// empty URLs are not the same repository: nothing is known about either.
func SameRepo(left string, right string) bool {
	a, b := NormalizeRepoURL(left), NormalizeRepoURL(right)
	return a != "" && a == b
}

func joinHostPath(authority string, path string) string {
	if at := strings.LastIndex(authority, "@"); at >= 0 {
		authority = authority[at+1:]
	}
	// Drop a port, but leave a bracketed IPv6 address alone.
	if !strings.HasPrefix(authority, "[") {
		if host, _, ok := strings.Cut(authority, ":"); ok {
			authority = host
		}
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if path == "" {
		return strings.ToLower(authority)
	}
	return strings.ToLower(authority) + "/" + path
}

func cleanRepoPath(path string) string {
	// Not filepath.ToSlash: a Windows path must normalize the same way on
	// every platform that reads the lock.
	path = strings.ReplaceAll(strings.TrimSpace(path), `\`, "/")
	if len(path) > 1 {
		path = strings.TrimRight(path, "/")
	}
	return path
}

func isWindowsDrivePath(value string) bool {
	return len(value) >= 3 && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

// IsLocalURL reports whether a source URL names a path on a filesystem
// rather than a host: a file:// URL, an absolute or relative path, or a
// Windows drive path. Such a URL only works on machines that share that
// filesystem.
func IsLocalURL(raw string) bool {
	url := strings.TrimSpace(raw)
	if url == "" {
		return false
	}
	if strings.HasPrefix(url, "file://") {
		return true
	}
	if strings.Contains(url, "://") {
		return false
	}
	if isWindowsDrivePath(url) || strings.HasPrefix(url, "/") || strings.HasPrefix(url, ".") || strings.HasPrefix(url, "~") || strings.HasPrefix(url, `\\`) {
		return true
	}
	// scp-like "host:path" has a colon before any slash; anything else
	// with no scheme is a relative path.
	colon := strings.Index(url, ":")
	return colon <= 0 || strings.ContainsAny(url[:colon], `/\`)
}

// ValidName checks a source name. A name becomes a directory under csaw's
// sources folder and an argument on command lines, so it may not hold a
// path separator or a space, be "." or "..", or begin with a dash. Names
// read from a lock are checked with this too: a lock is someone else's
// file, and its names decide where csaw clones to.
func ValidName(name string) error {
	if name == "" {
		return errors.New("source name is required")
	}
	if strings.ContainsAny(name, `/\ `) || name == "." || name == ".." || strings.HasPrefix(name, "-") || hasControl(name) {
		return fmt.Errorf("invalid source name %q: a name may not hold a slash, a backslash, or a space, be . or .., or begin with a dash", name)
	}
	return nil
}

// IsCommitID reports whether value is a full git commit id: 40 hex digits,
// or 64 in a SHA-256 repository. csaw only ever records full ids, so
// anything else in a lock is not one csaw wrote and must not reach git,
// where a value beginning with a dash would be read as an option.
func IsCommitID(value string) bool {
	if len(value) != 40 && len(value) != 64 {
		return false
	}
	for _, char := range value {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

// ValidRef checks a branch, tag, or revision before it is passed to git.
// It is not git's full rule, only what keeps the value from being read as
// something else: no leading dash (an option), no whitespace or control
// characters, and no colon, which would turn it into a refspec and write a
// ref in the local checkout.
func ValidRef(ref string) error {
	if strings.HasPrefix(ref, "-") || hasControl(ref) || strings.ContainsFunc(ref, unicode.IsSpace) || strings.Contains(ref, ":") {
		return fmt.Errorf("invalid ref %q", ref)
	}
	return nil
}

// ValidCloneURL checks a URL before it is passed to git clone: it may not
// be empty, begin with a dash (git would read it as an option), hold
// whitespace or control characters, or name one of git's built-in helpers
// that do not fetch from a repository at all: "ext::" runs any command
// and "fd::" talks over inherited file descriptors. Other helpers
// ("codecommit::...") are programs the user installed and are left alone.
func ValidCloneURL(url string) error {
	if url == "" {
		return errors.New("source URL is required")
	}
	if strings.HasPrefix(url, "-") || hasControl(url) || strings.ContainsFunc(url, unicode.IsSpace) {
		return fmt.Errorf("invalid source URL %q", url)
	}
	// Compared without regard to case: on a case-insensitive filesystem
	// "EXT::" finds the same helper program.
	if helper, _, ok := strings.Cut(url, "::"); ok {
		switch strings.ToLower(helper) {
		case "ext", "fd":
			return fmt.Errorf("invalid source URL %q: %s:: does not name a repository", url, strings.ToLower(helper))
		}
	}
	return nil
}

func hasControl(value string) bool {
	return strings.ContainsFunc(value, unicode.IsControl)
}

// ShareableURL returns a remote URL as it may be written into a lock or a
// message: without credentials. An HTTP or HTTPS URL loses its whole user
// part, because a token is as often put there as a name; other schemes
// keep the user (ssh://git@host needs it) and lose only a password.
func ShareableURL(raw string) string {
	url := strings.TrimSpace(raw)
	scheme, rest, ok := strings.Cut(url, "://")
	if !ok || scheme == "" || strings.EqualFold(scheme, "file") {
		return url
	}
	authority, path, hasPath := strings.Cut(rest, "/")
	at := strings.LastIndex(authority, "@")
	if at < 0 {
		return url
	}
	user, host := authority[:at], authority[at+1:]
	switch strings.ToLower(scheme) {
	case "http", "https":
		user = ""
	default:
		user, _, _ = strings.Cut(user, ":")
	}
	if user != "" {
		host = user + "@" + host
	}
	if hasPath {
		host += "/" + path
	}
	return scheme + "://" + host
}

// URLHasPassword reports whether a URL carries a password in its user
// part, as in https://name:secret@host/path.
func URLHasPassword(raw string) bool {
	scheme, rest, ok := strings.Cut(strings.TrimSpace(raw), "://")
	if !ok || scheme == "" {
		return false
	}
	authority, _, _ := strings.Cut(rest, "/")
	at := strings.LastIndex(authority, "@")
	return at >= 0 && strings.Contains(authority[:at], ":")
}
