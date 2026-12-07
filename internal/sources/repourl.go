package sources

import "strings"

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
