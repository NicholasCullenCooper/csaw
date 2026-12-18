package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// A personal source is one person's own. These tests cover what the mount
// does where its files meet another source's: which one the project holds,
// what the lock goes on describing, and what comes back.

// layersFixture is a project with two sources beside it: team, which
// everyone has, and me, which is personal. Both have rules/go.md.
type layersFixture struct {
	t        *testing.T
	project  string
	paths    runtime.Paths
	teamRoot string
	meRoot   string
	target   string
}

const layersPath = ".claude/rules/go.md"

func newLayersFixture(t *testing.T) layersFixture {
	t.Helper()
	root := t.TempDir()
	f := layersFixture{
		t:        t,
		project:  filepath.Join(root, "project"),
		paths:    runtime.BuildPaths(filepath.Join(root, ".csaw")),
		teamRoot: filepath.Join(root, "team"),
		meRoot:   filepath.Join(root, "me"),
	}
	f.target = filepath.Join(f.project, filepath.FromSlash(layersPath))
	for _, dir := range []string{filepath.Join(f.project, ".git", "info"), filepath.Join(f.teamRoot, "rules"), filepath.Join(f.meRoot, "rules")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
	}
	return f
}

// file writes content as rel in one of the sources and returns the entry a
// mount plans for it.
func (f layersFixture) file(source string, rel string, content string) SourceEntry {
	f.t.Helper()
	root := f.teamRoot
	if source == "me" {
		root = f.meRoot
	}
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		f.t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		f.t.Fatalf("WriteFile() error = %v", err)
	}
	return SourceEntry{
		SourceName:    source,
		RelativePath:  ".claude/" + rel,
		QualifiedPath: source + "/" + rel,
		FullPath:      full,
		SourceRel:     rel,
		Personal:      source == "me",
	}
}

func (f layersFixture) team(content string) SourceEntry {
	return f.file("team", "rules/go.md", content)
}
func (f layersFixture) mine(content string) SourceEntry { return f.file("me", "rules/go.md", content) }

func (f layersFixture) apply(entries ...SourceEntry) Result {
	f.t.Helper()
	result, err := Apply(f.project, f.paths, entries, mustNotAsk{f.t})
	if err != nil {
		f.t.Fatalf("Apply() error = %v", err)
	}
	return result
}

func (f layersFixture) held() string {
	f.t.Helper()
	return readOrFail(f.t, f.target)
}

// lockView is what a lock would be written from: one line for each path,
// "path from source hash".
func lockView(t *testing.T, project string) []string {
	t.Helper()
	var lines []string
	for _, entry := range mustState(t, project).LockView().Entries {
		lines = append(lines, entry.RelativePath+" from "+entry.SourceName+" "+entry.ContentSHA256)
	}
	return lines
}

func sha(content string) string {
	return workspace.ContentSHA256([]byte(content))
}

