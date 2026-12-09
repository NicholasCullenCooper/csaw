package mount

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type staticResolver struct {
	action ConflictAction
}

func (r staticResolver) Resolve(conflict Conflict) (ConflictAction, error) {
	_ = conflict
	return r.action, nil
}

func TestApplyUnmountAndRestoreState(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}

	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	sourceRoot := filepath.Join(root, "source")

	if err := os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sourceRoot, "agents"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	sourceFile := filepath.Join(sourceRoot, "agents", "base.md")
	if err := os.WriteFile(sourceFile, []byte("source"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	targetFile := filepath.Join(project, "agents", "base.md")
	if err := os.MkdirAll(filepath.Dir(targetFile), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(targetFile, []byte("local"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	result, err := ApplyWithOptions(project, paths, []SourceEntry{{
		SourceName:    "personal",
		RelativePath:  "agents/base.md",
		QualifiedPath: "personal/agents/base.md",
		FullPath:      sourceFile,
	}}, staticResolver{action: ConflictOverwrite}, ApplyOptions{Mode: ModeSymlink})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Linked != 1 || result.Stashed != 1 {
		t.Fatalf("Apply() result = %#v", result)
	}

	if _, err := os.Lstat(targetFile); err != nil {
		t.Fatalf("Lstat() error = %v", err)
	}
	if !linkmode.IsLink(linkmode.Detect(), targetFile, sourceFile) {
		t.Fatal("mounted target is not a csaw-managed link")
	}

	restoreState, err := workspace.ReadRestoreState(paths, project)
	if err != nil {
		t.Fatalf("ReadRestoreState() error = %v", err)
	}
	if len(restoreState.Entries) != 1 {
		t.Fatalf("restore state = %#v, want 1 entry", restoreState)
	}

	unmountResult, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if unmountResult.Removed != 1 || unmountResult.Restored != 1 {
		t.Fatalf("Unmount() result = %#v", unmountResult)
	}

	content, err := os.ReadFile(targetFile)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	if string(content) != "local" {
		t.Fatalf("restored content = %q, want %q", string(content), "local")
	}
}

func TestApplyRecordsProtectedSourceHash(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}

	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	sourceRoot := filepath.Join(root, "source")

	if err := os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755); err != nil {
		t.Fatalf("MkdirAll(project) error = %v", err)
	}
	if err := os.MkdirAll(sourceRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll(source) error = %v", err)
	}

	sourceFile := filepath.Join(sourceRoot, "AGENTS.md")
	if err := os.WriteFile(sourceFile, []byte("approved"), 0o644); err != nil {
		t.Fatalf("WriteFile(source) error = %v", err)
	}
	wantHash, err := workspace.FileSHA256(sourceFile)
	if err != nil {
		t.Fatalf("FileSHA256() error = %v", err)
	}

	_, err = Apply(project, paths, []SourceEntry{{
		SourceName:    "team",
		RelativePath:  "AGENTS.md",
		QualifiedPath: "team/AGENTS.md",
		FullPath:      sourceFile,
		Protected:     true,
	}}, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	state, err := workspace.ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	if got, want := len(state.Entries), 1; got != want {
		t.Fatalf("len(state.Entries) = %d, want %d", got, want)
	}
	if !state.Entries[0].Protected {
		t.Fatal("mounted state entry should be marked protected")
	}
	if state.Entries[0].SourceSHA256 != wantHash {
		t.Fatalf("SourceSHA256 = %q, want %q", state.Entries[0].SourceSHA256, wantHash)
	}
}

func TestIgnorePatternsFilterEntries(t *testing.T) {
	root := t.TempDir()
	sourceRoot := filepath.Join(root, "source")
	if err := os.MkdirAll(filepath.Join(sourceRoot, "skills", "experimental"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, runtime.IgnoreFile), []byte("skills/experimental/**\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "skills", "experimental", "SKILL.md"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(sourceRoot, "skills", "stable.md"), []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	entries, err := EnumerateSourceEntries(sources.CatalogSource{Name: "personal", Root: sourceRoot})
	if err != nil {
		t.Fatalf("EnumerateSourceEntries() error = %v", err)
	}
	patterns, err := ReadIgnorePatterns(sourceRoot)
	if err != nil {
		t.Fatalf("ReadIgnorePatterns() error = %v", err)
	}
	filtered, err := ApplyIgnore(entries, patterns)
	if err != nil {
		t.Fatalf("ApplyIgnore() error = %v", err)
	}
	if got, want := len(filtered), 1; got != want {
		t.Fatalf("len(filtered) = %d, want %d (%v)", got, want, filtered)
	}
}

func TestResolveConflictsByPriorityHigherWins(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "AGENTS.md", Priority: 0},
		{SourceName: "personal", RelativePath: "AGENTS.md", Priority: 10},
	}
	resolved, err := resolveConflictsByPriority(entries)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resolved) != 1 {
		t.Fatalf("len = %d, want 1", len(resolved))
	}
	if resolved[0].SourceName != "personal" {
		t.Fatalf("winner = %q, want personal", resolved[0].SourceName)
	}
}

func TestResolveConflictsByPriorityTiedErrors(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "AGENTS.md", Priority: 0},
		{SourceName: "community", RelativePath: "AGENTS.md", Priority: 0},
	}
	_, err := resolveConflictsByPriority(entries)
	if err == nil {
		t.Fatal("expected error for tied priority")
	}
}

