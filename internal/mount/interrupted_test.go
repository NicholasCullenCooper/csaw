package mount

import (
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// stopAt overwrites what it is asked about until it is asked about path,
// where it panics. That is as near as a test gets to csaw being killed in
// the middle of a mount: nothing after that point runs, the last write of
// the mount state included.
type stopAt struct{ path string }

func (r stopAt) Resolve(conflict Conflict) (ConflictAction, error) {
	if conflict.RelativePath == r.path {
		panic("stopped here")
	}
	return ConflictOverwrite, nil
}

func applyUntilStopped(t *testing.T, run func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("the mount ran to the end; the test needs it stopped part-way")
		}
	}()
	run()
}

// refuse fails the mount at the first file it is asked about.
type refuse struct{}

func (refuse) Resolve(Conflict) (ConflictAction, error) {
	return "", errors.New("nobody to ask")
}

// remember records what csaw asked about and overwrites.
type remember struct{ asked *[]Conflict }

func (r remember) Resolve(conflict Conflict) (ConflictAction, error) {
	*r.asked = append(*r.asked, conflict)
	return ConflictOverwrite, nil
}

// ruleEntry adds rules/<name> to the fixture's source and returns the entry
// that mounts it at .claude/rules/<name>.
func ruleEntry(t *testing.T, sourceFile string, name string, content string) SourceEntry {
	t.Helper()
	path := filepath.Join(filepath.Dir(sourceFile), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return SourceEntry{
		SourceName:    "team",
		RelativePath:  ".claude/rules/" + name,
		QualifiedPath: "team/rules/" + name,
		FullPath:      path,
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s should not exist (err %v)", path, err)
	}
}

// csaw wrote the mount state once, after the last file. Stopped before
// that, it had no record of the files it had written, the next mount took
// them for the project's own and set them aside, and unmount "restored"
// them: csaw's files were left in the project for good.
func TestAMountStoppedPartWayLeavesNoFilesBehind(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "from the source\n")
	last := ruleEntry(t, sourceFile, "z.md", "from the source\n")
	entries := []SourceEntry{first, last}
	mine := writeProjectFile(t, project, ".claude/rules/z.md", "my own\n")

	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, entries, stopAt{path: last.RelativePath})
	})
	placed := filepath.Join(project, ".claude", "rules", "a.md")
	if got := readOrFail(t, placed); got != "from the source\n" {
		t.Fatalf("the test needs a.md placed before the stop, got %q", got)
	}

	// The user runs the mount again, then takes it out.
	result, err := Apply(project, paths, entries, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Stashed != 1 {
		t.Fatalf("only the project's own z.md is set aside; csaw's a.md is csaw's: %#v", result)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}

	mustNotExist(t, placed)
	if got := readOrFail(t, mine); got != "my own\n" {
		t.Fatalf("the project's own file = %q", got)
	}
	mustNotExist(t, workspace.StashDir(project))
}

// A path that held the project's file is recorded as mounted before csaw's
// copy goes in. Stopped right after, unmount still knows to take the copy
// out and put the original back.
func TestAMountStoppedPartWayStillPutsBackWhatItSetAside(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "from the source\n")
	last := ruleEntry(t, sourceFile, "z.md", "from the source\n")
	mineA := writeProjectFile(t, project, ".claude/rules/a.md", "my own a\n")
	mineZ := writeProjectFile(t, project, ".claude/rules/z.md", "my own z\n")

	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, []SourceEntry{first, last}, stopAt{path: last.RelativePath})
	})
	if got := readOrFail(t, mineA); got != "from the source\n" {
		t.Fatalf("the test needs a.md mounted over before the stop, got %q", got)
	}

	result, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if result.Restored != 1 {
		t.Fatalf("Unmount() = %#v, want the one original back", result)
	}
	if got := readOrFail(t, mineA); got != "my own a\n" {
		t.Fatalf("a.md = %q, want the project's own file back", got)
	}
	if got := readOrFail(t, mineZ); got != "my own z\n" {
		t.Fatalf("z.md = %q, and it was never mounted over", got)
	}
	mustNotExist(t, workspace.StashDir(project))
}

