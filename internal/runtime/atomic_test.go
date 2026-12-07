package runtime

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"
)

func TestWriteFileAtomicReplacesContentAndLeavesNoTempFile(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "state.json")

	if err := WriteFileAtomic(target, []byte("one"), 0o644); err != nil {
		t.Fatalf("first write: %v", err)
	}
	if err := WriteFileAtomic(target, []byte("two"), 0o644); err != nil {
		t.Fatalf("second write: %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "two" {
		t.Fatalf("content = %q, want %q", got, "two")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("directory holds %v, want only state.json", names)
	}
}

func TestWriteFileAtomicFailsWithoutTouchingTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "missing-dir", "state.json")

	if err := WriteFileAtomic(target, []byte("data"), 0o644); err == nil {
		t.Fatal("expected an error when the directory does not exist")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("target should not exist, stat err = %v", err)
	}
}

// A config file kept in a dotfiles repository is a symlink into it. Writing
// through the link must change the file it points at and leave the link in
// place; replacing the link with a regular file would quietly detach the
// two.
func TestWriteFileAtomicWritesThroughASymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "dotfiles", "config.yml")
	if err := os.MkdirAll(filepath.Dir(real), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "config.yml")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	if err := WriteFileAtomic(link, []byte("new"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic() error = %v", err)
	}

	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the symlink was replaced by a regular file")
	}
	if got, _ := os.ReadFile(real); string(got) != "new" {
		t.Fatalf("the file the link points at holds %q, want %q", got, "new")
	}
}

// A link whose target does not exist yet gets the target created.
func TestWriteFileAtomicCreatesTheTargetOfADanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "state.json")
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink("state.json", link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := WriteFileAtomic(link, []byte("data"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic() error = %v", err)
	}
	if got, _ := os.ReadFile(real); string(got) != "data" {
		t.Fatalf("target holds %q, want %q", got, "data")
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link should still be a link: %v", err)
	}
}

// A file the user has made private stays private when csaw rewrites it.
func TestWriteFileAtomicKeepsAnExistingFilesPermissions(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows has no owner-only permission bits to keep")
	}
	target := filepath.Join(t.TempDir(), "config.yml")
	if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(target, []byte("new"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic() error = %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Fatalf("permissions = %o, want the file's own 600", got)
	}

	// A new file gets what the caller asked for.
	fresh := filepath.Join(t.TempDir(), "state.json")
	if err := WriteFileAtomic(fresh, []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if info, err = os.Stat(fresh); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("new file permissions = %v (%v), want 640", info.Mode().Perm(), err)
	}
}
