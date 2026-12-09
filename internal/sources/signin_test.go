package sources

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

// failingGit fails the git commands whose first argument it names, with
// the message git would print.
type failingGit struct {
	fail map[string]string
}

func (g failingGit) Run(_ context.Context, _ string, args ...string) (string, error) {
	if message, ok := g.fail[args[0]]; ok {
		return "", errors.New(message)
	}
	return "", nil
}

// A password in a source's URL would be written to ~/.csaw/config.yml in
// plain text, a file people keep in a dotfiles repository, and from there
// into what csaw prints. csaw does not take one.
func TestAddRefusesAURLThatHoldsAPassword(t *testing.T) {
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	manager := Manager{Paths: paths}

	err := manager.Add(Source{Name: "team", Kind: KindRemote, URL: "https://dev:s3cret@git.example.com/org/team.git"})
	if err == nil {
		t.Fatal("Add() took a URL that holds a password")
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("the refusal repeats the password: %v", err)
	}
	if !strings.Contains(err.Error(), "password") || !strings.Contains(err.Error(), "team") {
		t.Fatalf("the refusal should name the source and the reason: %v", err)
	}
	cfg, loadErr := manager.Load()
	if loadErr != nil {
		t.Fatalf("Load() error = %v", loadErr)
	}
	if len(cfg.Sources) != 0 {
		t.Fatalf("a refused source was registered: %#v", cfg.Sources)
	}
	if content, readErr := os.ReadFile(paths.Config); readErr == nil && strings.Contains(string(content), "s3cret") {
		t.Fatalf("the password reached config.yml:\n%s", content)
	}

	// A name alone is not a password, and neither is the user of an SSH URL.
	for _, url := range []string{
		"https://dev@git.example.com/org/one.git",
		"ssh://git@git.example.com/org/two.git",
		"git@git.example.com:org/three.git",
	} {
		name := strings.TrimSuffix(filepath.Base(url), ".git")
		if err := manager.Add(Source{Name: name, Kind: KindRemote, URL: url}); err != nil {
			t.Errorf("Add(%s) error = %v", url, err)
		}
	}
}

// A config written by an earlier csaw, or by hand, may still hold one. It
// is loaded, and every command says so without repeating it.
func TestValidateConfigWarnsAboutAPasswordInAURL(t *testing.T) {
	warnings := ValidateConfig(Config{Sources: []Source{
		{Name: "team", Kind: KindRemote, URL: "https://dev:s3cret@git.example.com/org/team.git"},
		{Name: "open", Kind: KindRemote, URL: "https://git.example.com/org/open.git"},
	}})
	if len(warnings) != 1 {
		t.Fatalf("ValidateConfig() = %q, want one warning", warnings)
	}
	if !strings.Contains(warnings[0], `"team"`) || !strings.Contains(warnings[0], "password") {
		t.Fatalf("the warning should name the source and the reason: %s", warnings[0])
	}
	if strings.Contains(warnings[0], "s3cret") {
		t.Fatalf("the warning repeats the password: %s", warnings[0])
	}
}

func TestSignInFailureIsToldFromOtherGitFailures(t *testing.T) {
	cases := map[string]bool{
		"fatal: could not read Username for 'https://git.example.com': terminal prompts disabled":                     true,
		"fatal: could not read Password for 'https://dev@git.example.com': No such device or address":                 true,
		"remote: authentication required\nfatal: Authentication failed for 'https://git.example.com/org/team.git/'":   true,
		"remote: HTTP Basic: Access denied\nfatal: Authentication failed for 'https://git.example.com/org/team.git/'": true,
		"fatal: unable to access 'https://git.example.com/org/team.git/': The requested URL returned error: 403":      true,
		"git@git.example.com: Permission denied (publickey).\nfatal: Could not read from remote repository.":          true,
		"remote: Repository not found.\nfatal: repository 'https://git.example.com/org/team.git/' not found":          true,
		"fatal: unable to access 'https://git.example.com/org/team.git/': Could not resolve host: git.example.com":    false,
		"fatal: unable to access 'http://127.0.0.1:1/team.git/': Failed to connect to 127.0.0.1 port 1 after 0 ms":    false,
		"fatal: destination path 'team' already exists and is not an empty directory.":                                false,
		"error: Your local changes to the following files would be overwritten by merge":                              false,
		"fatal: unable to access 'https://git.example.com/org/team.git/': The requested URL returned error: 500":      false,
		"fatal: Remote branch nope not found in upstream origin":                                                      false,
	}
	for message, want := range cases {
		if got := isSignInFailure(message); got != want {
			t.Errorf("isSignInFailure(%q) = %v, want %v", message, got, want)
		}
	}
}

// git's own message for a host that wants a sign-in says nothing about
// csaw. The error csaw returns keeps it and adds what to check.
func TestPullExplainsAFailedSignIn(t *testing.T) {
	denied := "fatal: could not read Username for 'https://git.example.com': terminal prompts disabled"
	for name, command := range map[string]string{"clone": "clone", "fetch": "fetch"} {
		t.Run(name, func(t *testing.T) {
			paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
			manager := Manager{Paths: paths, Git: failingGit{fail: map[string]string{command: denied}}}
			if err := manager.Add(Source{Name: "team", Kind: KindRemote, URL: "https://dev@git.example.com/org/team.git"}); err != nil {
				t.Fatalf("Add() error = %v", err)
			}
			if command == "fetch" {
				// A checkout that is already there is fetched, not cloned.
				if err := os.MkdirAll(filepath.Join(paths.Sources, "team"), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			err := manager.Pull(context.Background(), "team", false)
			var signIn *SignInError
			if !errors.As(err, &signIn) {
				t.Fatalf("Pull() error = %v, want a SignInError", err)
			}
			text := err.Error()
			if !strings.Contains(text, denied) {
				t.Errorf("git's own message is gone: %s", text)
			}
			if !strings.Contains(text, "git ls-remote https://git.example.com/org/team.git") {
				t.Errorf("the error should say what to check, without the user part of the URL: %s", text)
			}
		})
	}
}

func TestPullLeavesOtherGitFailuresAsTheyAre(t *testing.T) {
	down := "fatal: unable to access 'https://git.example.com/org/team.git/': Could not resolve host: git.example.com"
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	manager := Manager{Paths: paths, Git: failingGit{fail: map[string]string{"clone": down}}}
	if err := manager.Add(Source{Name: "team", Kind: KindRemote, URL: "https://git.example.com/org/team.git"}); err != nil {
		t.Fatalf("Add() error = %v", err)
	}
	err := manager.Pull(context.Background(), "team", false)
	if err == nil || err.Error() != down {
		t.Fatalf("Pull() error = %v, want git's message and nothing more", err)
	}
}

// A command reads the config several times. A warning about it is worth
// saying once.
func TestAConfigWarningIsSaidOncePerCommand(t *testing.T) {
	warning := "a warning only this test makes"
	// The set lasts as long as the process, so a second run of this test in
	// one process (go test -count=2) would find its own warnings in it.
	warnedMu.Lock()
	delete(warned, warning)
	delete(warned, warning+", and another")
	warnedMu.Unlock()
	if !firstTime(warning) {
		t.Fatal("the first time was not the first")
	}
	if firstTime(warning) {
		t.Fatal("the same warning would be printed twice")
	}
	if !firstTime(warning + ", and another") {
		t.Fatal("a different warning was taken for the same one")
	}
}