// Records are written ahead of the files. A mount that fails takes back
// the records of what it never wrote, and leaves no stash folder behind
// when nothing ended up mounted.
func TestAFailedMountTakesBackTheRecordsOfFilesItNeverPlaced(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "from the source\n")
	last := ruleEntry(t, sourceFile, "z.md", "from the source\n")
	writeProjectFile(t, project, ".claude/rules/a.md", "my own\n")

	if _, err := Apply(project, paths, []SourceEntry{first, last}, refuse{}); err == nil {
		t.Fatalf("Apply() should fail when nobody can answer")
	}

	mustNotExist(t, filepath.Join(project, ".claude", "rules", "z.md"))
	state, err := workspace.ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	if len(state.Entries) != 0 {
		t.Fatalf("nothing was placed, so nothing should be recorded: %#v", state.Entries)
	}
	mustNotExist(t, workspace.StashDir(project))
}

// The sources a mount wrote were collected and then dropped on the way
// out, so a mount added to an existing one kept the old commit on record
// for a source it had just taken newer files from.
func TestApplyNamesTheSourcesItWrote(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	result, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(result.Sources) != 1 || result.Sources[0] != "team" {
		t.Fatalf("Apply() Sources = %v, want [team]", result.Sources)
	}
}

// An unmount that stopped part-way had already put originals back and
// dropped their records, but the mount state still listed their paths. Run
// again, it took the restored originals for csaw's copies: one with the
// source's bytes was deleted, one that differed was moved off as "edits".
func TestUnmountStoppedPartWayCanBeRunAgain(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops unmount with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	project, paths, _, sourceFile := copyFixture(t)
	same := ruleEntry(t, sourceFile, "a.md", "same on both sides\n")
	differs := ruleEntry(t, sourceFile, "b.md", "from the source\n")
	stuck := ruleEntry(t, sourceFile, "c.md", "from the source\n")
	stuck.RelativePath = "locked/c.md" // sorts after the two rules

	mineSame := writeProjectFile(t, project, ".claude/rules/a.md", "same on both sides\n")
	mineDiffers := writeProjectFile(t, project, ".claude/rules/b.md", "my own\n")

	if _, err := Apply(project, paths, []SourceEntry{same, differs, stuck}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	locked := filepath.Join(project, "locked")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	if _, err := Unmount(project, Selection{}); err == nil {
		t.Fatalf("the test needs unmount to fail at locked/c.md")
	}
	if got := readOrFail(t, mineDiffers); got != "my own\n" {
		t.Fatalf("the test needs b.md restored before the failure, got %q", got)
	}

	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	result, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("second Unmount() error = %v", err)
	}
	if len(result.KeptModified) != 0 {
		t.Fatalf("the user's own files were taken for edited copies: %v", result.KeptModified)
	}
	if got := readOrFail(t, mineSame); got != "same on both sides\n" {
		t.Fatalf("a.md = %q", got)
	}
	if got := readOrFail(t, mineDiffers); got != "my own\n" {
		t.Fatalf("b.md = %q", got)
	}
	mustNotExist(t, filepath.Join(locked, "c.md"))
	mustNotExist(t, workspace.StashDir(project))
}