func TestResolveLayers(t *testing.T) {
	entry := func(source string, path string, change func(*SourceEntry)) SourceEntry {
		e := SourceEntry{SourceName: source, RelativePath: path, SourceRel: path, QualifiedPath: source + "/" + path, Personal: source == "me" || source == "me2"}
		if change != nil {
			change(&e)
		}
		return e
	}
	protected := func(e *SourceEntry) { e.Protected = true }
	hooks := func(e *SourceEntry) { e.MergeHooks, e.Content = true, "{}" }
	priority := func(n int) func(*SourceEntry) { return func(e *SourceEntry) { e.Priority = n } }

	cases := []struct {
		name        string
		entries     []SourceEntry
		wantWinner  map[string]string
		wantCovered map[string]string
		wantErr     string
	}{
		{
			name:        "a personal file goes over another source's",
			entries:     []SourceEntry{entry("team", "a.md", nil), entry("me", "a.md", nil)},
			wantWinner:  map[string]string{"a.md": "me"},
			wantCovered: map[string]string{"a.md": "team"},
		},
		{
			name:        "whatever the priorities",
			entries:     []SourceEntry{entry("team", "a.md", priority(50)), entry("me", "a.md", nil)},
			wantWinner:  map[string]string{"a.md": "me"},
			wantCovered: map[string]string{"a.md": "team"},
		},
		{
			name:       "a protected file stays, and nothing is covered",
			entries:    []SourceEntry{entry("team", "a.md", protected), entry("me", "a.md", priority(50))},
			wantWinner: map[string]string{"a.md": "team"},
		},
		{
			name:    "two sources protecting one path is still an error",
			entries: []SourceEntry{entry("team", "a.md", protected), entry("me", "a.md", protected)},
			wantErr: "protected by both team and me",
		},
		{
			name:       "another source's hooks stay",
			entries:    []SourceEntry{entry("team", ".claude/settings.json", hooks), entry("me", ".claude/settings.json", hooks)},
			wantWinner: map[string]string{".claude/settings.json": "team"},
		},
		{
			name:       "files only one of them has are both mounted",
			entries:    []SourceEntry{entry("team", "a.md", nil), entry("me", "b.md", nil)},
			wantWinner: map[string]string{"a.md": "team", "b.md": "me"},
		},
		{
			name:        "among the others, priority decides which one is covered",
			entries:     []SourceEntry{entry("team", "a.md", priority(5)), entry("org", "a.md", nil), entry("me", "a.md", nil)},
			wantWinner:  map[string]string{"a.md": "me"},
			wantCovered: map[string]string{"a.md": "team"},
		},
		{
			name:    "a tie among the others is not settled by a personal file over it",
			entries: []SourceEntry{entry("team", "a.md", nil), entry("org", "a.md", nil), entry("me", "a.md", priority(9))},
			wantErr: "ambiguous mount selection",
		},
		{
			name:    "two personal sources tie like any two",
			entries: []SourceEntry{entry("me", "a.md", nil), entry("me2", "a.md", nil)},
			wantErr: "ambiguous mount selection",
		},
		{
			name:       "with no personal source nothing changes",
			entries:    []SourceEntry{entry("team", "a.md", priority(5)), entry("org", "a.md", nil)},
			wantWinner: map[string]string{"a.md": "team"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolved, covered, err := resolveLayers(tc.entries)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("error = %v, want one that says %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveLayers() error = %v", err)
			}
			got := map[string]string{}
			for _, entry := range resolved {
				if earlier, twice := got[entry.RelativePath]; twice {
					t.Fatalf("%s went to both %s and %s", entry.RelativePath, earlier, entry.SourceName)
				}
				got[entry.RelativePath] = entry.SourceName
			}
			if len(got) != len(tc.wantWinner) {
				t.Fatalf("resolved = %v, want %v", got, tc.wantWinner)
			}
			for path, source := range tc.wantWinner {
				if got[path] != source {
					t.Fatalf("%s went to %s, want %s", path, got[path], source)
				}
			}
			under := map[string]string{}
			for _, entry := range covered {
				under[entry.RelativePath] = entry.SourceName
			}
			if len(under) != len(tc.wantCovered) {
				t.Fatalf("covered = %v, want %v", under, tc.wantCovered)
			}
			for path, source := range tc.wantCovered {
				if under[path] != source {
					t.Fatalf("%s covers %s, want %s", path, under[path], source)
				}
			}
		})
	}
}

// The reason a source has a path is said in the mount's result, so a
// person can tell their own override from a priority they forgot.
func TestShadowsSayWhy(t *testing.T) {
	team := SourceEntry{SourceName: "team", RelativePath: "a.md"}
	mine := SourceEntry{SourceName: "me", RelativePath: "a.md", Personal: true}
	cases := []struct {
		name    string
		entries []SourceEntry
		winner  string
		why     string
	}{
		{"personal", []SourceEntry{team, mine}, "me", WonByPersonal},
		{"protected", []SourceEntry{{SourceName: "team", RelativePath: "a.md", Protected: true}, mine}, "team", WonByProtected},
		{"hooks", []SourceEntry{{SourceName: "team", RelativePath: "a.md", MergeHooks: true, Content: "{}"}, {SourceName: "me", RelativePath: "a.md", Personal: true, MergeHooks: true, Content: "{}"}}, "team", WonByHooks},
		{"priority", []SourceEntry{{SourceName: "team", RelativePath: "a.md", Priority: 3}, {SourceName: "org", RelativePath: "a.md"}}, "team", WonByPriority},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, shadows, err := Resolve(tc.entries)
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
			if len(shadows) != 1 || shadows[0].Winner != tc.winner || shadows[0].Why != tc.why {
				t.Fatalf("shadows = %+v, want %s to have the path because of %q", shadows, tc.winner, tc.why)
			}
		})
	}
}

