package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func TestLoadPolicyParsesGovernanceChecks(t *testing.T) {
	project := t.TempDir()
	writePolicy(t, project, `
required_sources:
  - team
  - name: client
    url: git@example.com:org/client-ai.git
    ref: main
blocked_sources:
  - personal
  - other-client-*
blocked_kinds:
  - mcp
blocked_paths:
  - .claude/agents/**
required_kinds:
  - instructions
  - agents
`)

	policy, policyPath, found, err := LoadPolicy(project)
	if err != nil {
		t.Fatalf("LoadPolicy() error = %v", err)
	}
	if !found {
		t.Fatal("LoadPolicy() found = false, want true")
	}
	if filepath.Base(policyPath) != PolicyFileName {
		t.Fatalf("policy path = %q, want %s", policyPath, PolicyFileName)
	}
	if got, want := len(policy.RequiredSources), 2; got != want {
		t.Fatalf("required sources = %d, want %d", got, want)
	}
	if policy.RequiredSources[1].Name != "client" || policy.RequiredSources[1].Ref != "main" {
		t.Fatalf("object source requirement not parsed: %+v", policy.RequiredSources[1])
	}
	if got, want := policy.BlockedSources[1], "other-client-*"; got != want {
		t.Fatalf("blocked source = %q, want %q", got, want)
	}
	if got, want := policy.BlockedKinds[0], mount.KindMCP; got != want {
		t.Fatalf("blocked kind = %q, want %q", got, want)
	}
	if got, want := policy.BlockedPaths[0], ".claude/agents/**"; got != want {
		t.Fatalf("blocked path = %q, want %q", got, want)
	}
	if got, want := policy.RequiredKinds[1], mount.KindAgent; got != want {
		t.Fatalf("required kind = %q, want %q", got, want)
	}
}

func TestRunPassesWhenRequiredContextIsActive(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writePolicy(t, project, `
required_sources:
  - team
blocked_sources:
  - personal
blocked_kinds:
  - mcp
blocked_paths:
  - .claude/agents/**
required_kinds:
  - instructions
`)
	writeMountedFile(t, project, "AGENTS.md", "team", "instructions")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if report.Failed(false) {
		t.Fatalf("report should pass, findings: %+v", report.Findings)
	}
	assertFinding(t, report, "source.required.present", SeverityOK)
	assertFinding(t, report, "source.blocked.clear", SeverityOK)
	assertFinding(t, report, "kind.blocked.clear", SeverityOK)
	assertFinding(t, report, "path.blocked.clear", SeverityOK)
	assertFinding(t, report, "kind.required.present", SeverityOK)
}

func TestRunChecksRequiredSourceURLAndRef(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writeSourceConfig(t, paths, sources.Source{
		Name: "client",
		Kind: sources.KindRemote,
		URL:  "git@example.com:org/client-ai.git",
	})
	writePinState(t, project, pinning.Pin{Source: "client", Ref: "main"})
	writePolicy(t, project, `
required_sources:
  - name: client
    url: git@example.com:org/client-ai.git
    ref: main
`)
	writeMountedFile(t, project, "AGENTS.md", "client", "instructions")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if report.Failed(false) {
		t.Fatalf("report should pass, findings: %+v", report.Findings)
	}
	assertFinding(t, report, "source.required.present", SeverityOK)
	assertFinding(t, report, "source.required.url_match", SeverityOK)
	assertFinding(t, report, "source.required.ref_match", SeverityOK)
}

func TestRunFailsForRequiredSourceURLAndRefMismatch(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writeSourceConfig(t, paths, sources.Source{
		Name: "client",
		Kind: sources.KindRemote,
		URL:  "git@example.com:org/other-ai.git",
	})
	writePolicy(t, project, `
required_sources:
  - name: client
    url: git@example.com:org/client-ai.git
    ref: main
`)
	writeMountedFile(t, project, "AGENTS.md", "client", "instructions")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !report.Failed(false) {
		t.Fatalf("report should fail, findings: %+v", report.Findings)
	}
	assertFinding(t, report, "source.required.present", SeverityOK)
	assertFinding(t, report, "source.required.url_mismatch", SeverityError)
	assertFinding(t, report, "source.required.ref_mismatch", SeverityError)
}

func TestRunFailsForMissingAndBlockedContext(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writePolicy(t, project, `
required_sources:
  - team
blocked_sources:
  - personal
required_kinds:
  - mcp
`)
	writeMountedFile(t, project, "AGENTS.md", "personal", "instructions")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !report.Failed(false) {
		t.Fatalf("report should fail, findings: %+v", report.Findings)
	}
	assertFinding(t, report, "source.required.missing", SeverityError)
	assertFinding(t, report, "source.blocked.active", SeverityError)
	assertFinding(t, report, "kind.required.missing", SeverityError)
}

func TestRunFailsForBlockedKind(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writePolicy(t, project, `
blocked_kinds:
  - mcp
`)
	writeMountedFile(t, project, ".mcp.json", "personal", "{}")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !report.Failed(false) {
		t.Fatalf("report should fail, findings: %+v", report.Findings)
	}
	assertFinding(t, report, "kind.blocked.active", SeverityError)
}

func TestRunFailsForBlockedPath(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writePolicy(t, project, `
blocked_paths:
  - .claude/agents/**
`)
	writeMountedFile(t, project, ".claude/agents/reviewer.md", "personal", "agent")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !report.Failed(false) {
		t.Fatalf("report should fail, findings: %+v", report.Findings)
	}
	assertFinding(t, report, "path.blocked.active", SeverityError)
	assertFindingDetail(t, report, "path.blocked.active", "matched .claude/agents/**")
}

