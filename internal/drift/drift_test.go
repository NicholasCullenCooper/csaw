package drift

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func TestInspectMountStateClassifiesDrift(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}

	root := t.TempDir()
	project := filepath.Join(root, "project")
	sourceDir := filepath.Join(root, "source")
	wrongDir := filepath.Join(root, "wrong")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.MkdirAll(wrongDir, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}

	expected := filepath.Join(sourceDir, "AGENTS.md")
	wrong := filepath.Join(wrongDir, "AGENTS.md")
	target := filepath.Join(project, "AGENTS.md")
	if err := os.WriteFile(expected, []byte("expected"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(wrong, []byte("wrong"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.Symlink(wrong, target); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	statuses := InspectMountState(project, workspace.MountState{
		Entries: []workspace.MountedStateEntry{{
			RelativePath: "AGENTS.md",
			SourceName:   "personal",
			SourcePath:   expected,
		}},
	}, linkmode.Symlink)
	if got, want := len(statuses), 1; got != want {
		t.Fatalf("len(statuses) = %d, want %d", got, want)
	}
	if statuses[0].Issue != IssueDriftedLink {
		t.Fatalf("Issue = %q, want %q", statuses[0].Issue, IssueDriftedLink)
	}
}

func TestInspectMountStateDetectsProtectedContentDrift(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}

	root := t.TempDir()
	project := filepath.Join(root, "project")
	sourceDir := filepath.Join(root, "source")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatalf("MkdirAll(project) error = %v", err)
	}
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(source) error = %v", err)
	}

	source := filepath.Join(sourceDir, "AGENTS.md")
	target := filepath.Join(project, "AGENTS.md")
	if err := os.WriteFile(source, []byte("approved"), 0o644); err != nil {
		t.Fatalf("WriteFile(source) error = %v", err)
	}
	approvedHash, err := workspace.FileSHA256(source)
	if err != nil {
		t.Fatalf("FileSHA256() error = %v", err)
	}
	if err := os.Symlink(source, target); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}
	if err := os.WriteFile(source, []byte("changed"), 0o644); err != nil {
		t.Fatalf("WriteFile(changed source) error = %v", err)
	}

	statuses := InspectMountState(project, workspace.MountState{
		Entries: []workspace.MountedStateEntry{{
			RelativePath: "AGENTS.md",
			SourceName:   "team",
			SourcePath:   source,
			Protected:    true,
			SourceSHA256: approvedHash,
		}},
	}, linkmode.Symlink)
	if got, want := len(statuses), 1; got != want {
		t.Fatalf("len(statuses) = %d, want %d", got, want)
	}
	if statuses[0].Healthy {
		t.Fatalf("protected content drift should be unhealthy: %+v", statuses[0])
	}
	if statuses[0].Issue != IssueProtectedContentDrift {
		t.Fatalf("Issue = %q, want %q", statuses[0].Issue, IssueProtectedContentDrift)
	}
	if statuses[0].ExpectedHash != approvedHash {
		t.Fatalf("ExpectedHash = %q, want %q", statuses[0].ExpectedHash, approvedHash)
	}
	if statuses[0].ActualHash == "" || statuses[0].ActualHash == approvedHash {
		t.Fatalf("ActualHash = %q, want changed hash", statuses[0].ActualHash)
	}
}

