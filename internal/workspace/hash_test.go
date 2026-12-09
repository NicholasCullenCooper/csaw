package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

// Some paths csaw hashes come from a record in a project folder, which can
// name anything. A device was opened and read, and one that never ends
// (or a pipe nobody writes to) kept status, check, audit, and update from
// ever coming back.
func TestFileSHA256TakesOnlyAPlainFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "rule.md")
	if err := os.WriteFile(file, []byte("rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := ContentSHA256([]byte("rule"))
	if got, err := FileSHA256(file); err != nil || got != want {
		t.Fatalf("FileSHA256(a file) = %q, err %v", got, err)
	}
	for name, path := range map[string]string{
		"the null device": os.DevNull,
		"a folder":        dir,
		"nothing":         filepath.Join(dir, "gone"),
	} {
		if got, err := FileSHA256(path); err == nil {
			t.Errorf("FileSHA256(%s) = %q, want an error", name, got)
		}
	}

	link := filepath.Join(dir, "link.md")
	if err := os.Symlink(file, link); err != nil {
		t.Skipf("symbolic links are not allowed here: %v", err)
	}
	if got, err := FileSHA256(link); err != nil || got != want {
		t.Fatalf("FileSHA256(a link to a file) = %q, err %v", got, err)
	}
}