// A mount that replaces another is checked before the old one comes out.
// The check settles two sources at a path as the mount will: by priority
// alone it called a personal file over the team's a tie, and csaw use of a
// profile that holds both stopped there.
func TestCheckSettlesAPersonalFileOverAnotherAsTheMountDoes(t *testing.T) {
	f := newLayersFixture(t)
	if err := Check(f.project, []SourceEntry{f.team("team v1\n"), f.mine("mine\n")}); err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	other := f.team("team v1\n")
	other.SourceName = "org"
	if err := Check(f.project, []SourceEntry{f.team("team v1\n"), other, f.mine("mine\n")}); err == nil || !strings.Contains(err.Error(), "ambiguous mount selection") {
		t.Fatalf("Check() error = %v, want the tie between the two other sources still reported", err)
	}
}

// Mounted in one go, the personal file is the one in the project and the
// team's is what a lock would describe.
func TestAPersonalFileIsMountedAndTheOneItCoversIsWhatTheLockDescribes(t *testing.T) {
	f := newLayersFixture(t)
	result := f.apply(f.team("team v1\n"), f.mine("mine\n"), f.file("me", "rules/extra.md", "extra\n"))

	if got := f.held(); got != "mine\n" {
		t.Fatalf("the project holds %q, want the personal file", got)
	}
	state := mustState(t, f.project)
	if len(state.Entries) != 2 || !state.Entries[0].Personal || !state.Entries[1].Personal {
		t.Fatalf("entries = %+v, want the two personal files, marked", state.Entries)
	}
	want := []string{layersPath + " from team " + sha("team v1\n")}
	if got := lockView(t, f.project); len(got) != 1 || got[0] != want[0] {
		t.Fatalf("the lock would describe %v, want %v", got, want)
	}
	if strings.Join(result.Sources, ",") != "me,team" {
		t.Fatalf("Sources = %v, want both: the team's provenance is recorded for the file the lock describes", result.Sources)
	}
}

// Added to a mount, a personal file takes the place of the team's without
// a question: the file there is csaw's own copy and nothing is lost.
func TestAPersonalFileAddedOverAMountedOneIsNotAQuestion(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"))
	before := lockView(t, f.project)

	result := f.apply(f.mine("mine\n"))

	if got := f.held(); got != "mine\n" {
		t.Fatalf("the project holds %q, want the personal file", got)
	}
	if after := lockView(t, f.project); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatalf("the lock would change:\n before %v\n after  %v", before, after)
	}
	if len(result.Shadowed) != 1 || result.Shadowed[0].Winner != "me" || result.Shadowed[0].Why != WonByPersonal {
		t.Fatalf("Shadowed = %+v, want the mount to say the personal file went over the team's", result.Shadowed)
	}
	if result.Stashed != 0 {
		t.Fatal("csaw's own copy of the team's file was set aside as if it were the project's")
	}
}

// The team's copy with the person's edits in it is theirs, and is kept.
func TestAnEditedCopyUnderAPersonalFileIsKept(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"))
	writeProjectFile(t, f.project, layersPath, "team v1, edited here\n")

	result := f.apply(f.mine("mine\n"))

	if len(result.KeptModified) != 1 {
		t.Fatalf("KeptModified = %v, want the edited copy kept", result.KeptModified)
	}
	if got := readOrFail(t, result.KeptModified[0]); got != "team v1, edited here\n" {
		t.Fatalf("the kept copy holds %q", got)
	}
}