// blocked_paths name where a file is mounted. A pattern written as the file
// is named in its source matches nothing, and audit said only that no
// blocked paths were active, with the file the policy meant to block in
// place.
func TestRunWarnsWhenABlockedPathIsWrittenAsTheSourceNamesIt(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writePolicy(t, project, `
blocked_paths:
  - agents/**
  - .claude/rules/**
  - docs/**
`)
	writeMountedFile(t, project, ".claude/agents/reviewer.md", "personal", "agent")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "path.blocked.source_form", SeverityWarn)
	assertFindingDetail(t, report, "path.blocked.source_form", "to block what it names, write where it is mounted: .claude/agents/reviewer.md")
	count := 0
	for _, finding := range report.Findings {
		if finding.ID == "path.blocked.source_form" {
			count++
			if !strings.Contains(finding.Message, `"agents/**" blocks nothing`) || !strings.Contains(finding.Message, "agents/reviewer.md") {
				t.Errorf("message = %q", finding.Message)
			}
		}
	}
	if count != 1 {
		t.Fatalf("%d source-form warnings, want one: a pattern that matches no file either way is not called out", count)
	}
	if report.Failed(false) {
		t.Fatalf("a warning should not fail the audit, findings: %+v", report.Findings)
	}
	if !report.Failed(true) {
		t.Fatalf("--strict should fail on a blocked path that blocks nothing, findings: %+v", report.Findings)
	}
}

// A pattern that does match the mounted path is an error as before, with no
// warning beside it.
// The policy csaw audit --init writes has every list empty. An audit that
// passes against it has checked nothing, and has to say so: --strict then
// fails until the policy asks for something.
func TestRunWarnsWhenThePolicySetsNoRules(t *testing.T) {
	for name, write := range map[string]func(t *testing.T, project string){
		"the starter policy": func(t *testing.T, project string) {
			if _, _, err := InitPolicy(project, InitOptions{}); err != nil {
				t.Fatalf("InitPolicy() error = %v", err)
			}
		},
		"an empty file": func(t *testing.T, project string) { writePolicy(t, project, "") },
		"only a misspelt key": func(t *testing.T, project string) {
			writePolicy(t, project, "alowed_sources:\n  - example.com/org/*\n")
		},
		"require_lock off": func(t *testing.T, project string) { writePolicy(t, project, "require_lock: false\n") },
	} {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
			write(t, project)

			for subject, run := range map[string]func() (Report, error){
				"mounted": func() (Report, error) { return Run(project, paths) },
				"lock":    func() (Report, error) { return RunLock(project) },
			} {
				report, err := run()
				if err != nil {
					t.Fatalf("%s: error = %v", subject, err)
				}
				assertFinding(t, report, "policy.loaded", SeverityOK)
				assertFinding(t, report, "policy.empty", SeverityWarn)
			}
		})
	}
}

func TestRunDoesNotCallAPolicyWithARuleEmpty(t *testing.T) {
	for name, content := range map[string]string{
		"a blocked kind":    "blocked_kinds: [hooks]\n",
		"require_lock":      "require_lock: true\n",
		"a blocked path":    "blocked_paths:\n  - .claude/agents/**\n",
		"a required kind":   "required_kinds: [instructions]\n",
		"an allowed source": "allowed_sources:\n  - example.com/org/*\n",
	} {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
			writePolicy(t, project, content)

			report, err := Run(project, paths)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			for _, finding := range report.Findings {
				if finding.ID == "policy.empty" {
					t.Fatalf("a policy with a rule was called empty: %+v", finding)
				}
			}
		})
	}
}

// A skill is mounted once for Claude Code and once for Codex. An entry that
// names it as the source does has to be told both places: with one of them
// the policy would block that copy and leave the other.
func TestBlockedPathWrittenAsTheSourceNamesItIsToldEveryPlaceItIsMounted(t *testing.T) {
	statuses := []drift.Status{
		{RelativePath: ".claude/skills/review/SKILL.md", SourceName: "team", Healthy: true},
		{RelativePath: ".agents/skills/review/SKILL.md", SourceName: "team", Healthy: true},
		{RelativePath: "AGENTS.md", SourceName: "team", Healthy: true},
	}
	var report Report
	report.checkBlockedPaths([]string{"skills/review/**"}, statuses)

	assertFinding(t, report, "path.blocked.source_form", SeverityWarn)
	assertFindingDetail(t, report, "path.blocked.source_form", "to block what it names, write where it is mounted: .agents/skills/review/SKILL.md, .claude/skills/review/SKILL.md")
	for _, finding := range report.Findings {
		if finding.ID == "path.blocked.source_form" && finding.Path != ".agents/skills/review/SKILL.md" {
			t.Errorf("path = %q, want the first mounted place in order", finding.Path)
		}
	}
}

func TestBlockedPathWarningNamesAFewPlacesAndCountsTheRest(t *testing.T) {
	var statuses []drift.Status
	for _, name := range []string{"a", "b", "c", "d", "e", "f"} {
		statuses = append(statuses, drift.Status{RelativePath: ".claude/rules/" + name + ".md", SourceName: "team", Healthy: true})
	}
	var report Report
	report.checkBlockedPaths([]string{"rules/*.md"}, statuses)

	assertFindingDetail(t, report, "path.blocked.source_form", "to block what it names, write where it is mounted: .claude/rules/a.md, .claude/rules/b.md, .claude/rules/c.md, .claude/rules/d.md, and 2 more")
}

