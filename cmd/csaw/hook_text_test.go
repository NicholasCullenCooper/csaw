package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// The text of a file is put in front of the agent only when it is the
// content the lock records: a file changed since the sync, one that is not
// text, and one too long to give are all left for the agent to read.
func TestLockedTextIsOnlyWhatTheLockRecords(t *testing.T) {
	project := t.TempDir()
	write := func(name string, content []byte) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(project, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
		return workspace.ContentSHA256(content)
	}

	hash := write("AGENTS.md", []byte("the locked instructions"))
	if got := lockedText(project, "AGENTS.md", hash, 1000); got != "the locked instructions" {
		t.Fatalf("lockedText = %q", got)
	}
	if got := lockedText(project, "AGENTS.md", hash, 5); got != "" {
		t.Fatalf("a file longer than the limit gave %q", got)
	}
	if got := lockedText(project, "AGENTS.md", "", 1000); got != "" {
		t.Fatalf("a file the lock has no hash for gave %q", got)
	}
	if got := lockedText(project, "missing.md", hash, 1000); got != "" {
		t.Fatalf("a missing file gave %q", got)
	}

	// Somebody writes the file again between the sync and the read.
	write("AGENTS.md", []byte("something else entirely"))
	if got := lockedText(project, "AGENTS.md", hash, 1000); got != "" {
		t.Fatalf("a file that is not what the lock records gave %q", got)
	}

	for name, content := range map[string][]byte{
		"binary.md":  []byte("text\x00more"),
		"notutf8.md": {0xff, 0xfe, 'a'},
	} {
		if got := lockedText(project, name, write(name, content), 1000); got != "" {
			t.Fatalf("%s, which is not text, gave %q", name, got)
		}
	}

	// A folder where the file should be.
	if err := os.Mkdir(filepath.Join(project, "dir.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := lockedText(project, "dir.md", hash, 1000); got != "" {
		t.Fatalf("a folder gave %q", got)
	}
	if strings.Contains(lockedText(project, "AGENTS.md", hash, 1000), "else") {
		t.Fatal("lockedText gave text the lock does not record")
	}
}