// What a run killed between two steps leaves on disk, built by hand.
func TestUnmountFinishesWhatAStoppedRunLeftAside(t *testing.T) {
	store := workspace.FileStateStore{}

	t.Run("an original set aside with nothing mounted in its place comes back", func(t *testing.T) {
		project, _, _, _ := copyFixture(t)
		target := writeProjectFile(t, project, "AGENTS.md", "my own\n")
		if err := workspace.StashFile(store, project, "AGENTS.md", ""); err != nil {
			t.Fatalf("StashFile() error = %v", err)
		}
		if err := os.Remove(target); err != nil {
			t.Fatalf("Remove() error = %v", err)
		}

		result, err := Unmount(project, Selection{})
		if err != nil {
			t.Fatalf("Unmount() error = %v", err)
		}
		if result.Restored != 1 {
			t.Fatalf("Unmount() = %#v", result)
		}
		if got := readOrFail(t, target); got != "my own\n" {
			t.Fatalf("AGENTS.md = %q", got)
		}
		mustNotExist(t, workspace.StashDir(project))
	})

	t.Run("an original copied aside but never removed is left as it is", func(t *testing.T) {
		project, _, _, _ := copyFixture(t)
		target := writeProjectFile(t, project, "AGENTS.md", "my own\n")
		if err := workspace.StashFile(store, project, "AGENTS.md", ""); err != nil {
			t.Fatalf("StashFile() error = %v", err)
		}

		result, err := Unmount(project, Selection{})
		if err != nil {
			t.Fatalf("Unmount() error = %v", err)
		}
		if result.Restored != 0 || len(result.NotRestored) != 0 {
			t.Fatalf("Unmount() = %#v", result)
		}
		if got := readOrFail(t, target); got != "my own\n" {
			t.Fatalf("AGENTS.md = %q", got)
		}
		mustNotExist(t, workspace.StashDir(project))
	})

	t.Run("an original whose path now holds something else waits and is reported", func(t *testing.T) {
		project, _, _, _ := copyFixture(t)
		target := writeProjectFile(t, project, "AGENTS.md", "my own\n")
		if err := workspace.StashFile(store, project, "AGENTS.md", ""); err != nil {
			t.Fatalf("StashFile() error = %v", err)
		}
		writeProjectFile(t, project, "AGENTS.md", "written since\n")

		result, err := Unmount(project, Selection{})
		if err != nil {
			t.Fatalf("Unmount() error = %v", err)
		}
		if len(result.NotRestored) != 1 || result.NotRestored[0] != "AGENTS.md" {
			t.Fatalf("Unmount() = %#v, want AGENTS.md reported as not restored", result)
		}
		if got := readOrFail(t, target); got != "written since\n" {
			t.Fatalf("the file written since was overwritten: %q", got)
		}
		if got := readOrFail(t, filepath.Join(workspace.StashDir(project), "AGENTS.md")); got != "my own\n" {
			t.Fatalf("the original left the stash: %q", got)
		}
	})
}

// In symlink mode an editor that saves by writing a new file over the old
// name leaves a plain file where csaw's link was. Unmount wrote the
// original straight over it, and the edits existed nowhere.
func TestUnmountKeepsAPlainFileSavedOverAMountedLink(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}
	project, paths, entry, _ := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "my own\n")

	if _, err := ApplyWithOptions(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}, ApplyOptions{Mode: ModeSymlink}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	saveOverLink(t, target, "an hour of edits\n")

	result, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(result.KeptModified) != 1 {
		t.Fatalf("Unmount() = %#v, want the edited file kept", result)
	}
	if got := readOrFail(t, result.KeptModified[0]); got != "an hour of edits\n" {
		t.Fatalf("the kept file holds %q", got)
	}
	if got := readOrFail(t, target); got != "my own\n" {
		t.Fatalf("the original should be back at its path, got %q", got)
	}
}

// The same file, met by a mount instead of an unmount: it is kept, the
// link goes back, and there is nothing to ask.
func TestMountingAgainKeepsAPlainFileSavedOverAMountedLink(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}
	project, paths, entry, _ := copyFixture(t)
	target := filepath.Join(project, ".claude", "rules", "go.md")
	options := ApplyOptions{Mode: ModeSymlink}

	if _, err := ApplyWithOptions(project, paths, []SourceEntry{entry}, mustNotAsk{t}, options); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	saveOverLink(t, target, "an hour of edits\n")

	result, err := ApplyWithOptions(project, paths, []SourceEntry{entry}, mustNotAsk{t}, options)
	if err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if len(result.KeptModified) != 1 || result.Stashed != 0 {
		t.Fatalf("Apply() = %#v, want the edited file kept and nothing set aside as an original", result)
	}
	if got := readOrFail(t, result.KeptModified[0]); got != "an hour of edits\n" {
		t.Fatalf("the kept file holds %q", got)
	}
	if info, err := os.Lstat(target); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link should be back (err %v)", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, target)
}