func TestRunDoesNotWarnAboutABlockedPathThatMatches(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	// The second entry catches the same file as the first, and would match
	// it by its path in the source as well: it blocks something, so it is
	// not one to warn about.
	writePolicy(t, project, `
blocked_paths:
  - .claude/agents/**
  - "**/reviewer.md"
`)
	writeMountedFile(t, project, ".claude/agents/reviewer.md", "personal", "agent")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "path.blocked.active", SeverityError)
	for _, finding := range report.Findings {
		if finding.ID == "path.blocked.source_form" {
			t.Fatalf("a pattern that matched was also called a source path: %+v", finding)
		}
	}
}

func TestRunFailsForProtectedContentDrift(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	source := filepath.Join(t.TempDir(), "AGENTS.md")
	target := filepath.Join(project, "AGENTS.md")
	if err := os.WriteFile(source, []byte("approved"), 0o644); err != nil {
		t.Fatalf("WriteFile(source) error = %v", err)
	}
	approvedHash, err := workspace.FileSHA256(source)
	if err != nil {
		t.Fatalf("FileSHA256() error = %v", err)
	}
	if err := linkmode.Create(linkmode.Detect(), source, target); err != nil {
		t.Fatalf("Create link error = %v", err)
	}
	if err := os.WriteFile(source, []byte("changed"), 0o644); err != nil {
		t.Fatalf("WriteFile(changed source) error = %v", err)
	}
	state := workspace.MountState{
		Entries: []workspace.MountedStateEntry{{
			RelativePath: "AGENTS.md",
			SourceName:   "team",
			SourcePath:   source,
			Protected:    true,
			SourceSHA256: approvedHash,
		}},
	}
	if err := workspace.WriteMountState(project, state); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !report.Failed(false) {
		t.Fatalf("report should fail, findings: %+v", report.Findings)
	}
	assertFinding(t, report, "mount.unhealthy", SeverityError)
	assertFindingDetail(t, report, "mount.unhealthy", drift.IssueProtectedContentDrift)
}

func TestStrictModeFailsWarnings(t *testing.T) {
	report := Report{
		Findings: []Finding{
			{ID: "policy.missing", Severity: SeverityWarn},
		},
	}

	if report.Failed(false) {
		t.Fatal("default mode should not fail warnings")
	}
	if !report.Failed(true) {
		t.Fatal("strict mode should fail warnings")
	}
}

func TestLoadPolicyRejectsInvalidBlockedSourceGlob(t *testing.T) {
	project := t.TempDir()
	writePolicy(t, project, `
blocked_sources:
  - "client-["
`)

	_, _, _, err := LoadPolicy(project)
	if err == nil {
		t.Fatal("LoadPolicy() error = nil, want invalid glob error")
	}
}

func TestLoadPolicyRejectsInvalidBlockedPathGlob(t *testing.T) {
	project := t.TempDir()
	writePolicy(t, project, `
blocked_paths:
  - ".claude/agents/["
`)

	_, _, _, err := LoadPolicy(project)
	if err == nil {
		t.Fatal("LoadPolicy() error = nil, want invalid glob error")
	}
}

func TestBlockedPathMatchesDirectoryPrefix(t *testing.T) {
	if !blockedPathMatches(".claude/agents", ".claude/agents/reviewer.md") {
		t.Fatal("expected directory prefix blocked path match")
	}
	if blockedPathMatches(".claude/agents", ".claude/rules/reviewer.md") {
		t.Fatal("unexpected blocked path match")
	}
}

func TestInitPolicyCreatesDefaultPolicy(t *testing.T) {
	project := t.TempDir()

	policyPath, created, err := InitPolicy(project, InitOptions{})
	if err != nil {
		t.Fatalf("InitPolicy() error = %v", err)
	}
	if !created {
		t.Fatal("InitPolicy() created = false, want true")
	}
	if filepath.Base(policyPath) != PolicyFileName {
		t.Fatalf("policy path = %q, want %s", policyPath, PolicyFileName)
	}

	content, err := os.ReadFile(policyPath)
	if err != nil {
		t.Fatalf("ReadFile(policy) error = %v", err)
	}
	if !strings.Contains(string(content), "required_sources: []") {
		t.Fatalf("default policy missing required_sources: %s", content)
	}

	if _, _, found, err := LoadPolicy(project); err != nil || !found {
		t.Fatalf("LoadPolicy() found=%v err=%v, want found with no error", found, err)
	}
}

