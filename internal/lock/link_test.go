package lock

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
)

// The lock arrives through git, which can carry a link in its place. csaw
// never writes one. A link is not read: it can lead to a file outside the
// project, or to a device whose content never ends, and status, sync and
// audit all read the lock before anything else.
func TestReadTakesTheLockOnlyFromAPlainFile(t *testing.T) {
	project := newGitProject(t)
	outside := filepath.Join(t.TempDir(), "lock.yml")
	valid := fmt.Sprintf("version: %d\ntools: [claude]\nentries: []\n", Version)
	if err := os.WriteFile(outside, []byte(valid), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(Path(project)), 0o755); err != nil {
		t.Fatal(err)
	}

	targets := []struct{ name, target string }{
		{"a lock outside the project", outside},
		{"the null device", os.DevNull},
		{"nothing", filepath.Join(project, "gone")},
	}
	for _, tc := range targets {
		os.Remove(Path(project))
		if err := os.Symlink(tc.target, Path(project)); err != nil {
			t.Skipf("symbolic links are not allowed here: %v", err)
		}
		_, found, err := Read(project)
		if err == nil || found || !strings.Contains(err.Error(), "is a link or a folder") {
			t.Errorf("Read(a link to %s) = found %v, %v; want it refused as a link", tc.name, found, err)
		}
		if IsNewer(err) {
			t.Errorf("Read(a link to %s) was taken for a newer lock", tc.name)
		}
	}

	// csaw use is how the lock is written again: the link is replaced by
	// a file, and what it pointed at is left alone.
	os.Remove(Path(project))
	if err := os.Symlink(outside, Path(project)); err != nil {
		t.Fatal(err)
	}
	if err := Save(context.Background(), git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() over a link error = %v", err)
	}
	if info, err := os.Lstat(Path(project)); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the lock is still not a plain file: %v, %v", info, err)
	}
	if _, found, err := Read(project); err != nil || !found {
		t.Fatalf("Read() after Save() = found %v, %v", found, err)
	}
	if got, err := os.ReadFile(outside); err != nil || string(got) != valid {
		t.Fatalf("the file the link pointed at was changed: %q, %v", got, err)
	}
}

func TestReadRefusesAFolderWhereTheLockGoes(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(Path(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, found, err := Read(project); err == nil || found {
		t.Fatalf("Read(a folder) = found %v, %v", found, err)
	}
}
