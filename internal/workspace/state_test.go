package workspace

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func TestStashAndRestore(t *testing.T) {
	project := t.TempDir()
	target := filepath.Join(project, "AGENTS.md")
	if err := os.WriteFile(target, []byte("local"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	store := FileStateStore{}
	if err := StashFile(store, project, "AGENTS.md", "/tmp/source"); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}

	if err := os.WriteFile(target, []byte("changed"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	restored, err := RestoreFile(store, project, "AGENTS.md")
	if err != nil {
		t.Fatalf("RestoreFile() error = %v", err)
	}
	if !restored {
		t.Fatal("RestoreFile() restored = false, want true")
	}

	content, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(content) != "local" {
		t.Fatalf("restored content = %q, want %q", string(content), "local")
	}
}

func TestCleanupStashPreservesOtherStateFiles(t *testing.T) {
	project := t.TempDir()
	stashDir := StashDir(project)
	if err := os.MkdirAll(stashDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stashDir, "pins.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CleanupStash(FileStateStore{}, project); err != nil {
		t.Fatalf("CleanupStash() error = %v", err)
	}

	if _, err := os.Stat(filepath.Join(stashDir, "pins.json")); err != nil {
		t.Fatalf("pins.json should be preserved, got %v", err)
	}
}

func TestAddExclusion(t *testing.T) {
	project := t.TempDir()
	gitInfo := filepath.Join(project, ".git", "info")
	if err := os.MkdirAll(gitInfo, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	added, err := AddExclusion(project, "AGENTS.md")
	if err != nil {
		t.Fatalf("AddExclusion() error = %v", err)
	}
	if !added {
		t.Fatal("AddExclusion() added = false, want true")
	}

	lines, err := ReadExclude(project)
	if err != nil {
		t.Fatalf("ReadExclude() error = %v", err)
	}
	// A leading slash: the file at the project root, and no file of the
	// same name below it.
	if len(lines) < 2 || lines[len(lines)-2] != runtime.ManagedComment || lines[len(lines)-1] != "/AGENTS.md" {
		t.Fatalf("exclude contents = %v", lines)
	}
}

func TestAddRemoveExclusionRestoresTheFile(t *testing.T) {
	project := t.TempDir()
	original := "# git ls-files --others --exclude-from=.git/info/exclude\n# *~\n"
	excludePath := filepath.Join(project, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(excludePath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	paths := []string{"AGENTS.md", ".claude/rules/go.md", ".csaw-stash"}
	for cycle := 0; cycle < 3; cycle++ {
		for _, path := range paths {
			if _, err := AddExclusion(project, path); err != nil {
				t.Fatalf("AddExclusion(%s) error = %v", path, err)
			}
		}
		// Remove in a different order than added, so entries in the
		// middle of the managed block are removed too.
		for _, path := range []string{paths[1], paths[0], paths[2]} {
			if _, err := RemoveExclusion(project, path); err != nil {
				t.Fatalf("RemoveExclusion(%s) error = %v", path, err)
			}
		}
	}

	got, err := os.ReadFile(excludePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != original {
		t.Fatalf("exclude after add/remove cycles = %q, want %q", got, original)
	}
}

func TestRemoveExclusionKeepsOtherEntriesSeparated(t *testing.T) {
	project := t.TempDir()
	for _, path := range []string{"A.md", "B.md", "C.md"} {
		if _, err := AddExclusion(project, path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := RemoveExclusion(project, "B.md"); err != nil {
		t.Fatal(err)
	}
	lines, err := ReadExclude(project)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{runtime.ManagedComment, "/A.md", "", runtime.ManagedComment, "/C.md"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("exclude = %q, want %q", lines, want)
	}
}

func TestRemoveExclusionCleansUpAccumulatedBlankLines(t *testing.T) {
	project := t.TempDir()
	excludePath := filepath.Join(project, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		t.Fatal(err)
	}
	// What older csaw versions left behind after several cycles.
	content := "# *~\n\n\n\n\n" + runtime.ManagedComment + "\nAGENTS.md\n"
	if err := os.WriteFile(excludePath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveExclusion(project, "AGENTS.md"); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(excludePath)
	if string(got) != "# *~\n" {
		t.Fatalf("exclude = %q, want the blank run removed", got)
	}
}

// The manifest is a file in the project like any other. A name in it is
// used only when it is another spelling of the path's own name.
func TestRestorePathTakesOnlyAnotherSpellingOfTheSameName(t *testing.T) {
	dir := filepath.Join("project", ".claude")
	mounted := filepath.Join(dir, "CLAUDE.md")
	for name, want := range map[string]string{
		"":                   mounted,
		"CLAUDE.md":          mounted,
		"Claude.md":          filepath.Join(dir, "Claude.md"),
		"claude.MD":          filepath.Join(dir, "claude.MD"),
		"other.md":           mounted,
		"../CLAUDE.md":       mounted,
		"../../.git/config":  mounted,
		"sub/Claude.md":      mounted,
		"/etc/passwd":        mounted,
		"Claude.md/../../x":  mounted,
		"CLAUDE.md ":         mounted,
		"C:\\Users\\x\\a.md": mounted,
	} {
		if got := restorePath(mounted, ManifestEntry{Name: name}); got != want {
			t.Errorf("restorePath with name %q = %q, want %q", name, got, want)
		}
	}
}

// A stash that holds only what a stopped run leaves, empty folders and
// csaw's own temporary files, is removed. One real file in it keeps it.
func TestCleanupStashSeesThroughWhatAStoppedRunLeaves(t *testing.T) {
	project := t.TempDir()
	stashDir := StashDir(project)
	for _, dir := range []string{"modified", filepath.Join(".claude", "rules")} {
		if err := os.MkdirAll(filepath.Join(stashDir, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	temps := []string{
		".mount-state.json.csaw-tmp-1-2",
		".manifest.json.csaw-tmp-12345",
		filepath.Join(".claude", "rules", ".go.md.csaw-tmp-3-4"),
	}
	for _, name := range temps {
		if err := os.WriteFile(filepath.Join(stashDir, name), []byte("half"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	kept := filepath.Join(stashDir, ".claude", "rules", "mine.md")
	if err := os.WriteFile(kept, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := CleanupStash(FileStateStore{}, project); err != nil {
		t.Fatalf("CleanupStash() error = %v", err)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("a real file in the stash should keep it, got %v", err)
	}

	if err := os.Remove(kept); err != nil {
		t.Fatal(err)
	}
	if err := CleanupStash(FileStateStore{}, project); err != nil {
		t.Fatalf("CleanupStash() error = %v", err)
	}
	if _, err := os.Lstat(stashDir); !os.IsNotExist(err) {
		t.Fatalf("the stash should be gone, stat err = %v", err)
	}
}

// A stash that stays, because it holds edits the user has not collected,
// still loses the temporary files a stopped csaw left in it.
func TestSweepStashTempsRemovesWhatAStoppedCsawLeftAndNothingElse(t *testing.T) {
	project := t.TempDir()
	stashDir := StashDir(project)
	kept := filepath.Join(stashDir, ModifiedDirName, ".claude", "rules", "go.md")
	original := filepath.Join(stashDir, ".claude", "rules", ".hidden.md")
	left := filepath.Join(stashDir, ".claude", "rules", ".go.md.csaw-tmp-12345")
	fresh := filepath.Join(stashDir, ".mount-state.json.csaw-tmp-"+strconv.Itoa(os.Getpid())+"-77")
	for _, path := range []string{kept, original, left, fresh} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(left, long, long); err != nil {
		t.Fatal(err)
	}

	SweepStashTemps(project)

	if _, err := os.Lstat(left); !os.IsNotExist(err) {
		t.Fatalf("the temporary file a stopped csaw left should be gone, stat err = %v", err)
	}
	for _, path := range []string{kept, original, fresh} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("%s should be left alone: %v", path, err)
		}
	}
}
