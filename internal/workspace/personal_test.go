package workspace

import (
	"path/filepath"
	"strings"
	"testing"
)

// layeredState is a mount with a team file, a personal file over another
// team file, and a personal file of its own.
func layeredState() MountState {
	return MountState{
		Entries: []MountedStateEntry{
			{RelativePath: ".claude/rules/extra.md", SourceName: "me", Mode: "copy", ContentSHA256: "extra", Personal: true},
			{RelativePath: ".claude/rules/go.md", SourceName: "me", Mode: "copy", ContentSHA256: "mine", Personal: true},
			{RelativePath: "AGENTS.md", SourceName: "team", Mode: "copy", ContentSHA256: "agents"},
		},
		Covered: []MountedStateEntry{
			{RelativePath: ".claude/rules/go.md", SourceName: "team", Mode: "copy", ContentSHA256: "theirs"},
		},
		Tools:            []string{"claude"},
		Profiles:         []string{"team/backend", "me/extras"},
		PersonalProfiles: []string{"me/extras"},
		Sources: []MountedSource{
			{Name: "me"},
			{Name: "team", URL: "git@example.com:org/team.git", RefResolved: "abc"},
		},
	}
}

func describeEntries(entries []MountedStateEntry) string {
	var lines []string
	for _, entry := range entries {
		lines = append(lines, entry.RelativePath+"="+entry.SourceName+":"+entry.ContentSHA256)
	}
	return strings.Join(lines, " ")
}

// A lock is read on other machines, and a personal source is on this one.
func TestLockViewLeavesPersonalFilesOutAndPutsBackWhatTheyCover(t *testing.T) {
	view := layeredState().LockView()

	if got, want := describeEntries(view.Entries), ".claude/rules/go.md=team:theirs AGENTS.md=team:agents"; got != want {
		t.Fatalf("entries = %s, want %s", got, want)
	}
	if len(view.Sources) != 1 || view.Sources[0].Name != "team" || view.Sources[0].RefResolved != "abc" {
		t.Fatalf("sources = %+v, want the team's provenance alone", view.Sources)
	}
	if strings.Join(view.Profiles, ",") != "team/backend" {
		t.Fatalf("profiles = %v, want the personal one left out", view.Profiles)
	}
	if len(view.Covered) != 0 || len(view.PersonalProfiles) != 0 {
		t.Fatalf("the view still names what is personal: %+v", view)
	}
}

func TestLockViewOfAMountWithNothingPersonalIsTheMount(t *testing.T) {
	state := MountState{
		Entries:  []MountedStateEntry{{RelativePath: "AGENTS.md", SourceName: "team", ContentSHA256: "agents"}},
		Profiles: []string{"team/backend"},
		Sources:  []MountedSource{{Name: "team"}},
	}
	view := state.LockView()
	if describeEntries(view.Entries) != describeEntries(state.Entries) || len(view.Sources) != 1 || len(view.Profiles) != 1 {
		t.Fatalf("view = %+v, want the state as it is", view)
	}
}

// A stopped run can leave a covered record with no personal file over it.
// It stands for nothing: counted, the path would be in the lock twice or
// name a file that is not there.
func TestLockViewIgnoresACoveredRecordNothingIsOver(t *testing.T) {
	state := layeredState()
	state.Covered = append(state.Covered, MountedStateEntry{RelativePath: "AGENTS.md", SourceName: "org", ContentSHA256: "stray"})

	if got := describeEntries(state.LockView().Entries); strings.Contains(got, "stray") {
		t.Fatalf("entries = %s, want the stray record left out", got)
	}
}

func TestLockViewDoesNotChangeTheState(t *testing.T) {
	state := layeredState()
	_ = state.LockView()
	if len(state.Sources) != 2 || state.Sources[0].Name != "me" || len(state.Entries) != 3 || len(state.Covered) != 1 {
		t.Fatalf("state changed: %+v", state)
	}
}