// The policy directory is part of the project. If it arrived as a link to
// somewhere else, the template must not be written over there.
func TestInitPolicyStaysInsideTheProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	outside := filepath.Join(root, "outside")
	for _, dir := range []string{project, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(project, PolicyDirName)); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if _, _, err := InitPolicy(project, InitOptions{}); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("InitPolicy() = %v, want a refusal", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("%d file(s) were written outside the project", len(entries))
	}

	// A policy file that is itself a link is replaced, not written through.
	project = filepath.Join(root, "second")
	victim := filepath.Join(outside, "victim.txt")
	if err := os.MkdirAll(filepath.Join(project, PolicyDirName), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(project, PolicyDirName, PolicyFileName)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := InitPolicy(project, InitOptions{Force: true}); err != nil {
		t.Fatalf("InitPolicy(force) = %v", err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "keep me" {
		t.Fatalf("the file outside the project was changed to %q", got)
	}
}

func TestInitPolicyRefusesOverwriteWithoutForce(t *testing.T) {
	project := t.TempDir()
	writePolicy(t, project, "required_sources: []\n")

	if _, _, err := InitPolicy(project, InitOptions{}); err == nil {
		t.Fatal("InitPolicy() error = nil, want overwrite refusal")
	}

	policyPath, created, err := InitPolicy(project, InitOptions{Force: true})
	if err != nil {
		t.Fatalf("InitPolicy(force) error = %v", err)
	}
	if created {
		t.Fatal("InitPolicy(force) created = true, want false for overwrite")
	}
	content, err := os.ReadFile(policyPath)
	if err != nil {
		t.Fatalf("ReadFile(policy) error = %v", err)
	}
	if !strings.Contains(string(content), "csaw project policy") {
		t.Fatalf("policy was not overwritten with default template: %s", content)
	}
}

func TestSourceMatchesGlob(t *testing.T) {
	if !sourceMatches("client-*", "client-acme") {
		t.Fatal("expected glob source match")
	}
	if sourceMatches("client-*", "personal") {
		t.Fatal("unexpected glob source match")
	}
}

func writeSourceConfig(t *testing.T, paths runtime.Paths, source sources.Source) {
	t.Helper()
	manager := sources.Manager{Paths: paths}
	if err := manager.Save(sources.Config{Sources: []sources.Source{source}}); err != nil {
		t.Fatalf("Save(source config) error = %v", err)
	}
}

func writePinState(t *testing.T, project string, pins ...pinning.Pin) {
	t.Helper()
	if err := pinning.Write(project, pinning.PinState{Pins: pins}); err != nil {
		t.Fatalf("pinning.Write() error = %v", err)
	}
}

func writePolicy(t *testing.T, project string, content string) {
	t.Helper()
	policyDir := filepath.Join(project, PolicyDirName)
	if err := os.MkdirAll(policyDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(policy) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(policyDir, PolicyFileName), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(policy) error = %v", err)
	}
}

func writeMountedFile(t *testing.T, project string, relPath string, sourceName string, content string) {
	t.Helper()
	source := filepath.Join(t.TempDir(), filepath.Base(relPath))
	if err := os.WriteFile(source, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(source) error = %v", err)
	}

	target := filepath.Join(project, filepath.FromSlash(relPath))
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatalf("MkdirAll(target) error = %v", err)
	}
	mode := linkmode.Detect()
	if err := linkmode.Create(mode, source, target); err != nil {
		t.Fatalf("Create link error = %v", err)
	}

	state := workspace.MountState{
		Entries: []workspace.MountedStateEntry{
			{
				RelativePath: relPath,
				SourceName:   sourceName,
				SourcePath:   source,
			},
		},
	}
	if err := workspace.WriteMountState(project, state); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
}

func assertFinding(t *testing.T, report Report, id string, severity Severity) {
	t.Helper()
	for _, finding := range report.Findings {
		if finding.ID == id && finding.Severity == severity {
			return
		}
	}
	t.Fatalf("finding %s/%s not found in %+v", id, severity, report.Findings)
}

func assertFindingDetail(t *testing.T, report Report, id string, detail string) {
	t.Helper()
	for _, finding := range report.Findings {
		if finding.ID == id && finding.Detail == detail {
			return
		}
	}
	t.Fatalf("finding %s with detail %q not found in %+v", id, detail, report.Findings)
}

func TestLoadPolicyReportsUnknownKeys(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	// A misspelled key must not silently switch a control off.
	writePolicy(t, project, "blocked_source:\n  - personal\nrequire_lock: false\n")

	policy, _, _, err := LoadPolicy(project)
	if err != nil {
		t.Fatalf("LoadPolicy() error = %v", err)
	}
	if len(policy.UnknownKeys) != 1 || policy.UnknownKeys[0] != "blocked_source" {
		t.Fatalf("UnknownKeys = %v, want [blocked_source]", policy.UnknownKeys)
	}

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "policy.unknown_key", SeverityWarn)
	if !report.Failed(true) {
		t.Fatal("an unknown policy key should fail a strict audit")
	}
}

func TestAllowedSource(t *testing.T) {
	cases := []struct {
		name     string
		patterns []string
		source   string
		url      string
		want     bool
	}{
		{"same url", []string{"git@example.com:org/ai-team.git"}, "team", "git@example.com:org/ai-team.git", true},
		{"https entry allows the ssh url of the same repo", []string{"https://example.com/org/ai-team"}, "team", "git@example.com:org/ai-team.git", true},
		{"host path glob", []string{"example.com/org/*"}, "team", "https://example.com/org/ai-team.git", true},
		{"glob written as a url", []string{"git@example.com:org/*"}, "team", "https://example.com/org/ai-team", true},
		{"single star does not cross a slash", []string{"example.com/*"}, "team", "https://example.com/org/ai-team", false},
		{"double star crosses slashes", []string{"example.com/**"}, "team", "https://example.com/org/group/ai-team", true},
		{"another organisation", []string{"example.com/org/*"}, "team", "https://example.com/elsewhere/ai-team", false},
		{"another host", []string{"example.com/org/*"}, "team", "https://example.net/org/ai-team", false},
		{"the source name does not matter", []string{"example.com/org/*"}, "ai-team", "https://evil.example/org/ai-team", false},
		{"local source by name", []string{"local:personal"}, "personal", "", true},
		{"local source not listed", []string{"local:personal"}, "scratch", "", false},
		{"any local source", []string{"local:*"}, "scratch", "", true},
		{"a local entry does not allow a remote", []string{"local:*"}, "team", "https://example.com/org/ai-team", false},
		{"a remote entry does not allow a local", []string{"example.com/**"}, "team", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := allowedSource(tc.patterns, SourceIdentity(tc.source, tc.url)); got != tc.want {
				t.Fatalf("allowedSource(%v, %q) = %v, want %v", tc.patterns, SourceIdentity(tc.source, tc.url), got, tc.want)
			}
		})
	}
}

