package workspace

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func writeIn(t *testing.T, project string, rel string, content string, perm os.FileMode) string {
	t.Helper()
	path := filepath.Join(project, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.Chmod(path, perm); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	return path
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", path, err)
	}
	return string(content)
}

// Edits kept on one day were overwritten by the edits kept on the next,
// because both went to the same name.
func TestStashModifiedNeverOverwritesAnEarlierKeptCopy(t *testing.T) {
	project := t.TempDir()

	writeIn(t, project, "AGENTS.md", "first edit\n", 0o644)
	first, err := StashModified(project, "AGENTS.md")
	if err != nil {
		t.Fatalf("StashModified() error = %v", err)
	}
	writeIn(t, project, "AGENTS.md", "second edit\n", 0o644)
	second, err := StashModified(project, "AGENTS.md")
	if err != nil {
		t.Fatalf("StashModified() error = %v", err)
	}

	if first == second {
		t.Fatalf("both edits were kept at %s, so the first is gone", first)
	}
	if want := filepath.Join(StashDir(project), ModifiedDirName, "AGENTS.md.1"); second != want {
		t.Fatalf("the second edit went to %s, want %s", second, want)
	}
	if got := mustRead(t, first); got != "first edit\n" {
		t.Fatalf("the first kept edit now holds %q", got)
	}
	if got := mustRead(t, second); got != "second edit\n" {
		t.Fatalf("the second kept edit holds %q", got)
	}

	// The same bytes again are already kept. No third copy.
	writeIn(t, project, "AGENTS.md", "first edit\n", 0o644)
	again, err := StashModified(project, "AGENTS.md")
	if err != nil {
		t.Fatalf("StashModified() error = %v", err)
	}
	if again != first {
		t.Fatalf("bytes already kept at %s were kept again at %s", first, again)
	}
	if _, err := os.Lstat(filepath.Join(project, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("the project file should be gone once it is kept: %v", err)
	}
}

// With the manifest gone, the copy in the stash is the only one of the
// user's original. Stashing a newer file for the same path overwrote it.
func TestStashFileKeepsACopyTheManifestDoesNotRecord(t *testing.T) {
	project := t.TempDir()
	store := FileStateStore{}

	writeIn(t, project, "AGENTS.md", "the first original\n", 0o644)
	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	if err := os.Remove(ManifestPath(project)); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}

	writeIn(t, project, "AGENTS.md", "a newer file\n", 0o644)
	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}

	if got := mustRead(t, filepath.Join(StashDir(project), "AGENTS.md")); got != "a newer file\n" {
		t.Fatalf("the recorded copy holds %q", got)
	}
	if got := mustRead(t, filepath.Join(StashDir(project), "AGENTS.md.1")); got != "the first original\n" {
		t.Fatalf("the copy the manifest did not record should have been moved to a name of its own, got %q", got)
	}

	unrecorded, err := UnrecordedStashFiles(store, project)
	if err != nil {
		t.Fatalf("UnrecordedStashFiles() error = %v", err)
	}
	if len(unrecorded) != 1 || unrecorded[0] != "AGENTS.md.1" {
		t.Fatalf("UnrecordedStashFiles() = %v, want the moved copy", unrecorded)
	}

	// A recorded copy is csaw's own and is replaced in place.
	writeIn(t, project, "AGENTS.md", "newer still\n", 0o644)
	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(StashDir(project), "AGENTS.md.2")); !os.IsNotExist(err) {
		t.Fatalf("a recorded copy should be replaced, not moved aside: %v", err)
	}
}

func TestUnrecordedStashFilesLeavesOutCsawsOwn(t *testing.T) {
	project := t.TempDir()
	store := FileStateStore{}

	if found, err := UnrecordedStashFiles(store, project); err != nil || len(found) != 0 {
		t.Fatalf("no stash folder: got %v, %v", found, err)
	}

	writeIn(t, project, "AGENTS.md", "mine\n", 0o644)
	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	writeIn(t, project, "CLAUDE.md", "edited\n", 0o644)
	if _, err := StashModified(project, "CLAUDE.md"); err != nil {
		t.Fatalf("StashModified() error = %v", err)
	}
	if err := WriteMountState(project, MountState{Entries: []MountedStateEntry{{RelativePath: "AGENTS.md", SourceName: "team"}}}); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
	writeIn(t, project, runtime.StashDirName+"/.claude/rules/left.md", "left over\n", 0o644)
	// The project's source pins live in the stash folder too.
	writeIn(t, project, runtime.StashDirName+"/"+PinStateFileName, "{\"pins\":[]}\n", 0o644)

	found, err := UnrecordedStashFiles(store, project)
	if err != nil {
		t.Fatalf("UnrecordedStashFiles() error = %v", err)
	}
	if len(found) != 1 || found[0] != ".claude/rules/left.md" {
		t.Fatalf("UnrecordedStashFiles() = %v, want only the file nothing records", found)
	}
}