// The team's source is still one the mount uses when its only file here is
// under a personal one: its provenance is what the lock records.
func TestUsedSourcesCountsASourceWhoseFileIsCovered(t *testing.T) {
	state := MountState{
		Entries: []MountedStateEntry{{RelativePath: "a.md", SourceName: "me", Personal: true}},
		Covered: []MountedStateEntry{{RelativePath: "a.md", SourceName: "team"}},
		Sources: []MountedSource{{Name: "me"}, {Name: "team", RefResolved: "abc"}},
	}
	if got := strings.Join(state.UsedSources(), ","); got != "me,team" {
		t.Fatalf("UsedSources() = %s, want me,team", got)
	}
	if pruned := PruneSources(state); len(pruned.Sources) != 2 {
		t.Fatalf("PruneSources dropped the provenance of a covered file's source: %+v", pruned.Sources)
	}
}

func TestSetDropAndUncover(t *testing.T) {
	state := layeredState()

	state = SetCovered(state, MountedStateEntry{RelativePath: ".claude/rules/go.md", SourceName: "team", ContentSHA256: "newer", Pending: true})
	if len(state.Covered) != 1 || state.Covered[0].ContentSHA256 != "newer" || state.Covered[0].Pending {
		t.Fatalf("Covered = %+v, want the one record replaced, and not pending", state.Covered)
	}

	uncovered, was := Uncover(state, ".claude/rules/go.md")
	if !was || len(uncovered.Covered) != 0 {
		t.Fatalf("Uncover() = %+v, %v", uncovered, was)
	}
	at := map[string]MountedStateEntry{}
	for _, entry := range uncovered.Entries {
		at[entry.RelativePath] = entry
	}
	if got := at[".claude/rules/go.md"]; got.SourceName != "team" || got.Personal || got.ContentSHA256 != "newer" {
		t.Fatalf("the entry at the path = %+v, want the team's record", got)
	}
	if len(uncovered.Entries) != 3 {
		t.Fatalf("entries = %d, want the personal one replaced, not added to", len(uncovered.Entries))
	}

	if _, was := Uncover(state, "AGENTS.md"); was {
		t.Fatal("Uncover() found a record at a path nothing covers")
	}
	if dropped := DropCovered(state, []string{".claude/rules/go.md"}); len(dropped.Covered) != 0 {
		t.Fatalf("DropCovered left %+v", dropped.Covered)
	}
}

// What is written is what a later command reads, so a stray record never
// reaches the disk. The caller's own state is left as it is: a mount
// records a covered file before the personal one is in place over it.
func TestWriteMountStateLeavesStrayRecordsOut(t *testing.T) {
	project := t.TempDir()
	state := layeredState()
	state.Covered = append(state.Covered, MountedStateEntry{RelativePath: "AGENTS.md", SourceName: "org", ContentSHA256: "stray"})
	state.PersonalProfiles = append(state.PersonalProfiles, "me/gone")

	if err := WriteMountState(project, state); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
	if len(state.Covered) != 2 || len(state.PersonalProfiles) != 2 {
		t.Fatalf("the caller's state was changed: %+v", state)
	}
	read, err := ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	if len(read.Covered) != 1 || read.Covered[0].SourceName != "team" {
		t.Fatalf("Covered on disk = %+v, want the one record a personal file is over", read.Covered)
	}
	if strings.Join(read.PersonalProfiles, ",") != "me/extras" {
		t.Fatalf("PersonalProfiles on disk = %v", read.PersonalProfiles)
	}
	if !read.Entries[0].Personal || read.Entries[2].Personal {
		t.Fatalf("the personal mark was not kept: %+v", read.Entries)
	}
}

// A covered record becomes a mounted one when the file over it goes, and
// csaw then writes to the path it names. The state file sits in the
// project, where a checkout can put one csaw never wrote.
func TestACoveredRecordOutsideTheProjectIsRefused(t *testing.T) {
	for _, path := range []string{"../outside.md", ".git/hooks/pre-commit"} {
		project := t.TempDir()
		state := layeredState()
		state.Covered[0].RelativePath = path
		// Written as csaw would never write it.
		if err := writeStateFile(filepath.Join(project, "state.json"), state); err != nil {
			t.Fatalf("writeStateFile() error = %v", err)
		}
		if _, err := readStateFile(filepath.Join(project, "state.json")); err == nil {
			t.Fatalf("a covered record for %q was read without complaint", path)
		}
	}
}