// A source can be marked personal after its files were mounted. Mounted
// again, its file is the same file in a new layer. It is not recorded as
// covering itself, which would keep it in the lock it has just left.
func TestASourceMarkedPersonalAfterMountingDoesNotCoverItsOwnFile(t *testing.T) {
	f := newLayersFixture(t)
	before := f.mine("mine\n")
	before.Personal = false
	f.apply(before)
	if got := lockView(t, f.project); len(got) != 1 {
		t.Fatalf("before the mark the lock would describe %v, want the one file", got)
	}

	f.apply(f.mine("mine, newer\n"))

	state := mustState(t, f.project)
	if len(state.Covered) != 0 || len(state.Entries) != 1 || !state.Entries[0].Personal {
		t.Fatalf("state = %+v, want the one file, personal, covering nothing", state)
	}
	if got := lockView(t, f.project); len(got) != 0 {
		t.Fatalf("the lock would still describe %v", got)
	}
	if got := f.held(); got != "mine, newer\n" {
		t.Fatalf("the project holds %q", got)
	}
}

// What a sync does at a path the person has overridden: the file from the
// lock arrives, the personal one stays, and the record under it moves on.
func TestAFileArrivingWhereAPersonalOneIsLeavesItAndIsRecordedUnderIt(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"), f.mine("mine\n"))

	result := f.apply(f.team("team v2\n"))

	if got := f.held(); got != "mine\n" {
		t.Fatalf("the project holds %q, want the personal file left in place", got)
	}
	if got := lockView(t, f.project); len(got) != 1 || got[0] != layersPath+" from team "+sha("team v2\n") {
		t.Fatalf("the lock would describe %v, want the team's newer file", got)
	}
	if len(result.Shadowed) != 1 || result.Shadowed[0].Winner != "me" {
		t.Fatalf("Shadowed = %+v, want it said that the personal file stayed", result.Shadowed)
	}
}

func TestAProtectedFileIsNeitherCoveredNorKeptOut(t *testing.T) {
	t.Run("a personal file does not go over it", func(t *testing.T) {
		f := newLayersFixture(t)
		team := f.team("team v1\n")
		team.Protected = true
		f.apply(team)

		result := f.apply(f.mine("mine\n"))

		if got := f.held(); got != "team v1\n" {
			t.Fatalf("the project holds %q, want the protected file", got)
		}
		state := mustState(t, f.project)
		if len(state.Covered) != 0 || state.Entries[0].Personal {
			t.Fatalf("state = %+v, want the team's file mounted and nothing covered", state)
		}
		if len(result.Shadowed) != 1 || result.Shadowed[0].Winner != "team" || result.Shadowed[0].Why != WonByProtected {
			t.Fatalf("Shadowed = %+v, want it said that the team protects the path", result.Shadowed)
		}
	})
	t.Run("it takes the path from a personal file", func(t *testing.T) {
		f := newLayersFixture(t)
		f.apply(f.team("team v1\n"), f.mine("mine\n"))
		team := f.team("team v2\n")
		team.Protected = true

		f.apply(team)

		if got := f.held(); got != "team v2\n" {
			t.Fatalf("the project holds %q, want the protected file", got)
		}
		state := mustState(t, f.project)
		if len(state.Covered) != 0 || len(state.Entries) != 1 || state.Entries[0].Personal {
			t.Fatalf("state = %+v, want only the team's file", state)
		}
	})
}