// Two files of one source on one path were reported as "multiple sources
// with equal priority", naming the source twice, with advice to set a
// priority, which is between sources and settles nothing here.
func TestResolveConflictsSaysWhenTheTwoFilesAreInOneSource(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: ".claude/skills/review/SKILL.md", SourceRel: "skills/review/SKILL.md"},
		{SourceName: "team", RelativePath: ".claude/skills/review/SKILL.md", SourceRel: "skills/experimental/review/SKILL.md"},
	}
	_, err := resolveConflictsByPriority(entries)
	if err == nil {
		t.Fatal("expected an error for two files on one path")
	}
	for _, want := range []string{"two files of one source", ".claude/skills/review/SKILL.md (skills/experimental/review/SKILL.md and skills/review/SKILL.md, both in team)", "experimental/"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should say %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "priority") {
		t.Errorf("priority cannot settle two files of one source:\n%v", err)
	}

	// Two sources at one priority is still a question of priority.
	_, err = resolveConflictsByPriority([]SourceEntry{
		{SourceName: "team", RelativePath: "AGENTS.md", SourceRel: "AGENTS.md"},
		{SourceName: "mine", RelativePath: "AGENTS.md", SourceRel: "AGENTS.md"},
	})
	if err == nil || !strings.Contains(err.Error(), "ambiguous mount selection") || !strings.Contains(err.Error(), "--priority") {
		t.Errorf("two sources at one priority: %v", err)
	}
}

func TestResolveConflictsProtectedWinsOverPriority(t *testing.T) {
	// Even with higher priority on personal, the team's protected file wins.
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "AGENTS.md", Priority: 0, Protected: true},
		{SourceName: "personal", RelativePath: "AGENTS.md", Priority: 100},
	}
	resolved, err := resolveConflictsByPriority(entries)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resolved) != 1 || resolved[0].SourceName != "team" {
		t.Fatalf("protected team file should win; got %v", resolved)
	}
}

// A protected file wins over other sources. Two files of its own source on
// one path were not reported: the protected one was queued once for each.
func TestResolveConflictsReportsTwoFilesOfTheProtectingSource(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: ".claude/skills/review/SKILL.md", SourceRel: "skills/review/SKILL.md", Protected: true},
		{SourceName: "team", RelativePath: ".claude/skills/review/SKILL.md", SourceRel: "skills/experimental/review/SKILL.md"},
		{SourceName: "mine", RelativePath: ".claude/skills/review/SKILL.md", SourceRel: "skills/review/SKILL.md", Priority: 10},
	}
	resolved, err := resolveConflictsByPriority(entries)
	if err == nil {
		t.Fatalf("expected an error for two files of one source on one path, got %d entries", len(resolved))
	}
	if !strings.Contains(err.Error(), "two files of one source") || !strings.Contains(err.Error(), "both in team") {
		t.Errorf("error should name the two files and their source:\n%v", err)
	}
}

// A hooks file that gives a tool nothing it can run is planned as an entry
// that carries only the notes saying so. It names the tool's hooks file and
// no source, and it stood against another source's hooks for that file as
// a rival of equal priority: the mount stopped with "ambiguous mount
// selection ... (, tools)", or with "two files of one source ... ( and ,
// both in )" when two sources each gave the tool nothing.
func TestHooksAToolCannotRunAreNoRivalForItsHooksFile(t *testing.T) {
	nothing := func(source string) SourceEntry {
		return SourceEntry{RelativePath: ".codex/hooks.json", MergeHooks: true, Notes: []string{source + "/hooks/hooks.json: nothing Codex can run; skipped"}}
	}
	real := SourceEntry{
		SourceName:   "tools",
		RelativePath: ".codex/hooks.json",
		SourceRel:    "hooks/hooks.json",
		MergeHooks:   true,
		Content:      `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"done.sh"}]}]}}`,
	}

	resolved, err := resolveConflictsByPriority(withoutNotesOnly([]SourceEntry{nothing("extra"), real}))
	if err != nil {
		t.Fatalf("one source with hooks the tool runs, one without: %v", err)
	}
	if len(resolved) != 1 || resolved[0].SourceName != "tools" {
		t.Fatalf("the hooks the tool can run should be the only entry, got %+v", resolved)
	}

	resolved, err = resolveConflictsByPriority(withoutNotesOnly([]SourceEntry{nothing("extra"), nothing("team")}))
	if err != nil {
		t.Fatalf("two sources that give the tool nothing: %v", err)
	}
	if len(resolved) != 0 {
		t.Fatalf("nothing should be placed, got %+v", resolved)
	}

	if _, err := PlannedState([]SourceEntry{nothing("extra"), real}, DefaultMountMode); err != nil {
		t.Fatalf("PlannedState: %v", err)
	}
}

