package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type runtimePaths = runtime.Paths

// In symlink mode csaw took any link at a mounted path for its own. A link
// the user put there, to a file of their own, was deleted by unmount and
// replaced by the next mount, with nothing kept. Only a link that points at
// the recorded source is csaw's.
func TestUnmountLeavesALinkTheUserPutAtAMountedPath(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}
	project, paths, entry, _ := copyFixture(t)
	if _, err := ApplyWithOptions(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}, ApplyOptions{Mode: ModeSymlink}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	target := filepath.Join(project, ".claude", "rules", "go.md")
	notes := writeProjectFile(t, project, "NOTES.md", "my notes\n")
	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.Symlink(notes, target); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	got, err := os.Readlink(target)
	if err != nil {
		t.Fatalf("the user's link is gone: %v", err)
	}
	if got != notes {
		t.Fatalf("the user's link now points at %q", got)
	}
	if state := mustState(t, project); len(state.Entries) != 0 {
		t.Fatalf("the path is still on record: %#v", state.Entries)
	}
}

// The same link, when the next mount comes to its path: it is the user's,
// so it is set aside and comes back on unmount.
func TestMountingAgainSetsAsideALinkTheUserPutAtAMountedPath(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}
	project, paths, entry, _ := copyFixture(t)
	options := ApplyOptions{Mode: ModeSymlink}
	if _, err := ApplyWithOptions(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}, options); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	target := filepath.Join(project, ".claude", "rules", "go.md")
	notes := writeProjectFile(t, project, "NOTES.md", "my notes\n")
	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.Symlink(notes, target); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	var asked []Conflict
	if _, err := ApplyWithOptions(project, paths, []SourceEntry{entry}, remember{asked: &asked}, options); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if len(asked) != 1 || asked[0].MountedFrom != "" {
		t.Fatalf("csaw should ask about the user's link as a file it did not place, asked %#v", asked)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got, err := os.Readlink(target); err != nil || got != notes {
		t.Fatalf("the user's link did not come back: %q, %v", got, err)
	}
}

// stoppedBeforeAnyFile leaves what a mount killed right after its first
// state write leaves: a.md on record, nothing written. z.md, which the
// project already had, is where the mount stops.
func stoppedBeforeAnyFile(t *testing.T) (project string, paths runtimePaths, entries []SourceEntry) {
	t.Helper()
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "from the source\n")
	last := ruleEntry(t, sourceFile, "z.md", "from the source\n")
	// z.md comes first so the mount stops before it writes a.md.
	entries = []SourceEntry{last, first}
	writeProjectFile(t, project, ".claude/rules/z.md", "the project's\n")
	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, entries, stopAt{path: last.RelativePath})
	})
	mustNotExist(t, filepath.Join(project, ".claude", "rules", "a.md"))
	if state := mustState(t, project); len(state.Entries) != 1 || state.Entries[0].RelativePath != first.RelativePath {
		t.Fatalf("the test needs a.md on record and not written, state = %#v", state.Entries)
	}
	return project, paths, entries
}

// csaw records a file before it writes it. Stopped in between, the record
// names a path csaw never wrote to. A file the user then made there was
// taken for csaw's own: unmount moved it to the kept edits, or deleted it
// when it matched. A record made ahead of its file now counts only while
// the path is empty or holds exactly what the record says.
func TestAFileTheUserWritesAfterAStoppedMountIsLeftAlone(t *testing.T) {
	project, _, _ := stoppedBeforeAnyFile(t)
	mine := writeProjectFile(t, project, ".claude/rules/a.md", "my own, written after the crash\n")

	result, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(result.KeptModified) != 0 {
		t.Fatalf("the user's file was taken for an edited copy: %v", result.KeptModified)
	}
	if got := readOrFail(t, mine); got != "my own, written after the crash\n" {
		t.Fatalf("the user's file = %q", got)
	}
	if got := readOrFail(t, filepath.Join(project, ".claude", "rules", "z.md")); got != "the project's\n" {
		t.Fatalf("z.md = %q", got)
	}
}

