package main

import (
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