func TestRunChecksTheSourceAllowlist(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writeSourceConfig(t, paths, sources.Source{Name: "team", Kind: sources.KindRemote, URL: "git@example.com:org/ai-team.git"})
	writeMountedFile(t, project, "AGENTS.md", "team", "instructions")

	writePolicy(t, project, "allowed_sources:\n  - https://example.com/org/ai-team\n")
	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "source.allowed.clear", SeverityOK)

	writePolicy(t, project, "allowed_sources:\n  - example.com/other/*\n")
	report, err = Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "source.allowed.unlisted", SeverityError)
	assertFindingDetail(t, report, "source.allowed.unlisted", "example.com/org/ai-team matches no allowed_sources entry")
}

func TestRunAcceptsEitherURLFormForARequiredSource(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	// The policy was written with the SSH URL; this machine cloned over HTTPS.
	writeSourceConfig(t, paths, sources.Source{Name: "client", Kind: sources.KindRemote, URL: "https://example.com/org/client-ai"})
	writePolicy(t, project, "required_sources:\n  - name: client\n    url: git@example.com:org/client-ai.git\n")
	writeMountedFile(t, project, "AGENTS.md", "client", "instructions")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "source.required.url_match", SeverityOK)
}

func TestRunReportsALockWithNothingMounted(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writeLock(t, project, lock.File{
		Tools:   []string{"claude"},
		Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/ai-team.git", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		Entries: []lock.EntryLock{{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h"}},
	})

	// A teammate who has not synced yet is told so, not left guessing.
	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "lock.unmounted", SeverityWarn)

	// When the policy requires the locked context, not having it is an error.
	writePolicy(t, project, "require_lock: true\n")
	report, err = Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "lock.unmounted", SeverityError)
}

func TestRunRequiresALockEvenWithNothingMounted(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writePolicy(t, project, "require_lock: true\n")

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "lock.missing", SeverityError)
}

// A lock edited by hand to make csaw sync do something else (clone outside
// its sources folder, pass an option to git, fetch a repository no policy
// check looks at) has to fail the check that reviews lock changes.
func TestRunFlagsALockCsawWillNotActOn(t *testing.T) {
	commit := "0123456789abcdef0123456789abcdef01234567"
	base := func() lock.File {
		return lock.File{
			Tools:   []string{"claude"},
			Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/ai-team.git", RefResolved: commit}},
			Entries: []lock.EntryLock{{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h"}},
		}
	}
	cases := map[string]func(*lock.File){
		"option-like commit": func(f *lock.File) { f.Sources[0].RefResolved = "--upload-pack=touch x;" },
		"name that climbs":   func(f *lock.File) { f.Sources[0].Name = "../../outside"; f.Entries[0].Source = "../../outside" },
		"unused source": func(f *lock.File) {
			f.Sources = append(f.Sources, lock.SourceLock{Name: "extra", Kind: "remote", URL: "git@example.com:other/repo.git", RefResolved: commit})
		},
		"password in URL": func(f *lock.File) { f.Sources[0].URL = "https://alice:s3cret@example.com/org/ai-team.git" },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
			file := base()
			change(&file)
			writeLock(t, project, file)
			writePolicy(t, project, "allowed_sources:\n  - example.com/org/*\n")

			lockOnly, err := RunLock(project)
			if err != nil {
				t.Fatalf("RunLock() error = %v", err)
			}
			assertFinding(t, lockOnly, "lock.invalid", SeverityError)
			if !lockOnly.Failed(false) {
				t.Fatal("a lock csaw will not act on must fail the lock-only audit")
			}

			mounted, err := Run(project, paths)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			assertFinding(t, mounted, "lock.invalid", SeverityError)
		})
	}

	// The lock csaw writes is not flagged.
	project := t.TempDir()
	writeLock(t, project, base())
	report, err := RunLock(project)
	if err != nil {
		t.Fatalf("RunLock() error = %v", err)
	}
	for _, finding := range report.Findings {
		if finding.ID == "lock.invalid" {
			t.Fatalf("a well-formed lock was flagged: %+v", finding)
		}
	}
}