// The next mount treats that file as the project's too: it asks, sets it
// aside, and unmount brings it back.
func TestAFileTheUserWritesAfterAStoppedMountIsSetAsideByTheNextMount(t *testing.T) {
	project, paths, entries := stoppedBeforeAnyFile(t)
	mine := writeProjectFile(t, project, ".claude/rules/a.md", "my own, written after the crash\n")

	var asked []Conflict
	result, err := Apply(project, paths, entries, remember{asked: &asked})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(result.KeptModified) != 0 {
		t.Fatalf("the user's file was taken for an edited copy: %v", result.KeptModified)
	}
	sawMine := false
	for _, conflict := range asked {
		if conflict.RelativePath == ".claude/rules/a.md" {
			sawMine = true
			if conflict.KeptAsEdit || conflict.MountedFrom != "" {
				t.Fatalf("csaw asked about the user's file as if it were its own: %#v", conflict)
			}
		}
	}
	if !sawMine {
		t.Fatalf("csaw replaced the user's file without asking; asked %#v", asked)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, mine); got != "my own, written after the crash\n" {
		t.Fatalf("the user's file = %q", got)
	}
}

// A stopped mount run again, with nothing made in between, still finishes:
// the record made ahead is for an empty path, and csaw fills it.
func TestAStoppedMountRunAgainFillsThePathsItHadOnRecord(t *testing.T) {
	project, paths, entries := stoppedBeforeAnyFile(t)
	if _, err := Apply(project, paths, entries, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	placed := filepath.Join(project, ".claude", "rules", "a.md")
	if got := readOrFail(t, placed); got != "from the source\n" {
		t.Fatalf("a.md = %q", got)
	}
	for _, entry := range mustState(t, project).Entries {
		if entry.Pending {
			t.Fatalf("%s is still marked as not yet written", entry.RelativePath)
		}
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, placed)
	if got := readOrFail(t, filepath.Join(project, ".claude", "rules", "z.md")); got != "the project's\n" {
		t.Fatalf("z.md = %q", got)
	}
}

// The same for hooks: a record made ahead of a merge that never happened
// says csaw created the hooks file. A file the user then makes there holds
// nothing of csaw's, and unmount must not delete it as csaw's own.
func TestAHooksFileTheUserMakesAfterAStoppedMountIsLeftAlone(t *testing.T) {
	root, project, _ := hooksProject(t)
	entry := hooksEntry(root, "team", ".codex/hooks.json", "guard.sh")
	record, changed, err := hooksRecord(filepath.Join(project, ".codex", "hooks.json"), entry, workspace.MountedStateEntry{}, false)
	if err != nil || !changed || !record.CreatedFile {
		t.Fatalf("hooksRecord() = %#v, %v, %v", record, changed, err)
	}
	record.Pending = true
	if err := workspace.WriteMountState(project, workspace.MountState{Entries: []workspace.MountedStateEntry{record}}); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
	mine := writeProjectFile(t, project, ".codex/hooks.json", "{}\n")

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, mine); got != "{}\n" {
		t.Fatalf("the user's hooks file = %q", got)
	}
}

func needsADiskThatIgnoresCase(t *testing.T, project string) {
	t.Helper()
	lower, err := os.Lstat(filepath.Join(project, ".git"))
	if err != nil {
		t.Fatalf("Lstat() error = %v", err)
	}
	upper, err := os.Lstat(filepath.Join(project, ".GIT"))
	if err != nil || !os.SameFile(lower, upper) {
		t.Skip("this disk tells upper case from lower")
	}
}