// The same entry had the tool's folder made before it was passed over, so
// a project that never had .codex/ got an empty one that no record named
// and unmount left behind. A hooks file that does not parse did the same
// with a hooks/ folder at the project root.
func TestApplyMakesNoFolderForHooksAToolCannotRun(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755)

	entries := []SourceEntry{
		{RelativePath: ".codex/hooks.json", MergeHooks: true, Notes: []string{"team/hooks/hooks.json: nothing Codex can run; skipped"}},
		{SourceName: "team", RelativePath: "hooks/hooks.json", MergeHooks: true, Notes: []string{"team/hooks/hooks.json: does not parse; hooks not projected"}},
	}
	if _, err := Apply(project, paths, entries, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	for _, folder := range []string{".codex", "hooks"} {
		if _, err := os.Lstat(filepath.Join(project, folder)); !os.IsNotExist(err) {
			t.Errorf("%s/ should not be made for hooks that are not placed (err = %v)", folder, err)
		}
	}
}

func TestResolveConflictsTwoSourcesProtectSamePathErrors(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "AGENTS.md", Protected: true},
		{SourceName: "community", RelativePath: "AGENTS.md", Protected: true},
	}
	_, err := resolveConflictsByPriority(entries)
	if err == nil {
		t.Fatal("expected protection conflict error")
	}
}

func TestResolveConflictsByPriorityNoConflict(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "AGENTS.md", Priority: 0},
		{SourceName: "personal", RelativePath: "skills/foo/SKILL.md", Priority: 10},
	}
	resolved, err := resolveConflictsByPriority(entries)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resolved) != 2 {
		t.Fatalf("len = %d, want 2", len(resolved))
	}
}

func canCreateSymlink() (bool, string) {
	root, err := os.MkdirTemp("", "csaw-symlink-*")
	if err != nil {
		return false, err.Error()
	}
	defer os.RemoveAll(root)
	target := filepath.Join(root, "target")
	link := filepath.Join(root, "link")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		return false, err.Error()
	}
	if err := os.Symlink(target, link); err != nil {
		return false, err.Error()
	}
	return true, ""
}

func generatedBridgeFixture(t *testing.T) (project string, paths runtime.Paths, entry SourceEntry) {
	t.Helper()
	root := t.TempDir()
	paths = runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project = filepath.Join(root, "project")
	sourceRoot := filepath.Join(root, "source")
	if err := os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.MkdirAll(sourceRoot, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	agents := filepath.Join(sourceRoot, "AGENTS.md")
	if err := os.WriteFile(agents, []byte("# instructions\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	entry = SourceEntry{
		SourceName:    "team",
		RelativePath:  "CLAUDE.md",
		QualifiedPath: "team/AGENTS.md→CLAUDE.md",
		FullPath:      agents,
		Generated:     true,
		Content:       "@AGENTS.md\n",
	}
	return project, paths, entry
}

func TestApplyWritesAndUnmountsGeneratedFiles(t *testing.T) {
	project, paths, entry := generatedBridgeFixture(t)
	target := filepath.Join(project, "CLAUDE.md")

	result, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Linked != 1 {
		t.Fatalf("Apply() result = %#v, want 1 written", result)
	}

	info, err := os.Lstat(target)
	if err != nil {
		t.Fatalf("Lstat() error = %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatal("generated file must be a regular file, not a link")
	}
	content, _ := os.ReadFile(target)
	if string(content) != entry.Content {
		t.Fatalf("generated content = %q, want %q", content, entry.Content)
	}

	state, err := workspace.ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	if len(state.Entries) != 1 || !state.Entries[0].Generated || state.Entries[0].ContentSHA256 == "" {
		t.Fatalf("mount state should record a generated entry with a content hash: %#v", state.Entries)
	}

	again, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip})
	if err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if again.AlreadyLinked != 1 || again.Linked != 0 {
		t.Fatalf("re-applying an identical generated file should be a no-op: %#v", again)
	}

	unmountResult, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if unmountResult.Removed != 1 || len(unmountResult.KeptModified) != 0 {
		t.Fatalf("Unmount() result = %#v", unmountResult)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("generated file should be removed on unmount")
	}
}

func TestUnmountPreservesEditedGeneratedFile(t *testing.T) {
	project, paths, entry := generatedBridgeFixture(t)
	target := filepath.Join(project, "CLAUDE.md")

	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := os.WriteFile(target, []byte("@AGENTS.md\n\n## my additions\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	result, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(result.KeptModified) != 1 {
		t.Fatalf("expected the edited file to be kept, got %#v", result)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("edited generated file should leave the project root")
	}
	kept, err := os.ReadFile(result.KeptModified[0])
	if err != nil {
		t.Fatalf("kept file unreadable: %v", err)
	}
	if string(kept) != "@AGENTS.md\n\n## my additions\n" {
		t.Fatalf("kept content = %q", kept)
	}
	if !strings.Contains(filepath.ToSlash(result.KeptModified[0]), ".csaw-stash/modified/CLAUDE.md") {
		t.Fatalf("kept path = %q, want it under .csaw-stash/modified/", result.KeptModified[0])
	}
}

func TestRepairRewritesMissingGeneratedFile(t *testing.T) {
	project, paths, entry := generatedBridgeFixture(t)
	target := filepath.Join(project, "CLAUDE.md")

	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}

	result, statuses, err := repairAnywhere(project)
	if err != nil {
		t.Fatalf("Repair() error = %v", err)
	}
	if result.Linked != 1 {
		t.Fatalf("Repair() result = %#v, want 1 rewritten", result)
	}
	for _, status := range statuses {
		if !status.Healthy {
			t.Fatalf("status after repair = %#v", status)
		}
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != entry.Content {
		t.Fatalf("rewritten content = %q (err %v), want %q", content, err, entry.Content)
	}
}

func TestEntriesFromMountedStateCarriesGeneratedContent(t *testing.T) {
	entries := EntriesFromMountedState(workspace.MountState{Entries: []workspace.MountedStateEntry{{
		RelativePath: "CLAUDE.md", SourceName: "team", SourcePath: "/team/AGENTS.md", Generated: true, Content: "@AGENTS.md\n",
	}}})
	if len(entries) != 1 || !entries[0].Generated || entries[0].Content != "@AGENTS.md\n" {
		t.Fatalf("restore entries lost generated content: %#v", entries)
	}
}

func copyFixture(t *testing.T) (project string, paths runtime.Paths, entry SourceEntry, sourceFile string) {
	t.Helper()
	root := t.TempDir()
	paths = runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project = filepath.Join(root, "project")
	sourceRoot := filepath.Join(root, "source")
	if err := os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sourceRoot, "rules"), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	sourceFile = filepath.Join(sourceRoot, "rules", "go.md")
	if err := os.WriteFile(sourceFile, []byte("v1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	entry = SourceEntry{
		SourceName:    "team",
		RelativePath:  ".claude/rules/go.md",
		QualifiedPath: "team/rules/go.md",
		FullPath:      sourceFile,
	}
	return project, paths, entry, sourceFile
}

func TestApplyCopyModeWritesPlainFilesWithHashes(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	target := filepath.Join(project, ".claude", "rules", "go.md")

	result, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Linked != 1 {
		t.Fatalf("Apply() result = %#v", result)
	}
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("copy mode must write a regular file (err %v)", err)
	}
	if content, _ := os.ReadFile(target); string(content) != "v1\n" {
		t.Fatalf("copied content = %q", content)
	}

	state, _ := workspace.ReadMountState(project)
	wantHash, _ := workspace.FileSHA256(sourceFile)
	if len(state.Entries) != 1 || state.Entries[0].Mode != "copy" || state.Entries[0].ContentSHA256 != wantHash || state.Entries[0].SourceSHA256 != wantHash {
		t.Fatalf("state should record copy mode and hashes: %#v", state.Entries)
	}

	again, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip})
	if err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if again.AlreadyLinked != 1 || again.Linked != 0 {
		t.Fatalf("identical copy should be a no-op: %#v", again)
	}

	unmountResult, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if unmountResult.Removed != 1 || len(unmountResult.KeptModified) != 0 {
		t.Fatalf("Unmount() result = %#v", unmountResult)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("unmodified copy should be removed")
	}
}

