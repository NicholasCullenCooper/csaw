package lock

import (
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func personalState() workspace.MountState {
	return workspace.MountState{
		Entries: []workspace.MountedStateEntry{
			{RelativePath: ".claude/rules/extra.md", SourceName: "me", SourceRel: "rules/extra.md", Mode: "copy", ContentSHA256: "extra", ContentBytes: 5, Personal: true},
			{RelativePath: ".claude/rules/go.md", SourceName: "me", SourceRel: "rules/go.md", Mode: "copy", ContentSHA256: "mine", ContentBytes: 4, Personal: true},
			{RelativePath: "AGENTS.md", SourceName: "team", SourceRel: "AGENTS.md", Mode: "copy", ContentSHA256: "agents", ContentBytes: 6},
		},
		Covered: []workspace.MountedStateEntry{
			{RelativePath: ".claude/rules/go.md", SourceName: "team", SourceRel: "rules/go.md", Mode: "copy", ContentSHA256: "theirs", ContentBytes: 7},
		},
		Tools:            []string{"claude"},
		Profiles:         []string{"team/backend", "me/extras"},
		PersonalProfiles: []string{"me/extras"},
		Sources: []workspace.MountedSource{
			{Name: "me"},
			{Name: "team", URL: "git@example.com:org/team.git", RefResolved: "0123456789abcdef"},
		},
	}
}

func entriesOf(file File) string {
	var lines []string
	for _, entry := range file.Entries {
		lines = append(lines, entry.Path+"="+entry.Source+":"+entry.ContentSHA256)
	}
	return strings.Join(lines, " ")
}

// The lock is what a teammate mounts. A personal file is on one machine,
// so it is never in a lock, and the file it is mounted over still is.
func TestFromStateDescribesTheMountWithoutThePersonalFiles(t *testing.T) {
	file, err := FromState(personalState(), nil)
	if err != nil {
		t.Fatalf("FromState() error = %v", err)
	}
	if got, want := entriesOf(file), ".claude/rules/go.md=team:theirs AGENTS.md=team:agents"; got != want {
		t.Fatalf("entries = %s, want %s", got, want)
	}
	if len(file.Sources) != 1 || file.Sources[0].Name != "team" || file.Sources[0].RefResolved != "0123456789abcdef" {
		t.Fatalf("sources = %+v, want the team alone, with the commit its files came from", file.Sources)
	}
	if strings.Join(file.Profiles, ",") != "team/backend" {
		t.Fatalf("profiles = %v, want the personal one left out", file.Profiles)
	}
	for _, entry := range file.Entries {
		if entry.Path == ".claude/rules/go.md" && (entry.SourcePath != "rules/go.md" || entry.Bytes != 7) {
			t.Fatalf("the covered file is described as %+v, want its own source path and size", entry)
		}
	}
}

// Adding a personal layer, or taking it off, is no change to the lock.
func TestALockIsTheSameWithAndWithoutThePersonalLayer(t *testing.T) {
	without := workspace.MountState{
		Entries: []workspace.MountedStateEntry{
			{RelativePath: ".claude/rules/go.md", SourceName: "team", SourceRel: "rules/go.md", Mode: "copy", ContentSHA256: "theirs", ContentBytes: 7},
			{RelativePath: "AGENTS.md", SourceName: "team", SourceRel: "AGENTS.md", Mode: "copy", ContentSHA256: "agents", ContentBytes: 6},
		},
		Tools:    []string{"claude"},
		Profiles: []string{"team/backend"},
		Sources:  []workspace.MountedSource{{Name: "team", URL: "git@example.com:org/team.git", RefResolved: "0123456789abcdef"}},
	}
	plain, err := FromState(without, nil)
	if err != nil {
		t.Fatalf("FromState() error = %v", err)
	}
	layered, err := FromState(personalState(), nil)
	if err != nil {
		t.Fatalf("FromState() error = %v", err)
	}
	if !Equivalent(plain, layered) || Digest(plain) != Digest(layered) {
		t.Fatalf("the personal layer changed the lock:\n without %+v\n with    %+v", plain, layered)
	}
	if diffs := Diff(plain, layered); len(diffs) != 0 {
		t.Fatalf("Diff() = %v, want none", diffs)
	}
}

// The budget and csaw which ask what is in the project on this machine.
func TestOfEverythingMountedDescribesWhatIsInTheProject(t *testing.T) {
	file, err := OfEverythingMounted(personalState(), nil)
	if err != nil {
		t.Fatalf("OfEverythingMounted() error = %v", err)
	}
	if got, want := entriesOf(file), ".claude/rules/extra.md=me:extra .claude/rules/go.md=me:mine AGENTS.md=team:agents"; got != want {
		t.Fatalf("entries = %s, want %s", got, want)
	}
	if len(file.Sources) != 2 {
		t.Fatalf("sources = %+v, want both", file.Sources)
	}
}

func TestAMountOfPersonalFilesAloneHasNothingForALock(t *testing.T) {
	state := personalState()
	state.Entries = state.Entries[:2]
	state.Covered = nil
	file, err := FromState(state, nil)
	if err != nil {
		t.Fatalf("FromState() error = %v", err)
	}
	if len(file.Entries) != 0 || len(file.Sources) != 0 {
		t.Fatalf("lock = %+v, want no entry and no source", file)
	}
}