// Two sources each bring a rule whose names differ only by case. On a disk
// that ignores case they are one file, and csaw's records, which are kept
// by name, could not say so: the second mount set csaw's first copy aside
// as if it were the project's, pushed the project's real original out of
// its place in the stash, and unmount did not put it back. csaw now stops
// before it changes anything.
func TestMountRefusesTwoFilesThatDifferOnlyByCaseOnADiskThatIgnoresCase(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	needsADiskThatIgnoresCase(t, project)
	lower := ruleEntry(t, sourceFile, "r1.md", "from a\n")
	upper := SourceEntry{
		SourceName:    "other",
		RelativePath:  ".claude/rules/R1.md",
		QualifiedPath: "other/rules/R1.md",
		FullPath:      filepath.Join(filepath.Dir(sourceFile), "upper-R1.md"),
	}
	if err := os.WriteFile(upper.FullPath, []byte("from b\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	mine := writeProjectFile(t, project, ".claude/rules/r1.md", "the project's\n")

	// In one mount.
	if _, err := Apply(project, paths, []SourceEntry{lower, upper}, staticResolver{action: ConflictOverwrite}); err == nil {
		t.Fatal("Apply() mounted two files that are one file on this disk")
	}
	if got := readOrFail(t, mine); got != "the project's\n" {
		t.Fatalf("the refused mount changed the project's file: %q", got)
	}
	if err := Check(project, []SourceEntry{lower, upper}); err == nil {
		t.Fatal("Check() should find the same thing before an old mount is removed")
	}

	// Added to a mount that is already there.
	if _, err := Apply(project, paths, []SourceEntry{lower}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if _, err := Apply(project, paths, []SourceEntry{upper}, staticResolver{action: ConflictOverwrite}); err == nil {
		t.Fatal("Apply() mounted R1.md over the mounted r1.md")
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, mine); got != "the project's\n" {
		t.Fatalf("the project's file = %q", got)
	}
	mustNotExist(t, workspace.StashDir(project))
}

// On such a disk the project's own Go.md came back from the stash as
// go.md, the way the source spells it. It comes back under its own name.
func TestAnOriginalComesBackUnderItsOwnSpelling(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	needsADiskThatIgnoresCase(t, project)
	writeProjectFile(t, project, ".claude/rules/Go.md", "the project's\n")

	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	names, err := os.ReadDir(filepath.Join(project, ".claude", "rules"))
	if err != nil || len(names) != 1 {
		t.Fatalf("ReadDir() = %v, %v", names, err)
	}
	if names[0].Name() != "Go.md" {
		t.Fatalf("the project's Go.md came back as %s", names[0].Name())
	}
}

func excludeLines(t *testing.T, project string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(project, ".git", "info", "exclude"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("ReadFile() error = %v", err)
	}
	return string(content)
}

// A mount killed after it copied the project's file aside and before it
// removed it leaves the file in place with its copy in the stash. The next
// mount found "something at a path that already has an original" and kept
// the untouched file as the user's edit. It is the original itself.
func TestAnOriginalStillInPlaceAfterAStoppedMountIsNotKeptAsAnEdit(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	mine := writeProjectFile(t, project, ".claude/rules/go.md", "the project's\n")
	if err := workspace.StashFile(workspace.FileStateStore{}, project, entry.RelativePath, entry.FullPath); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}

	result, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(result.KeptModified) != 0 {
		t.Fatalf("the untouched original was kept as an edit: %v", result.KeptModified)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, mine); got != "the project's\n" {
		t.Fatalf("the project's file = %q", got)
	}
	mustNotExist(t, workspace.StashDir(project))
}

// The same for a link of the project's: recorded as set aside, still in
// place. Unmount warned about it on every run, naming a stash file that
// does not exist, and the next mount failed on it.
func TestAProjectLinkStillInPlaceAfterAStoppedMountIsNotStuck(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}
	for name, mountFirst := range map[string]bool{"unmount": false, "mount again": true} {
		t.Run(name, func(t *testing.T) {
			project, paths, entry, _ := copyFixture(t)
			target := filepath.Join(project, ".claude", "rules", "go.md")
			writeProjectFile(t, project, "NOTES.md", "my notes\n")
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatalf("MkdirAll() error = %v", err)
			}
			if err := os.Symlink("../../NOTES.md", target); err != nil {
				t.Fatalf("Symlink() error = %v", err)
			}
			if err := workspace.StashFile(workspace.FileStateStore{}, project, entry.RelativePath, entry.FullPath); err != nil {
				t.Fatalf("StashFile() error = %v", err)
			}

			if mountFirst {
				if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
					t.Fatalf("Apply() error = %v", err)
				}
			}
			result, err := Unmount(project, Selection{})
			if err != nil {
				t.Fatalf("Unmount() error = %v", err)
			}
			if len(result.NotRestored) != 0 {
				t.Fatalf("unmount says it could not put back %v", result.NotRestored)
			}
			// Windows hands a link's target back with its own separators.
			if got, err := os.Readlink(target); err != nil || filepath.ToSlash(got) != "../../NOTES.md" {
				t.Fatalf("the project's link = %q, %v", got, err)
			}
			mustNotExist(t, workspace.StashDir(project))
		})
	}
}

