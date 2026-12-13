package sources

import (
	"errors"
	"testing"
)

func TestExplainFetchTellsARefusedSignInFromASourceThatIsNotThere(t *testing.T) {
	if err := explainFetch(nil, "https://example.com/acme/ai.git"); err != nil {
		t.Fatalf("explainFetch(nil) = %v", err)
	}

	refused := errors.New("fatal: Authentication failed for 'https://example.com/acme/ai.git/'")
	var signIn *SignInError
	var unreachable *UnreachableError
	if err := explainFetch(refused, "https://example.com/acme/ai.git"); !errors.As(err, &signIn) || errors.As(err, &unreachable) {
		t.Errorf("a refused sign-in came back as %T: %v", err, err)
	}

	for _, message := range []string{
		"fatal: unable to access 'https://example.com/acme/ai.git/': Could not resolve host: example.com",
		"fatal: '/srv/git/ai.git' does not appear to be a git repository",
		"ssh: connect to host example.com port 22: Connection refused",
	} {
		gits := errors.New(message)
		err := explainFetch(gits, "https://example.com/acme/ai.git")
		if !errors.As(err, &unreachable) || errors.As(err, &signIn) {
			t.Errorf("%q came back as %T", message, err)
			continue
		}
		// The words are git's, and the error under it is still git's.
		if err.Error() != message || !errors.Is(err, gits) {
			t.Errorf("explainFetch changed the message: %q", err)
		}
	}
}
