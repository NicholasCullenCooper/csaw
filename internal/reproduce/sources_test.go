package reproduce

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func TestSettleNamesLastingCheckoutsAndRecordsTheLocksProvenance(t *testing.T) {
	temp := filepath.Join(t.TempDir(), "sync", "checkout-1", "source")
	lasting := filepath.Join(t.TempDir(), "sources", "team")
	mine := filepath.Join(t.TempDir(), "my-notes")

	state := workspace.MountState{
		Entries: []workspace.MountedStateEntry{
			{RelativePath: ".claude/rules/go.md", SourceName: "team", SourcePath: filepath.Join(temp, "rules", "go.md"), SourceRel: "rules/go.md"},
			{RelativePath: "NOTES.md", SourceName: "notes", SourcePath: filepath.Join(mine, "NOTES.md"), SourceRel: "NOTES.md"},
		},
		// A record left over from an earlier mount of a source no longer used.
		Sources: []workspace.MountedSource{{Name: "gone", RefResolved: "old"}},
	}
	locked := lock.File{Sources: []lock.SourceLock{
		{Name: "team", Kind: "remote", URL: "git@example.com:org/team.git", RefRequested: "v2", RefResolved: "abc"},
		{Name: "notes", Kind: "local"},
	}}

	settled := Settle(state, locked, map[string]string{temp: lasting})

	if got, want := settled.Entries[0].SourcePath, filepath.Join(lasting, "rules", "go.md"); got != want {
		t.Fatalf("SourcePath = %q, want the lasting checkout %q", got, want)
	}
	if got, want := settled.Entries[1].SourcePath, filepath.Join(mine, "NOTES.md"); got != want {
		t.Fatalf("a source read in place must keep its path: %q, want %q", got, want)
	}
	team, ok := settled.Source("team")
	if !ok || team.RefResolved != "abc" || team.RefRequested != "v2" || team.URL != "git@example.com:org/team.git" {
		t.Fatalf("team provenance = %+v, want what the lock records", team)
	}
	if _, ok := settled.Source("gone"); ok {
		t.Fatal("provenance for a source with no mounted files should be dropped")
	}
}

// A locked file that a personal one is mounted over is on record too, and
// was read from the same temporary checkout. Its record outlives that
// checkout: unmounting the personal file reads the source it names.
func TestSettleNamesTheLastingCheckoutForACoveredFileToo(t *testing.T) {
	temp := filepath.Join(t.TempDir(), "sync", "checkout-1", "source")
	lasting := filepath.Join(t.TempDir(), "sources", "team")
	mine := filepath.Join(t.TempDir(), "me")

	state := workspace.MountState{
		Entries: []workspace.MountedStateEntry{
			{RelativePath: ".claude/rules/go.md", SourceName: "me", SourcePath: filepath.Join(mine, "rules", "go.md"), SourceRel: "rules/go.md", Personal: true},
		},
		Covered: []workspace.MountedStateEntry{
			{RelativePath: ".claude/rules/go.md", SourceName: "team", SourcePath: filepath.Join(temp, "rules", "go.md"), SourceRel: "rules/go.md"},
		},
		Sources: []workspace.MountedSource{{Name: "me", Kind: "local"}},
	}
	locked := lock.File{Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: "abc"}}}

	settled := Settle(state, locked, map[string]string{temp: lasting})

	if got, want := settled.Covered[0].SourcePath, filepath.Join(lasting, "rules", "go.md"); got != want {
		t.Fatalf("the covered file's SourcePath = %q, want the lasting checkout %q", got, want)
	}
	if got, want := settled.Entries[0].SourcePath, filepath.Join(mine, "rules", "go.md"); got != want {
		t.Fatalf("the personal file's SourcePath = %q, want it left at %q", got, want)
	}
	if team, ok := settled.Source("team"); !ok || team.RefResolved != "abc" {
		t.Fatalf("team provenance = %+v, want the lock's: its only file here is the covered one", team)
	}
	if _, ok := settled.Source("me"); !ok {
		t.Fatal("the personal source's own record was dropped")
	}
}

func TestSourceErrorsSayWhatToDo(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want []string
	}{
		{
			"no url",
			&Unfetchable{Sources: []lock.SourceLock{{Name: "personal"}}},
			[]string{"personal", "has no URL", "csaw source add personal <path-or-url>"},
		},
		{
			"declined",
			&Declined{Sources: []lock.SourceLock{{Name: "team", URL: "git@example.com:org/team.git"}}},
			[]string{"csaw source add team git@example.com:org/team.git", "csaw sync --yes"},
		},
		{
			"conflict",
			&SourceConflict{Name: "team", Registered: "https://example.com/other/repo", Locked: "git@example.com:org/team.git"},
			[]string{"https://example.com/other/repo", "git@example.com:org/team.git", "csaw source remove team"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, want := range tc.want {
				if !strings.Contains(tc.err.Error(), want) {
					t.Fatalf("error %q should contain %q", tc.err.Error(), want)
				}
			}
		})
	}
}

// The message for a source registered here under the lock's name but for
// another repository names both. The one registered here comes from this
// machine's config or from a clone's origin, and either may hold a
// password; the message goes to the terminal and to CI logs.
func TestASourceConflictDoesNotPrintAPassword(t *testing.T) {
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	manager := sources.Manager{Paths: paths}
	// Saved directly, as an earlier csaw would have left it.
	if err := manager.Save(sources.Config{Sources: []sources.Source{
		{Name: "team", Kind: sources.KindRemote, URL: "https://dev:s3cret@git.example.com/org/team.git"},
	}}); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	locked := lock.File{Sources: []lock.SourceLock{{Name: "team", URL: "https://git.example.com/other/team.git"}}}

	_, err := Resolver{Manager: manager}.Resolve(context.Background(), locked)
	var conflict *SourceConflict
	if !errors.As(err, &conflict) {
		t.Fatalf("Resolve() error = %v, want a SourceConflict", err)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("the password is printed: %v", err)
	}
	if !strings.Contains(err.Error(), "https://git.example.com/org/team.git") {
		t.Fatalf("the registered repository should still be named: %v", err)
	}
}