// A copy in the stash that the manifest does not record, with the very
// bytes of the project's file at that path, is what a run leaves when it
// is killed between the copy and the record. It was kept for good under a
// numbered name and reported by every unmount. It has nothing to add.
func TestAnUnrecordedStashCopyOfTheFileInPlaceIsNotKept(t *testing.T) {
	for name, mountFirst := range map[string]bool{"unmount": false, "mount and unmount": true} {
		t.Run(name, func(t *testing.T) {
			project, paths, entry, _ := copyFixture(t)
			mine := writeProjectFile(t, project, ".claude/rules/go.md", "the project's\n")
			writeProjectFile(t, project, ".csaw-stash/.claude/rules/go.md", "the project's\n")
			if _, err := workspace.AddExclusion(project, ".csaw-stash"); err != nil {
				t.Fatalf("AddExclusion() error = %v", err)
			}

			if mountFirst {
				if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
					t.Fatalf("Apply() error = %v", err)
				}
			}
			if _, err := Unmount(project, Selection{}); err != nil {
				t.Fatalf("Unmount() error = %v", err)
			}
			if got := readOrFail(t, mine); got != "the project's\n" {
				t.Fatalf("the project's file = %q", got)
			}
			mustNotExist(t, workspace.StashDir(project))
			if lines := excludeLines(t, project); strings.Contains(lines, ".csaw-stash") {
				t.Fatalf("the stash folder is gone and its exclude line is not:\n%s", lines)
			}
		})
	}
}

// An unrecorded copy that differs from the file in place may be the only
// copy of something. It stays, as before.
func TestAnUnrecordedStashCopyThatDiffersIsStillKept(t *testing.T) {
	project, _, _, _ := copyFixture(t)
	writeProjectFile(t, project, ".claude/rules/go.md", "the project's\n")
	kept := writeProjectFile(t, project, ".csaw-stash/.claude/rules/go.md", "an older original\n")
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, kept); got != "an older original\n" {
		t.Fatalf("the unrecorded copy = %q", got)
	}
}

