package lock

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A program that runs csaw tells a lock csaw cannot read from any other
// failure by the error's type, which becomes the code lock.invalid.
func TestTextThatIsNotALockIsInvalid(t *testing.T) {
	_, err := Parse([]byte("version: 1\nsources: [\n"))
	var invalid *InvalidError
	if !errors.As(err, &invalid) {
		t.Fatalf("Parse() error = %v, want an InvalidError", err)
	}
	if !strings.HasPrefix(err.Error(), "parse: ") || IsConflict(err) || IsNewer(err) {
		t.Errorf("Parse() error = %q; want the parser's words, and neither a conflict nor a newer lock", err)
	}

	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, DirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(root), []byte("version: 1\nsources: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err = Read(root)
	if !errors.As(err, &invalid) || !strings.HasPrefix(err.Error(), Path(root)+": parse: ") {
		t.Fatalf("Read() error = %v, want an InvalidError that names the file", err)
	}
}

// A lock from a newer csaw and one git could not merge are their own
// kinds: what to do about each is different.
func TestANewerLockAndAConflictedLockAreNotCalledInvalid(t *testing.T) {
	var invalid *InvalidError
	if _, err := Parse([]byte("version: 99\n")); err == nil || errors.As(err, &invalid) || !IsNewer(err) {
		t.Errorf("Parse() of a newer lock: %v", err)
	}
	if _, err := Parse([]byte("version: 1\n<<<<<<< HEAD\ntools: [claude]\n=======\ntools: [codex]\n>>>>>>> other\n")); err == nil || errors.As(err, &invalid) || !IsConflict(err) {
		t.Errorf("Parse() of a conflicted lock: %v", err)
	}
}
