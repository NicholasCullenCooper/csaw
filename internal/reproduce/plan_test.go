package reproduce

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// writeSource creates a source directory holding files and returns it.
func writeSource(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// lockFor builds the lock a mount of patterns from root would write: the
// same steps `csaw use` takes, without touching a project.
func lockFor(t *testing.T, name string, root string, tools []string, keep func(rel string) bool) lock.File {
	t.Helper()
	all, err := mount.EnumerateSourceEntries(sources.CatalogSource{Name: name, Root: root})
	if err != nil {
		t.Fatal(err)
	}
	var selected []mount.SourceEntry
	for _, entry := range all {
		if keep(entry.SourceRel) {
			selected = append(selected, entry)
		}
	}
	specs, err := mount.ToolsByName(tools)
	if err != nil {
		t.Fatal(err)
	}
	planned, err := mount.PlannedState(mount.ExpandToolTargets(selected, specs), mount.ModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	planned.Tools = tools
	file, err := lock.FromState(planned, map[string]lock.SourceInfo{name: {Kind: "remote", URL: "git@example.com:org/" + name + ".git", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}})
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func paths(entries []mount.SourceEntry) []string {
	var out []string
	for _, entry := range entries {
		out = append(out, entry.RelativePath)
	}
	return out
}

func everything(string) bool { return true }

func TestPlanReproducesTheLockedFilesForTheLockedTools(t *testing.T) {
	root := writeSource(t, map[string]string{
		"AGENTS.md":            "instructions",
		"rules/go.md":          "rule",
		"skills/demo/SKILL.md": "---\nname: demo\n---\n",
		"agents/reviewer.md":   "agent",
	})
	locked := lockFor(t, "team", root, []string{"claude", "codex"}, everything)

	entries, mode, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, nil)
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if mode != mount.ModeCopy {
		t.Fatalf("mode = %q, want copy", mode)
	}
	var want []string
	for _, entry := range locked.Entries {
		want = append(want, entry.Path)
	}
	got := paths(entries)
	// Order is the lock's concern, not the plan's.
	if len(got) != len(want) {
		t.Fatalf("planned %v, want the locked paths %v", got, want)
	}
	seen := make(map[string]bool)
	for _, path := range got {
		seen[path] = true
	}
	for _, path := range want {
		if !seen[path] {
			t.Fatalf("planned %v, missing locked path %s", got, path)
		}
	}
	// Both tools' skill directories, and the generated CLAUDE.md bridge.
	for _, path := range []string{".claude/skills/demo/SKILL.md", ".agents/skills/demo/SKILL.md", "CLAUDE.md", "AGENTS.md"} {
		if !seen[path] {
			t.Fatalf("planned %v, want %s for claude and codex", got, path)
		}
	}
}

func TestPlanUsesTheLocksToolsNotTheMachines(t *testing.T) {
	root := writeSource(t, map[string]string{"AGENTS.md": "instructions", "rules/go.md": "rule"})
	locked := lockFor(t, "team", root, []string{"codex"}, everything)

	entries, _, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, nil)
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	// Codex reads neither rules nor a CLAUDE.md, so neither is planned.
	if got := paths(entries); !reflect.DeepEqual(got, []string{"AGENTS.md"}) {
		t.Fatalf("planned %v, want only AGENTS.md for codex", got)
	}
}

func TestPlanMountsOnlyWhatTheLockLists(t *testing.T) {
	root := writeSource(t, map[string]string{
		"AGENTS.md":       "instructions",
		"rules/go.md":     "rule",
		"rules/python.md": "another rule, added to the source after the lock was written",
	})
	locked := lockFor(t, "team", root, []string{"claude"}, func(rel string) bool { return rel != "rules/python.md" })

	entries, _, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, nil)
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	for _, path := range paths(entries) {
		if strings.Contains(path, "python") {
			t.Fatalf("planned %v: a file the lock does not list must not be mounted", paths(entries))
		}
	}
}