// A mount killed after it made the folders in the stash and before it
// copied anything into them left the empty folders, the stash, and its
// exclude line for good.
func TestUnmountRemovesAStashThatHoldsOnlyEmptyFolders(t *testing.T) {
	project, _, _, _ := copyFixture(t)
	if err := os.MkdirAll(filepath.Join(workspace.StashDir(project), ".claude", "rules"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if _, err := workspace.AddExclusion(project, ".csaw-stash"); err != nil {
		t.Fatalf("AddExclusion() error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, workspace.StashDir(project))
	if lines := excludeLines(t, project); strings.Contains(lines, ".csaw-stash") {
		t.Fatalf("the stash folder is gone and its exclude line is not:\n%s", lines)
	}
}

// A csaw killed between writing a mounted file's temporary copy and
// renaming it into place leaves that copy in the project, where git shows
// it. Unmount takes it away with the path it was for.
func TestUnmountRemovesTheTempFileAStoppedMountLeftBesideAMountedPath(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	left := writeProjectFile(t, project, ".claude/rules/.go.md.csaw-tmp-12345", "half\n")
	long := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(left, long, long); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	other := writeProjectFile(t, project, ".claude/rules/.mine.md.csaw-tmp-12345", "the user's\n")
	if err := os.Chtimes(other, long, long); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, left)
	if got := readOrFail(t, other); got != "the user's\n" {
		t.Fatalf("a file that is not for a mounted path = %q", got)
	}
}

// While a path is mounted the file in place is csaw's, and it goes on
// unmount. An unrecorded copy in the stash with the same bytes may then be
// all that is left of the project's own file, so a partial unmount that
// leaves the path mounted must not take the copy for a leftover.
func TestAPartialUnmountKeepsAnUnrecordedCopyOfAPathThatIsStillMounted(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	other := entry
	other.RelativePath = ".claude/rules/other.md"
	if _, err := Apply(project, paths, []SourceEntry{entry, other}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	mounted := readOrFail(t, filepath.Join(project, ".claude", "rules", "go.md"))
	kept := writeProjectFile(t, project, ".csaw-stash/.claude/rules/go.md", mounted)

	if _, err := Unmount(project, Selection{IncludePatterns: []string{".claude/rules/other.md"}}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, kept); got != mounted {
		t.Fatalf("the unrecorded copy = %q", got)
	}
}

// A csaw killed while it wrote git's exclude file leaves a temporary file
// in .git/info. An unmount that has no line to take out does not rewrite
// the exclude file, so it has to look for what was left.
func TestUnmountRemovesTheTempFileAStoppedWriteLeftBesideTheExcludeFile(t *testing.T) {
	project, _, _, _ := copyFixture(t)
	left := writeProjectFile(t, project, ".git/info/.exclude.csaw-tmp-12345", "half\n")
	long := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(left, long, long); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, left)
}

// A mount added with --keep replaces a file an earlier mount placed from
// another source. The new record was written only at the end. Stopped
// before that, the old record called the new file an edited copy of the old
// one, and unmount kept it under modified/ as the user's edits.
func TestAMountStoppedAfterReplacingAnotherSourcesFileLeavesNothingBehind(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "from team\n")
	if _, err := Apply(project, paths, []SourceEntry{first}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	otherFile := filepath.Join(filepath.Dir(filepath.Dir(sourceFile)), "other-a.md")
	if err := os.WriteFile(otherFile, []byte("from other\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	second := SourceEntry{SourceName: "other", RelativePath: ".claude/rules/a.md", QualifiedPath: "other/rules/a.md", FullPath: otherFile}
	// One more path, holding a file of the project's, where the mount
	// is stopped.
	last := ruleEntry(t, sourceFile, "z.md", "from team\n")
	mine := writeProjectFile(t, project, ".claude/rules/z.md", "the project's\n")

	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, []SourceEntry{second, last}, stopAt{path: ".claude/rules/z.md"})
	})
	replaced := filepath.Join(project, ".claude", "rules", "a.md")
	if got := readOrFail(t, replaced); got != "from other\n" {
		t.Fatalf("the test needs the file replaced before the stop, got %q", got)
	}
	state, err := workspace.ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	if entry, ok := mountedEntryAt(state, ".claude/rules/a.md"); !ok || entry.SourceName != "other" {
		t.Fatalf("the record on disk should name the source whose file is there now: %#v", entry)
	}

	result, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(result.KeptModified) != 0 {
		t.Fatalf("csaw's own file was kept as the user's edits: %v", result.KeptModified)
	}
	mustNotExist(t, replaced)
	if got := readOrFail(t, mine); got != "the project's\n" {
		t.Fatalf("the project's file = %q", got)
	}
	mustNotExist(t, workspace.StashDir(project))
}

// The same for a newer file from the same source: stopped after the file
// is replaced, the record on disk already describes the new one, so status
// does not call csaw's own copy edited.
func TestAMountStoppedAfterRefreshingAFileHasTheNewFileOnRecord(t *testing.T) {
	project, paths, _, sourceFile := copyFixture(t)
	first := ruleEntry(t, sourceFile, "a.md", "v1\n")
	if _, err := Apply(project, paths, []SourceEntry{first}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	newer := ruleEntry(t, sourceFile, "a.md", "v2\n")
	last := ruleEntry(t, sourceFile, "z.md", "from team\n")
	writeProjectFile(t, project, ".claude/rules/z.md", "the project's\n")

	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, []SourceEntry{newer, last}, stopAt{path: ".claude/rules/z.md"})
	})
	refreshed := filepath.Join(project, ".claude", "rules", "a.md")
	if got := readOrFail(t, refreshed); got != "v2\n" {
		t.Fatalf("the test needs the file refreshed before the stop, got %q", got)
	}
	state, err := workspace.ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	entry, ok := mountedEntryAt(state, ".claude/rules/a.md")
	if !ok {
		t.Fatal("the refreshed file has no record")
	}
	if want := workspace.ContentSHA256([]byte("v2\n")); entry.ContentSHA256 != want {
		t.Fatalf("the record on disk still describes the old file: %s, want %s", entry.ContentSHA256, want)
	}
}

