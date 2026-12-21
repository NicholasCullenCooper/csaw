package mount

import (
	"strings"
	"testing"
)

// instructionsFrom is one source's AGENTS.md, as the catalog lists it.
func instructionsFrom(source string, priority int, protected bool) SourceEntry {
	return SourceEntry{
		SourceName:    source,
		RelativePath:  "AGENTS.md",
		QualifiedPath: source + "/AGENTS.md",
		FullPath:      "/" + source + "/AGENTS.md",
		SourceRel:     "AGENTS.md",
		Priority:      priority,
		Protected:     protected,
	}
}

// entriesAt returns the entries that go to one project path.
func entriesAt(entries []SourceEntry, path string) []SourceEntry {
	var found []SourceEntry
	for _, entry := range entries {
		if entry.RelativePath == path {
			found = append(found, entry)
		}
	}
	return found
}

// Three sources had an AGENTS.md each, and the one with the highest
// priority was mounted. The generated CLAUDE.md that loads it was made from
// whichever of the three came last in the list, so the lock and the mount
// record named a source for it whose AGENTS.md was not the one in the
// project.
func TestAGeneratedFileIsRecordedFromTheSourceOfTheFileItLoads(t *testing.T) {
	cases := []struct {
		name    string
		entries []SourceEntry
		want    string
	}{
		{
			name: "the source of the mounted file is listed first",
			entries: []SourceEntry{
				instructionsFrom("checkout", 100, false),
				instructionsFrom("company", 10, false),
				instructionsFrom("payments", 50, false),
			},
			want: "checkout",
		},
		{
			name: "it is listed in the middle",
			entries: []SourceEntry{
				instructionsFrom("company", 10, false),
				instructionsFrom("checkout", 100, false),
				instructionsFrom("payments", 50, false),
			},
			want: "checkout",
		},
		{
			name: "it is listed last",
			entries: []SourceEntry{
				instructionsFrom("company", 10, false),
				instructionsFrom("payments", 50, false),
				instructionsFrom("checkout", 100, false),
			},
			want: "checkout",
		},
		{
			name: "a protected file wins over a higher priority listed after it",
			entries: []SourceEntry{
				instructionsFrom("company", 10, true),
				instructionsFrom("payments", 50, false),
				instructionsFrom("checkout", 100, false),
			},
			want: "company",
		},
		{
			name: "a protected file wins over a higher priority listed before it",
			entries: []SourceEntry{
				instructionsFrom("checkout", 100, false),
				instructionsFrom("payments", 50, false),
				instructionsFrom("company", 10, true),
			},
			want: "company",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resolved, shadows, err := Resolve(ExpandToolTargets(tc.entries, specs("claude", "codex")))
			if err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}

			loaded := entriesAt(resolved, "AGENTS.md")
			if len(loaded) != 1 || loaded[0].SourceName != tc.want {
				t.Fatalf("AGENTS.md is mounted from %+v, want one file from %s", loaded, tc.want)
			}
			generated := entriesAt(resolved, "CLAUDE.md")
			if len(generated) != 1 {
				t.Fatalf("%d generated CLAUDE.md files are mounted, want one: %+v", len(generated), generated)
			}
			bridge := generated[0]
			if !bridge.Generated || bridge.Loads() != "AGENTS.md" {
				t.Fatalf("CLAUDE.md should be generated and load AGENTS.md: %+v", bridge)
			}
			if bridge.SourceName != tc.want {
				t.Errorf("CLAUDE.md is recorded from %s, want %s, whose AGENTS.md it loads", bridge.SourceName, tc.want)
			}
			if bridge.FullPath != loaded[0].FullPath || bridge.SourceRel != loaded[0].SourceRel {
				t.Errorf("CLAUDE.md is recorded as made from %s (%s), want the mounted AGENTS.md at %s", bridge.FullPath, bridge.SourceRel, loaded[0].FullPath)
			}
			if bridge.Priority != loaded[0].Priority || bridge.Protected != loaded[0].Protected {
				t.Errorf("CLAUDE.md has priority %d, protected %v; the file it loads has %d, %v", bridge.Priority, bridge.Protected, loaded[0].Priority, loaded[0].Protected)
			}

			// The sources clash over AGENTS.md. No source has a CLAUDE.md
			// of its own, so there is one clash to tell the user about.
			if len(shadows) != 1 || shadows[0].RelativePath != "AGENTS.md" || shadows[0].Winner != tc.want {
				t.Errorf("shadows = %+v, want AGENTS.md alone, won by %s", shadows, tc.want)
			}
		})
	}
}