// A script the project tracked as executable came back from the stash as
// 0644, and git reported a mode change the user never made.
func TestStashAndRestoreKeepTheOriginalsPermissions(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows has no executable bit")
	}
	for _, perm := range []os.FileMode{0o755, 0o444, 0o600} {
		project := t.TempDir()
		store := FileStateStore{}
		target := writeIn(t, project, "run.sh", "#!/bin/sh\n", perm)

		if err := StashFile(store, project, "run.sh", ""); err != nil {
			t.Fatalf("StashFile() error = %v", err)
		}
		if err := os.Remove(target); err != nil {
			t.Fatalf("Remove() error = %v", err)
		}
		if restored, err := RestoreFile(store, project, "run.sh"); err != nil || !restored {
			t.Fatalf("RestoreFile() = %v, %v", restored, err)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if info.Mode().Perm() != perm {
			t.Fatalf("a %o file came back as %o", perm, info.Mode().Perm())
		}
	}
}

// A manifest written before permissions were recorded restores as before.
func TestRestoreFileWithoutARecordedModeUsesTheDefault(t *testing.T) {
	project := t.TempDir()
	store := FileStateStore{}
	writeIn(t, project, runtime.StashDirName+"/AGENTS.md", "mine\n", 0o644)
	if err := store.WriteManifest(project, Manifest{"AGENTS.md": {StashedAt: "2026-01-01T00:00:00Z"}}); err != nil {
		t.Fatalf("WriteManifest() error = %v", err)
	}
	if restored, err := RestoreFile(store, project, "AGENTS.md"); err != nil || !restored {
		t.Fatalf("RestoreFile() = %v, %v", restored, err)
	}
	info, err := os.Stat(filepath.Join(project, "AGENTS.md"))
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if goruntime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("restored as %o, want 644", info.Mode().Perm())
	}
}

func TestStashModifiedKeepsTheExecutableBit(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows has no executable bit")
	}
	project := t.TempDir()
	writeIn(t, project, "run.sh", "#!/bin/sh\necho edited\n", 0o755)
	kept, err := StashModified(project, "run.sh")
	if err != nil {
		t.Fatalf("StashModified() error = %v", err)
	}
	info, err := os.Stat(kept)
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("the kept script lost its executable bit: %o", info.Mode().Perm())
	}
}