// A stash that stays after unmount, because it holds edits the user has
// not collected, does not keep the temporary files a stopped csaw left.
func TestUnmountSweepsTempFilesOutOfAStashThatStays(t *testing.T) {
	project, _, _, _ := copyFixture(t)
	edits := writeProjectFile(t, project, ".csaw-stash/modified/.claude/rules/go.md", "my edits\n")
	left := writeProjectFile(t, project, ".csaw-stash/.claude/rules/.go.md.csaw-tmp-12345", "half\n")
	long := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(left, long, long); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, left)
	if got := readOrFail(t, edits); got != "my edits\n" {
		t.Fatalf("the kept edits = %q", got)
	}
}

// oldTemp writes a temporary file as a csaw stopped long ago would have
// left it.
func oldTemp(t *testing.T, project string, relativePath string) string {
	t.Helper()
	left := writeProjectFile(t, project, relativePath, "half\n")
	long := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(left, long, long); err != nil {
		t.Fatalf("Chtimes() error = %v", err)
	}
	return left
}

// A merge stopped between writing the hooks file's temporary copy and
// renaming it into place leaves the record made ahead and the temporary
// copy. The hooks never went in, so the record is dropped and the file is
// the user's. The temporary copy beside it is still csaw's, and went with
// nothing: no path was unmounted there.
func TestUnmountRemovesTheTempFileAStoppedMergeLeftBesideTheUsersHooksFile(t *testing.T) {
	root, project, _ := hooksProject(t)
	entry := hooksEntry(root, "team", ".codex/hooks.json", "guard.sh")
	mine := writeProjectFile(t, project, ".codex/hooks.json", "{}\n")
	record, changed, err := hooksRecord(mine, entry, workspace.MountedStateEntry{}, false)
	if err != nil || !changed {
		t.Fatalf("hooksRecord() = %#v, %v, %v", record, changed, err)
	}
	record.Pending = true
	if err := workspace.WriteMountState(project, workspace.MountState{Entries: []workspace.MountedStateEntry{record}}); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
	left := oldTemp(t, project, ".codex/.hooks.json.csaw-tmp-12345")

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, left)
	if got := readOrFail(t, mine); got != "{}\n" {
		t.Fatalf("the user's hooks file = %q", got)
	}
}

// The same beside a file the user made at a path a stopped mount had on
// record: the file stays, the temporary copy csaw left there goes.
func TestUnmountRemovesTheTempFileBesideAFileTheUserMadeAfterAStoppedMount(t *testing.T) {
	project, _, _ := stoppedBeforeAnyFile(t)
	mine := writeProjectFile(t, project, ".claude/rules/a.md", "my own, written after the crash\n")
	left := oldTemp(t, project, ".claude/rules/.a.md.csaw-tmp-12345")

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, left)
	if got := readOrFail(t, mine); got != "my own, written after the crash\n" {
		t.Fatalf("the user's file = %q", got)
	}
}