func saveOverLink(t *testing.T, target string, content string) {
	t.Helper()
	temp := target + ".editor-tmp"
	if err := os.WriteFile(temp, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.Rename(temp, target); err != nil {
		t.Fatalf("Rename() error = %v", err)
	}
}

// Something csaw did not place sits where an original has to go back: here
// a folder. Unmount used to fail on it, or write over it. Now the original
// waits in the stash, the path stays on record, and a later unmount
// finishes the job.
func TestUnmountLeavesAnOriginalAsideWhileItsPathIsTaken(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "my own\n")
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}

	result, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(result.NotRestored) != 1 || result.NotRestored[0] != ".claude/rules/go.md" {
		t.Fatalf("Unmount() = %#v, want the path reported", result)
	}
	if got := readOrFail(t, filepath.Join(workspace.StashDir(project), ".claude", "rules", "go.md")); got != "my own\n" {
		t.Fatalf("the original left the stash: %q", got)
	}

	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	result, err = Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("second Unmount() error = %v", err)
	}
	if result.Restored != 1 {
		t.Fatalf("second Unmount() = %#v", result)
	}
	if got := readOrFail(t, target); got != "my own\n" {
		t.Fatalf("restored content = %q", got)
	}
	mustNotExist(t, workspace.StashDir(project))
}

// The three kinds of file in the way end differently when mounted over, so
// csaw has to be able to tell the user which one it is.
func TestAConflictSaysWhoseFileIsInTheWay(t *testing.T) {
	t.Run("the project's own file", func(t *testing.T) {
		project, paths, entry, _ := copyFixture(t)
		writeProjectFile(t, project, ".claude/rules/go.md", "my own\n")
		var asked []Conflict
		if _, err := Apply(project, paths, []SourceEntry{entry}, remember{&asked}); err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if len(asked) != 1 || asked[0].MountedFrom != "" || asked[0].KeptAsEdit {
			t.Fatalf("asked = %#v", asked)
		}
	})

	t.Run("another source's file, untouched", func(t *testing.T) {
		project, paths, entry, sourceFile := copyFixture(t)
		if _, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t}); err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		other := ruleEntry(t, sourceFile, "other.md", "from another source\n")
		other.SourceName, other.RelativePath = "personal", entry.RelativePath
		var asked []Conflict
		if _, err := Apply(project, paths, []SourceEntry{other}, remember{&asked}); err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if len(asked) != 1 || asked[0].MountedFrom != "team" || asked[0].KeptAsEdit {
			t.Fatalf("asked = %#v", asked)
		}
	})

	t.Run("another source's file, edited since", func(t *testing.T) {
		project, paths, entry, sourceFile := copyFixture(t)
		if _, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t}); err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		writeProjectFile(t, project, ".claude/rules/go.md", "v1\nand my edits\n")
		other := ruleEntry(t, sourceFile, "other.md", "from another source\n")
		other.SourceName, other.RelativePath = "personal", entry.RelativePath
		var asked []Conflict
		result, err := Apply(project, paths, []SourceEntry{other}, remember{&asked})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		if len(asked) != 1 || asked[0].MountedFrom != "" || !asked[0].KeptAsEdit {
			t.Fatalf("asked = %#v", asked)
		}
		if len(result.KeptModified) != 1 {
			t.Fatalf("Apply() = %#v, want the edited file kept", result)
		}
	})
}

// Checking comes before removing: a mount that cannot be placed is found
// out while the old one is still there.
func TestCheckFindsATargetThatLeavesTheProject(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}
	project, _, entry, _ := copyFixture(t)
	if err := Check(project, []SourceEntry{entry}); err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(project, ".claude")); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if err := Check(project, []SourceEntry{entry}); err == nil {
		t.Fatalf("Check() should refuse a target folder that is a link out of the project")
	}
	entries, err := os.ReadDir(elsewhere)
	if err != nil || len(entries) != 0 {
		t.Fatalf("Check() wrote something: %v, %v", entries, err)
	}
}

