package drift

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/hooks"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// Merged hooks are made from a file of the source, so they are judged
// against that file as a copy is: behind it when it changes, intact when it
// goes away, and in need of repair only when the project's file lost them.
func TestInspectMergedHooksAgainstTheirSource(t *testing.T) {
	stop := func(command string) string {
		return `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"` + command + `"}]}]}}`
	}
	const unchanged = "(unchanged)"
	const gone = "(gone)"

	cases := []struct {
		name string
		// path is where the record says the hooks were merged.
		path string
		// source is what the source's hooks file holds at inspection.
		source string
		// project, when set, replaces the project's file after the merge.
		project     string
		wantHealthy bool
		wantIssue   string
		sourceOnly  bool
		needsUpdate bool
	}{
		{name: "source as it was", path: ".codex/hooks.json", source: unchanged, wantHealthy: true},
		{name: "source changed the hook", path: ".codex/hooks.json", source: stop("echo second"), wantIssue: IssueStale, sourceOnly: true, needsUpdate: true},
		{name: "source reformatted only", path: ".codex/hooks.json", source: "{\n  \"hooks\": {\"Stop\": [{\"hooks\": [{\"command\": \"echo first\", \"type\": \"command\"}]}]}\n}\n", wantHealthy: true},
		{name: "source has only an event the tool lacks", path: ".codex/hooks.json", source: `{"hooks":{"Notification":[{"hooks":[{"type":"command","command":"echo first"}]}]}}`, wantIssue: IssueStale, sourceOnly: true, needsUpdate: true},
		{name: "source no longer parses", path: ".codex/hooks.json", source: `{"hooks":`, wantIssue: IssueStale, sourceOnly: true, needsUpdate: true},
		{name: "source file gone", path: ".codex/hooks.json", source: gone, wantIssue: IssueMissingSource, sourceOnly: true},
		{name: "hook deleted from the project, source changed", path: ".codex/hooks.json", source: stop("echo second"), project: "{}", wantIssue: IssueHooksMissing, needsUpdate: true},
		{name: "claude's file, source changed", path: ".claude/settings.local.json", source: stop("echo second"), wantIssue: IssueStale, sourceOnly: true, needsUpdate: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			project := filepath.Join(root, "project")
			sourceFile := filepath.Join(root, "team", "hooks", "hooks.json")
			targetFile := filepath.Join(project, filepath.FromSlash(tc.path))
			for _, dir := range []string{filepath.Dir(sourceFile), filepath.Dir(targetFile)} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(sourceFile, []byte(stop("echo first")), 0o644); err != nil {
				t.Fatal(err)
			}
			target, ok := hooks.TargetAt(tc.path)
			if !ok {
				t.Fatalf("no tool keeps hooks at %s", tc.path)
			}
			content := PlannedHooks(sourceFile, target)
			owned, err := hooks.Decode(content)
			if err != nil || hooks.Count(owned) != 1 {
				t.Fatalf("planned hooks = %q, err %v", content, err)
			}
			if _, err := hooks.Merge(targetFile, owned); err != nil {
				t.Fatal(err)
			}
			entry := workspace.MountedStateEntry{
				RelativePath:  tc.path,
				SourceName:    "team",
				SourcePath:    sourceFile,
				SourceRel:     "hooks/hooks.json",
				Mode:          workspace.ModeMergeHooks,
				Content:       content,
				ContentSHA256: workspace.ContentSHA256([]byte(content)),
				CreatedFile:   true,
			}

			switch tc.source {
			case unchanged:
			case gone:
				if err := os.Remove(sourceFile); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.WriteFile(sourceFile, []byte(tc.source), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.project != "" {
				if err := os.WriteFile(targetFile, []byte(tc.project), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			statuses := InspectMountState(project, workspace.MountState{Entries: []workspace.MountedStateEntry{entry}}, linkmode.Detect())
			got := statuses[0]
			if got.Healthy != tc.wantHealthy || got.Issue != tc.wantIssue {
				t.Fatalf("healthy %v, issue %q; want healthy %v, issue %q", got.Healthy, got.Issue, tc.wantHealthy, tc.wantIssue)
			}
			if got.SourceOnly() != tc.sourceOnly {
				t.Errorf("SourceOnly() = %v, want %v", got.SourceOnly(), tc.sourceOnly)
			}
			if got.NeedsUpdate() != tc.needsUpdate {
				t.Errorf("NeedsUpdate() = %v, want %v", got.NeedsUpdate(), tc.needsUpdate)
			}
			if got.LocallyModified() {
				t.Error("merged hooks are never an edit csaw must keep")
			}
		})
	}
}

// A record for a path no tool keeps hooks at has nothing to be planned
// again from, and is left to the check of the file alone.
func TestInspectMergedHooksLeavesAnUnknownFileToTheFileCheck(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	content := `{"hooks":{"Stop":[{"hooks":[{"command":"echo first","type":"command"}]}]}}`
	owned, err := hooks.Decode(content)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hooks.Merge(filepath.Join(project, "elsewhere.json"), owned); err != nil {
		t.Fatal(err)
	}
	entry := workspace.MountedStateEntry{
		RelativePath:  "elsewhere.json",
		SourceName:    "team",
		SourcePath:    filepath.Join(root, "team", "hooks", "hooks.json"),
		Mode:          workspace.ModeMergeHooks,
		Content:       content,
		ContentSHA256: workspace.ContentSHA256([]byte(content)),
	}
	statuses := InspectMountState(project, workspace.MountState{Entries: []workspace.MountedStateEntry{entry}}, linkmode.Detect())
	if !statuses[0].Healthy {
		t.Fatalf("status = %#v", statuses[0])
	}
}