// The stash keeps its own records at these names. An original stored there
// would overwrite them, or be taken for someone's kept edits.
func TestStashFileRefusesTheStashsOwnNames(t *testing.T) {
	for _, rel := range []string{"manifest.json", "mount-state.json", "pins.json", "modified/AGENTS.md"} {
		project := t.TempDir()
		store := FileStateStore{}
		target := writeIn(t, project, rel, "the project's own\n", 0o644)

		if err := StashFile(store, project, rel, ""); err == nil {
			t.Fatalf("StashFile(%s) should refuse a name the stash uses itself", rel)
		}
		if got := mustRead(t, target); got != "the project's own\n" {
			t.Fatalf("%s was changed: %q", rel, got)
		}
		if _, err := os.Lstat(StashDir(project)); !os.IsNotExist(err) {
			t.Fatalf("nothing should have been written to the stash for %s: %v", rel, err)
		}
	}

	// The same names deeper in the project are ordinary paths.
	project := t.TempDir()
	writeIn(t, project, "web/manifest.json", "{}\n", 0o644)
	if err := StashFile(FileStateStore{}, project, "web/manifest.json", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
}

// An empty manifest kept the stash folder in the project after the last
// original had gone back.
func TestWriteManifestRemovesTheFileWhenNothingIsSetAside(t *testing.T) {
	project := t.TempDir()
	store := FileStateStore{}
	writeIn(t, project, "AGENTS.md", "mine\n", 0o644)
	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	if err := os.Remove(filepath.Join(project, "AGENTS.md")); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if restored, err := RestoreFile(store, project, "AGENTS.md"); err != nil || !restored {
		t.Fatalf("RestoreFile() = %v, %v", restored, err)
	}
	if _, err := os.Lstat(ManifestPath(project)); !os.IsNotExist(err) {
		t.Fatalf("an empty manifest should not be left behind: %v", err)
	}
	manifest, err := store.ReadManifest(project)
	if err != nil || len(manifest) != 0 {
		t.Fatalf("ReadManifest() = %v, %v", manifest, err)
	}
}

func TestDropStashedIfSame(t *testing.T) {
	store := FileStateStore{}

	// The project still holds the very file that was copied aside.
	project := t.TempDir()
	target := writeIn(t, project, "AGENTS.md", "mine\n", 0o644)
	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	dropped, err := DropStashedIfSame(store, project, "AGENTS.md")
	if err != nil || !dropped {
		t.Fatalf("DropStashedIfSame() = %v, %v", dropped, err)
	}
	if got := mustRead(t, target); got != "mine\n" {
		t.Fatalf("the project file was changed: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(StashDir(project), "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("the stashed copy should be gone: %v", err)
	}
	if manifest, _ := store.ReadManifest(project); len(manifest) != 0 {
		t.Fatalf("the record should be gone: %v", manifest)
	}

	// Something else is at the path: the original stays where it is.
	project = t.TempDir()
	target = writeIn(t, project, "AGENTS.md", "mine\n", 0o644)
	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	writeIn(t, project, "AGENTS.md", "written later\n", 0o644)
	dropped, err = DropStashedIfSame(store, project, "AGENTS.md")
	if err != nil || dropped {
		t.Fatalf("DropStashedIfSame() = %v, %v, want the original kept", dropped, err)
	}
	if got := mustRead(t, filepath.Join(StashDir(project), "AGENTS.md")); got != "mine\n" {
		t.Fatalf("the original was lost from the stash: %q", got)
	}
	if got := mustRead(t, target); got != "written later\n" {
		t.Fatalf("the project file was changed: %q", got)
	}
}

// The copy csaw sets aside was written 0644 whatever the original was, so
// a file kept to its owner could be read by every user of the machine for
// as long as the mount stood.
func TestStashFileKeepsTheCopyAsPrivateAsTheOriginal(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows has no group and other permission bits")
	}
	for _, perm := range []os.FileMode{0o600, 0o640, 0o400} {
		project := t.TempDir()
		writeIn(t, project, "AGENTS.md", "notes with a token\n", perm)
		if err := StashFile(FileStateStore{}, project, "AGENTS.md", ""); err != nil {
			t.Fatalf("StashFile() error = %v", err)
		}
		info, err := os.Stat(filepath.Join(project, runtime.StashDirName, "AGENTS.md"))
		if err != nil {
			t.Fatalf("Stat() error = %v", err)
		}
		if wider := info.Mode().Perm() &^ (perm | 0o600); wider != 0 {
			t.Errorf("a %o file was set aside as %o, readable by more than the original", perm, info.Mode().Perm())
		}
	}
}

// The kept edits are what is still in a project after unmount. Listing them
// reads only plain files in the folder itself: a folder that is a link is
// someone else's, and a write cut short never held the only copy.
func TestKeptEditsListsWhatIsSetAside(t *testing.T) {
	project := t.TempDir()
	if kept, err := KeptEdits(project); err != nil || len(kept) != 0 {
		t.Fatalf("KeptEdits() with no stash = %v, %v", kept, err)
	}

	for _, rel := range []string{".claude/rules/go.md", "AGENTS.md"} {
		full := filepath.Join(project, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("edited "+rel), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := StashModified(project, rel); err != nil {
			t.Fatalf("StashModified(%s) error = %v", rel, err)
		}
	}
	keptDir := filepath.Join(StashDir(project), ModifiedDirName)
	if err := os.Symlink(filepath.Join(project, "AGENTS.md"), filepath.Join(keptDir, "link.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	kept, err := KeptEdits(project)
	if err != nil {
		t.Fatalf("KeptEdits() error = %v", err)
	}
	if want := []string{".claude/rules/go.md", "AGENTS.md"}; strings.Join(kept, "|") != strings.Join(want, "|") {
		t.Fatalf("KeptEdits() = %v, want %v", kept, want)
	}

	// The folder itself a link: nothing in it is csaw's to list.
	elsewhere := filepath.Join(t.TempDir(), "elsewhere")
	if err := os.Rename(keptDir, elsewhere); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, keptDir); err != nil {
		t.Fatal(err)
	}
	if kept, err := KeptEdits(project); err != nil || len(kept) != 0 {
		t.Fatalf("KeptEdits() through a linked folder = %v, %v, want none", kept, err)
	}
}