// A mount that replaces a file it had already mounted with a newer one
// records the new hash at the end. Stopped before that, the refreshed file
// no longer matches its record. Running the mount again sets that right:
// the file is what csaw would write, so nothing is kept as an edit.
func TestARefreshStoppedPartWayIsSetRightByRunningItAgain(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "v1\n")
	last := ruleEntry(t, sourceFile, "z.md", "v1\n")
	entries := []SourceEntry{first, last}
	if _, err := Apply(project, paths, entries, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	// The source moves on and gains a file. The project has one of its
	// own at that path, so the second mount has something to ask about.
	for _, entry := range entries {
		if err := os.WriteFile(entry.FullPath, []byte("v2\n"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}
	added := ruleEntry(t, sourceFile, "zz.md", "v2\n")
	entries = append(entries, added)
	mine := writeProjectFile(t, project, ".claude/rules/zz.md", "my own\n")
	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, entries, stopAt{path: added.RelativePath})
	})
	placed := filepath.Join(project, ".claude", "rules", "a.md")
	if got := readOrFail(t, placed); got != "v2\n" {
		t.Fatalf("the test needs a.md refreshed before the stop, got %q", got)
	}

	result, err := Apply(project, paths, entries, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("Apply() again error = %v", err)
	}
	for _, kept := range result.KeptModified {
		if filepath.Base(kept) == "a.md" {
			t.Fatalf("csaw's own refreshed file was kept as an edit: %v", result.KeptModified)
		}
	}
	removed, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(removed.KeptModified) != 0 {
		t.Fatalf("nothing was edited after the second run, but unmount kept %v", removed.KeptModified)
	}
	mustNotExist(t, placed)
	if got := readOrFail(t, mine); got != "my own\n" {
		t.Fatalf("the project's own file = %q", got)
	}
}