func TestRunSaysWhenItCannotCheckThatARequiredLockIsCommitted(t *testing.T) {
	// The project is not a git checkout, so nothing can say whether the
	// lock is committed. A policy that requires the lock must not pass
	// over that quietly.
	project := t.TempDir()
	// Keep git from finding a repository above the temporary directory.
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(project))
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writeLock(t, project, lock.File{
		Tools:   []string{"claude"},
		Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/ai-team.git", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		Entries: []lock.EntryLock{{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h"}},
	})

	for _, lockOnly := range []bool{false, true} {
		run := func() Report {
			t.Helper()
			var report Report
			var err error
			if lockOnly {
				report, err = RunLock(project)
			} else {
				report, err = Run(project, paths)
			}
			if err != nil {
				t.Fatalf("lockOnly=%v: error = %v", lockOnly, err)
			}
			return report
		}

		writePolicy(t, project, "require_lock: false\n")
		for _, finding := range run().Findings {
			if finding.ID == "lock.tracking_unknown" {
				t.Fatalf("lockOnly=%v: nothing requires a committed lock, so there is nothing to report: %+v", lockOnly, finding)
			}
		}

		writePolicy(t, project, "require_lock: true\n")
		report := run()
		assertFinding(t, report, "lock.tracking_unknown", SeverityWarn)
		for _, finding := range report.Findings {
			if finding.ID == "lock.untracked" {
				t.Fatalf("lockOnly=%v: git could not answer, so the lock must not be called untracked: %+v", lockOnly, finding)
			}
		}
	}
}

func TestRunLockChecksTheLockAgainstPolicyWithoutAMount(t *testing.T) {
	project := t.TempDir()
	writeLock(t, project, lock.File{
		Tools: []string{"claude"},
		Sources: []lock.SourceLock{
			{Name: "team", Kind: "remote", URL: "git@example.com:org/ai-team.git", RefRequested: "v2", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
			{Name: "personal", Kind: "local"},
		},
		Entries: []lock.EntryLock{
			{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h1"},
			{Path: ".mcp.json", Source: "personal", SourcePath: "mcp/claude-code.json", Mode: "copy", ContentSHA256: "h2"},
		},
	})
	writePolicy(t, project, `
required_sources:
  - name: team
    url: https://example.com/org/ai-team
    ref: v2
blocked_sources:
  - personal
allowed_sources:
  - example.com/org/*
blocked_kinds:
  - mcp
required_kinds:
  - instructions
  - rules
`)

	report, err := RunLock(project)
	if err != nil {
		t.Fatalf("RunLock() error = %v", err)
	}
	if report.Subject != SubjectLock {
		t.Fatalf("Subject = %q, want %q", report.Subject, SubjectLock)
	}
	if report.Mounted != 2 {
		t.Fatalf("Mounted = %d, want the 2 lock entries", report.Mounted)
	}
	assertFinding(t, report, "lock.loaded", SeverityOK)
	assertFinding(t, report, "source.required.present", SeverityOK)
	assertFinding(t, report, "source.required.url_match", SeverityOK)
	assertFinding(t, report, "source.required.ref_match", SeverityOK)
	assertFinding(t, report, "source.blocked.active", SeverityError)
	assertFinding(t, report, "source.allowed.unlisted", SeverityError)
	assertFindingDetail(t, report, "source.allowed.unlisted", "local:personal matches no allowed_sources entry")
	assertFinding(t, report, "kind.blocked.active", SeverityError)
	assertFinding(t, report, "kind.required.present", SeverityOK)
	assertFinding(t, report, "kind.required.missing", SeverityError)
	// A lock is for other machines, which cannot fetch a source with no URL.
	assertFinding(t, report, "lock.source.no_url", SeverityWarn)
	// Nothing about the files on this machine belongs in a lock-only report.
	for _, finding := range report.Findings {
		if strings.HasPrefix(finding.ID, "mount.") {
			t.Fatalf("lock-only audit reported %s", finding.ID)
		}
	}
}

func TestRunLockFailsWithoutALock(t *testing.T) {
	report, err := RunLock(t.TempDir())
	if err != nil {
		t.Fatalf("RunLock() error = %v", err)
	}
	assertFinding(t, report, "lock.missing", SeverityError)
	if !report.Failed(false) {
		t.Fatal("a lock-only audit with no lock must fail")
	}
}

func TestRunLockPassesACleanLock(t *testing.T) {
	project := t.TempDir()
	writeLock(t, project, lock.File{
		Tools:   []string{"claude", "codex"},
		Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/ai-team.git", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		Entries: []lock.EntryLock{{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h"}},
	})
	writePolicy(t, project, "allowed_sources:\n  - example.com/org/*\nrequired_kinds:\n  - instructions\n")

	report, err := RunLock(project)
	if err != nil {
		t.Fatalf("RunLock() error = %v", err)
	}
	if report.Failed(true) {
		t.Fatalf("a clean lock should pass a strict lock-only audit: %+v", report.Findings)
	}
}

func TestRunLockWarnsAboutALockWithoutTools(t *testing.T) {
	project := t.TempDir()
	writeLock(t, project, lock.File{
		Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/ai-team.git"}},
		Entries: []lock.EntryLock{{Path: "AGENTS.md", Source: "team", Mode: "copy", ContentSHA256: "h"}},
	})
	report, err := RunLock(project)
	if err != nil {
		t.Fatalf("RunLock() error = %v", err)
	}
	assertFinding(t, report, "lock.tools_missing", SeverityWarn)
}

func writeLock(t *testing.T, project string, file lock.File) {
	t.Helper()
	if err := lock.Write(project, file); err != nil {
		t.Fatalf("lock.Write() error = %v", err)
	}
}

