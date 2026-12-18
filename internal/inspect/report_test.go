package inspect

import (
	"encoding/json"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
)

func TestClassifyFile(t *testing.T) {
	cases := []struct {
		name   string
		status drift.Status
		want   string
	}{
		{"healthy", drift.Status{Healthy: true}, FileOK},
		{"source moved on", drift.Status{Issue: drift.IssueStale, Copy: true}, FileBehind},
		{"source file gone, copy intact", drift.Status{Issue: drift.IssueMissingSource, Copy: true, ExpectedHash: "h", ActualHash: "h"}, FileBehind},
		{"source file gone, copy edited", drift.Status{Issue: drift.IssueMissingSource, Copy: true, ExpectedHash: "h", ActualHash: "other"}, FileBroken},
		{"link to a source that is gone", drift.Status{Issue: drift.IssueMissingSource}, FileBroken},
		{"edited", drift.Status{Issue: drift.IssueModifiedLocally, Copy: true}, FileEdited},
		{"edited and source moved on", drift.Status{Issue: drift.IssueStaleAndModified, Copy: true}, FileEdited},
		{"protected copy edited", drift.Status{Issue: drift.IssueProtectedContentDrift, Copy: true}, FileEdited},
		{"deleted", drift.Status{Issue: drift.IssueMissingFile, Copy: true}, FileRepairable},
		{"hooks removed", drift.Status{Issue: drift.IssueHooksMissing}, FileRepairable},
		{"link points elsewhere", drift.Status{Issue: drift.IssueDriftedLink}, FileRepairable},
		{"replaced by a directory", drift.Status{Issue: drift.IssueReplacedFile, Copy: true}, FileBroken},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ClassifyFile(tc.status); got != tc.want {
				t.Fatalf("ClassifyFile() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNeedsAttentionCountsStaleFilesUnlessACommittedLockSettlesIt(t *testing.T) {
	counts := Counts{Mounted: 6, OK: 2, Behind: 2, Edited: 1, Repairable: 1}

	cases := []struct {
		name string
		lock LockReport
		want int
	}{
		{"no lock", LockReport{State: LockNone}, 4},
		{"private lock that matches", LockReport{Present: true, State: LockMatch}, 4},
		{"committed lock that matches", LockReport{Present: true, Committed: true, State: LockMatch}, 2},
		{"committed lock that differs", LockReport{Present: true, Committed: true, State: LockDiffers}, 4},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := Report{Summary: counts, Lock: tc.lock}
			if got := report.NeedsAttention(); got != tc.want {
				t.Fatalf("NeedsAttention() = %d, want %d", got, tc.want)
			}
		})
	}
}

// The JSON field names are read by scripts. Renaming one is a breaking
// change, so this test spells them out.
func TestReportJSONFieldNames(t *testing.T) {
	report := Report{
		ProjectRoot: "/project",
		CsawHome:    "/home/.csaw",
		Tools:       []string{"claude"},
		Profiles:    []string{"team/backend"},
		Sources:     []SourceReport{{Name: "team", Kind: "remote", URL: "u", Registered: true, Mounted: 1, Pin: "v1", Commit: "c2", MountedCommit: "c1", Uncommitted: 2, Unreadable: "why"}},
		Files:       []FileReport{{Path: "AGENTS.md", Source: "team", Kind: "instructions", Needs: FileBehind, Detail: "stale"}},
		Summary:     Counts{Mounted: 1, Behind: 1, Stashed: 3},
		Lock:        LockReport{Path: ".csaw/lock.yml", Present: true, Committed: true, State: LockDiffers, Differences: []string{"d"}},
	}
	content, err := report.JSON()
	if err != nil {
		t.Fatalf("JSON() error = %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(content, &decoded); err != nil {
		t.Fatalf("JSON() is not valid JSON: %v", err)
	}

	assertKeys(t, "report", decoded, "project_root", "csaw_home", "tools", "profiles", "sources", "files", "summary", "lock")
	assertKeys(t, "source", decoded["sources"].([]any)[0].(map[string]any), "name", "kind", "url", "registered", "mounted", "pin", "commit", "mounted_commit", "uncommitted", "unreadable")
	assertKeys(t, "file", decoded["files"].([]any)[0].(map[string]any), "path", "source", "kind", "needs", "detail")
	assertKeys(t, "summary", decoded["summary"].(map[string]any), "mounted", "ok", "behind", "edited", "repairable", "broken", "stashed", "kept_edits", "personal", "covering")
	assertKeys(t, "lock", decoded["lock"].(map[string]any), "path", "present", "committed", "state", "differences")
}

func assertKeys(t *testing.T, what string, object map[string]any, want ...string) {
	t.Helper()
	if len(object) != len(want) {
		t.Fatalf("%s has %d fields, want %d: %v", what, len(object), len(want), object)
	}
	for _, key := range want {
		if _, ok := object[key]; !ok {
			t.Fatalf("%s is missing field %q: %v", what, key, object)
		}
	}
}

// A file that is behind because its source file is gone is counted apart:
// csaw update has nothing to refresh it from.
func TestGoneFromSourceCountsOnlyIntactFilesWhoseSourceFileIsGone(t *testing.T) {
	report := Report{Files: []FileReport{
		{Path: "a", Needs: FileBehind, Detail: drift.IssueStale},
		{Path: "b", Needs: FileBehind, Detail: drift.IssueMissingSource},
		{Path: ".claude/settings.json", Needs: FileBehind, Detail: drift.IssueMissingSource, Kind: "hook"},
		{Path: "c", Needs: FileBroken, Detail: drift.IssueMissingSource},
		{Path: "d", Needs: FileOK},
	}}
	if got := report.GoneFromSource(); got != 2 {
		t.Fatalf("GoneFromSource() = %d, want 2", got)
	}
}