// A tool's hooks file holds one source's hooks at a time, so a personal
// source's would take the team's out. They do not.
func TestPersonalHooksGiveWayToAnotherSources(t *testing.T) {
	root, project, paths := hooksProject(t)
	target := ".claude/settings.json"
	team := hooksEntry(root, "team", target, "team-check")
	mine := hooksEntry(root, "me", target, "my-check")
	mine.Personal = true

	t.Run("mounted together", func(t *testing.T) {
		result, err := Apply(project, paths, []SourceEntry{mine, team}, mustNotAsk{t})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		held := mustRead(t, filepath.Join(project, filepath.FromSlash(target)))
		if !strings.Contains(held, "team-check") || strings.Contains(held, "my-check") {
			t.Fatalf("the hooks file holds:\n%s\nwant the team's hooks only", held)
		}
		if len(result.Shadowed) != 1 || result.Shadowed[0].Why != WonByHooks {
			t.Fatalf("Shadowed = %+v, want it said why the personal hooks are not there", result.Shadowed)
		}
	})
	t.Run("added afterwards", func(t *testing.T) {
		result, err := Apply(project, paths, []SourceEntry{mine}, mustNotAsk{t})
		if err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
		held := mustRead(t, filepath.Join(project, filepath.FromSlash(target)))
		if !strings.Contains(held, "team-check") || strings.Contains(held, "my-check") {
			t.Fatalf("the hooks file holds:\n%s\nwant the team's hooks only", held)
		}
		if len(result.Shadowed) != 1 || result.Shadowed[0].Winner != "team" || result.Shadowed[0].Why != WonByHooks {
			t.Fatalf("Shadowed = %+v", result.Shadowed)
		}
		if state := mustState(t, project); len(state.Covered) != 0 {
			t.Fatalf("Covered = %+v, want none: hooks are never covered", state.Covered)
		}
	})
}

func TestTheTeamsHooksTakeTheFileFromPersonalOnes(t *testing.T) {
	root, project, paths := hooksProject(t)
	target := ".claude/settings.json"
	mine := hooksEntry(root, "me", target, "my-check")
	mine.Personal = true
	if _, err := Apply(project, paths, []SourceEntry{mine}, mustNotAsk{t}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	result, err := Apply(project, paths, []SourceEntry{hooksEntry(root, "team", target, "team-check")}, mustNotAsk{t})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	held := mustRead(t, filepath.Join(project, filepath.FromSlash(target)))
	if !strings.Contains(held, "team-check") || strings.Contains(held, "my-check") {
		t.Fatalf("the hooks file holds:\n%s\nwant the team's hooks only", held)
	}
	if len(result.ReplacedHooks) != 1 || result.ReplacedHooks[0].From != "me" {
		t.Fatalf("ReplacedHooks = %+v, want it said that the personal hooks came out", result.ReplacedHooks)
	}
}

// Taking a personal file out gives the path back to the file it covered,
// which is what the lock has described all along.
func TestUnmountingAPersonalFileBringsBackTheOneItCovered(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"))
	f.apply(f.mine("mine\n"), f.file("me", "rules/extra.md", "extra\n"))
	before := lockView(t, f.project)

	result, err := Unmount(f.project, Selection{IncludePatterns: []string{"me/**"}})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(result.Uncovered) != 1 || result.Uncovered[0] != layersPath {
		t.Fatalf("Uncovered = %v, want the one path the personal file covered", result.Uncovered)
	}
	state := mustState(t, f.project)
	if len(state.Entries) != 1 || state.Entries[0].SourceName != "team" || state.Entries[0].Personal || len(state.Covered) != 0 {
		t.Fatalf("state = %+v, want the team's file as the mounted one again", state)
	}
	if after := lockView(t, f.project); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Fatalf("the lock would change:\n before %v\n after  %v", before, after)
	}

	back, left, err := BringBack(f.project, result.Uncovered, []string{f.teamRoot})
	if err != nil || len(back) != 1 || len(left) != 0 {
		t.Fatalf("BringBack() = %v, %v, %v; want the file back", back, left, err)
	}
	if got := f.held(); got != "team v1\n" {
		t.Fatalf("the project holds %q, want the team's file", got)
	}
	mustNotExist(t, filepath.Join(f.project, ".claude", "rules", "extra.md"))
}

// The lock describes the file as it was mounted. A source that has moved
// on since no longer holds that, and an unmount is not the command that
// takes newer content.
func TestACoveredFileWhoseSourceMovedOnIsLeftForSyncOrUpdate(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"))
	f.apply(f.mine("mine\n"))
	f.team("team v2\n")

	result, err := Unmount(f.project, Selection{IncludePatterns: []string{"me/**"}})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	back, left, err := BringBack(f.project, result.Uncovered, []string{f.teamRoot})
	if err != nil || len(back) != 0 || len(left) != 1 {
		t.Fatalf("BringBack() = %v, %v, %v; want the file left for sync or update", back, left, err)
	}
	mustNotExist(t, f.target)
	if got := lockView(t, f.project); len(got) != 1 || got[0] != layersPath+" from team "+sha("team v1\n") {
		t.Fatalf("the lock would describe %v, want the file as it was mounted", got)
	}

	// csaw update is the command that takes what the source holds now.
	if _, _, err := repairAnywhere(f.project); err != nil {
		t.Fatalf("repair error = %v", err)
	}
	if got := f.held(); got != "team v2\n" {
		t.Fatalf("after an update the project holds %q, want the source's file", got)
	}
}

