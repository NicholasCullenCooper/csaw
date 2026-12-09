package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func TestInsideRel(t *testing.T) {
	inside := []string{"", "AGENTS.md", ".claude/rules/go.md", "a/b/c", "notes..md", "..hidden", "a/..b/c"}
	outside := []string{"..", "../x", "a/../../x", `a\..\..\x`, `..\x`, "/etc/passwd", `\\server\share\x`, `C:\Users\x`, "C:/Users/x", "a/b/.."}
	for _, path := range inside {
		if !InsideRel(path) {
			t.Errorf("InsideRel(%q) = false, want true", path)
		}
	}
	for _, path := range outside {
		if InsideRel(path) {
			t.Errorf("InsideRel(%q) = true, want false", path)
		}
	}
}

func TestProjectPathKeepsPathsInsideTheProject(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".claude", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"AGENTS.md", ".claude/rules/go.md", "not/yet/there/file.md"} {
		got, err := ProjectPath(project, rel)
		if err != nil {
			t.Fatalf("ProjectPath(%q) error = %v", rel, err)
		}
		if want := filepath.Join(project, filepath.FromSlash(rel)); got != want {
			t.Fatalf("ProjectPath(%q) = %q, want %q", rel, got, want)
		}
	}
	for _, rel := range []string{"", "../outside.txt", ".claude/../../outside.txt", "/etc/hosts", `C:\outside.txt`} {
		if _, err := ProjectPath(project, rel); err == nil {
			t.Errorf("ProjectPath(%q) = nil error, want it refused", rel)
		}
	}
}

