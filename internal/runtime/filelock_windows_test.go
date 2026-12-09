//go:build windows

package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

// Release on Windows closes the lock file and then removes it. That order
// is safe only because Windows will not remove a file some process still
// has open: if the next holder opened it in between, the removal fails and
// the file it holds stays. Were Go to open files so that they can be
// removed while open, the removal would go through under the next holder,
// and a third process could take a new file of the same name while the
// second still held the old one. This test is here to say so on the day
// that changes.
func TestALockFileThatIsOpenCannotBeRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "csaw.lock")
	file, err := openLockFile(path)
	if err != nil {
		t.Fatalf("open the lock file: %v", err)
	}
	defer file.Close()

	if err := os.Remove(path); err == nil {
		t.Fatal("a lock file that is open was removed: Release must stop removing it on Windows, or remove it while the lock is held")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the lock file is gone or cannot be read after the refused removal: %v", err)
	}
}