func TestPlanLeavesOutAPathTheLockAuthorSkipped(t *testing.T) {
	root := writeSource(t, map[string]string{"AGENTS.md": "instructions"})
	locked := lockFor(t, "team", root, []string{"claude"}, everything)
	// The author's project had its own CLAUDE.md and kept it, so the lock
	// has AGENTS.md but not the generated bridge.
	var kept []lock.EntryLock
	for _, entry := range locked.Entries {
		if entry.Path != "CLAUDE.md" {
			kept = append(kept, entry)
		}
	}
	locked.Entries = kept

	entries, _, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, nil)
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if got := paths(entries); !reflect.DeepEqual(got, []string{"AGENTS.md"}) {
		t.Fatalf("planned %v, want only AGENTS.md", got)
	}
}

func TestPlanReportsContentThatIsNotTheLockedContent(t *testing.T) {
	root := writeSource(t, map[string]string{"AGENTS.md": "instructions", "rules/go.md": "rule", "rules/old.md": "old"})
	locked := lockFor(t, "team", root, []string{"claude"}, everything)

	// The source moved on: one file changed and one was deleted.
	if err := os.WriteFile(filepath.Join(root, "rules", "go.md"), []byte("rule v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "rules", "old.md")); err != nil {
		t.Fatal(err)
	}

	_, _, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, nil)
	var mismatch *Mismatch
	if !errors.As(err, &mismatch) {
		t.Fatalf("Plan() error = %v, want a *Mismatch", err)
	}
	if len(mismatch.Changed) != 1 || mismatch.Changed[0].Path != ".claude/rules/go.md" {
		t.Fatalf("Changed = %+v, want .claude/rules/go.md", mismatch.Changed)
	}
	if len(mismatch.Missing) != 1 || mismatch.Missing[0].Path != ".claude/rules/old.md" {
		t.Fatalf("Missing = %+v, want .claude/rules/old.md", mismatch.Missing)
	}
	if got := mismatch.Sources(); !reflect.DeepEqual(got, []string{"team"}) {
		t.Fatalf("Sources() = %v, want [team]", got)
	}
	for _, want := range []string{"source team has no rules/old.md", "rules/go.md in source team is not the locked content"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q should say %q", err.Error(), want)
		}
	}
}

func TestPlanMarksProtectedFiles(t *testing.T) {
	root := writeSource(t, map[string]string{"AGENTS.md": "instructions"})
	locked := lockFor(t, "team", root, []string{"codex"}, everything)

	entries, _, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, map[string]bool{"team/AGENTS.md": true})
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	if len(entries) != 1 || !entries[0].Protected {
		t.Fatalf("entries = %+v, want AGENTS.md marked protected", entries)
	}
}