// A project can be committed with a directory that is really a link to
// somewhere else (.claude pointing at a folder in the user's home). csaw
// must not place, rewrite, or remove files through it.
func TestProjectPathRefusesADirectoryThatLinksOutOfTheProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	outside := filepath.Join(root, "outside")
	inside := filepath.Join(project, "shared")
	for _, dir := range []string{project, outside, inside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(project, ".claude")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := os.Symlink(inside, filepath.Join(project, ".agents")); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{".claude/settings.local.json", ".claude/rules/go.md"} {
		_, err := ProjectPath(project, rel)
		if err == nil || !strings.Contains(err.Error(), "outside the project") {
			t.Errorf("ProjectPath(%q) = %v, want it refused as leading outside the project", rel, err)
		}
	}
	// A link that stays inside the project is the user's own arrangement.
	if _, err := ProjectPath(project, ".agents/skills/demo/SKILL.md"); err != nil {
		t.Errorf("a directory link that stays inside the project should be allowed: %v", err)
	}
	// What sits at the path itself is not followed: csaw replaces or
	// removes the link, never what it points at.
	if err := os.Symlink(filepath.Join(outside, "x"), filepath.Join(project, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := ProjectPath(project, "CLAUDE.md"); err != nil {
		t.Errorf("a link at the path itself is not a reason to refuse: %v", err)
	}
}

// The mount state and the stash manifest sit in the project, so they can
// arrive with a checkout or an archive. csaw deletes, rewrites, and
// restores the paths they list.
func TestStateFilesListingPathsOutsideTheProjectAreRefused(t *testing.T) {
	project := t.TempDir()
	stash := StashDir(project)
	if err := os.MkdirAll(stash, 0o755); err != nil {
		t.Fatal(err)
	}

	state := MountState{Entries: []MountedStateEntry{{RelativePath: "../other/victim.txt", SourceName: "team", Mode: "copy", ContentSHA256: "h"}}}
	content, _ := json.Marshal(state)
	if err := os.WriteFile(filepath.Join(stash, mountStateFileName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMountState(project); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("ReadMountState() = %v, want a refusal naming the path", err)
	}

	manifest := Manifest{"../other/victim.txt": ManifestEntry{}}
	content, _ = json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(stash, runtime.ManifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (FileStateStore{}).ReadManifest(project); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("ReadManifest() = %v, want a refusal naming the path", err)
	}
}

func TestStashAndRestoreRefuseToLeaveTheProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	other := filepath.Join(root, "other")
	for _, dir := range []string{project, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	victim := filepath.Join(other, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := FileStateStore{}

	if err := StashFile(store, project, "../other/victim.txt", ""); err == nil {
		t.Error("StashFile() accepted a path outside the project")
	}
	if _, err := StashModified(project, "../other/victim.txt"); err == nil {
		t.Error("StashModified() accepted a path outside the project")
	}
	if _, err := RestoreFile(store, project, "../other/victim.txt"); err == nil {
		t.Error("RestoreFile() accepted a path outside the project")
	}
	if got, err := os.ReadFile(victim); err != nil || string(got) != "keep me" {
		t.Fatalf("the file outside the project was touched: %q, %v", got, err)
	}

	// A stash directory that is itself a link out of the project.
	if err := os.Symlink(other, filepath.Join(project, runtime.StashDirName)); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StashFile(store, project, "AGENTS.md", ""); err == nil {
		t.Error("StashFile() wrote through a stash directory that links out of the project")
	}
	if err := WriteMountState(project, MountState{Entries: []MountedStateEntry{{RelativePath: "AGENTS.md"}}}); err == nil {
		t.Error("WriteMountState() wrote through a stash directory that links out of the project")
	}
	if entries, _ := os.ReadDir(other); len(entries) != 1 {
		t.Fatalf("something was written outside the project: %d entries in the other directory, want only victim.txt", len(entries))
	}
}

func TestTouchesGitDir(t *testing.T) {
	inGit := []string{
		".git", ".git/hooks/pre-commit", "sub/.git/config", `sub\.git\config`,
		".GIT/hooks/pre-commit", ".Git/config",
		".git./hooks/x", ".git /hooks/x", ".git. . /x", // Windows drops trailing dots and spaces
		".git::$INDEX_ALLOCATION/hooks/x", ".git:stream", // and reads past a colon as a stream
		"GIT~1/hooks/x", "git~1/config", // the short name of .git
		".g\u200cit/hooks/x", ".git\u200d/config", "\ufeff.git/config", // characters HFS+ ignores
	}
	notGit := []string{
		"", "AGENTS.md", ".github/workflows/ci.yml", ".gitignore", ".gitattributes", ".gitmodules",
		"docs/git/hooks.md", "x.git/config", ".git2/config", "my.git", "git/hooks/pre-commit", "GIT~2/x",
	}
	for _, path := range inGit {
		if !TouchesGitDir(path) {
			t.Errorf("TouchesGitDir(%q) = false, want true", path)
		}
	}
	for _, path := range notGit {
		if TouchesGitDir(path) {
			t.Errorf("TouchesGitDir(%q) = true, want false", path)
		}
	}
}

// A file under .git/hooks is a program git runs, so a recorded path there
// is the difference between placing a file and running someone's code.
func TestProjectPathRefusesGitsOwnDirectory(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))

	for _, rel := range []string{".git/hooks/pre-commit", ".git/config", ".GIT/hooks/pre-commit", ".git", "nested/.git/hooks/pre-commit"} {
		_, err := ProjectPath(project, rel)
		if err == nil || !strings.Contains(err.Error(), "git's own directory") {
			t.Errorf("ProjectPath(%q) = %v, want it refused as inside git's own directory", rel, err)
		}
	}
	for _, rel := range []string{".github/workflows/ci.yml", ".gitignore", "docs/git/notes.md"} {
		if _, err := ProjectPath(project, rel); err != nil {
			t.Errorf("ProjectPath(%q) = %v, want it allowed", rel, err)
		}
	}
}

// The spelling is not the only way in. A directory that is a link to .git
// reaches the same place under any name, and git will commit such a link.
func TestProjectPathRefusesALinkIntoGitsDirectory(t *testing.T) {
	project := gitRepo(t, filepath.Join(t.TempDir(), "project"))
	if err := os.MkdirAll(filepath.Join(project, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", ".git"), filepath.Join(project, ".claude", "skills")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := os.Symlink(filepath.Join(".git", "hooks"), filepath.Join(project, "tools")); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{".claude/skills/hooks/pre-commit", ".claude/skills/config", "tools/pre-commit", "tools/deeper/still/in/git"} {
		_, err := ProjectPath(project, rel)
		if err == nil || !strings.Contains(err.Error(), "git's own directory") {
			t.Errorf("ProjectPath(%q) = %v, want it refused as inside git's own directory", rel, err)
		}
	}
	// The link itself is the user's file; replacing or removing it does
	// not touch what it points at.
	if _, err := ProjectPath(project, "tools"); err != nil {
		t.Errorf("a link at the path itself is not a reason to refuse: %v", err)
	}
}

// When .git is a file, the git directory can be anywhere, including
// somewhere else in the project under a name nobody would guess.
func TestProjectPathRefusesAGitDirectoryKeptUnderAnotherName(t *testing.T) {
	project := filepath.Join(t.TempDir(), "project")
	writeGitDir(t, filepath.Join(project, "meta", "repo"), "[core]\n\tbare = false\n")
	if err := os.WriteFile(filepath.Join(project, ".git"), []byte("gitdir: meta/repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"meta/repo/hooks/pre-commit", "meta/repo/config"} {
		_, err := ProjectPath(project, rel)
		if err == nil || !strings.Contains(err.Error(), "git's own directory") {
			t.Errorf("ProjectPath(%q) = %v, want it refused as inside git's own directory", rel, err)
		}
	}
	if _, err := ProjectPath(project, "meta/notes.md"); err != nil {
		t.Errorf("a path beside the git directory should be allowed: %v", err)
	}
}

func TestStateFilesListingPathsInGitsDirectoryAreRefused(t *testing.T) {
	project := t.TempDir()
	stash := StashDir(project)
	if err := os.MkdirAll(stash, 0o755); err != nil {
		t.Fatal(err)
	}

	state := MountState{Entries: []MountedStateEntry{{RelativePath: ".git/hooks/pre-commit", SourceName: "team", Mode: "copy", ContentSHA256: "h"}}}
	content, _ := json.Marshal(state)
	if err := os.WriteFile(filepath.Join(stash, mountStateFileName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadMountState(project); err == nil || !strings.Contains(err.Error(), "git's own directory") {
		t.Fatalf("ReadMountState() = %v, want a refusal naming the path", err)
	}

	manifest := Manifest{".git/config": ManifestEntry{}}
	content, _ = json.Marshal(manifest)
	if err := os.WriteFile(filepath.Join(stash, runtime.ManifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (FileStateStore{}).ReadManifest(project); err == nil || !strings.Contains(err.Error(), "git's own directory") {
		t.Fatalf("ReadManifest() = %v, want a refusal naming the path", err)
	}
}

// besideProject makes a project and a file next to it that nothing may
// change, and returns both paths.
func besideProject(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	project := filepath.Join(root, "project")
	other := filepath.Join(root, "other")
	for _, dir := range []string{project, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	victim := filepath.Join(other, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	return project, victim
}

func mustBeUntouched(t *testing.T, victim string) {
	t.Helper()
	if got, err := os.ReadFile(victim); err != nil || string(got) != "keep me" {
		t.Fatalf("the file outside the project was changed: %q, %v", got, err)
	}
}

// Restoring a stashed file replaces what is at the path. A link planted
// there must not turn the restore into a write to the link's target.
func TestRestoreFileReplacesALinkInsteadOfWritingThroughIt(t *testing.T) {
	project, victim := besideProject(t)
	store := FileStateStore{}
	if err := os.MkdirAll(StashDir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(StashDir(project), "NOTES.md"), []byte("stashed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteManifest(project, Manifest{"NOTES.md": ManifestEntry{}}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(project, "NOTES.md")
	if err := os.Symlink(victim, target); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	restored, err := RestoreFile(store, project, "NOTES.md")
	if err != nil || !restored {
		t.Fatalf("RestoreFile() = %v, %v", restored, err)
	}
	mustBeUntouched(t, victim)
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the restored path should be a plain file now: %v, %v", info, err)
	}
	if got, _ := os.ReadFile(target); string(got) != "stashed" {
		t.Fatalf("restored content = %q, want the stashed bytes", got)
	}
}

// The stash holds plain files csaw put there. A link in it would have a
// restore copy some other file's content into the project.
func TestRestoreFileRefusesALinkInTheStash(t *testing.T) {
	project, victim := besideProject(t)
	store := FileStateStore{}
	if err := os.MkdirAll(StashDir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(StashDir(project), "NOTES.md")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	// Without a record in the manifest it is not an original at all.
	if restored, err := RestoreFile(store, project, "NOTES.md"); err != nil || restored {
		t.Fatalf("RestoreFile() = %v, %v; an unrecorded stash entry should be left alone", restored, err)
	}
	if _, err := os.Lstat(filepath.Join(project, "NOTES.md")); err == nil {
		t.Fatal("the content behind the link was copied into the project")
	}

	// With a record, the link is refused rather than read through.
	if err := store.WriteManifest(project, Manifest{"NOTES.md": {StashedAt: "2026-01-01T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreFile(store, project, "NOTES.md"); err == nil || !strings.Contains(err.Error(), "not a plain file") {
		t.Fatalf("RestoreFile() = %v, want a refusal", err)
	}
	if _, err := os.Lstat(filepath.Join(project, "NOTES.md")); err == nil {
		t.Fatal("the content behind the link was copied into the project")
	}
}

// Restoring an original clears it out of the stash. Before the fix the copy
// stayed, the stash folder stayed with it, and a later unmount put the copy
// back into a project that had since removed the file.
func TestRestoreFileRemovesTheStashedCopyAndIsNotRepeated(t *testing.T) {
	project := t.TempDir()
	store := FileStateStore{}
	target := filepath.Join(project, ".claude", "rules", "go.md")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := StashFile(store, project, ".claude/rules/go.md", "/source/rules/go.md"); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}

	restored, err := RestoreFile(store, project, ".claude/rules/go.md")
	if err != nil || !restored {
		t.Fatalf("RestoreFile() = %v, %v", restored, err)
	}
	if got, _ := os.ReadFile(target); string(got) != "mine" {
		t.Fatalf("restored content = %q", got)
	}
	if _, err := os.Lstat(filepath.Join(StashDir(project), ".claude")); !os.IsNotExist(err) {
		t.Fatalf("the stashed copy and its empty folders should be gone (err %v)", err)
	}
	if err := CleanupStash(store, project); err != nil {
		t.Fatalf("CleanupStash() error = %v", err)
	}
	if _, err := os.Lstat(StashDir(project)); !os.IsNotExist(err) {
		t.Fatalf("with everything restored the stash folder should be gone (err %v)", err)
	}

	// The project removes the file. Nothing is recorded, so nothing comes back.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if restored, err := RestoreFile(store, project, ".claude/rules/go.md"); err != nil || restored {
		t.Fatalf("second RestoreFile() = %v, %v; want nothing to restore", restored, err)
	}
}

// A copy an earlier csaw left in the stash after restoring it has no record
// in the manifest. It must not be put back a second time.
func TestRestoreFileIgnoresACopyTheManifestDoesNotRecord(t *testing.T) {
	project := t.TempDir()
	store := FileStateStore{}
	leftover := filepath.Join(StashDir(project), "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(leftover), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leftover, []byte("an old original"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteManifest(project, Manifest{}); err != nil {
		t.Fatal(err)
	}

	restored, err := RestoreFile(store, project, "AGENTS.md")
	if err != nil || restored {
		t.Fatalf("RestoreFile() = %v, %v; want nothing restored", restored, err)
	}
	if _, err := os.Lstat(filepath.Join(project, "AGENTS.md")); !os.IsNotExist(err) {
		t.Fatalf("a file the project does not have was put into it (err %v)", err)
	}
	if got, _ := os.ReadFile(leftover); string(got) != "an old original" {
		t.Fatal("the leftover copy is not csaw's to delete; it should still be there")
	}
}

// A record whose copy is gone has nothing to restore and is dropped, so the
// path is not treated as having an original kept from then on.
func TestRestoreFileDropsARecordWhoseCopyIsGone(t *testing.T) {
	project := t.TempDir()
	store := FileStateStore{}
	if err := os.MkdirAll(StashDir(project), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.WriteManifest(project, Manifest{"AGENTS.md": {StashedAt: "2026-01-01T00:00:00Z"}}); err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreFile(store, project, "AGENTS.md")
	if err != nil || restored {
		t.Fatalf("RestoreFile() = %v, %v", restored, err)
	}
	manifest, err := store.ReadManifest(project)
	if err != nil || len(manifest) != 0 {
		t.Fatalf("the record should be dropped: %#v, err %v", manifest, err)
	}
}

func TestStashingDoesNotWriteThroughALinkInTheStash(t *testing.T) {
	project, victim := besideProject(t)
	store := FileStateStore{}
	for _, dir := range []string{StashDir(project), filepath.Join(StashDir(project), ModifiedDirName)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(victim, filepath.Join(StashDir(project), "AGENTS.md")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := os.Symlink(victim, filepath.Join(StashDir(project), ModifiedDirName, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		if err := os.WriteFile(filepath.Join(project, name), []byte("the user's own"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := StashFile(store, project, "AGENTS.md", ""); err != nil {
		t.Fatalf("StashFile() = %v", err)
	}
	mustBeUntouched(t, victim)
	// A link already sitting at the kept name is neither written through
	// nor replaced: the kept copy takes the next free name.
	keptEdit, err := StashModified(project, "CLAUDE.md")
	if err != nil {
		t.Fatalf("StashModified() = %v", err)
	}
	mustBeUntouched(t, victim)
	if want := filepath.Join(StashDir(project), ModifiedDirName, "CLAUDE.md.1"); keptEdit != want {
		t.Fatalf("StashModified() kept the file at %s, want %s", keptEdit, want)
	}
	for _, kept := range []string{filepath.Join(StashDir(project), "AGENTS.md"), keptEdit} {
		info, err := os.Lstat(kept)
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("%s should be a plain file: %v", kept, err)
		}
		if got, _ := os.ReadFile(kept); string(got) != "the user's own" {
			t.Fatalf("%s = %q, want the stashed bytes", kept, got)
		}
	}
}

// CopyFile used to write "<name>.csaw-tmp" first. A link planted under that
// name sent the bytes wherever it pointed.
func TestCopyFileDoesNotWriteThroughALinkAtAGuessableTemporaryName(t *testing.T) {
	project, victim := besideProject(t)
	source := filepath.Join(t.TempDir(), "run.sh")
	if err := os.WriteFile(source, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(project, "run.sh")
	if err := os.Symlink(victim, target+".csaw-tmp"); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	hash, err := CopyFile(source, target)
	if err != nil {
		t.Fatalf("CopyFile() = %v", err)
	}
	mustBeUntouched(t, victim)
	if got, _ := os.ReadFile(target); string(got) != "#!/bin/sh\n" || hash != ContentSHA256(got) {
		t.Fatalf("copied content = %q, hash %s", got, hash)
	}
	if goruntime.GOOS != "windows" {
		if info, _ := os.Stat(target); info.Mode().Perm()&0o100 == 0 {
			t.Fatalf("the copy lost its executable bit: %v", info.Mode())
		}
	}

	// A copy over an existing file takes the source's permissions again.
	if err := os.Chmod(source, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := CopyFile(source, target); err != nil {
		t.Fatal(err)
	}
	if goruntime.GOOS != "windows" {
		if info, _ := os.Stat(target); info.Mode().Perm()&0o111 != 0 {
			t.Fatalf("the copy kept an executable bit its source no longer has: %v", info.Mode())
		}
	}
}

func TestRegularFileInside(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "source")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{filepath.Join(root, "rules"), filepath.Join(root, ".git"), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "rules", "go.md"))
	write(filepath.Join(root, ".git", "config"))
	write(filepath.Join(outside, "secret"))

	// Without links: a plain file, git's own file, a folder, nothing.
	if _, inside, err := RegularFileInside(root, filepath.Join(root, "rules", "go.md")); err != nil || !inside {
		t.Fatalf("a plain file in the root: inside = %v, err = %v", inside, err)
	}
	if _, inside, err := RegularFileInside(root, filepath.Join(root, ".git", "config")); err != nil || inside {
		t.Fatalf("a file in the root's .git: inside = %v, err = %v; want it kept out", inside, err)
	}
	if resolved, _, err := RegularFileInside(root, filepath.Join(root, "rules")); err == nil || resolved == "" {
		t.Fatalf("a folder: resolved = %q, err = %v; want an error that says where it leads", resolved, err)
	}
	if resolved, _, err := RegularFileInside(root, filepath.Join(root, "rules", "missing.md")); err == nil || resolved != "" {
		t.Fatalf("a missing file: resolved = %q, err = %v", resolved, err)
	}

	links := []struct {
		name   string
		target string
		inside bool
		fails  bool
	}{
		{"to-a-file-inside.md", "go.md", true, false},
		{"to-a-file-outside.md", filepath.Join(outside, "secret"), false, false},
		{"climbing-out.md", filepath.Join("..", "..", "outside", "secret"), false, false},
		{"to-gits-config.md", filepath.Join("..", ".git", "config"), false, false},
		{"to-a-folder.md", outside, false, true},
		{"to-nothing.md", "nowhere", false, true},
	}
	for _, link := range links {
		path := filepath.Join(root, "rules", link.name)
		if err := os.Symlink(link.target, path); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		_, inside, err := RegularFileInside(root, path)
		if (err != nil) != link.fails || inside != link.inside {
			t.Errorf("%s -> %s: inside = %v, err = %v; want inside = %v, an error = %v", link.name, link.target, inside, err, link.inside, link.fails)
		}
	}
}

// A source gets the rule a project does, and the refusal names it.
func TestSourcePathHoldsASourceToTheProjectRule(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "source")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{root, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := SourcePath(root, "vendor/community"); err != nil || got != filepath.Join(root, "vendor", "community") {
		t.Fatalf("SourcePath() = %q, %v", got, err)
	}
	for _, bad := range []string{"", "../x", "vendor/../../x", ".git/hooks/pre-commit", "/etc/passwd"} {
		if _, err := SourcePath(root, bad); err == nil {
			t.Errorf("SourcePath(%q) was accepted", bad)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "vendor")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if _, err := SourcePath(root, "vendor/community"); err == nil || !strings.Contains(err.Error(), "outside the source") {
		t.Fatalf("SourcePath() through a link out of the source = %v, want it refused by name", err)
	}
}

func TestReadFileInside(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "source")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "csaw.yml"), []byte("own"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "secret.yml"), []byte("someone else's"), 0o600); err != nil {
		t.Fatal(err)
	}

	if got, err := ReadFileInside(root, filepath.Join(root, "csaw.yml")); err != nil || string(got) != "own" {
		t.Fatalf("a plain file: %q, %v", got, err)
	}
	if _, err := ReadFileInside(root, filepath.Join(root, "missing.yml")); !os.IsNotExist(err) {
		t.Fatalf("a missing file should read as not existing, got %v", err)
	}

	if err := os.Symlink("csaw.yml", filepath.Join(root, "alias.yml")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if got, err := ReadFileInside(root, filepath.Join(root, "alias.yml")); err != nil || string(got) != "own" {
		t.Fatalf("a link inside the root: %q, %v", got, err)
	}
	if err := os.Symlink(filepath.Join("..", "secret.yml"), filepath.Join(root, "out.yml")); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadFileInside(root, filepath.Join(root, "out.yml")); err == nil || len(got) != 0 {
		t.Fatalf("a link out of the root was read: %q, %v", got, err)
	}
	if err := os.Symlink("nowhere", filepath.Join(root, "dangling.yml")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFileInside(root, filepath.Join(root, "dangling.yml")); !os.IsNotExist(err) {
		t.Fatalf("a link to nothing should read as not existing, got %v", err)
	}
}

// A file csaw moves aside to mount over can be a link: people link
// CLAUDE.md to AGENTS.md, or to a file kept elsewhere. It is set aside and
// brought back as that link. Copying what it points at would hand the user
// back a different thing, and bring a file from elsewhere into the project.
func TestStashKeepsALinkAsALink(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(base, "notes.md")
	if err := os.WriteFile(outside, []byte("kept elsewhere"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(project, "AGENTS.md")
	if err := os.Symlink(outside, target); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	store := FileStateStore{}
	// As the system reports it, which is what "the same link" means.
	wantTarget, err := os.Readlink(target)
	if err != nil {
		t.Fatal(err)
	}

	if err := StashFile(store, project, "AGENTS.md", "/source/AGENTS.md"); err != nil {
		t.Fatalf("StashFile() = %v", err)
	}
	manifest, err := store.ReadManifest(project)
	if err != nil {
		t.Fatal(err)
	}
	if got := manifest["AGENTS.md"].LinkTarget; got != wantTarget {
		t.Fatalf("recorded link target = %q, want %q", got, wantTarget)
	}
	err = filepath.WalkDir(StashDir(project), func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		if content, _ := os.ReadFile(path); strings.Contains(string(content), "kept elsewhere") {
			t.Errorf("%s holds a copy of the file the link pointed at", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// The mount replaces the link with its own file; unmount removes that.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	restored, err := RestoreFile(store, project, "AGENTS.md")
	if err != nil || !restored {
		t.Fatalf("RestoreFile() = %v, %v", restored, err)
	}
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link came back as something else: %v, %v", info, err)
	}
	if got, _ := os.Readlink(target); got != wantTarget {
		t.Fatalf("restored link points at %q, want %q", got, wantTarget)
	}
	if manifest, _ := store.ReadManifest(project); len(manifest) != 0 {
		t.Fatalf("the manifest still lists it: %v", manifest)
	}
}

// Clearing the mount state deletes a file. With .csaw-stash a link out of
// the project, that must not delete one somewhere else.
func TestClearingMountStateDoesNotDeleteThroughALinkedStash(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	elsewhere := filepath.Join(base, "elsewhere")
	for _, dir := range []string{project, elsewhere} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	kept := filepath.Join(elsewhere, mountStateFileName)
	if err := os.WriteFile(kept, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(project, runtime.StashDirName)); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if err := WriteMountState(project, MountState{}); err == nil {
		t.Fatal("WriteMountState() went through a .csaw-stash linked out of the project")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("a file outside the project was deleted: %v", err)
	}
}

// On a disk that does not tell upper case from lower, a folder named under
// another spelling is the same folder, and a file in it is inside. Only the
// spelling was compared, so a source registered as Team and recorded as
// team had its own files refused.
func TestRegularFileInsideKnowsAFolderUnderAnotherSpelling(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "Team")
	for _, dir := range []string{filepath.Join(root, "rules"), filepath.Join(root, ".git")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{filepath.Join(root, "rules", "go.md"), filepath.Join(root, ".git", "config")} {
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	other := filepath.Join(base, "team")

	if _, err := os.Stat(other); err != nil {
		// This disk tells them apart: a folder of that name is another
		// folder, and a file in Team is not in it.
		if err := os.MkdirAll(other, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, inside, err := RegularFileInside(other, filepath.Join(root, "rules", "go.md")); err != nil || inside {
			t.Fatalf("a file in Team, asked of the separate folder team: inside = %v, err = %v; want it outside", inside, err)
		}
		return
	}

	if _, inside, err := RegularFileInside(other, filepath.Join(root, "rules", "go.md")); err != nil || !inside {
		t.Fatalf("a file in Team, asked of the same folder spelled team: inside = %v, err = %v; want it inside", inside, err)
	}
	if _, inside, err := RegularFileInside(root, filepath.Join(other, "RULES", "go.md")); err != nil || !inside {
		t.Fatalf("a file spelled team/RULES, asked of Team: inside = %v, err = %v; want it inside", inside, err)
	}
	// git's own files stay out under any spelling.
	if _, inside, err := RegularFileInside(other, filepath.Join(root, ".git", "config")); err != nil || inside {
		t.Fatalf("the folder's .git/config under another spelling: inside = %v, err = %v; want it kept out", inside, err)
	}
	if _, inside, err := RegularFileInside(other, filepath.Join(root, ".GIT", "config")); err != nil || inside {
		t.Fatalf("the folder's .GIT/config under another spelling: inside = %v, err = %v; want it kept out", inside, err)
	}
	// A folder beside it is still outside.
	beside := filepath.Join(base, "elsewhere")
	if err := os.MkdirAll(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beside, "secret"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, inside, err := RegularFileInside(other, filepath.Join(beside, "secret")); err != nil || inside {
		t.Fatalf("a file beside the folder: inside = %v, err = %v; want it outside", inside, err)
	}
}
