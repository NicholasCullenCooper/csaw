package runtime

import (
	"errors"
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

// A project can arrive with a link planted where csaw writes its state
// (.csaw/lock.yml pointing at a file in the user's home, say). The write
// must land in the project and leave whatever the link pointed at alone.
func TestWriteFileAtomicReplacesASymlinkInsteadOfWritingThroughIt(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside", "important.txt")
	if err := os.MkdirAll(filepath.Dir(outside), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("the user's file"), 0o600); err != nil {
		t.Fatal(err)
	}
	planted := filepath.Join(dir, "lock.yml")
	if err := os.Symlink(outside, planted); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	if err := WriteFileAtomic(planted, []byte("csaw state"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic() error = %v", err)
	}

	if got, _ := os.ReadFile(outside); string(got) != "the user's file" {
		t.Fatalf("the file the link pointed at was overwritten: %q", got)
	}
	info, err := os.Lstat(planted)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("the planted link should have been replaced by a regular file")
	}
	if got, _ := os.ReadFile(planted); string(got) != "csaw state" {
		t.Fatalf("the path holds %q, want what was written", got)
	}
}

// The user's own config kept in a dotfiles repository is a symlink into it.
// Writing through the link must change the file it points at and leave the
// link in place; replacing the link with a regular file would quietly
// detach the two.
func TestWriteFileAtomicThroughLinkWritesToWhatTheLinkPointsAt(t *testing.T) {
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

	if err := WriteFileAtomicThroughLink(link, []byte("new"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomicThroughLink() error = %v", err)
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
	if goruntime.GOOS != "windows" {
		if info, err := os.Stat(real); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("the file should keep its own permissions 600, got %v (%v)", info.Mode().Perm(), err)
		}
	}
}

// A link whose target does not exist yet gets the target created.
func TestWriteFileAtomicThroughLinkCreatesTheTargetOfADanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "state.json")
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink("state.json", link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := WriteFileAtomicThroughLink(link, []byte("data"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomicThroughLink() error = %v", err)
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

func TestReadFileNoLink(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain.json")
	if err := os.WriteFile(plain, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadFileNoLink(plain); err != nil || string(got) != "{}" {
		t.Fatalf("a plain file: %q, %v", got, err)
	}
	if _, err := ReadFileNoLink(filepath.Join(dir, "missing.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
	if _, err := ReadFileNoLink(dir); !errors.Is(err, ErrNotPlainFile) {
		t.Fatalf("a folder: %v", err)
	}
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(plain, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if got, err := ReadFileNoLink(link); !errors.Is(err, ErrNotPlainFile) || got != nil {
		t.Fatalf("a link was read: %q, %v", got, err)
	}
}