func TestPlanRefusesALockItCannotReproduce(t *testing.T) {
	root := writeSource(t, map[string]string{"AGENTS.md": "instructions"})
	base := lockFor(t, "team", root, []string{"claude"}, everything)
	roots := []sources.CatalogSource{{Name: "team", Root: root}}

	cases := []struct {
		name   string
		change func(*lock.File)
		want   string
	}{
		{"no tools recorded", func(f *lock.File) { f.Tools = nil }, "does not record which tools"},
		{"a tool this build does not know", func(f *lock.File) { f.Tools = []string{"claude", "futuretool"} }, `"futuretool"`},
		{"an entry with no source path", func(f *lock.File) { f.Entries[0].SourcePath = "" }, "does not record where"},
		{"an entry from a source the lock does not describe", func(f *lock.File) { f.Entries[0].Source = "ghost" }, "source ghost"},
		{"no entries", func(f *lock.File) { f.Entries = nil }, "lists no files"},
		{"copies and symlinks together", func(f *lock.File) {
			f.Entries = append(f.Entries, lock.EntryLock{Path: "x.md", Source: "team", SourcePath: "x.md", Mode: "symlink"})
		}, "both copies and symlinks"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			locked := base
			locked.Tools = append([]string(nil), base.Tools...)
			locked.Entries = append([]lock.EntryLock(nil), base.Entries...)
			tc.change(&locked)
			_, _, err := Plan(locked, roots, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Plan() error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestMode(t *testing.T) {
	cases := []struct {
		name    string
		modes   []string
		want    mount.MountMode
		wantErr bool
	}{
		{"copies", []string{"copy", "generated"}, mount.ModeCopy, false},
		{"symlinks", []string{"symlink", "generated", "merge-hooks"}, mount.ModeSymlink, false},
		{"only generated files", []string{"generated"}, mount.ModeCopy, false},
		{"mixed", []string{"copy", "symlink"}, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var file lock.File
			for _, mode := range tc.modes {
				file.Entries = append(file.Entries, lock.EntryLock{Mode: mode})
			}
			got, err := Mode(file)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("Mode() = %q, %v; want %q, error %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

// A lock written by a csaw that laid files out differently names a file at
// a path this one does not use. The source has the file, so saying it does
// not would send the reader after the wrong thing.
func TestPlanTellsAFilePlacedElsewhereFromOneTheSourceLacks(t *testing.T) {
	root := writeSource(t, map[string]string{"rules/top.md": "top", "rules/backend/style.md": "backend"})
	locked := lockFor(t, "team", root, []string{"claude"}, everything)
	moved := false
	for i := range locked.Entries {
		if locked.Entries[i].Path == ".claude/rules/backend/style.md" {
			locked.Entries[i].Path = ".claude/rules/style.md"
			moved = true
		}
	}
	if !moved {
		t.Fatalf("the lock does not name .claude/rules/backend/style.md: %+v", locked.Entries)
	}

	_, _, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, nil)
	var mismatch *Mismatch
	if !errors.As(err, &mismatch) {
		t.Fatalf("Plan() error = %v, want a *Mismatch", err)
	}
	if len(mismatch.Missing)+len(mismatch.Changed) != 0 {
		t.Fatalf("Missing = %+v, Changed = %+v, want neither: the source has the file as locked", mismatch.Missing, mismatch.Changed)
	}
	if len(mismatch.Elsewhere) != 1 || mismatch.Elsewhere[0].Entry.Path != ".claude/rules/style.md" {
		t.Fatalf("Elsewhere = %+v, want .claude/rules/style.md", mismatch.Elsewhere)
	}
	if got := mismatch.Elsewhere[0].Now; !reflect.DeepEqual(got, []string{".claude/rules/backend/style.md"}) {
		t.Fatalf("Now = %v, want [.claude/rules/backend/style.md]", got)
	}
	if got := mismatch.Sources(); len(got) != 0 {
		t.Fatalf("Sources() = %v, want none: no file of the source is missing or changed", got)
	}
	want := ".claude/rules/style.md: this csaw places rules/backend/style.md from source team at .claude/rules/backend/style.md"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q should say %q", err.Error(), want)
	}
	if strings.Contains(err.Error(), "has no") {
		t.Fatalf("error %q says the source lacks a file it has", err.Error())
	}
}

// Hooks are merged, not placed: when the source's hooks file is there and
// does not give the locked path, what it says has changed.
func TestPlanCallsHooksThatDoNotGiveTheLockedPathChanged(t *testing.T) {
	hooksFile := `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "echo hi"}]}]}}`
	root := writeSource(t, map[string]string{"hooks/hooks.json": hooksFile})
	locked := lockFor(t, "team", root, []string{"claude"}, everything)
	if len(locked.Entries) == 0 {
		t.Fatal("the lock names no merged hooks")
	}
	for i := range locked.Entries {
		locked.Entries[i].Path = ".claude/other.json"
	}

	_, _, err := Plan(locked, []sources.CatalogSource{{Name: "team", Root: root}}, nil)
	var mismatch *Mismatch
	if !errors.As(err, &mismatch) {
		t.Fatalf("Plan() error = %v, want a *Mismatch", err)
	}
	if len(mismatch.Changed) != 1 || len(mismatch.Missing)+len(mismatch.Elsewhere) != 0 {
		t.Fatalf("mismatch = %+v, want the hooks file as changed and nothing else", mismatch)
	}
	if !strings.Contains(err.Error(), "hooks/hooks.json in source team is not the locked content") {
		t.Fatalf("error %q should say the hooks file is not the locked content", err.Error())
	}
}

// csaw used to mount a source's list of MCP servers for Codex as a file at
// mcp/codex.toml, and a lock written then lists it. Now that the file is
// left to csaw mcp sync, such a lock is still reproduced as written: a
// teammate on the newer csaw was told the lock "was written from files
// that were not committed".
func TestPlanReproducesALockThatListsTheCodexServerList(t *testing.T) {
	root := writeSource(t, map[string]string{"AGENTS.md": "instructions", "mcp/codex.toml": "[mcp_servers.docs]\ncommand = \"docs-server\"\n"})
	catalog := []sources.CatalogSource{{Name: "team", Root: root}}

	all, err := mount.EnumerateSourceEntries(catalog[0])
	if err != nil {
		t.Fatal(err)
	}
	specs, err := mount.ToolsByName([]string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	planned, err := mount.PlannedState(mount.ExpandToolTargetsWith(all, specs, mount.ProjectionOptions{KeepCodexServerList: true}), mount.ModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	planned.Tools = []string{"codex"}
	earlier, err := lock.FromState(planned, map[string]lock.SourceInfo{"team": {Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}})
	if err != nil {
		t.Fatal(err)
	}

	entries, _, err := Plan(earlier, catalog, nil)
	if err != nil {
		t.Fatalf("Plan() of a lock that lists mcp/codex.toml = %v", err)
	}
	if got := paths(entries); !reflect.DeepEqual(got, []string{"AGENTS.md", "mcp/codex.toml"}) {
		t.Fatalf("Plan() = %v, want the lock's two files", got)
	}

	// A lock written now does not list the file, and none is mounted.
	entries, _, err = Plan(lockFor(t, "team", root, []string{"codex"}, everything), catalog, nil)
	if err != nil {
		t.Fatalf("Plan() = %v", err)
	}
	if got := paths(entries); !reflect.DeepEqual(got, []string{"AGENTS.md"}) {
		t.Fatalf("Plan() = %v, want AGENTS.md alone", got)
	}
}

// twoSourceLock builds the lock a mount of every file of two sources would
// write for Claude Code, with edit applied to the entries before they are
// settled between the sources.
func twoSourceLock(t *testing.T, catalog []sources.CatalogSource, edit func([]mount.SourceEntry) []mount.SourceEntry) lock.File {
	t.Helper()
	specs, err := mount.ToolsByName([]string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	var all []mount.SourceEntry
	infos := make(map[string]lock.SourceInfo, len(catalog))
	for _, source := range catalog {
		entries, err := mount.EnumerateSourceEntries(source)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, entries...)
		infos[source.Name] = lock.SourceInfo{Kind: "remote", URL: "git@example.com:org/" + source.Name + ".git", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	}
	expanded := mount.ExpandToolTargets(all, specs)
	if edit != nil {
		expanded = edit(expanded)
	}
	planned, err := mount.PlannedState(expanded, mount.ModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	planned.Tools = []string{"claude"}
	file, err := lock.FromState(planned, infos)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func lockedSourceOf(t *testing.T, file lock.File, path string) string {
	t.Helper()
	for _, entry := range file.Entries {
		if entry.Path == path {
			return entry.Source
		}
	}
	t.Fatalf("the lock has no entry for %s", path)
	return ""
}

func plannedSourceOf(t *testing.T, entries []mount.SourceEntry, path string) string {
	t.Helper()
	source := ""
	for _, entry := range entries {
		if entry.RelativePath != path {
			continue
		}
		if source != "" {
			t.Fatalf("the plan has two entries for %s", path)
		}
		source = entry.SourceName
	}
	if source == "" {
		t.Fatalf("the plan has no entry for %s", path)
	}
	return source
}

// Two sources have an AGENTS.md and the one with the higher priority is
// mounted. The lock named the other source for the generated CLAUDE.md
// that loads it, because that source came later in the list.
func TestALockNamesTheSourceOfTheLoadedFileForTheGeneratedOne(t *testing.T) {
	catalog := []sources.CatalogSource{
		{Name: "alpha", Root: writeSource(t, map[string]string{"AGENTS.md": "alpha's instructions"}), Priority: 100},
		{Name: "zulu", Root: writeSource(t, map[string]string{"AGENTS.md": "zulu's instructions", "rules/z.md": "a rule"}), Priority: 10},
	}
	locked := twoSourceLock(t, catalog, nil)

	if got := lockedSourceOf(t, locked, "AGENTS.md"); got != "alpha" {
		t.Fatalf("the lock takes AGENTS.md from %s, want alpha, which has the higher priority", got)
	}
	if got := lockedSourceOf(t, locked, "CLAUDE.md"); got != "alpha" {
		t.Errorf("the lock records the generated CLAUDE.md from %s, want alpha, whose AGENTS.md it loads", got)
	}

	entries, _, err := Plan(locked, catalog, nil)
	if err != nil {
		t.Fatalf("Plan() error = %v", err)
	}
	for _, path := range []string{"AGENTS.md", "CLAUDE.md"} {
		if got := plannedSourceOf(t, entries, path); got != "alpha" {
			t.Errorf("the plan takes %s from %s, want alpha", path, got)
		}
	}
}

// A lock written before that was fixed names the other source for the
// generated file. It is a lock like any other, committed in projects that
// have it, and is reproduced as it was written.
func TestPlanReproducesALockThatNamesAnotherSourceForTheGeneratedFile(t *testing.T) {
	catalog := []sources.CatalogSource{
		{Name: "alpha", Root: writeSource(t, map[string]string{"AGENTS.md": "alpha's instructions"}), Priority: 100},
		{Name: "zulu", Root: writeSource(t, map[string]string{"AGENTS.md": "zulu's instructions", "rules/z.md": "a rule"}), Priority: 10},
	}
	// As csaw wrote it then: every generated CLAUDE.md but zulu's is gone
	// before the sources are settled, so zulu's is the one recorded.
	earlier := twoSourceLock(t, catalog, func(entries []mount.SourceEntry) []mount.SourceEntry {
		var kept []mount.SourceEntry
		zulus := 0
		for _, entry := range entries {
			if entry.Generated && entry.RelativePath == "CLAUDE.md" {
				if entry.SourceName != "zulu" {
					continue
				}
				zulus++
			}
			kept = append(kept, entry)
		}
		if zulus != 1 {
			t.Fatalf("%d generated CLAUDE.md files from zulu to build the earlier lock with, want one", zulus)
		}
		return kept
	})
	if lockedSourceOf(t, earlier, "AGENTS.md") != "alpha" || lockedSourceOf(t, earlier, "CLAUDE.md") != "zulu" {
		t.Fatalf("the earlier lock should take AGENTS.md from alpha and record CLAUDE.md from zulu: %+v", earlier.Entries)
	}

	entries, _, err := Plan(earlier, catalog, nil)
	if err != nil {
		t.Fatalf("Plan() of a lock written before the fix = %v", err)
	}
	if got := plannedSourceOf(t, entries, "AGENTS.md"); got != "alpha" {
		t.Errorf("the plan takes AGENTS.md from %s, want alpha as the lock says", got)
	}
	if got := plannedSourceOf(t, entries, "CLAUDE.md"); got != "zulu" {
		t.Errorf("the plan records CLAUDE.md from %s, want zulu as the lock says", got)
	}
	if len(entries) != len(earlier.Entries) {
		t.Errorf("the plan has %d entries for a lock of %d: %v", len(entries), len(earlier.Entries), paths(entries))
	}
}