// A source's files are read only from where that source is registered.
func TestBringBackReadsOnlyFromARegisteredSource(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"))
	f.apply(f.mine("mine\n"))
	result, err := Unmount(f.project, Selection{IncludePatterns: []string{"me/**"}})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}

	back, left, err := BringBack(f.project, result.Uncovered, []string{f.meRoot})
	if err != nil || len(back) != 0 || len(left) != 1 {
		t.Fatalf("BringBack() = %v, %v, %v; want nothing read from a folder no source is registered at", back, left, err)
	}
	mustNotExist(t, f.target)
}

// A path named without its source is the path: both files for it go, and
// the project's own file, set aside when the team's was mounted, is back.
func TestUnmountingAPathTakesBothFilesForIt(t *testing.T) {
	f := newLayersFixture(t)
	writeProjectFile(t, f.project, layersPath, "the project's own\n")
	if _, err := Apply(f.project, f.paths, []SourceEntry{f.team("team v1\n")}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	f.apply(f.mine("mine\n"))

	result, err := Unmount(f.project, Selection{IncludePatterns: []string{layersPath}})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if len(result.Uncovered) != 0 || result.Restored != 1 {
		t.Fatalf("result = %+v, want the original restored and nothing uncovered", result)
	}
	if got := f.held(); got != "the project's own\n" {
		t.Fatalf("the project holds %q, want its own file back", got)
	}
	if state := mustState(t, f.project); len(state.Entries) != 0 || len(state.Covered) != 0 {
		t.Fatalf("state = %+v, want nothing left", state)
	}
}

// While a personal file is over the team's, the project's own file stays
// aside; it comes back when the team's goes too.
func TestTheProjectsOwnFileStaysAsideUnderBothLayers(t *testing.T) {
	f := newLayersFixture(t)
	writeProjectFile(t, f.project, layersPath, "the project's own\n")
	if _, err := Apply(f.project, f.paths, []SourceEntry{f.team("team v1\n")}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	f.apply(f.mine("mine\n"))

	result, err := Unmount(f.project, Selection{IncludePatterns: []string{"me/**"}})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if result.Restored != 0 {
		t.Fatal("the project's own file came back while the team's file still has the path")
	}
	if _, _, err := BringBack(f.project, result.Uncovered, []string{f.teamRoot}); err != nil {
		t.Fatalf("BringBack() error = %v", err)
	}
	if got := f.held(); got != "team v1\n" {
		t.Fatalf("the project holds %q, want the team's file", got)
	}

	if _, err := Unmount(f.project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := f.held(); got != "the project's own\n" {
		t.Fatalf("the project holds %q, want its own file back", got)
	}
}

// The first half of a sync: everything the lock is about goes, and the
// personal files are not touched.
func TestUnmountKeepingPersonalLeavesThePersonalFilesAlone(t *testing.T) {
	f := newLayersFixture(t)
	other := f.file("team", "rules/py.md", "python\n")
	if _, err := ApplyWithOptions(f.project, f.paths, []SourceEntry{f.team("team v1\n"), other, f.mine("mine\n")}, mustNotAsk{t},
		ApplyOptions{Tools: []string{"claude"}, Profiles: []string{"team/backend", "me/extras"}, PersonalProfiles: []string{"me/extras"}}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	writeProjectFile(t, f.project, layersPath, "mine, edited\n")

	result, err := UnmountKeepingPersonal(f.project)
	if err != nil {
		t.Fatalf("UnmountKeepingPersonal() error = %v", err)
	}
	if result.Removed != 1 || len(result.KeptModified) != 0 {
		t.Fatalf("result = %+v, want the one team file removed and the personal one not moved", result)
	}
	if got := f.held(); got != "mine, edited\n" {
		t.Fatalf("the personal file holds %q, want it untouched", got)
	}
	mustNotExist(t, filepath.Join(f.project, ".claude", "rules", "py.md"))
	state := mustState(t, f.project)
	if len(state.Entries) != 1 || !state.Entries[0].Personal || len(state.Covered) != 0 {
		t.Fatalf("state = %+v, want the personal file and no record under it", state)
	}
	if len(state.Tools) != 0 || len(state.Profiles) != 1 || state.Profiles[0] != "me/extras" {
		t.Fatalf("tools %v, profiles %v: want only the personal profile left on record", state.Tools, state.Profiles)
	}
}

// csaw update moves the lock to where the sources stand. The file under a
// personal one has to move with it, or the lock would name the source's
// new commit beside this file's old content.
func TestUpdateBringsACoveredRecordUpToItsSource(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"), f.mine("mine\n"))
	f.team("team v2\n")

	result, _, err := repairAnywhere(f.project)
	if err != nil {
		t.Fatalf("repair error = %v", err)
	}
	if result.CoveredRefreshed != 1 || strings.Join(result.Sources, ",") != "team" {
		t.Fatalf("result = %+v, want one covered record refreshed, from team", result)
	}
	if got := f.held(); got != "mine\n" {
		t.Fatalf("the project holds %q, want the personal file left in place", got)
	}
	if got := lockView(t, f.project); len(got) != 1 || got[0] != layersPath+" from team "+sha("team v2\n") {
		t.Fatalf("the lock would describe %v, want the team's file as its source holds it now", got)
	}

	again, _, err := repairAnywhere(f.project)
	if err != nil || again.CoveredRefreshed != 0 {
		t.Fatalf("a second update refreshed %d covered records (err %v), want none", again.CoveredRefreshed, err)
	}
}

// A mount record is replayed by csaw mount --restore and copied into a
// linked worktree. Both layers come back, each in its place.
func TestARecordWithBothLayersIsMountedAgainAsItWas(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"), f.mine("mine\n"))
	recorded := mustState(t, f.project)
	if _, err := Unmount(f.project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}

	planned, err := PlannedState(EntriesFromMountedState(recorded), ModeCopy)
	if err != nil {
		t.Fatalf("PlannedState() error = %v", err)
	}
	if len(planned.Entries) != 1 || !planned.Entries[0].Personal || len(planned.Covered) != 1 || planned.Covered[0].SourceName != "team" {
		t.Fatalf("planned = %+v, want the personal file over the team's", planned)
	}

	f.apply(EntriesFromMountedState(recorded)...)
	if got := f.held(); got != "mine\n" {
		t.Fatalf("the project holds %q, want the personal file", got)
	}
	if got := lockView(t, f.project); len(got) != 1 || got[0] != layersPath+" from team "+sha("team v1\n") {
		t.Fatalf("the lock would describe %v, want the team's file", got)
	}
}

func TestUncoversSaysWhatAnUnmountWouldBringBack(t *testing.T) {
	f := newLayersFixture(t)
	f.apply(f.team("team v1\n"))
	f.apply(f.mine("mine\n"), f.file("me", "rules/extra.md", "extra\n"))

	cases := []struct {
		name      string
		selection Selection
		want      map[string]string
	}{
		{"the personal source's files", Selection{IncludePatterns: []string{"me/**"}}, map[string]string{layersPath: "team"}},
		{"the path itself", Selection{IncludePatterns: []string{layersPath}}, map[string]string{}},
		{"everything", Selection{}, map[string]string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Uncovers(f.project, tc.selection)
			if err != nil {
				t.Fatalf("Uncovers() error = %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("Uncovers() = %v, want %v", got, tc.want)
			}
			for path, source := range tc.want {
				if got[path] != source {
					t.Fatalf("Uncovers() = %v, want %v", got, tc.want)
				}
			}
		})
	}
}
