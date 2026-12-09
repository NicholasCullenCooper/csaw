package runtime

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// endedProcess returns the id of a process that has run and ended: what a
// temporary file left by a stopped csaw is named for.
func endedProcess(t *testing.T) int {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skipf("cannot find the test binary: %v", err)
	}
	command := exec.Command(self, "-test.run=^$")
	if err := command.Run(); err != nil {
		t.Skipf("cannot run a process to its end: %v", err)
	}
	return command.Process.Pid
}

func TestRemoveStaleTempsRemovesOnlyWhatAStoppedCsawLeft(t *testing.T) {
	gone := strconv.Itoa(endedProcess(t))
	self := strconv.Itoa(os.Getpid())
	parent := strconv.Itoa(os.Getppid())
	old := time.Now().Add(-2 * staleTempAge)

	cases := []struct {
		name    string
		file    string
		aged    bool
		removed bool
	}{
		{"its process has ended", ".state.json.csaw-tmp-" + gone + "-111", false, true},
		{"this process is writing it", ".state.json.csaw-tmp-" + self + "-222", false, false},
		{"another running process is writing it", ".state.json.csaw-tmp-" + parent + "-333", false, false},
		{"another running process, but older than any write", ".state.json.csaw-tmp-" + parent + "-444", true, true},
		{"an older csaw's name, just written", ".state.json.csaw-tmp-555", false, false},
		{"an older csaw's name, long left", ".state.json.csaw-tmp-666", true, true},
		{"a temporary file for another file", ".other.json.csaw-tmp-" + gone + "-777", false, false},
		{"a file of the user's with a similar name", "state.json.csaw-tmp-" + gone + "-888", false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, c.file)
			if err := os.WriteFile(path, []byte("half"), 0o644); err != nil {
				t.Fatal(err)
			}
			if c.aged {
				if err := os.Chtimes(path, old, old); err != nil {
					t.Fatal(err)
				}
			}
			RemoveStaleTemps(filepath.Join(dir, "state.json"))
			_, err := os.Lstat(path)
			if c.removed && !os.IsNotExist(err) {
				t.Fatalf("%s should be gone, stat err = %v", c.file, err)
			}
			if !c.removed && err != nil {
				t.Fatalf("%s should be left alone, stat err = %v", c.file, err)
			}
		})
	}
}

// A folder or a link with a temporary file's name is not one csaw made.
func TestRemoveStaleTempsLeavesWhatIsNotAPlainFile(t *testing.T) {
	dir := t.TempDir()
	name := ".state.json.csaw-tmp-" + strconv.Itoa(endedProcess(t)) + "-1"
	folder := filepath.Join(dir, name)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	RemoveStaleTemps(filepath.Join(dir, "state.json"))
	if _, err := os.Lstat(folder); err != nil {
		t.Fatalf("the folder should be left alone, stat err = %v", err)
	}
}

// A csaw killed between writing its temporary file and renaming it leaves
// the file. The next write to the same path takes it away.
func TestTheNextWriteRemovesTheTempFileAStoppedWriteLeft(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "AGENTS.md")
	left := filepath.Join(dir, ".AGENTS.md.csaw-tmp-"+strconv.Itoa(endedProcess(t))+"-4242")
	if err := os.WriteFile(left, []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(target, []byte("whole"), 0o644); err != nil {
		t.Fatalf("WriteFileAtomic() error = %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "AGENTS.md" {
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("the folder holds %v, want only AGENTS.md", names)
	}
}

func TestIsTempName(t *testing.T) {
	for name, want := range map[string]bool{
		".AGENTS.md.csaw-tmp-12-34": true,
		".AGENTS.md.csaw-tmp-1234":  true,
		"AGENTS.md.csaw-tmp-1234":   false,
		".AGENTS.md":                false,
		"AGENTS.md":                 false,
	} {
		if got := IsTempName(name); got != want {
			t.Errorf("IsTempName(%q) = %v, want %v", name, got, want)
		}
	}
}