func canCreateSymlink() (bool, string) {
	root, err := os.MkdirTemp("", "csaw-drift-*")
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

func TestInspectMountStateClassifiesGeneratedFiles(t *testing.T) {
	project := t.TempDir()
	target := filepath.Join(project, "CLAUDE.md")
	content := []byte("@AGENTS.md\n")
	if err := os.WriteFile(target, content, 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	entry := workspace.MountedStateEntry{
		RelativePath:  "CLAUDE.md",
		SourceName:    "team",
		SourcePath:    filepath.Join(project, "does-not-matter", "AGENTS.md"),
		Generated:     true,
		Content:       string(content),
		ContentSHA256: workspace.ContentSHA256(content),
	}
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{entry}}

	statuses := InspectMountState(project, state, linkmode.Symlink)
	if len(statuses) != 1 || !statuses[0].Healthy || !statuses[0].Generated {
		t.Fatalf("intact generated file should be healthy: %#v", statuses)
	}

	if err := os.WriteFile(target, []byte("@AGENTS.md\nextra\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	statuses = InspectMountState(project, state, linkmode.Symlink)
	if statuses[0].Healthy || statuses[0].Issue != IssueModifiedLocally {
		t.Fatalf("edited generated file should report %s: %#v", IssueModifiedLocally, statuses[0])
	}

	if err := os.Remove(target); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	statuses = InspectMountState(project, state, linkmode.Symlink)
	if statuses[0].Healthy || statuses[0].Issue != IssueMissingFile {
		t.Fatalf("missing generated file should report %s: %#v", IssueMissingFile, statuses[0])
	}
}

func TestSourceOnlyIssuesLeaveTheProjectCopyIntact(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	source := filepath.Join(root, "source")
	for _, dir := range []string{project, source} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mounted := workspace.ContentSHA256([]byte("v1"))
	entry := func(name string) workspace.MountedStateEntry {
		return workspace.MountedStateEntry{
			RelativePath:  name,
			SourceName:    "team",
			SourcePath:    filepath.Join(source, name),
			Mode:          "copy",
			ContentSHA256: mounted,
			SourceSHA256:  mounted,
		}
	}

	cases := []struct {
		name       string
		project    string // "" means the project file is absent
		source     string // "" means the source file is absent
		wantIssue  string
		sourceOnly bool
	}{
		{"source moved on", "v1", "v2", IssueStale, true},
		{"source file gone, copy untouched", "v1", "", IssueMissingSource, true},
		{"source file gone and copy edited", "edited", "", IssueMissingSource, false},
		{"source file gone and copy deleted", "", "", IssueMissingSource, false},
		{"copy edited", "edited", "v1", IssueModifiedLocally, false},
		{"copy deleted", "", "v1", IssueMissingFile, false},
	}
	for index, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			name := fmt.Sprintf("file-%d.md", index)
			if tc.project != "" {
				write(filepath.Join(project, name), tc.project)
			}
			if tc.source != "" {
				write(filepath.Join(source, name), tc.source)
			}
			statuses := InspectMountState(project, workspace.MountState{Entries: []workspace.MountedStateEntry{entry(name)}}, linkmode.Detect())
			if len(statuses) != 1 {
				t.Fatalf("got %d statuses, want 1", len(statuses))
			}
			status := statuses[0]
			if status.Issue != tc.wantIssue {
				t.Fatalf("Issue = %q, want %q", status.Issue, tc.wantIssue)
			}
			if status.SourceOnly() != tc.sourceOnly {
				t.Fatalf("SourceOnly() = %v, want %v for %s", status.SourceOnly(), tc.sourceOnly, tc.wantIssue)
			}
		})
	}
}

// The record is a file in the project folder and can name anything as the
// place a copy came from. A device is not a source file: it is reported as
// a source that is not there, and never opened, since reading one may
// never end.
func TestInspectMountStateDoesNotReadADeviceTheRecordNames(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("mounted"), 0o644); err != nil {
		t.Fatal(err)
	}
	mounted, err := workspace.FileSHA256(filepath.Join(project, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}

	statuses := InspectMountState(project, workspace.MountState{
		Entries: []workspace.MountedStateEntry{{
			RelativePath:  "AGENTS.md",
			SourceName:    "team",
			SourcePath:    os.DevNull,
			Mode:          "copy",
			ContentSHA256: mounted,
		}},
	}, linkmode.Symlink)
	if len(statuses) != 1 {
		t.Fatalf("len(statuses) = %d, want 1", len(statuses))
	}
	got := statuses[0]
	if got.Healthy || got.Issue != IssueMissingSource || got.SourceHash != "" {
		t.Fatalf("status = %+v, want a missing source and nothing read from it", got)
	}
	if got.ActualHash != mounted {
		t.Fatalf("ActualHash = %q, want the project file's own", got.ActualHash)
	}
}