// Which generated file is mounted follows the file it loads. Two sources
// that cannot be told apart over AGENTS.md are one problem, and it is named
// once, for the file the sources do have.
func TestAClashOverTheLoadedFileIsNotReportedForTheGeneratedOneToo(t *testing.T) {
	cases := []struct {
		name    string
		entries []SourceEntry
		want    string
	}{
		{
			name:    "two sources of equal priority",
			entries: []SourceEntry{instructionsFrom("payments", 50, false), instructionsFrom("checkout", 50, false)},
			want:    "equal priority",
		},
		{
			name:    "two sources protect the file",
			entries: []SourceEntry{instructionsFrom("payments", 50, true), instructionsFrom("checkout", 100, true)},
			want:    "protection conflict",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Resolve(ExpandToolTargets(tc.entries, specs("claude", "codex")))
			if err == nil {
				t.Fatal("Resolve() error = nil, want the clash over AGENTS.md")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "AGENTS.md") {
				t.Errorf("error does not name the clash over AGENTS.md: %v", err)
			}
			if strings.Contains(err.Error(), "CLAUDE.md") {
				t.Errorf("error names the generated file as a clash of its own: %v", err)
			}
		})
	}
}

// A lock written before this was fixed names another source for the
// generated file than for the file it loads. Reproduced, that is one
// generated file with no other beside it and nothing to settle, so it is
// mounted as the lock records it.
func TestAGeneratedFileWithNoRivalIsLeftAsItIs(t *testing.T) {
	var asLocked SourceEntry
	for _, entry := range ExpandToolTargets([]SourceEntry{instructionsFrom("payments", 50, false)}, specs("claude")) {
		if entry.RelativePath == "CLAUDE.md" {
			asLocked = entry
		}
	}
	if !asLocked.Generated {
		t.Fatal("no generated CLAUDE.md to test with")
	}

	resolved, shadows, err := Resolve([]SourceEntry{instructionsFrom("checkout", 100, false), asLocked})
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}
	generated := entriesAt(resolved, "CLAUDE.md")
	if len(generated) != 1 || generated[0].SourceName != "payments" {
		t.Errorf("CLAUDE.md = %+v, want the one generated file, still from payments", generated)
	}
	if len(entriesAt(resolved, "AGENTS.md")) != 1 || len(shadows) != 0 {
		t.Errorf("resolved %+v with shadows %+v, want both files and no clash", resolved, shadows)
	}
}

// A source that has a CLAUDE.md of its own is given no generated one, and
// neither is any other source: the file csaw would generate is already
// spoken for. That is as it was before.
func TestNoSourceIsGivenAGeneratedFileWhereOneHasItsOwn(t *testing.T) {
	own := SourceEntry{SourceName: "company", RelativePath: "CLAUDE.md", QualifiedPath: "company/CLAUDE.md", FullPath: "/company/CLAUDE.md", SourceRel: "CLAUDE.md", Priority: 10}
	entries := []SourceEntry{instructionsFrom("checkout", 100, false), instructionsFrom("company", 10, false), own}

	for _, entry := range entriesAt(ExpandToolTargets(entries, specs("claude")), "CLAUDE.md") {
		if entry.Generated {
			t.Errorf("a CLAUDE.md was generated from %s beside the one company has", entry.SourceName)
		}
	}
}