func TestCopyModePreservesExecutableBit(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows has no executable permission bit")
	}
	project, paths, entry, sourceFile := copyFixture(t)
	if err := os.Chmod(sourceFile, 0o755); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	info, err := os.Stat(filepath.Join(project, ".claude", "rules", "go.md"))
	if err != nil {
		t.Fatalf("Stat() error = %v", err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("executable bit lost: %v", info.Mode())
	}
}

func TestRepairRefreshesStaleCopyAndKeepsEdits(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	target := filepath.Join(project, ".claude", "rules", "go.md")
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	// Source moves on: the copy is stale and update refreshes it.
	if err := os.WriteFile(sourceFile, []byte("v2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	statuses := drift.InspectMountState(project, mustState(t, project), linkmode.Detect())
	if statuses[0].Issue != drift.IssueStale {
		t.Fatalf("expected stale, got %#v", statuses[0])
	}
	result, after, err := repairAnywhere(project)
	if err != nil {
		t.Fatalf("Repair() error = %v", err)
	}
	if result.Linked != 1 || !after[0].Healthy {
		t.Fatalf("Repair() = %#v, statuses %#v", result, after)
	}
	if content, _ := os.ReadFile(target); string(content) != "v2\n" {
		t.Fatalf("refreshed content = %q", content)
	}

	// A local edit is reported, never overwritten, and kept on unmount.
	if err := os.WriteFile(target, []byte("v2 + mine\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	statuses = drift.InspectMountState(project, mustState(t, project), linkmode.Detect())
	if statuses[0].Issue != drift.IssueModifiedLocally {
		t.Fatalf("expected modified-locally, got %#v", statuses[0])
	}
	if err := os.WriteFile(sourceFile, []byte("v3\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	statuses = drift.InspectMountState(project, mustState(t, project), linkmode.Detect())
	if statuses[0].Issue != drift.IssueStaleAndModified {
		t.Fatalf("expected stale-and-modified, got %#v", statuses[0])
	}
	result, _, err = repairAnywhere(project)
	if err != nil {
		t.Fatalf("Repair() error = %v", err)
	}
	if result.Linked != 0 {
		t.Fatalf("Repair must not touch an edited copy: %#v", result)
	}
	if content, _ := os.ReadFile(target); string(content) != "v2 + mine\n" {
		t.Fatalf("edit overwritten: %q", content)
	}
	unmountResult, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(unmountResult.KeptModified) != 1 {
		t.Fatalf("edit should be kept: %#v", unmountResult)
	}
}

func TestCopyModeProtectedEditIsProtectedDrift(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	entry.Protected = true
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	target := filepath.Join(project, ".claude", "rules", "go.md")
	if err := os.WriteFile(target, []byte("tampered\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	statuses := drift.InspectMountState(project, mustState(t, project), linkmode.Detect())
	if statuses[0].Issue != drift.IssueProtectedContentDrift {
		t.Fatalf("expected protected-content-drift, got %#v", statuses[0])
	}
}

func mustState(t *testing.T, project string) workspace.MountState {
	t.Helper()
	state, err := workspace.ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	return state
}

// plannedHooksEntry writes content as the hooks file of the source at
// sourceDir and returns the merge entry a mount plans from it for tool.
func plannedHooksEntry(t *testing.T, sourceDir string, tool string, content string) SourceEntry {
	t.Helper()
	file := filepath.Join(sourceDir, "hooks", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(sourceDir)
	planned := planHookMerges(SourceEntry{
		SourceName:    name,
		RelativePath:  "hooks/hooks.json",
		QualifiedPath: name + "/hooks/hooks.json",
		FullPath:      file,
		SourceRel:     "hooks/hooks.json",
	}, []ToolSpec{ToolRegistry[tool]})
	if len(planned) != 1 || planned[0].Content == "" {
		t.Fatalf("the source's hooks gave %s nothing to merge: %#v", tool, planned)
	}
	return planned[0]
}

func TestApplyMergesHooksAndUnmountRemovesOnlyOwnedGroups(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755)
	os.MkdirAll(filepath.Join(project, ".claude"), 0o755)
	settings := filepath.Join(project, ".claude", "settings.local.json")
	os.WriteFile(settings, []byte(`{"permissions":{"allow":["Bash(ls *)"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`), 0o644)

	// The entry is the one a mount plans from a source's hooks file.
	entry := plannedHooksEntry(t, filepath.Join(root, "team"), "claude",
		`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"guard.sh"}]}]}}`)
	result, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip})
	if err != nil || result.Linked != 1 {
		t.Fatalf("Apply() = %#v, err %v", result, err)
	}
	content, _ := os.ReadFile(settings)
	if !strings.Contains(string(content), "guard.sh") || !strings.Contains(string(content), "mine.sh") || !strings.Contains(string(content), "permissions") {
		t.Fatalf("merge should add csaw's group and keep the user's:\n%s", content)
	}
	state := mustState(t, project)
	if len(state.Entries) != 1 || state.Entries[0].Mode != workspace.ModeMergeHooks || state.Entries[0].CreatedFile {
		t.Fatalf("state = %#v", state.Entries)
	}

	again, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip})
	if err != nil || again.AlreadyLinked != 1 {
		t.Fatalf("second Apply() = %#v, err %v", again, err)
	}

	statuses := drift.InspectMountState(project, state, linkmode.Detect())
	if !statuses[0].Healthy {
		t.Fatalf("merged hooks should be healthy: %#v", statuses[0])
	}

	// Removing csaw's group by hand is reported and repaired.
	os.WriteFile(settings, []byte(`{"permissions":{"allow":["Bash(ls *)"]},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`), 0o644)
	statuses = drift.InspectMountState(project, state, linkmode.Detect())
	if statuses[0].Issue != drift.IssueHooksMissing {
		t.Fatalf("expected hooks-missing, got %#v", statuses[0])
	}
	repaired, after, err := repairAnywhere(project)
	if err != nil || repaired.Linked != 1 || !after[0].Healthy {
		t.Fatalf("Repair() = %#v, statuses %#v, err %v", repaired, after, err)
	}

	unmountResult, err := Unmount(project, Selection{})
	if err != nil || unmountResult.Removed != 1 {
		t.Fatalf("Unmount() = %#v, err %v", unmountResult, err)
	}
	content, _ = os.ReadFile(settings)
	if strings.Contains(string(content), "guard.sh") || !strings.Contains(string(content), "mine.sh") {
		t.Fatalf("unmount should remove only csaw's group:\n%s", content)
	}
}

func TestApplyCreatesHooksFileAndUnmountDeletesIt(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755)
	target := filepath.Join(project, ".codex", "hooks.json")

	entry := SourceEntry{
		SourceName:   "team",
		RelativePath: ".codex/hooks.json",
		FullPath:     filepath.Join(root, "team", "hooks", "hooks.json"),
		MergeHooks:   true,
		Content:      `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"done.sh"}]}]}}`,
	}
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("hooks file should be created: %v", err)
	}
	state := mustState(t, project)
	if !state.Entries[0].CreatedFile {
		t.Fatal("state should record that csaw created the file")
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("a hooks file csaw created and emptied should be deleted on unmount")
	}
}

func TestApplyValidatesHooksTargetBeforePlacingAnything(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	os.MkdirAll(filepath.Join(project, ".claude"), 0o755)
	settings := filepath.Join(project, ".claude", "settings.local.json")
	if err := os.WriteFile(settings, []byte(`{"hooks": {`), 0o644); err != nil {
		t.Fatal(err)
	}
	hooksEntry := SourceEntry{
		SourceName:   "team",
		RelativePath: ".claude/settings.local.json",
		FullPath:     filepath.Join(filepath.Dir(entry.FullPath), "hooks.json"),
		MergeHooks:   true,
		Content:      `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"guard.sh"}]}]}}`,
	}

	// The rule sorts before the settings file, so without the up-front
	// check it would be written before the merge fails.
	_, err := Apply(project, paths, []SourceEntry{entry, hooksEntry}, staticResolver{action: ConflictSkip})
	if err == nil || !strings.Contains(err.Error(), "cannot merge hooks into .claude/settings.local.json") {
		t.Fatalf("Apply() error = %v, want a hooks merge error", err)
	}
	if _, statErr := os.Stat(filepath.Join(project, ".claude", "rules", "go.md")); !os.IsNotExist(statErr) {
		t.Fatalf("no file should be placed when validation fails, stat err = %v", statErr)
	}
	if state := mustState(t, project); len(state.Entries) != 0 {
		t.Fatalf("state should be empty, got %#v", state.Entries)
	}
	content, _ := os.ReadFile(settings)
	if string(content) != `{"hooks": {` {
		t.Fatalf("the user's malformed settings file must be left as it was, got %q", content)
	}
}

func TestApplyRecordsPlacedEntriesWhenALaterEntryFails(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	instructions := SourceEntry{
		SourceName:    "team",
		RelativePath:  "AGENTS.md",
		QualifiedPath: "team/AGENTS.md",
		FullPath:      sourceFile,
	}
	// .claude is a file, so the rule's directory cannot be created. The
	// source is fine, so the up-front check passes and the failure comes
	// after AGENTS.md is already written.
	if err := os.WriteFile(filepath.Join(project, ".claude"), []byte("not a directory"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Apply(project, paths, []SourceEntry{instructions, entry}, staticResolver{action: ConflictSkip})
	if err == nil {
		t.Fatal("Apply() should fail when a target directory cannot be created")
	}
	if !strings.Contains(err.Error(), "1 file(s) were placed before the failure") {
		t.Fatalf("error should say what was placed: %v", err)
	}
	if result.Linked != 1 {
		t.Fatalf("Linked = %d, want 1", result.Linked)
	}

	state := mustState(t, project)
	if len(state.Entries) != 1 || state.Entries[0].RelativePath != "AGENTS.md" {
		t.Fatalf("the placed file must be recorded, state = %#v", state.Entries)
	}
	// A failed mount must not replace what `csaw mount --restore` replays.
	restore, err := workspace.ReadRestoreState(paths, project)
	if err != nil {
		t.Fatal(err)
	}
	if len(restore.Entries) != 0 {
		t.Fatalf("restore snapshot should be untouched by a failed mount, got %#v", restore.Entries)
	}

	// Because it is recorded, unmount cleans it up.
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(project, "AGENTS.md")); !os.IsNotExist(statErr) {
		t.Fatalf("AGENTS.md should be removed by unmount, stat err = %v", statErr)
	}
}

func TestApplyRestoresDisplacedOriginalWhenPlacingFails(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	target := filepath.Join(project, ".claude", "rules", "go.md")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A directory passes the existence check but cannot be copied, so the
	// failure comes after the user's file was stashed.
	entry.FullPath = filepath.Dir(sourceFile)

	_, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite})
	if err == nil {
		t.Fatal("Apply() should fail when the source cannot be copied")
	}
	content, readErr := os.ReadFile(target)
	if readErr != nil || string(content) != "mine\n" {
		t.Fatalf("the displaced original must be back in place, got %q, err %v", content, readErr)
	}
	manifest, err := workspace.FileStateStore{}.ReadManifest(project)
	if err != nil {
		t.Fatal(err)
	}
	if len(manifest) != 0 {
		t.Fatalf("stash manifest should be empty after the restore, got %#v", manifest)
	}
}

// Repair makes merged hooks again from the source's hooks file as it is
// now: the hooks merged before come out, the new ones go in, the project's
// own stay, and the record says what is there.
func TestRepairTakesChangedHooksFromTheSource(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755)
	os.MkdirAll(filepath.Join(project, ".codex"), 0o755)
	target := filepath.Join(project, ".codex", "hooks.json")
	os.WriteFile(target, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`), 0o644)

	sourceDir := filepath.Join(root, "team")
	entry := plannedHooksEntry(t, sourceDir, "codex", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"first.sh"}]}]}}`)
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	next := plannedHooksEntry(t, sourceDir, "codex", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"second.sh"}]}]}}`)
	statuses := drift.InspectMountState(project, mustState(t, project), linkmode.Detect())
	if statuses[0].Issue != drift.IssueStale {
		t.Fatalf("expected stale, got %#v", statuses[0])
	}

	repaired, after, err := repairAnywhere(project)
	if err != nil || repaired.Linked != 1 || repaired.Removed != 0 {
		t.Fatalf("Repair() = %#v, err %v", repaired, err)
	}
	if len(repaired.MergedHooks) != 1 || repaired.MergedHooks[0] != ".codex/hooks.json" {
		t.Fatalf("MergedHooks = %v", repaired.MergedHooks)
	}
	if len(repaired.Sources) != 1 || repaired.Sources[0] != "team" {
		t.Fatalf("Sources = %v", repaired.Sources)
	}
	if len(after) != 1 || !after[0].Healthy {
		t.Fatalf("statuses after = %#v", after)
	}
	content, _ := os.ReadFile(target)
	if !strings.Contains(string(content), "second.sh") || strings.Contains(string(content), "first.sh") || !strings.Contains(string(content), "mine.sh") {
		t.Fatalf("the file should hold the new hook and the project's own:\n%s", content)
	}
	state := mustState(t, project)
	if len(state.Entries) != 1 {
		t.Fatalf("state = %#v", state.Entries)
	}
	record := state.Entries[0]
	if record.Content != next.Content || record.ContentSHA256 != workspace.ContentSHA256([]byte(next.Content)) || record.Pending || record.CreatedFile {
		t.Fatalf("record = %#v", record)
	}

	// A second run finds nothing to do.
	again, _, err := repairAnywhere(project)
	if err != nil || again.Linked != 0 || len(again.MergedHooks) != 0 {
		t.Fatalf("second repairAnywhere() = %#v, err %v", again, err)
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	content, _ = os.ReadFile(target)
	if strings.Contains(string(content), "second.sh") || !strings.Contains(string(content), "mine.sh") {
		t.Fatalf("unmount should take out the hook update merged and leave the project's:\n%s", content)
	}
}

// When the source's hooks file gives the tool nothing it can run any more,
// Repair takes csaw's hooks out and drops the record, and says why.
func TestRepairTakesHooksOutWhenTheSourceGivesTheToolNone(t *testing.T) {
	cases := []struct {
		name   string
		source string
		note   string
	}{
		{"an event the tool lacks", `{"hooks":{"Notification":[{"hooks":[{"type":"command","command":"first.sh"}]}]}}`, "Notification"},
		{"no hooks at all", `{"hooks":{}}`, "nothing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
			project := filepath.Join(root, "project")
			os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755)
			target := filepath.Join(project, ".codex", "hooks.json")

			sourceDir := filepath.Join(root, "team")
			entry := plannedHooksEntry(t, sourceDir, "codex", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"first.sh"}]}]}}`)
			if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if err := os.WriteFile(entry.FullPath, []byte(tc.source), 0o644); err != nil {
				t.Fatal(err)
			}

			repaired, after, err := repairAnywhere(project)
			if err != nil || repaired.Removed != 1 || repaired.Linked != 0 || len(repaired.MergedHooks) != 0 {
				t.Fatalf("Repair() = %#v, err %v", repaired, err)
			}
			if len(after) != 0 {
				t.Fatalf("statuses after = %#v", after)
			}
			if !strings.Contains(strings.Join(repaired.Notes, "\n"), tc.note) {
				t.Fatalf("notes should say why, got %q", repaired.Notes)
			}
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				t.Fatalf("the file csaw made should be gone, Lstat err = %v", err)
			}
			if _, err := os.Lstat(filepath.Dir(target)); !os.IsNotExist(err) {
				t.Fatalf("the folder csaw made should be gone, Lstat err = %v", err)
			}
			if state := mustState(t, project); len(state.Entries) != 0 {
				t.Fatalf("state = %#v", state.Entries)
			}
			exclude, _ := os.ReadFile(filepath.Join(project, ".git", "info", "exclude"))
			if strings.Contains(string(exclude), ".codex/hooks.json") {
				t.Fatalf("git's exclude file still hides the path:\n%s", exclude)
			}
		})
	}
}