func TestRunLockWarnsAboutASourceFetchedFromAPath(t *testing.T) {
	project := t.TempDir()
	writeLock(t, project, lock.File{
		Tools:   []string{"claude"},
		Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "file:///srv/git/team.git", RefResolved: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		Entries: []lock.EntryLock{{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h"}},
	})
	report, err := RunLock(project)
	if err != nil {
		t.Fatalf("RunLock() error = %v", err)
	}
	assertFinding(t, report, "lock.source.local_url", SeverityWarn)
}

// writeCopiedFile mounts content as a copy-mode entry and returns the path
// of its source file.
func writeCopiedFile(t *testing.T, project string, relPath string, content string) string {
	t.Helper()
	source := filepath.Join(t.TempDir(), filepath.Base(relPath))
	target := filepath.Join(project, filepath.FromSlash(relPath))
	for _, path := range []string{source, target} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%s) error = %v", path, err)
		}
	}
	hash, err := workspace.FileSHA256(source)
	if err != nil {
		t.Fatalf("FileSHA256() error = %v", err)
	}
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{{
		RelativePath:  relPath,
		SourceName:    "team",
		SourcePath:    source,
		Mode:          "copy",
		ContentSHA256: hash,
	}}}
	if err := workspace.WriteMountState(project, state); err != nil {
		t.Fatalf("WriteMountState() error = %v", err)
	}
	return source
}

func TestRunWarnsWhenOnlyTheSourceHasChanged(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, source string)
		detail string
	}{
		{"newer version in the source", func(t *testing.T, source string) {
			if err := os.WriteFile(source, []byte("v2"), 0o644); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
		}, drift.IssueStale},
		{"source file gone", func(t *testing.T, source string) {
			if err := os.Remove(source); err != nil {
				t.Fatalf("Remove() error = %v", err)
			}
		}, drift.IssueMissingSource},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			project := t.TempDir()
			paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
			source := writeCopiedFile(t, project, "AGENTS.md", "v1")
			tc.change(t, source)

			report, err := Run(project, paths)
			if err != nil {
				t.Fatalf("Run() error = %v", err)
			}
			// The project's copy is intact, so this is a warning: it
			// fails only a strict audit. The detail is the bare state
			// name, which scripts match on.
			assertFinding(t, report, "mount.stale", SeverityWarn)
			assertFindingDetail(t, report, "mount.stale", tc.detail)
			if report.Failed(false) {
				t.Fatalf("a file that is only behind its source should not fail a plain audit: %+v", report.Findings)
			}
			if !report.Failed(true) {
				t.Fatalf("a strict audit should fail on mount.stale: %+v", report.Findings)
			}
		})
	}
}

func TestRunFailsWhenAMountedCopyWasEdited(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	writeCopiedFile(t, project, "AGENTS.md", "v1")
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("edited"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "mount.unhealthy", SeverityError)
	assertFindingDetail(t, report, "mount.unhealthy", drift.IssueModifiedLocally)
}

// The policy arrives through git like the lock, and a link in its place is
// not read: not one to a policy kept somewhere else, and not one to a
// device. A link that leads nowhere is still a policy file someone put
// there, so it is refused too and not taken for "no policy".
func TestLoadPolicyTakesThePolicyOnlyFromAPlainFile(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "policy.yml")
	if err := os.WriteFile(outside, []byte("require_lock: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{PolicyFileName, "policy.yaml"} {
		for target, what := range map[string]string{outside: "a policy outside the project", os.DevNull: "the null device", filepath.Join(t.TempDir(), "gone"): "nothing"} {
			project := t.TempDir()
			if err := os.MkdirAll(filepath.Join(project, PolicyDirName), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(project, PolicyDirName, name)); err != nil {
				t.Skipf("symbolic links are not allowed here: %v", err)
			}
			_, _, found, err := LoadPolicy(project)
			if err == nil || found || !strings.Contains(err.Error(), "is a link or a folder") {
				t.Errorf("LoadPolicy(%s as a link to %s) = found %v, %v; want it refused as a link", name, what, found, err)
			}
		}
	}
}

