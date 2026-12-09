package lock

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
)

func writeRawLock(t *testing.T, project string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(Path(project)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(project), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadRefusesALockFromANewerCsawAndSaysToUpgrade(t *testing.T) {
	project := t.TempDir()
	// A later format may well keep the fields this csaw knows. It is
	// still refused whole.
	writeRawLock(t, project, "version: 2\ntools: [claude]\nentries: []\n")

	_, found, err := Read(project)
	if err == nil {
		t.Fatal("Read accepted a lock of a version this csaw does not know")
	}
	if found {
		t.Fatal("a refused lock was reported as found")
	}
	for _, want := range []string{"newer csaw", "lock version 2", "reads version 1", "Upgrade csaw"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not say %q: %v", want, err)
		}
	}
}

func TestReadRefusesALockWithNoVersionItKnows(t *testing.T) {
	cases := map[string]string{
		"no version":       "tools: [claude]\nentries: []\n",
		"version zero":     "version: 0\nentries: []\n",
		"negative version": "version: -1\nentries: []\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			writeRawLock(t, project, content)
			_, _, err := Read(project)
			if err == nil {
				t.Fatal("Read accepted the lock")
			}
			if strings.Contains(err.Error(), "newer csaw") {
				t.Errorf("a lock with no usable version was called newer: %v", err)
			}
			if !strings.Contains(err.Error(), "unsupported lock version") {
				t.Errorf("error does not name the problem: %v", err)
			}
		})
	}
}

func TestReadIgnoresAFieldALaterCsawAdded(t *testing.T) {
	project := t.TempDir()
	// Fields are added to the format, never renamed: a csaw that
	// predates one reads the rest.
	writeRawLock(t, project, "version: 1\ntools: [claude]\nadded_later: true\nentries: []\n")
	file, found, err := Read(project)
	if err != nil || !found {
		t.Fatalf("Read() = found %v, error %v; a field this csaw does not know should be ignored", found, err)
	}
	if len(file.Tools) != 1 || file.Tools[0] != "claude" {
		t.Fatalf("the fields this csaw knows were not read: %+v", file)
	}
}

func TestSaveDoesNotWriteOverALockFromANewerCsaw(t *testing.T) {
	project := newGitProject(t)
	newer := "version: 2\ntools: [claude]\nsomething_new: true\nentries: []\n"
	writeRawLock(t, project, newer)

	err := Save(context.Background(), git.ExecGit{}, project, sampleLock())
	if !IsNewer(err) {
		t.Fatalf("Save() error = %v, want the refusal of a newer lock", err)
	}
	got, readErr := os.ReadFile(Path(project))
	if readErr != nil || string(got) != newer {
		t.Fatalf("the newer lock was changed: %q, %v", got, readErr)
	}
}

func TestSaveStillReplacesALockThatDoesNotParse(t *testing.T) {
	project := newGitProject(t)
	// Not a newer format, only a broken file: csaw use is how it is
	// written again.
	writeRawLock(t, project, "version: [this is not a lock\n")
	if err := Save(context.Background(), git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if _, found, err := Read(project); err != nil || !found {
		t.Fatalf("the lock was not written again: found %v, %v", found, err)
	}
}