// csaw hides each mounted path from git with a line in .git/info/exclude.
// Unmount took a path out of the mount state first and its line out of the
// exclude file second. Stopped in between, nothing remembered the line: it
// stayed for good, and the user's own file, back at that path, was hidden
// from git. The line now goes before the record does.
func TestUnmountStoppedAtTheExcludeFileLeavesNoLineBehind(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	entry := ruleEntry(t, sourceFile, "a.md", "from the source\n")
	mine := writeProjectFile(t, project, ".claude/rules/a.md", "my own\n")
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	excludePath := filepath.Join(project, ".git", "info", "exclude")
	hidden := readOrFail(t, excludePath)
	if !strings.Contains(hidden, ".claude/rules/a.md") {
		t.Fatalf("the test needs the mounted path hidden from git:\n%s", hidden)
	}

	// The exclude file cannot be read: a folder is in its place.
	if err := os.Remove(excludePath); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.Mkdir(excludePath, 0o755); err != nil {
		t.Fatalf("Mkdir() error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err == nil {
		t.Fatalf("the test needs unmount to fail at the exclude file")
	}

	if err := os.Remove(excludePath); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.WriteFile(excludePath, []byte(hidden), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("second Unmount() error = %v", err)
	}
	if got := readOrFail(t, mine); got != "my own\n" {
		t.Fatalf("the project's own file = %q", got)
	}
	if after := readOrFail(t, excludePath); strings.Contains(after, ".claude/rules/a.md") {
		t.Fatalf("the user's own file is still hidden from git:\n%s", after)
	}
}

// csaw update wrote the mount state once, after the last file. When it
// failed part-way, the files it had already refreshed kept their old
// hashes on record, so csaw took its own new copies for the user's edits:
// update would not touch them again and unmount kept them as edits.
func TestUpdateThatFailsPartWayRecordsWhatItRefreshed(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops update with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "v1\n")
	stuck := ruleEntry(t, sourceFile, "c.md", "v1\n")
	stuck.RelativePath = "locked/c.md" // sorts after the rule
	entries := []SourceEntry{first, stuck}
	if _, err := Apply(project, paths, entries, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	for _, entry := range entries {
		if err := os.WriteFile(entry.FullPath, []byte("v2\n"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}
	locked := filepath.Join(project, "locked")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	if _, _, err := repairAnywhere(project); err == nil {
		t.Fatalf("the test needs update to fail at locked/c.md")
	}
	placed := filepath.Join(project, ".claude", "rules", "a.md")
	if got := readOrFail(t, placed); got != "v2\n" {
		t.Fatalf("the test needs a.md refreshed before the failure, got %q", got)
	}

	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	_, statuses, err := repairAnywhere(project)
	if err != nil {
		t.Fatalf("second repairAnywhere() error = %v", err)
	}
	for _, status := range statuses {
		if !status.Healthy {
			t.Fatalf("%s is %q after the second update; csaw took its own copy for an edit", status.RelativePath, status.Issue)
		}
	}
	removed, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(removed.KeptModified) != 0 {
		t.Fatalf("nothing was edited, but unmount kept %v", removed.KeptModified)
	}
}

// A csaw update that is killed leaves the copies it had written with their
// old hashes on record. They hold what the source holds, so the next
// update has nothing to overwrite and only brings the record up to date.
// Before, csaw called them edited and would not touch them again.
func TestUpdateRecordsACopyThatAlreadyHoldsWhatTheSourceHolds(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	entry := ruleEntry(t, sourceFile, "a.md", "v1\n")
	edited := ruleEntry(t, sourceFile, "b.md", "v1\n")
	if _, err := Apply(project, paths, []SourceEntry{entry, edited}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	// What a killed update leaves: the source moved on and a.md was
	// copied, but the state was never written. b.md the user really
	// edited.
	for _, e := range []SourceEntry{entry, edited} {
		if err := os.WriteFile(e.FullPath, []byte("v2\n"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}
	placed := writeProjectFile(t, project, ".claude/rules/a.md", "v2\n")
	mine := writeProjectFile(t, project, ".claude/rules/b.md", "my edit\n")

	result, statuses, err := repairAnywhere(project)
	if err != nil {
		t.Fatalf("Repair() error = %v", err)
	}
	for _, status := range statuses {
		switch status.RelativePath {
		case ".claude/rules/a.md":
			if !status.Healthy {
				t.Fatalf("a.md holds the source's content and is still %q", status.Issue)
			}
		case ".claude/rules/b.md":
			if status.Healthy {
				t.Fatalf("b.md was edited and must still be reported")
			}
		}
	}
	if len(result.Sources) != 1 || result.Sources[0] != "team" {
		t.Fatalf("Sources = %v; the lock has to be rewritten for the source", result.Sources)
	}
	if got := readOrFail(t, mine); got != "my edit\n" {
		t.Fatalf("update overwrote an edit: %q", got)
	}

	removed, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(removed.KeptModified) != 1 {
		t.Fatalf("only the edited b.md is kept, got %v", removed.KeptModified)
	}
	mustNotExist(t, placed)
}

// A copy that no longer matches its record but holds exactly what its
// source holds has nothing of the user's in it: a mount or an update that
// was killed after writing it leaves that. Unmount removes it instead of
// keeping a second copy of the source's file as "your edits".
func TestUnmountDoesNotKeepACopyThatHoldsWhatItsSourceHolds(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	entry := ruleEntry(t, sourceFile, "a.md", "v1\n")
	edited := ruleEntry(t, sourceFile, "b.md", "v1\n")
	if _, err := Apply(project, paths, []SourceEntry{entry, edited}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	for _, e := range []SourceEntry{entry, edited} {
		if err := os.WriteFile(e.FullPath, []byte("v2\n"), 0o644); err != nil {
			t.Fatalf("WriteFile() error = %v", err)
		}
	}
	placed := writeProjectFile(t, project, ".claude/rules/a.md", "v2\n")
	writeProjectFile(t, project, ".claude/rules/b.md", "my edit\n")

	removed, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(removed.KeptModified) != 1 || filepath.Base(removed.KeptModified[0]) != "b.md" {
		t.Fatalf("only the edited b.md is kept, got %v", removed.KeptModified)
	}
	if got := readOrFail(t, removed.KeptModified[0]); got != "my edit\n" {
		t.Fatalf("the kept edit = %q", got)
	}
	mustNotExist(t, placed)
}