// A blocked path written with a leading slash, as .gitignore writes "at
// the root", matched nothing: the policy loaded, the rule passed every
// audit, and the file it named stayed mounted.
func TestLoadPolicyRefusesABlockedPathThatCanMatchNothing(t *testing.T) {
	for pattern, want := range map[string]string{
		"/AGENTS.md":     `write "AGENTS.md"`,
		"/.claude/rules": `write ".claude/rules"`,
		"../other":       "leads out of the project",
		"a/../../b":      "leads out of the project",
	} {
		projectRoot := t.TempDir()
		policyPath := filepath.Join(projectRoot, PolicyDirName, PolicyFileName)
		if err := os.MkdirAll(filepath.Dir(policyPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(policyPath, []byte("blocked_paths: [\""+pattern+"\"]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, _, err := LoadPolicy(projectRoot)
		if err == nil || !strings.Contains(err.Error(), "blocked_paths") || !strings.Contains(err.Error(), want) {
			t.Errorf("LoadPolicy() with blocked_paths %q = %v, want it refused saying %q", pattern, err, want)
		}
	}

	// A path that only looks like those is still a path in the project.
	projectRoot := t.TempDir()
	policyPath := filepath.Join(projectRoot, PolicyDirName, PolicyFileName)
	if err := os.MkdirAll(filepath.Dir(policyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policyPath, []byte("blocked_paths: [\"./AGENTS.md\", \".claude/rules/\", \"docs/..hidden\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	policy, _, _, err := LoadPolicy(projectRoot)
	if err != nil || len(policy.BlockedPaths) != 3 {
		t.Errorf("LoadPolicy() = %v, %v, want three paths accepted", policy.BlockedPaths, err)
	}
}

// A policy that is good YAML and not a set of named rules was refused in
// the YAML library's words: "cannot unmarshal !!seq into map[string]interface {}".
func TestLoadPolicySaysWhenTheFileIsNotASetOfRules(t *testing.T) {
	for _, content := range []string{"- team\n- mine\n", "allowed_sources\n"} {
		projectRoot := t.TempDir()
		policyPath := filepath.Join(projectRoot, PolicyDirName, PolicyFileName)
		if err := os.MkdirAll(filepath.Dir(policyPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(policyPath, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		_, _, _, err := LoadPolicy(projectRoot)
		if err == nil || !strings.Contains(err.Error(), "a policy is a set of named rules") || strings.Contains(err.Error(), "unmarshal") {
			t.Errorf("LoadPolicy() of %q = %v, want it to say what a policy is", content, err)
		}
	}

	// A mistake inside a set of rules keeps the message that names it.
	projectRoot := t.TempDir()
	policyPath := filepath.Join(projectRoot, PolicyDirName, PolicyFileName)
	if err := os.MkdirAll(filepath.Dir(policyPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(policyPath, []byte("blocked_kinds: [hooks]\nblocked_kinds: [mcp]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := LoadPolicy(projectRoot); err == nil || !strings.Contains(err.Error(), "already defined") {
		t.Errorf("LoadPolicy() of a policy with a key twice = %v, want the duplicate named", err)
	}
}

// The policy rules counted only files with nothing to report. A file whose
// source has a newer version is one with something to report, so from the
// day its source moved on a blocked path was called clear and a required
// kind and source missing, with the same file in the project all along.
func TestPolicyRulesCountAFileItsSourceHasMovedAheadOf(t *testing.T) {
	project := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	if err := os.MkdirAll(filepath.Join(project, ".claude", "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	writePolicy(t, project, `
blocked_paths:
  - .claude/rules/go.md
blocked_kinds:
  - rules
required_kinds:
  - rules
required_sources:
  - team
`)
	source := writeCopiedFile(t, project, ".claude/rules/go.md", "v1")
	if err := os.WriteFile(source, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "mount.stale", SeverityWarn)
	assertFinding(t, report, "path.blocked.active", SeverityError)
	assertFinding(t, report, "kind.blocked.active", SeverityError)
	assertFinding(t, report, "kind.required.present", SeverityOK)
	assertFinding(t, report, "source.required.present", SeverityOK)

	// Edited in the project, the file is still at the blocked path. It is
	// no longer what the source gives, so it does not meet a requirement.
	if err := os.WriteFile(filepath.Join(project, ".claude", "rules", "go.md"), []byte("edited"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err = Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "path.blocked.active", SeverityError)
	assertFinding(t, report, "kind.blocked.active", SeverityError)
	assertFinding(t, report, "kind.required.missing", SeverityError)

	// Gone from the project, it is at no path at all.
	if err := os.Remove(filepath.Join(project, ".claude", "rules", "go.md")); err != nil {
		t.Fatal(err)
	}
	report, err = Run(project, paths)
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	assertFinding(t, report, "path.blocked.clear", SeverityOK)
	assertFinding(t, report, "kind.blocked.clear", SeverityOK)
}

// A generated CLAUDE.md holds nothing of its source: it loads AGENTS.md.
// Mounted without the source's AGENTS.md it loads whatever the project has
// there, and a policy that requires instructions passed on it.
func TestABridgeWithoutItsInstructionsIsNotRequiredInstructions(t *testing.T) {
	bridge := drift.Status{RelativePath: "CLAUDE.md", SourceName: "team", Healthy: true, Generated: true}
	rule := drift.Status{RelativePath: ".claude/rules/go.md", SourceName: "team", Healthy: true}
	instructions := drift.Status{RelativePath: "AGENTS.md", SourceName: "team", Healthy: true}
	edited := drift.Status{RelativePath: "AGENTS.md", SourceName: "team", Issue: drift.IssueModifiedLocally}
	others := drift.Status{RelativePath: "AGENTS.md", SourceName: "other", Healthy: true}

	for name, tc := range map[string]struct {
		statuses []drift.Status
		want     string
	}{
		"alone":                        {[]drift.Status{bridge, rule}, "kind.required.missing"},
		"with its instructions":        {[]drift.Status{bridge, instructions}, "kind.required.present"},
		"with its instructions edited": {[]drift.Status{bridge, edited}, "kind.required.missing"},
		"with another source's":        {[]drift.Status{bridge, others}, "kind.required.present"},
		"instructions and no bridge":   {[]drift.Status{instructions}, "kind.required.present"},
		"a rule is not instructions":   {[]drift.Status{rule}, "kind.required.missing"},
	} {
		t.Run(name, func(t *testing.T) {
			var report Report
			report.checkRequiredKinds([]mount.Kind{mount.KindInstruction}, tc.statuses)
			if len(report.Findings) != 1 || report.Findings[0].ID != tc.want {
				t.Fatalf("findings = %+v, want %s", report.Findings, tc.want)
			}
		})
	}

	// The same file is nothing of the source's when a source is required.
	if active := healthySources([]drift.Status{bridge}); active["team"] {
		t.Error("a bridge alone made its source count as active")
	}
	if active := healthySources([]drift.Status{bridge, instructions}); !active["team"] {
		t.Error("a source with its instructions mounted should count as active")
	}
}
