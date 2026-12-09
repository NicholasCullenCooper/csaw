package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A team that keeps its context in a bare repository on a shared disk and
// adds it by path used to get a source with no profiles, and "unknown
// profile" from every mount. csaw now says what the path is and gives the
// command that works.
func TestE2ESourceAddSaysABareRepositoryNeedsAURL(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":  "backend:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions",
	})
	bare := filepath.FromSlash(strings.TrimPrefix(url, "file://"))

	_, err := env.runAllowError("source", "add", "team", bare)
	if err == nil || !strings.Contains(err.Error(), "bare git repository") || !strings.Contains(err.Error(), "csaw source add team "+url) {
		t.Fatalf("csaw source add should say the path is a bare repository and give the URL, got %v", err)
	}
	if out := env.run("source", "list"); strings.Contains(out, "team") {
		t.Fatalf("the bare repository was registered all the same:\n%s", out)
	}

	// The command it gives.
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "codex")
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("AGENTS.md = %q", got)
	}
}

// The shared disk's folder can have a space or a percent sign in its name.
// The command csaw gives has to be one word to a shell all the same, and
// has to work when it is run.
func TestE2ETheURLGivenForABareRepositoryWorksFromAFolderWithASpace(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":  "backend:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions",
	})
	bare := filepath.FromSlash(strings.TrimPrefix(url, "file://"))
	moved := filepath.Join(filepath.Dir(bare), "shared disk 100%", "team.git")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(bare, moved); err != nil {
		t.Fatal(err)
	}

	_, err := env.runAllowError("source", "add", "team", moved)
	if err == nil {
		t.Fatal("csaw source add took a bare repository as a folder")
	}
	_, given, found := strings.Cut(err.Error(), "csaw source add team ")
	if !found || !strings.HasPrefix(given, "file://") || strings.ContainsAny(given, " \t\n'\"") {
		t.Fatalf("the command csaw gives should end in one URL with no space in it, got %q", err.Error())
	}
	if !strings.HasSuffix(given, "/shared%20disk%20100%25/team.git") {
		t.Fatalf("the URL should spell the space and the percent sign as git reads them, got %q", given)
	}

	env.run("source", "add", "team", given)
	env.run("use", "team/backend", "--tools", "codex")
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("AGENTS.md = %q", got)
	}
}
