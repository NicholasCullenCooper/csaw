package sources

import (
	"fmt"
	"strings"
)

// SignInError is a git failure that comes from the host not letting git
// in: no credentials, the wrong ones, or an account that cannot see the
// repository. csaw runs the user's own git and has no credentials of its
// own to add, so the error says where to look.
type SignInError struct {
	// URL is the repository, as it may be shown: without credentials.
	URL string
	Err error
}

func (e *SignInError) Error() string {
	return fmt.Sprintf("%v\ngit was not let in to %s. csaw runs your own git and adds no credentials of its own: once `git ls-remote %s` works in this shell (a credential helper, an SSH key, or a token your CI gives git), run this again",
		e.Err, e.URL, e.URL)
}

func (e *SignInError) Unwrap() error {
	return e.Err
}

// explainSignIn turns a git failure that is about signing in into a
// SignInError. Any other failure is returned as it is.
func explainSignIn(err error, url string) error {
	if err == nil || !isSignInFailure(err.Error()) {
		return err
	}
	return &SignInError{URL: ShareableURL(url), Err: err}
}

// UnreachableError is a failure to clone or fetch a source that is not a
// refused sign-in: the address is wrong, the repository is gone, or the
// network is down. Its text is git's, as it always was; the type is there
// so a program running csaw can tell it from a failure of csaw's own.
type UnreachableError struct {
	Err error
}

func (e *UnreachableError) Error() string { return e.Err.Error() }
func (e *UnreachableError) Unwrap() error { return e.Err }

// explainFetch names a failure of git clone or git fetch: a refused
// sign-in as a SignInError, anything else as an UnreachableError.
func explainFetch(err error, url string) error {
	if err == nil {
		return nil
	}
	if explained := explainSignIn(err, url); explained != err {
		return explained
	}
	return &UnreachableError{Err: err}
}

// isSignInFailure reports whether git's message says the host refused it,
// as opposed to the host being unreachable or the repository being in a
// state git will not touch. A repository a host says it cannot find
// counts: hosts answer that for one the account may not see.
func isSignInFailure(message string) bool {
	text := strings.ToLower(message)
	for _, sign := range []string{
		"could not read username",
		"could not read password",
		"terminal prompts disabled",
		"authentication failed",
		"access denied",
		"permission denied (publickey",
		"returned error: 401",
		"returned error: 403",
		"repository not found",
	} {
		if strings.Contains(text, sign) {
			return true
		}
	}
	return false
}
