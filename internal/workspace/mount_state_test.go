package workspace

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestMountStateRoundTripsToolsProfilesAndProvenance(t *testing.T) {
	project := t.TempDir()
	state := MountState{
		Entries:  []MountedStateEntry{{RelativePath: "AGENTS.md", SourceName: "team", SourcePath: filepath.Join(project, "src", "AGENTS.md"), SourceRel: "AGENTS.md", Mode: "copy"}},
		Tools:    []string{"claude"},
		Profiles: []string{"team/backend"},
		Sources:  []MountedSource{{Name: "team", Kind: "remote", URL: "git@example.com:org/team.git", RefRequested: "v1", RefResolved: "abc"}},
	}
	if err := WriteMountState(project, state); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
	got, err := ReadMountState(project)
	if err != nil {
		t.Fatalf("ReadMountState() error = %v", err)
	}
	if !reflect.DeepEqual(got, state) {
		t.Fatalf("round trip changed the state:\n got %#v\nwant %#v", got, state)
	}
}

func TestSetMountedSourceReplacesAndSorts(t *testing.T) {
	state := MountState{}
	state = SetMountedSource(state, MountedSource{Name: "team", RefResolved: "one"})
	state = SetMountedSource(state, MountedSource{Name: "company", RefResolved: "two"})
	state = SetMountedSource(state, MountedSource{Name: "team", RefResolved: "three"})

	want := []MountedSource{{Name: "company", RefResolved: "two"}, {Name: "team", RefResolved: "three"}}
	if !reflect.DeepEqual(state.Sources, want) {
		t.Fatalf("Sources = %#v, want %#v", state.Sources, want)
	}
	if got, ok := state.Source("team"); !ok || got.RefResolved != "three" {
		t.Fatalf("Source(team) = %#v, %v", got, ok)
	}
	if _, ok := state.Source("absent"); ok {
		t.Fatal("Source(absent) should not be found")
	}
}

func TestRemovingASourcesLastEntryDropsItsProvenance(t *testing.T) {
	state := MountState{
		Entries: []MountedStateEntry{
			{RelativePath: "AGENTS.md", SourceName: "company"},
			{RelativePath: ".claude/rules/go.md", SourceName: "team"},
		},
		Sources: []MountedSource{{Name: "company"}, {Name: "team"}},
	}
	if got := state.UsedSources(); !reflect.DeepEqual(got, []string{"company", "team"}) {
		t.Fatalf("UsedSources() = %v", got)
	}

	state = RemoveMountedEntries(state, []string{".claude/rules/go.md"})
	if len(state.Sources) != 1 || state.Sources[0].Name != "company" {
		t.Fatalf("Sources = %#v, want only company once team has no entries", state.Sources)
	}
}

func TestAddUniqueKeepsOrderAndSkipsRepeatsAndBlanks(t *testing.T) {
	got := AddUnique([]string{"a"}, "b", "a", "", "c", "b")
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("AddUnique() = %v, want %v", got, want)
	}
}
