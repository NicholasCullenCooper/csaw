package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// personalMount mounts, as copies, AGENTS.md from team and two rules from
// the personal source me, one of them over the team's rule, and writes the
// lock that describes it. It returns the project.
func personalMount(t *testing.T) string {
	t.Helper()
	project := t.TempDir()
	sourceDir := t.TempDir()
	mounted := func(relPath string, source string, content string, personal bool) workspace.MountedStateEntry {
		sourcePath := filepath.Join(sourceDir, source, filepath.FromSlash(relPath))
		target := filepath.Join(project, filepath.FromSlash(relPath))
		for _, path := range []string{sourcePath, target} {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("MkdirAll() error = %v", err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("WriteFile(%s) error = %v", path, err)
			}
		}
		return workspace.MountedStateEntry{
			RelativePath:  relPath,
			SourceName:    source,
			SourcePath:    sourcePath,
			Mode:          "copy",
			ContentSHA256: workspace.ContentSHA256([]byte(content)),
			SourceSHA256:  workspace.ContentSHA256([]byte(content)),
			ContentBytes:  int64(len(content)),
			Personal:      personal,
		}
	}
	state := workspace.MountState{
		Entries: []workspace.MountedStateEntry{
			mounted(".claude/rules/extra.md", "me", "my extra rule\n", true),
			mounted(".claude/rules/go.md", "me", "my go rule\n", true),
			mounted("AGENTS.md", "team", "team instructions\n", false),
		},
		Covered: []workspace.MountedStateEntry{{
			RelativePath:  ".claude/rules/go.md",
			SourceName:    "team",
			SourcePath:    filepath.Join(sourceDir, "team", "rules", "go.md"),
			Mode:          "copy",
			ContentSHA256: workspace.ContentSHA256([]byte("the team's go rule\n")),
			ContentBytes:  19,
		}},
		Tools: []string{"claude"},
	}
	if err := workspace.WriteMountState(project, state); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
	file, err := lock.FromState(state, nil)
	if err != nil {
		t.Fatalf("FromState() error = %v", err)
	}
	writeLock(t, project, file)
	return project
}

func findingWith(report Report, id string) (Finding, bool) {
	for _, finding := range report.Findings {
		if finding.ID == id {
			return finding, true
		}
	}
	return Finding{}, false
}

// A lock describes nothing personal, so the audit on the machine is the
// one place that says what is: what was added, and what stands where the
// lock has another source's file.
func TestAuditListsWhatIsPersonal(t *testing.T) {
	project := personalMount(t)
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if finding, ok := findingWith(report, "lock.mismatch"); ok {
		t.Fatalf("the personal files count against the lock: %+v", finding)
	}
	match, ok := findingWith(report, "lock.match")
	if !ok || match.Severity != SeverityOK || !strings.Contains(match.Detail, "personal files") {
		t.Fatalf("lock.match = %+v, want it found and saying the personal files were left out", match)
	}
	added, ok := findingWith(report, "personal.mounted")
	if !ok || added.Severity != SeverityOK || added.Source != "me" || !strings.Contains(added.Message, "2 mounted file(s)") || !strings.Contains(added.Detail, ".claude/rules/extra.md") {
		t.Fatalf("personal.mounted = %+v", added)
	}
	covers, ok := findingWith(report, "personal.covers")
	if !ok || covers.Severity != SeverityWarn || covers.Source != "me" || !strings.Contains(covers.Detail, ".claude/rules/go.md (over team)") {
		t.Fatalf("personal.covers = %+v", covers)
	}
	if strings.Contains(covers.Detail, "extra.md") {
		t.Fatalf("personal.covers names a file that covers nothing: %s", covers.Detail)
	}
	// What an agent here reads: the three files in the project.
	if report.Budget == nil || report.Budget.Files+report.Budget.Unsized != 3 {
		t.Fatalf("budget = %+v, want the three mounted files counted", report.Budget)
	}
	if report.Failed(false) {
		t.Fatalf("a personal layer alone fails the audit: %+v", report.Findings)
	}
}

func TestAuditOfAMountWithNothingPersonalSaysNothingAboutIt(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writeCopiedFile(t, project, "AGENTS.md", "team instructions\n")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, finding := range report.Findings {
		if strings.HasPrefix(finding.ID, "personal.") {
			t.Fatalf("unexpected finding %+v", finding)
		}
	}
}

// The rules about what may be mounted look at every file in the project,
// whichever layer it is in: a personal source is allowed only where the
// policy allows it.
func TestThePolicyHoldsPersonalFilesToo(t *testing.T) {
	cases := []struct {
		name    string
		policy  string
		finding string
		want    Severity
	}{
		{"a source not on the allowlist", "allowed_sources:\n  - local:team\n", "source.allowed.unlisted", SeverityError},
		{"a source on the allowlist", "allowed_sources:\n  - local:team\n  - local:me\n", "source.allowed.clear", SeverityOK},
		{"a blocked source", "blocked_sources:\n  - me\n", "source.blocked.active", SeverityError},
		{"a blocked path", "blocked_paths:\n  - .claude/rules/extra.md\n", "path.blocked.active", SeverityError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := personalMount(t)
			paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
			writePolicy(t, project, tc.policy)

			report, err := Run(project, paths)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			assertFinding(t, report, tc.finding, tc.want)
		})
	}
}

// CI audits the lock alone, and the lock never held anything personal.
func TestTheLockAuditSeesNothingPersonal(t *testing.T) {
	project := personalMount(t)
	writePolicy(t, project, "allowed_sources:\n  - local:team\n")

	report, err := RunLock(project)
	if err != nil {
		t.Fatalf("RunLock() error = %v", err)
	}
	for _, finding := range report.Findings {
		if finding.Source == "me" || strings.HasPrefix(finding.ID, "personal.") {
			t.Fatalf("the lock audit reports on the personal source: %+v", finding)
		}
	}
	assertFinding(t, report, "source.allowed.clear", SeverityOK)
}
