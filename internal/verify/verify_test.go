package verify

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func write(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func hashOf(content string) string {
	return workspace.ContentSHA256([]byte(content))
}

func TestProjectChecksEachModeTheWayItIsMounted(t *testing.T) {
	project := t.TempDir()
	source := t.TempDir()

	write(t, filepath.Join(project, "AGENTS.md"), "copied")
	write(t, filepath.Join(project, "CLAUDE.md"), "written by csaw")
	write(t, filepath.Join(source, "rules", "go.md"), "linked")
	if err := os.MkdirAll(filepath.Join(project, ".claude", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	linked := true
	if err := os.Symlink(filepath.Join(source, "rules", "go.md"), filepath.Join(project, ".claude", "rules", "go.md")); err != nil {
		linked = false
	}

	locked := lock.File{Entries: []lock.EntryLock{
		{Path: "AGENTS.md", Source: "team", Mode: "copy", ContentSHA256: hashOf("copied")},
		{Path: "CLAUDE.md", Source: "team", Mode: "generated", ContentSHA256: hashOf("written by csaw")},
		{Path: ".claude/settings.json", Source: "team", Mode: workspace.ModeMergeHooks, ContentSHA256: hashOf("hooks")},
		{Path: "NOHASH.md", Source: "team", Mode: "copy"},
		{Path: "../outside.md", Source: "team", Mode: "copy", ContentSHA256: hashOf("x")},
	}}
	if linked {
		locked.Entries = append(locked.Entries, lock.EntryLock{Path: ".claude/rules/go.md", Source: "team", Mode: "symlink", ContentSHA256: hashOf("linked")})
	}

	report := Project(project, locked, workspace.MountState{})
	wantVerified := 2
	if linked {
		wantVerified = 3
	}
	if report.Verified != wantVerified || report.Files != len(locked.Entries) {
		t.Fatalf("verified %d of %d, want %d: %+v", report.Verified, report.Files, wantVerified, report)
	}
	// Hooks merged on another machine, and an entry with no hash, cannot
	// be settled from the lock; neither is called a failure.
	if len(report.Unchecked) != 2 {
		t.Fatalf("unchecked = %+v, want the merged hooks and the entry with no hash", report.Unchecked)
	}
	// A path that leaves the project is never opened.
	if len(report.Problems) != 1 || report.Problems[0].Path != "../outside.md" || report.Problems[0].Problem != Replaced {
		t.Fatalf("problems = %+v, want only the path outside the project", report.Problems)
	}
	if report.OK(false) || report.OK(true) {
		t.Fatal("a report with a problem is OK")
	}

	if linked {
		// The link still resolves, to other content.
		write(t, filepath.Join(source, "rules", "go.md"), "changed in the source")
		report = Project(project, lock.File{Entries: []lock.EntryLock{
			{Path: ".claude/rules/go.md", Source: "team", Mode: "symlink", ContentSHA256: hashOf("linked")},
		}}, workspace.MountState{})
		if len(report.Problems) != 1 || report.Problems[0].Problem != Changed {
			t.Fatalf("a link to changed content: %+v", report.Problems)
		}
	}
}

func TestStrictCountsWhatCouldNotBeChecked(t *testing.T) {
	project := t.TempDir()
	report := Project(project, lock.File{Entries: []lock.EntryLock{
		{Path: ".codex/hooks.json", Source: "team", Mode: workspace.ModeMergeHooks, ContentSHA256: hashOf("hooks")},
	}}, workspace.MountState{})
	if !report.OK(false) {
		t.Fatalf("an unchecked entry failed a plain verify: %+v", report)
	}
	if report.OK(true) {
		t.Fatal("an unchecked entry passed a strict verify")
	}
}

// A personal file mounted over a locked one is not the locked file, and
// verify says so like any other. What it adds is whose file is there:
// csaw sync, the usual way back, leaves a personal file where it is.
func TestAPersonalFileOverALockedOneIsStillNotTheLockedFile(t *testing.T) {
	project := t.TempDir()
	write(t, filepath.Join(project, ".claude", "rules", "go.md"), "my rule")
	write(t, filepath.Join(project, ".claude", "rules", "py.md"), "edited by hand")
	write(t, filepath.Join(project, "AGENTS.md"), "team instructions")
	locked := lock.File{Entries: []lock.EntryLock{
		{Path: ".claude/rules/go.md", Source: "team", Mode: "copy", ContentSHA256: hashOf("the team's rule")},
		{Path: ".claude/rules/py.md", Source: "team", Mode: "copy", ContentSHA256: hashOf("the team's other rule")},
		{Path: "AGENTS.md", Source: "team", Mode: "copy", ContentSHA256: hashOf("team instructions")},
	}}
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{
		{RelativePath: ".claude/rules/go.md", SourceName: "me", Mode: "copy", ContentSHA256: hashOf("my rule"), Personal: true},
		{RelativePath: ".claude/rules/py.md", SourceName: "team", Mode: "copy", ContentSHA256: hashOf("the team's other rule")},
		{RelativePath: "AGENTS.md", SourceName: "team", Mode: "copy", ContentSHA256: hashOf("team instructions")},
	}}

	report := Project(project, locked, state)

	if report.OK(false) || report.Verified != 1 || len(report.Problems) != 2 {
		t.Fatalf("report = %+v, want the two files that are not the locked ones reported", report)
	}
	under, edited := report.Problems[0], report.Problems[1]
	if under.Path != ".claude/rules/go.md" || under.Problem != Changed || under.Personal != "me" || under.Detail == "" {
		t.Fatalf("the file under a personal one is reported as %+v", under)
	}
	if edited.Path != ".claude/rules/py.md" || edited.Personal != "" || edited.Detail != "" {
		t.Fatalf("the file edited by hand is reported as %+v", edited)
	}
}
