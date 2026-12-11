package lock

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
)

// conflictedLock is a lock as git leaves it when two branches changed the
// same lines: both versions, between git's markers.
func conflictedLock() string {
	return fmt.Sprintf(`version: %d
<<<<<<< HEAD
generated_at: "2026-01-02T03:04:05Z"
=======
generated_at: "2026-01-03T03:04:05Z"
>>>>>>> other
tools:
  - claude
entries: []
`, Version)
}

func TestReadNamesALockGitCouldNotMerge(t *testing.T) {
	project := t.TempDir()
	writeRawLock(t, project, conflictedLock())

	_, found, err := Read(project)
	if err == nil || found {
		t.Fatalf("Read() = found %v, %v; want the conflicted lock refused", found, err)
	}
	if !IsConflict(err) {
		t.Fatalf("Read() error is not a conflict: %v", err)
	}
	if IsNewer(err) {
		t.Errorf("a conflicted lock was taken for a newer one: %v", err)
	}
	for _, want := range []string{Path(project), "could not merge", "git checkout --theirs " + RelPath, "--ours", "git add " + RelPath, "csaw sync"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
	if strings.Contains(err.Error(), "yaml") {
		t.Errorf("the error is the parser's, not the problem's: %v", err)
	}
}

func TestReadKeepsWindowsLineEndingsInAConflictedLock(t *testing.T) {
	project := t.TempDir()
	writeRawLock(t, project, strings.ReplaceAll(conflictedLock(), "\n", "\r\n"))

	if _, _, err := Read(project); !IsConflict(err) {
		t.Fatalf("Read() of a conflicted lock with CRLF line endings = %v; want a conflict", err)
	}
}

func TestParseNamesAConflictInALockThatIsNotTheProjects(t *testing.T) {
	_, err := Parse([]byte(conflictedLock()))
	if !IsConflict(err) {
		t.Fatalf("Parse() error = %v; want a conflict", err)
	}
	if !strings.Contains(err.Error(), "this lock") {
		t.Errorf("the error names a file it was not read from: %v", err)
	}
}

func TestABrokenLockWithoutMarkersIsNotCalledAConflict(t *testing.T) {
	cases := map[string]string{
		"not yaml":            "version: 1\ntools: [claude\n",
		"only an opening":     "version: 1\n<<<<<<< HEAD\nentries: []\n",
		"a value with arrows": fmt.Sprintf("version: %d\ntools: [claude]\nentries:\n  - path: \"<<<<<<< x\"\n    source: team\n", Version),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			writeRawLock(t, project, content)
			if _, _, err := Read(project); IsConflict(err) {
				t.Fatalf("Read() called it a merge conflict: %v", err)
			}
		})
	}
}

func TestSaveLeavesALockGitCouldNotMergeAsItIs(t *testing.T) {
	project := t.TempDir()
	writeRawLock(t, project, conflictedLock())

	err := Save(context.Background(), git.ExecGit{}, project, sampleLock())
	if !IsConflict(err) {
		t.Fatalf("Save() over a conflicted lock = %v; want it refused as a conflict", err)
	}
	got, readErr := os.ReadFile(Path(project))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != conflictedLock() {
		t.Fatalf("Save() wrote over the lock git is waiting on:\n%s", got)
	}
}