// A source file that is gone gives nothing to plan from. What is merged
// stays, and a hook someone deleted is put back as it was recorded.
func TestRepairPutsBackRecordedHooksWhenTheirSourceIsGone(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755)
	target := filepath.Join(project, ".codex", "hooks.json")

	entry := plannedHooksEntry(t, filepath.Join(root, "team"), "codex", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"first.sh"}]}]}}`)
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := os.Remove(entry.FullPath); err != nil {
		t.Fatal(err)
	}

	// With every hook in place there is nothing for Repair to do.
	repaired, after, err := repairAnywhere(project)
	if err != nil || repaired.Linked != 0 || repaired.Removed != 0 {
		t.Fatalf("Repair() = %#v, err %v", repaired, err)
	}
	if len(after) != 1 || after[0].Issue != drift.IssueMissingSource || !after[0].SourceOnly() {
		t.Fatalf("statuses after = %#v", after)
	}

	if err := os.WriteFile(target, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	repaired, _, err = repairAnywhere(project)
	if err != nil || repaired.Linked != 1 {
		t.Fatalf("Repair() after the hook was deleted = %#v, err %v", repaired, err)
	}
	if content, _ := os.ReadFile(target); !strings.Contains(string(content), "first.sh") {
		t.Fatalf("the recorded hook should be back:\n%s", content)
	}
}

// RepairHooks brings the hooks files named up to date and leaves every
// other entry as it is: another hooks file, and the same source's copies,
// are for csaw update.
func TestRepairHooksTouchesOnlyTheHooksFilesNamed(t *testing.T) {
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755)

	hook := func(command string) string {
		return `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"` + command + `"}]}]}}`
	}
	teamDir := filepath.Join(root, "team")
	otherDir := filepath.Join(root, "other")
	teamHooks := plannedHooksEntry(t, teamDir, "codex", hook("team-first.sh"))
	otherHooks := plannedHooksEntry(t, otherDir, "claude", hook("other-first.sh"))
	rule := filepath.Join(teamDir, "rules", "go.md")
	os.MkdirAll(filepath.Dir(rule), 0o755)
	os.WriteFile(rule, []byte("rule v1"), 0o644)
	copyEntry := SourceEntry{
		SourceName:    "team",
		RelativePath:  ".claude/rules/go.md",
		QualifiedPath: "team/rules/go.md",
		FullPath:      rule,
		SourceRel:     "rules/go.md",
	}
	if _, err := ApplyWithOptions(project, paths, []SourceEntry{teamHooks, otherHooks, copyEntry}, staticResolver{action: ConflictSkip}, ApplyOptions{Mode: ModeCopy}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	// Everything moves on in its source.
	plannedHooksEntry(t, teamDir, "codex", hook("team-second.sh"))
	plannedHooksEntry(t, otherDir, "claude", hook("other-second.sh"))
	os.WriteFile(rule, []byte("rule v2"), 0o644)

	// No file named, nothing done; a path that is not a hooks file is not
	// repaired by being named.
	if result, err := repairHooksAnywhere(project, nil); err != nil || result.Linked != 0 {
		t.Fatalf("RepairHooks(none) = %#v, err %v", result, err)
	}
	if result, err := repairHooksAnywhere(project, []string{".claude/rules/go.md"}); err != nil || result.Linked != 0 {
		t.Fatalf("RepairHooks(a copy) = %#v, err %v", result, err)
	}
	result, err := repairHooksAnywhere(project, []string{".codex/hooks.json"})
	if err != nil || result.Linked != 1 {
		t.Fatalf("RepairHooks() = %#v, err %v", result, err)
	}
	if len(result.Sources) != 1 || result.Sources[0] != "team" {
		t.Fatalf("Sources = %v", result.Sources)
	}
	read := func(rel string) string {
		t.Helper()
		content, err := os.ReadFile(filepath.Join(project, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	if got := read(".codex/hooks.json"); !strings.Contains(got, "team-second.sh") || strings.Contains(got, "team-first.sh") {
		t.Fatalf("team's hooks should be the new ones:\n%s", got)
	}
	if got := read(".claude/settings.local.json"); !strings.Contains(got, "other-first.sh") || strings.Contains(got, "other-second.sh") {
		t.Fatalf("other's hooks should be left as they were:\n%s", got)
	}
	if got := read(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("team's copy should be left as it was, got %q", got)
	}

	// What was left is still there for csaw update to take.
	everything, _, err := repairAnywhere(project)
	if err != nil || everything.Linked != 2 {
		t.Fatalf("Repair() = %#v, err %v", everything, err)
	}
}

// The bridge only loads AGENTS.md. With the project's own AGENTS.md left in
// place it loaded that file, and the mount state and the lock called it the
// source's instructions.
func TestApplyLeavesOutTheBridgeWhenTheFileItLoadsIsSkipped(t *testing.T) {
	project, paths, bridge := generatedBridgeFixture(t)
	own := filepath.Join(project, "AGENTS.md")
	if err := os.WriteFile(own, []byte("# the project's own\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	canonical := SourceEntry{
		SourceName:    "team",
		RelativePath:  "AGENTS.md",
		QualifiedPath: "team/AGENTS.md",
		FullPath:      bridge.FullPath,
		SourceRel:     "AGENTS.md",
	}
	// The bridge is given first: the order the entries come in must not
	// decide this.
	entries := []SourceEntry{bridge, canonical}

	result, err := Apply(project, paths, entries, staticResolver{action: ConflictSkip})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(project, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatalf("CLAUDE.md was written, and all it loads is the project's own AGENTS.md (Lstat error = %v)", err)
	}
	if len(result.NotBridged) != 1 || result.NotBridged[0].RelativePath != "CLAUDE.md" || result.NotBridged[0].Loads != "AGENTS.md" || result.NotBridged[0].SourceName != "team" {
		t.Fatalf("NotBridged = %#v, want CLAUDE.md, which loads AGENTS.md, from team", result.NotBridged)
	}
	if result.Linked != 0 || result.Skipped != 1 {
		t.Fatalf("result = %#v, want nothing written and one path skipped", result)
	}
	state, err := workspace.ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	if len(state.Entries) != 0 {
		t.Fatalf("mount state records %#v, and nothing was mounted", state.Entries)
	}
	if content, _ := os.ReadFile(own); string(content) != "# the project's own\n" {
		t.Fatalf("the project's AGENTS.md was changed: %q", content)
	}

	// Mounted over the project's file, the bridge goes in with it.
	result, err = Apply(project, paths, entries, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("Apply() over the project's file: error = %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(project, "CLAUDE.md")); string(content) != bridge.Content {
		t.Fatalf("CLAUDE.md = %q, want the bridge once AGENTS.md is the source's", content)
	}
	if len(result.NotBridged) != 0 {
		t.Fatalf("NotBridged = %#v, want none", result.NotBridged)
	}

	// Skipping from here on leaves both: csaw wrote them, nothing is in the way.
	result, err = Apply(project, paths, entries, staticResolver{action: ConflictSkip})
	if err != nil {
		t.Fatalf("Apply() again: error = %v", err)
	}
	if result.AlreadyLinked != 2 || len(result.NotBridged) != 0 {
		t.Fatalf("result = %#v, want both files found in place", result)
	}
}
