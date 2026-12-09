package mount

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func TestKindOfRegistryPaths(t *testing.T) {
	tests := []struct {
		path string
		want Kind
	}{
		{"AGENTS.md", KindInstruction},
		{"CLAUDE.md", KindInstruction},
		{"GEMINI.md", KindInstruction},
		{"QWEN.md", KindInstruction},
		{".goosehints", KindInstruction},
		{"agents/code-reviewer.md", KindAgent},
		{"agents/planner.md", KindAgent},
		{"skills/code-review/SKILL.md", KindSkill},
		{"skills/deploy/references/runbook.md", KindSkill},
		{"skills/deploy/scripts/run.sh", KindSkill},
		{"skills/experimental/foo/SKILL.md", KindSkill},
		{"skills/README.md", KindOther},
		{"rules/go-conventions.md", KindRule},
		{"mcp/claude-code.json", KindMCP},
		{"hooks/pre-commit.sh", KindHook},
		{"hooks/on-save.json", KindHook},
		{"ignore/cursor", KindIgnore},
		{"ignore/cody", KindIgnore},
		{"unknown/random.txt", KindOther},
	}
	for _, tc := range tests {
		got := KindOf(SourceEntry{RelativePath: tc.path})
		if got != tc.want {
			t.Errorf("KindOf(%q) = %s, want %s", tc.path, got, tc.want)
		}
	}
}

func TestKindOfProjectPath(t *testing.T) {
	tests := []struct {
		path string
		want Kind
	}{
		{"AGENTS.md", KindInstruction},
		{"CLAUDE.md", KindInstruction},
		{".goosehints", KindInstruction},
		{".claude/agents/code-reviewer.md", KindAgent},
		{".claude/skills/code-review/SKILL.md", KindSkill},
		{".claude/skills/deploy/scripts/run.sh", KindSkill},
		{".agents/skills/foo/SKILL.md", KindSkill},
		{".claude/rules/go.md", KindRule},
		{".mcp.json", KindMCP},
		{".cursor/mcp.json", KindMCP},
		{".vscode/mcp.json", KindMCP},
		{".claude/hooks/pre-commit.sh", KindHook},
		{".codex/hooks/scripts/guard.sh", KindHook},
		{".claude/settings.local.json", KindHook},
		{".codex/hooks.json", KindHook},
		{".cursorignore", KindIgnore},
		{".cody/ignore", KindIgnore},
		{".aiderignore", KindIgnore},
		{".tongyiignore", KindIgnore},
		{".geminiignore", KindIgnore},
		// Directories of tools csaw does not support are not classified.
		{".cursor/rules/style.mdc", KindOther},
		{".github/agents/reviewer.agent.md", KindOther},
		{"random/path.txt", KindOther},
	}
	for _, tc := range tests {
		got := KindOfProjectPath(tc.path)
		if got != tc.want {
			t.Errorf("KindOfProjectPath(%q) = %s, want %s", tc.path, got, tc.want)
		}
	}
}

func TestParseKind(t *testing.T) {
	tests := []struct {
		input   string
		want    Kind
		wantErr bool
	}{
		{"agents", KindAgent, false},
		{"agent", KindAgent, false},
		{"AGENTS", KindAgent, false},
		{"  skills ", KindSkill, false},
		{"rules", KindRule, false},
		{"mcp", KindMCP, false},
		{"instructions", KindInstruction, false},
		{"hooks", KindHook, false},
		{"ignore", KindIgnore, false},
		{"bogus", "", true},
	}
	for _, tc := range tests {
		got, err := ParseKind(tc.input)
		if (err != nil) != tc.wantErr {
			t.Errorf("ParseKind(%q) error = %v, wantErr %v", tc.input, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("ParseKind(%q) = %s, want %s", tc.input, got, tc.want)
		}
	}
}

func toolNames(tools []ToolSpec) []string {
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

func specs(names ...string) []ToolSpec {
	out := make([]ToolSpec, 0, len(names))
	for _, name := range names {
		spec, ok := ToolRegistry[name]
		if !ok {
			panic("unknown tool in test: " + name)
		}
		out = append(out, spec)
	}
	return out
}

func TestToolRegistryIsClaudeAndCodex(t *testing.T) {
	if got, want := AllToolNames(), []string{"claude", "codex"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("AllToolNames() = %v, want %v (other tools live in the JSON catalogue only)", got, want)
	}
}

func TestResolveToolsWithConfig(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".codex"), 0o755)

	got := toolNames(ResolveTools(dir, []string{"claude"}))
	want := []string{"claude", "codex"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveTools() = %v, want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents")); err == nil {
		t.Error(".agents must not be created when real tools are resolved")
	}
}

func TestResolveToolsNoConfigFallsBackToNeutral(t *testing.T) {
	dir := t.TempDir()

	got := ResolveTools(dir, nil)
	if len(got) != 1 || got[0].Name != StandardFallback.Name {
		t.Fatalf("ResolveTools() = %v, want only the neutral fallback", toolNames(got))
	}
	if _, err := os.Stat(filepath.Join(dir, ".agents")); err == nil {
		t.Error("ResolveTools must not create directories")
	}
}

func TestResolveToolsAutoDetect(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, ".claude"), 0o755)

	got := toolNames(ResolveTools(dir, nil))
	if want := []string{"claude"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveTools() = %v, want %v", got, want)
	}

	os.MkdirAll(filepath.Join(dir, ".codex"), 0o755)
	got = toolNames(ResolveTools(dir, nil))
	if want := []string{"claude", "codex"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveTools() after .codex = %v, want %v", got, want)
	}
}

func TestResolveToolsIgnoresFoldersHoldingOnlyCsawFiles(t *testing.T) {
	dir := t.TempDir()
	rule := filepath.Join(dir, ".claude", "rules", "go.md")
	if err := os.MkdirAll(filepath.Dir(rule), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rule, []byte("rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{
		{RelativePath: ".claude/rules/go.md", SourceName: "reg", Mode: "copy"},
	}}
	if err := workspace.WriteMountState(dir, state); err != nil {
		t.Fatal(err)
	}

	// .claude holds only a file csaw mounted, so it says nothing about
	// whether the user runs Claude Code.
	if got := toolNames(ResolveTools(dir, []string{"codex"})); !reflect.DeepEqual(got, []string{"codex"}) {
		t.Fatalf("ResolveTools() = %v, want only codex", got)
	}

	// A file csaw didn't place makes the folder the user's again.
	if err := os.WriteFile(filepath.Join(dir, ".claude", "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := toolNames(ResolveTools(dir, []string{"codex"})); !reflect.DeepEqual(got, []string{"claude", "codex"}) {
		t.Fatalf("ResolveTools() with a user file = %v, want claude and codex", got)
	}
}

func TestResolveToolsCountsMergeTargetsCsawDidNotCreate(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	merged := workspace.MountedStateEntry{RelativePath: ".claude/settings.local.json", SourceName: "reg", Mode: workspace.ModeMergeHooks}

	// The user had this file before csaw merged hooks into it.
	if err := workspace.WriteMountState(dir, workspace.MountState{Entries: []workspace.MountedStateEntry{merged}}); err != nil {
		t.Fatal(err)
	}
	if got := toolNames(ResolveTools(dir, nil)); !reflect.DeepEqual(got, []string{"claude"}) {
		t.Fatalf("ResolveTools() = %v, want claude for a user-owned settings file", got)
	}

	// csaw created the file, so it is csaw's.
	merged.CreatedFile = true
	if err := workspace.WriteMountState(dir, workspace.MountState{Entries: []workspace.MountedStateEntry{merged}}); err != nil {
		t.Fatal(err)
	}
	if got := ResolveTools(dir, nil); len(got) != 1 || got[0].Name != StandardFallback.Name {
		t.Fatalf("ResolveTools() = %v, want the fallback", toolNames(got))
	}
}

func TestResolveToolsDedupesAndIgnoresUnknown(t *testing.T) {
	dir := t.TempDir()
	got := toolNames(ResolveTools(dir, []string{"codex", "claude", "codex", "cursor"}))
	want := []string{"claude", "codex"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveTools() = %v, want %v", got, want)
	}
}

func TestToolRegistryInvariants(t *testing.T) {
	check := func(name string, spec ToolSpec) {
		if spec.DisplayName == "" || spec.InstructionFile == "" {
			t.Errorf("%s: DisplayName and InstructionFile are required", name)
		}
		if spec.InstructionFile != "AGENTS.md" && spec.BridgeImport == "" {
			t.Errorf("%s: reads %s, so it needs a BridgeImport", name, spec.InstructionFile)
		}
		for kind, dir := range spec.Writes {
			if !spec.readsDir(kind, dir) {
				t.Errorf("%s/%s: write target %q must appear in Reads", name, kind, dir)
			}
		}
		for kind := range spec.Reads {
			if _, ok := spec.Writes[kind]; !ok {
				t.Errorf("%s/%s: tool reads the kind but has no write target", name, kind)
			}
		}
	}
	for name, spec := range ToolRegistry {
		if spec.Name != name {
			t.Errorf("%s: Name field %q must match registry key", name, spec.Name)
		}
		check(name, spec)
	}
	check("fallback", StandardFallback)
}

func TestPlanTargetsForSupportedTools(t *testing.T) {
	tests := []struct {
		name  string
		tools []string
		kind  Kind
		want  []string
	}{
		{"claude skills", []string{"claude"}, KindSkill, []string{".claude/skills"}},
		{"codex skills", []string{"codex"}, KindSkill, []string{".agents/skills"}},
		// Claude Code does not read .agents/, so both directories are needed.
		{"claude+codex skills", []string{"claude", "codex"}, KindSkill, []string{".agents/skills", ".claude/skills"}},
		{"claude+codex agents", []string{"claude", "codex"}, KindAgent, []string{".claude/agents"}},
		{"claude+codex rules", []string{"claude", "codex"}, KindRule, []string{".claude/rules"}},
		{"claude+codex hooks", []string{"claude", "codex"}, KindHook, []string{".claude/hooks", ".codex/hooks"}},
		{"codex rules (unsupported)", []string{"codex"}, KindRule, nil},
		{"codex agents (unsupported)", []string{"codex"}, KindAgent, nil},
	}
	for _, tc := range tests {
		got := PlanTargets(tc.kind, specs(tc.tools...))
		if len(got) == 0 {
			got = nil
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: PlanTargets = %v, want %v", tc.name, got, tc.want)
		}
	}

	if got := PlanTargets(KindSkill, []ToolSpec{StandardFallback}); !reflect.DeepEqual(got, []string{".agents/skills"}) {
		t.Errorf("fallback skills = %v, want [.agents/skills]", got)
	}
}

// TestPlanTargetsSetCover exercises the greedy cover with synthetic specs so
// the algorithm stays correct when compatibility paths are added later: one
// shared directory should serve every tool that reads it.
func TestPlanTargetsSetCover(t *testing.T) {
	native := ToolSpec{Name: "native", Reads: map[Kind][]string{KindSkill: {".native/skills"}}, Writes: map[Kind]string{KindSkill: ".native/skills"}}
	compat1 := ToolSpec{Name: "compat1", Reads: map[Kind][]string{KindSkill: {".compat1/skills", ".native/skills"}}, Writes: map[Kind]string{KindSkill: ".compat1/skills"}}
	compat2 := ToolSpec{Name: "compat2", Reads: map[Kind][]string{KindSkill: {".compat2/skills", ".native/skills"}}, Writes: map[Kind]string{KindSkill: ".compat2/skills"}}
	loner := ToolSpec{Name: "loner", Reads: map[Kind][]string{KindSkill: {".loner/skills"}}, Writes: map[Kind]string{KindSkill: ".loner/skills"}}
	blind := ToolSpec{Name: "blind"}

	got := PlanTargets(KindSkill, []ToolSpec{compat1, compat2, native, loner, blind})
	want := []string{".loner/skills", ".native/skills"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PlanTargets = %v, want %v", got, want)
	}

	// Without the shared native directory, each compat tool gets its own.
	got = PlanTargets(KindSkill, []ToolSpec{compat1, compat2})
	want = []string{".compat1/skills", ".compat2/skills"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("PlanTargets without shared dir = %v, want %v", got, want)
	}
}

func relPaths(entries []SourceEntry) map[string]SourceEntry {
	paths := make(map[string]SourceEntry, len(entries))
	for _, e := range entries {
		paths[e.RelativePath] = e
	}
	return paths
}

func sortedPaths(paths map[string]SourceEntry) []string {
	out := make([]string, 0, len(paths))
	for p := range paths {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func TestExpandToolTargetsAllProjections(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "reg", RelativePath: "AGENTS.md", QualifiedPath: "reg/AGENTS.md", FullPath: "/reg/AGENTS.md"},
		{SourceName: "reg", RelativePath: "agents/reviewer.md", QualifiedPath: "reg/agents/reviewer.md", FullPath: "/reg/agents/reviewer.md"},
		{SourceName: "reg", RelativePath: "rules/go-conventions.md", QualifiedPath: "reg/rules/go-conventions.md", FullPath: "/reg/rules/go-conventions.md"},
		{SourceName: "reg", RelativePath: "skills/code-review/SKILL.md", QualifiedPath: "reg/skills/code-review/SKILL.md", FullPath: "/reg/skills/code-review/SKILL.md"},
		{SourceName: "reg", RelativePath: "hooks/pre-commit.sh", QualifiedPath: "reg/hooks/pre-commit.sh", FullPath: "/reg/hooks/pre-commit.sh"},
	}

	expanded := ExpandToolTargets(entries, specs("claude", "codex"))
	paths := relPaths(expanded)

	for _, want := range []string{
		"AGENTS.md",                           // root file: kept, Codex reads it
		"CLAUDE.md",                           // generated bridge for Claude Code
		".claude/agents/reviewer.md",          // subagent → .claude/agents/
		".claude/rules/go-conventions.md",     // rule → .claude/rules/
		".claude/skills/code-review/SKILL.md", // skill → .claude/skills/
		".agents/skills/code-review/SKILL.md", // skill → .agents/skills/ for Codex
		".claude/hooks/pre-commit.sh",         // hook script → .claude/hooks/
		".codex/hooks/pre-commit.sh",          // hook script → .codex/hooks/
	} {
		if _, ok := paths[want]; !ok {
			t.Errorf("expected path %q not found in %v", want, sortedPaths(paths))
		}
	}
	for _, gone := range []string{"agents/reviewer.md", "rules/go-conventions.md", "skills/code-review/SKILL.md", "hooks/pre-commit.sh", ".codex/skills/code-review/SKILL.md"} {
		if _, ok := paths[gone]; ok {
			t.Errorf("path %q should not be present", gone)
		}
	}
	if len(expanded) != 8 {
		t.Fatalf("ExpandToolTargets() returned %d entries, want 8: %v", len(expanded), sortedPaths(paths))
	}
}

func TestExpandToolTargetsProjectsWholeSkillDirectory(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "reg", RelativePath: "skills/deploy/SKILL.md", QualifiedPath: "reg/skills/deploy/SKILL.md", FullPath: "/reg/skills/deploy/SKILL.md"},
		{SourceName: "reg", RelativePath: "skills/deploy/references/runbook.md", QualifiedPath: "reg/skills/deploy/references/runbook.md", FullPath: "/reg/skills/deploy/references/runbook.md"},
		{SourceName: "reg", RelativePath: "skills/deploy/scripts/deploy.sh", QualifiedPath: "reg/skills/deploy/scripts/deploy.sh", FullPath: "/reg/skills/deploy/scripts/deploy.sh"},
		{SourceName: "reg", RelativePath: "skills/README.md", QualifiedPath: "reg/skills/README.md", FullPath: "/reg/skills/README.md"},
	}

	paths := relPaths(ExpandToolTargets(entries, specs("claude")))
	for _, want := range []string{
		".claude/skills/deploy/SKILL.md",
		".claude/skills/deploy/references/runbook.md",
		".claude/skills/deploy/scripts/deploy.sh",
		"skills/README.md", // not inside a skill directory: kept as-is
	} {
		if _, ok := paths[want]; !ok {
			t.Errorf("expected %q in %v", want, sortedPaths(paths))
		}
	}
	for p := range paths {
		if strings.HasPrefix(p, "skills/deploy/") {
			t.Errorf("supporting file %q must not land at the project root", p)
		}
	}
}

func TestExpandToolTargetsExperimentalSkillKeepsName(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "reg", RelativePath: "skills/experimental/new-idea/SKILL.md", FullPath: "/reg/skills/experimental/new-idea/SKILL.md"},
	}
	paths := relPaths(ExpandToolTargets(entries, specs("codex")))
	if _, ok := paths[".agents/skills/new-idea/SKILL.md"]; !ok {
		t.Fatalf("experimental skill should project under its own name, got %v", sortedPaths(paths))
	}
}

func TestExpandToolTargetsGeneratesClaudeBridge(t *testing.T) {
	agents := SourceEntry{SourceName: "team", RelativePath: "AGENTS.md", QualifiedPath: "team/AGENTS.md", FullPath: "/team/AGENTS.md", Priority: 50, Protected: true}

	t.Run("claude gets CLAUDE.md", func(t *testing.T) {
		paths := relPaths(ExpandToolTargets([]SourceEntry{agents}, specs("claude", "codex")))
		bridge, ok := paths["CLAUDE.md"]
		if !ok {
			t.Fatalf("CLAUDE.md bridge missing: %v", sortedPaths(paths))
		}
		if !bridge.Generated || !strings.Contains(bridge.Content, "@AGENTS.md") {
			t.Errorf("bridge should be generated and import AGENTS.md: %+v", bridge)
		}
		if bridge.SourceName != "team" || bridge.Priority != 50 || !bridge.Protected {
			t.Errorf("bridge should inherit source metadata: %+v", bridge)
		}
		if bridge.FullPath != agents.FullPath {
			t.Errorf("bridge FullPath = %q, want the AGENTS.md path for provenance", bridge.FullPath)
		}
	})

	t.Run("no bridge when the registry ships CLAUDE.md", func(t *testing.T) {
		claude := SourceEntry{SourceName: "team", RelativePath: "CLAUDE.md", FullPath: "/team/CLAUDE.md"}
		paths := relPaths(ExpandToolTargets([]SourceEntry{agents, claude}, specs("claude")))
		if paths["CLAUDE.md"].Generated {
			t.Error("registry CLAUDE.md must win over the generated bridge")
		}
	})

	t.Run("no bridge without AGENTS.md", func(t *testing.T) {
		rule := SourceEntry{SourceName: "team", RelativePath: "rules/go.md", FullPath: "/team/rules/go.md"}
		paths := relPaths(ExpandToolTargets([]SourceEntry{rule}, specs("claude")))
		if _, ok := paths["CLAUDE.md"]; ok {
			t.Error("nothing to bridge without AGENTS.md")
		}
	})

	t.Run("codex alone gets no bridge", func(t *testing.T) {
		paths := relPaths(ExpandToolTargets([]SourceEntry{agents}, specs("codex")))
		if len(paths) != 1 {
			t.Errorf("expected only AGENTS.md, got %v", sortedPaths(paths))
		}
	})
}

func TestExpandToolTargetsPreservesProtectedMetadata(t *testing.T) {
	entries := []SourceEntry{
		{
			SourceName:    "team",
			RelativePath:  "agents/reviewer.md",
			QualifiedPath: "team/agents/reviewer.md",
			FullPath:      "/registry/agents/reviewer.md",
			Priority:      7,
			Protected:     true,
		},
	}

	expanded := ExpandToolTargets(entries, specs("claude"))
	if got, want := len(expanded), 1; got != want {
		t.Fatalf("len(expanded) = %d, want %d", got, want)
	}
	if !expanded[0].Protected {
		t.Fatal("projected entry should remain protected")
	}
	if expanded[0].Priority != 7 {
		t.Fatalf("projected priority = %d, want 7", expanded[0].Priority)
	}
}

func TestExpandToolTargetsSkipsKindsNoToolReads(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "reg", RelativePath: "AGENTS.md", FullPath: "/r/AGENTS.md"},
		{SourceName: "reg", RelativePath: "rules/go.md", FullPath: "/r/rules/go.md"},
		{SourceName: "reg", RelativePath: "rules/ts.md", FullPath: "/r/rules/ts.md"},
		{SourceName: "reg", RelativePath: "agents/reviewer.md", FullPath: "/r/agents/reviewer.md"},
	}
	// Codex has no rules or agents directory, so with Codex alone those files
	// are skipped with one note per kind instead of being copied to paths
	// nothing reads.
	expanded := ExpandToolTargets(entries, specs("codex"))
	paths := relPaths(expanded)
	for _, unwanted := range []string{"rules/go.md", "rules/ts.md", "agents/reviewer.md"} {
		if _, ok := paths[unwanted]; ok {
			t.Errorf("%q should not be mounted when no tool reads it, got %v", unwanted, sortedPaths(paths))
		}
	}
	if _, ok := paths["AGENTS.md"]; !ok {
		t.Errorf("AGENTS.md should still be mounted, got %v", sortedPaths(paths))
	}
	notes := strings.Join(collectNotes(expanded), "\n")
	for _, want := range []string{
		"rules not mounted (2 files): none of the tools in use (codex) reads them",
		"agents not mounted (1 file): none of the tools in use (codex) reads them",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes missing %q in:\n%s", want, notes)
		}
	}

	// With Claude Code in use, the same files are projected as before.
	paths = relPaths(ExpandToolTargets(entries, specs("claude", "codex")))
	for _, want := range []string{".claude/rules/go.md", ".claude/agents/reviewer.md"} {
		if _, ok := paths[want]; !ok {
			t.Errorf("expected %q with claude in use, got %v", want, sortedPaths(paths))
		}
	}
}

func TestExpandToolTargetsFallbackSkipsToolSpecificKinds(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "reg", RelativePath: "rules/go.md", FullPath: "/r/rules/go.md"},
		{SourceName: "reg", RelativePath: "hooks/scripts/guard.sh", FullPath: "/r/hooks/scripts/guard.sh"},
	}
	expanded := ExpandToolTargets(entries, []ToolSpec{StandardFallback})
	paths := relPaths(expanded)
	delete(paths, "") // note-only entries
	if len(paths) != 0 {
		t.Fatalf("no file should be mounted without a tool that reads it, got %v", sortedPaths(paths))
	}
	notes := strings.Join(collectNotes(expanded), "\n")
	for _, want := range []string{"rules not mounted (1 file): no tool is configured", "hook scripts not mounted (1 file): no tool is configured"} {
		if !strings.Contains(notes, want) {
			t.Errorf("notes missing %q in:\n%s", want, notes)
		}
	}
}

func collectNotes(entries []SourceEntry) []string {
	var notes []string
	for _, entry := range entries {
		notes = append(notes, entry.Notes...)
	}
	return notes
}

func TestExpandToolTargetsMergesHooksConfigPerTool(t *testing.T) {
	dir := t.TempDir()
	hooksFile := filepath.Join(dir, "hooks.json")
	os.WriteFile(hooksFile, []byte(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"scripts/guard.sh"}]}],"Notification":[{"hooks":[{"type":"command","command":"notify"}]}]}}`), 0o644)

	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "hooks/hooks.json", QualifiedPath: "team/hooks/hooks.json", FullPath: hooksFile},
		{SourceName: "team", RelativePath: "hooks/scripts/guard.sh", QualifiedPath: "team/hooks/scripts/guard.sh", FullPath: "/team/hooks/scripts/guard.sh"},
	}
	paths := relPaths(ExpandToolTargets(entries, specs("claude", "codex")))

	claude, ok := paths[".claude/settings.local.json"]
	if !ok || !claude.MergeHooks || !strings.Contains(claude.Content, "${CLAUDE_PROJECT_DIR}/.claude/hooks/scripts/guard.sh") {
		t.Fatalf("claude merge entry = %+v", claude)
	}
	codex, ok := paths[".codex/hooks.json"]
	if !ok || !codex.MergeHooks || !strings.Contains(codex.Content, ".codex/hooks/scripts/guard.sh") {
		t.Fatalf("codex merge entry = %+v", codex)
	}
	if strings.Contains(codex.Content, "Notification") || len(codex.Notes) == 0 {
		t.Fatalf("codex should drop the unsupported event with a note: %+v", codex)
	}
	if _, ok := paths["hooks/hooks.json"]; ok {
		t.Error("hooks.json must not be placed as a file")
	}
	for _, want := range []string{".claude/hooks/scripts/guard.sh", ".codex/hooks/scripts/guard.sh"} {
		if _, ok := paths[want]; !ok {
			t.Errorf("script should keep its scripts/ subpath: missing %q in %v", want, sortedPaths(paths))
		}
	}

	// A registry hooks.json that does not parse yields a note and no merge.
	os.WriteFile(hooksFile, []byte("{nope"), 0o644)
	entries = []SourceEntry{{SourceName: "team", RelativePath: "hooks/hooks.json", QualifiedPath: "team/hooks/hooks.json", FullPath: hooksFile}}
	expanded := ExpandToolTargets(entries, specs("claude"))
	if len(expanded) != 1 || expanded[0].Content != "" || len(expanded[0].Notes) != 1 {
		t.Fatalf("expected one note-only entry, got %+v", expanded)
	}
}

func TestScanAdoptableFiles(t *testing.T) {
	dir := t.TempDir()

	mk := func(rel, content string) {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(full), 0o755)
		os.WriteFile(full, []byte(content), 0o644)
	}
	mk("AGENTS.md", "x")
	mk(".claude/skills/testing/SKILL.md", "x")
	mk(".claude/skills/testing/references/notes.md", "x")
	mk(".agents/skills/testing/SKILL.md", "x") // same skill via the neutral dir
	mk(".claude/rules/go.md", "x")
	mk(".claude/agents/reviewer.md", "x")
	mk(".mcp.json", "{}")

	files := ScanAdoptableFiles(dir)

	found := make(map[string]string)
	for _, f := range files {
		found[f.RegistryPath] = f.ProjectPath
	}

	// Directories are scanned in sorted order, so the neutral .agents/ copy of
	// SKILL.md wins the dedupe while its references/ file is only under .claude/.
	expected := map[string]string{
		"AGENTS.md":                          "AGENTS.md",
		"skills/testing/SKILL.md":            ".agents/skills/testing/SKILL.md",
		"skills/testing/references/notes.md": ".claude/skills/testing/references/notes.md",
		"rules/go.md":                        ".claude/rules/go.md",
		"agents/reviewer.md":                 ".claude/agents/reviewer.md",
		"mcp/claude-code.json":               ".mcp.json",
	}
	for registryPath, projectPath := range expected {
		got, ok := found[registryPath]
		if !ok {
			t.Errorf("expected registry path %q not found (found: %v)", registryPath, found)
			continue
		}
		if got != projectPath {
			t.Errorf("%s adopted from %q, want %q", registryPath, got, projectPath)
		}
	}
	if len(files) != len(expected) {
		t.Errorf("len = %d, want %d (deduplication failed?): %v", len(files), len(expected), found)
	}
}

func TestScanAdoptableFilesEmpty(t *testing.T) {
	dir := t.TempDir()
	files := ScanAdoptableFiles(dir)
	if len(files) != 0 {
		t.Fatalf("expected 0 adoptable files, got %d", len(files))
	}
}

func TestExpandIgnoreTargetsProjectsToToolPaths(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "reg", RelativePath: "ignore/cursor", FullPath: "/r/ignore/cursor"},
		{SourceName: "reg", RelativePath: "ignore/cody", FullPath: "/r/ignore/cody"},
		{SourceName: "reg", RelativePath: "ignore/aider", FullPath: "/r/ignore/aider"},
		{SourceName: "reg", RelativePath: "ignore/lingma", FullPath: "/r/ignore/lingma"},
		{SourceName: "reg", RelativePath: "ignore/gemini", FullPath: "/r/ignore/gemini"},
		{SourceName: "reg", RelativePath: "ignore/unknown-tool", FullPath: "/r/ignore/unknown-tool"},
	}

	paths := relPaths(expandIgnoreTargets(entries))
	for _, path := range []string{".cursorignore", ".cody/ignore", ".aiderignore", ".tongyiignore", ".geminiignore"} {
		if _, ok := paths[path]; !ok {
			t.Errorf("expected ignore projection %q not found", path)
		}
	}
	if _, ok := paths["ignore/unknown-tool"]; !ok {
		t.Error("unknown ignore file should pass through at original path")
	}
}

func TestExpandMCPTargetsProjectsToToolPaths(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "dotagent", RelativePath: "mcp/claude-code.json", QualifiedPath: "dotagent/mcp/claude-code.json", FullPath: "/registry/mcp/claude-code.json"},
		{SourceName: "dotagent", RelativePath: "mcp/vscode.json", QualifiedPath: "dotagent/mcp/vscode.json", FullPath: "/registry/mcp/vscode.json"},
		{SourceName: "dotagent", RelativePath: "mcp/cursor.json", QualifiedPath: "dotagent/mcp/cursor.json", FullPath: "/registry/mcp/cursor.json"},
		{SourceName: "dotagent", RelativePath: "AGENTS.md", QualifiedPath: "dotagent/AGENTS.md", FullPath: "/registry/AGENTS.md"},
	}

	expanded := expandMCPTargets(entries)
	paths := relPaths(expanded)

	for _, path := range []string{".mcp.json", ".vscode/mcp.json", ".cursor/mcp.json", "AGENTS.md"} {
		if _, ok := paths[path]; !ok {
			t.Errorf("expected path %q not found in expanded entries", path)
		}
	}
	for _, path := range []string{"mcp/claude-code.json", "mcp/vscode.json", "mcp/cursor.json"} {
		if _, ok := paths[path]; ok {
			t.Errorf("MCP config should not be at original path %q — should be projected", path)
		}
	}
	if len(expanded) != 4 {
		t.Fatalf("expandMCPTargets() returned %d entries, want 4", len(expanded))
	}
}

func TestExpandMCPTargetsUnknownFilePassesThrough(t *testing.T) {
	entries := []SourceEntry{{RelativePath: "mcp/unknown-tool.json", FullPath: "/x"}}
	expanded := expandMCPTargets(entries)
	if len(expanded) != 1 || expanded[0].RelativePath != "mcp/unknown-tool.json" {
		t.Errorf("unknown MCP file should keep original path, got %+v", expanded)
	}
}

func TestExpandMCPTargetsNonJSONIgnored(t *testing.T) {
	entries := []SourceEntry{{RelativePath: "mcp/README.md", FullPath: "/x"}}
	expanded := expandMCPTargets(entries)
	if expanded[0].RelativePath != "mcp/README.md" {
		t.Errorf("non-JSON in mcp/ should pass through, got %q", expanded[0].RelativePath)
	}
}

func TestExpandToolTargetsIncludesMCPProjection(t *testing.T) {
	entries := []SourceEntry{
		{RelativePath: "mcp/claude-code.json", FullPath: "/registry/mcp/claude-code.json"},
		{RelativePath: "skills/testing/SKILL.md", FullPath: "/registry/skills/testing/SKILL.md"},
	}
	paths := relPaths(ExpandToolTargets(entries, specs("claude")))
	if _, ok := paths[".mcp.json"]; !ok {
		t.Error("MCP config should be projected to .mcp.json")
	}
	if _, ok := paths[".claude/skills/testing/SKILL.md"]; !ok {
		t.Error("skill should be projected to .claude/skills/testing/SKILL.md")
	}
}

func TestExpandToolTargetsNoToolsFallback(t *testing.T) {
	entries := []SourceEntry{{RelativePath: "skills/code-review/SKILL.md", FullPath: "/x"}}
	expanded := ExpandToolTargets(entries, nil)
	if len(expanded) != 1 || expanded[0].RelativePath != "skills/code-review/SKILL.md" {
		t.Fatalf("with no tools, expected the original path, got %+v", expanded)
	}
}

func TestSkillParts(t *testing.T) {
	tests := []struct {
		rel      string
		wantName string
		wantRest string
		wantOK   bool
	}{
		{"skills/deploy/SKILL.md", "deploy", "SKILL.md", true},
		{"skills/deploy/references/a.md", "deploy", "references/a.md", true},
		{"skills/experimental/new/SKILL.md", "new", "SKILL.md", true},
		{"team/skills/deploy/SKILL.md", "deploy", "SKILL.md", true},
		{"skills/README.md", "", "", false},
		{"skills/experimental/README.md", "", "", false},
		{"rules/go.md", "", "", false},
	}
	for _, tc := range tests {
		name, rest, ok := skillParts(tc.rel)
		if name != tc.wantName || rest != tc.wantRest || ok != tc.wantOK {
			t.Errorf("skillParts(%q) = (%q, %q, %v), want (%q, %q, %v)", tc.rel, name, rest, ok, tc.wantName, tc.wantRest, tc.wantOK)
		}
	}
}

func TestKnownTopLevelDirs(t *testing.T) {
	got := KnownTopLevelDirs()
	if want := []string{".agents", ".claude", ".codex"}; !reflect.DeepEqual(got, want) {
		t.Errorf("KnownTopLevelDirs() = %v, want %v", got, want)
	}
}

func TestToolsByName(t *testing.T) {
	tools, err := ToolsByName([]string{"codex", "claude", "codex"})
	if err != nil {
		t.Fatalf("ToolsByName() error = %v", err)
	}
	if got := ToolNames(tools); !reflect.DeepEqual(got, []string{"claude", "codex"}) {
		t.Fatalf("ToolNames() = %v, want claude, codex once each", got)
	}

	// A mount made with no tool configured records the fallback's name.
	fallback, err := ToolsByName([]string{StandardFallback.Name})
	if err != nil || len(fallback) != 1 || fallback[0].Name != StandardFallback.Name {
		t.Fatalf("ToolsByName(fallback) = %v, %v", fallback, err)
	}

	// A tool this build doesn't know must not be dropped silently: the
	// mount it reproduced would differ from the one that was locked.
	if _, err := ToolsByName([]string{"claude", "cursor"}); err == nil || !strings.Contains(err.Error(), `"cursor"`) {
		t.Fatalf("ToolsByName(unknown) error = %v, want one naming the tool", err)
	}
}

// A source that sorts its rules and agents into folders has files of one
// name in several. Each keeps its folder in the project, where Claude Code
// reads them; placed by file name alone, two met at one path and the mount
// stopped with advice about source priority that could not apply.
func TestExpandToolTargetsKeepsTheFoldersBelowRulesAndAgents(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "rules/top.md", FullPath: "/team/rules/top.md"},
		{SourceName: "team", RelativePath: "rules/backend/style.md", FullPath: "/team/rules/backend/style.md"},
		{SourceName: "team", RelativePath: "rules/frontend/style.md", FullPath: "/team/rules/frontend/style.md"},
		{SourceName: "team", RelativePath: "rules/frontend/web/forms.md", FullPath: "/team/rules/frontend/web/forms.md"},
		{SourceName: "team", RelativePath: "agents/reviewer.md", FullPath: "/team/agents/reviewer.md"},
		{SourceName: "team", RelativePath: "agents/ops/reviewer.md", FullPath: "/team/agents/ops/reviewer.md"},
	}
	tools, err := ToolsByName([]string{"claude", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, entry := range ExpandToolTargets(entries, tools) {
		if entry.FullPath != "" {
			got[entry.RelativePath] = entry.FullPath
		}
	}
	want := map[string]string{
		".claude/rules/top.md":                "/team/rules/top.md",
		".claude/rules/backend/style.md":      "/team/rules/backend/style.md",
		".claude/rules/frontend/style.md":     "/team/rules/frontend/style.md",
		".claude/rules/frontend/web/forms.md": "/team/rules/frontend/web/forms.md",
		".claude/agents/reviewer.md":          "/team/agents/reviewer.md",
		".claude/agents/ops/reviewer.md":      "/team/agents/ops/reviewer.md",
	}
	if len(got) != len(want) {
		t.Fatalf("projected %d paths, want %d: %v", len(got), len(want), got)
	}
	for path, source := range want {
		if got[path] != source {
			t.Errorf("%s comes from %q, want %q", path, got[path], source)
		}
	}
}

// Adopting a project takes its rules and agents from the folders below too,
// to the same folders in the source. Only the ones at the top were found.
func TestScanAdoptableFilesFindsRulesAndAgentsInFolders(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{
		".claude/rules/top.md", ".claude/rules/backend/api.md", ".claude/rules/backend/db/queries.md",
		".claude/rules/backend/notes.txt", ".claude/agents/reviewer.md", ".claude/agents/ops/reviewer.md",
	} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(rel), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	found := map[string]string{}
	for _, file := range ScanAdoptableFiles(dir) {
		found[file.RegistryPath] = file.ProjectPath
	}
	want := map[string]string{
		"rules/top.md":                ".claude/rules/top.md",
		"rules/backend/api.md":        ".claude/rules/backend/api.md",
		"rules/backend/db/queries.md": ".claude/rules/backend/db/queries.md",
		"agents/reviewer.md":          ".claude/agents/reviewer.md",
		"agents/ops/reviewer.md":      ".claude/agents/ops/reviewer.md",
	}
	if len(found) != len(want) {
		t.Fatalf("found %d files, want %d: %v", len(found), len(want), found)
	}
	for registryPath, projectPath := range want {
		if found[registryPath] != projectPath {
			t.Errorf("%s is taken from %q, want %q", registryPath, found[registryPath], projectPath)
		}
	}
}

// RegistryPathFor undoes the projection: for every file csaw places as a
// file of its own, the path it gives is the one the file has in its source.
func TestRegistryPathForReversesTheProjection(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"AGENTS.md":               "instructions",
		"rules/go.md":             "rule",
		"rules/backend/style.md":  "rule",
		"agents/reviewer.md":      "---\nname: reviewer\ndescription: Reviews.\n---\n",
		"agents/ops/reviewer.md":  "---\nname: ops-reviewer\ndescription: Reviews ops.\n---\n",
		"skills/review/SKILL.md":  "---\nname: review\ndescription: Reviews code.\n---\nbody\n",
		"skills/review/ref/a.md":  "reference",
		"hooks/scripts/format.sh": "#!/bin/sh\n",
		"docs/notes.md":           "notes",
	}
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := EnumerateSourceEntries(sources.CatalogSource{Name: "team", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	tools, err := ToolsByName([]string{"claude", "codex"})
	if err != nil {
		t.Fatal(err)
	}
	placed := map[string]bool{}
	for _, entry := range ExpandToolTargets(entries, tools) {
		if entry.Generated || entry.MergeHooks || entry.FullPath == "" {
			continue
		}
		placed[entry.SourceRel] = true
		if got := RegistryPathFor(entry.RelativePath); got != entry.SourceRel {
			t.Errorf("RegistryPathFor(%q) = %q, and the file comes from %q", entry.RelativePath, got, entry.SourceRel)
		}
	}
	for rel := range files {
		if !placed[rel] {
			t.Errorf("%s was not placed, so the test did not cover it", rel)
		}
	}
	if got := RegistryPathFor(".mcp.json"); got != "mcp/claude-code.json" {
		t.Errorf("RegistryPathFor(.mcp.json) = %q", got)
	}
}

// A source's list of MCP servers for Codex landed at mcp/codex.toml in the
// project, where nothing reads it, and nothing said how the servers reach
// Codex.
func TestExpandToolTargetsLeavesTheCodexServerListToMCPSync(t *testing.T) {
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: "AGENTS.md", SourceRel: "AGENTS.md"},
		{SourceName: "team", RelativePath: "mcp/codex.toml", SourceRel: "mcp/codex.toml"},
		{SourceName: "team", RelativePath: "mcp/claude-code.json", SourceRel: "mcp/claude-code.json"},
	}
	placed := func(expanded []SourceEntry) (paths []string, notes []string) {
		for _, entry := range expanded {
			if entry.RelativePath != "" {
				paths = append(paths, entry.RelativePath)
			}
			notes = append(notes, entry.Notes...)
		}
		return paths, notes
	}
	has := func(items []string, want string) bool {
		for _, item := range items {
			if strings.Contains(item, want) {
				return true
			}
		}
		return false
	}

	codex, err := ToolsByName([]string{"codex"})
	if err != nil {
		t.Fatal(err)
	}
	paths, notes := placed(ExpandToolTargets(entries, codex))
	if has(paths, "mcp/codex.toml") {
		t.Errorf("mcp/codex.toml is mounted as a file: %v", paths)
	}
	if !has(paths, ".mcp.json") {
		t.Errorf("the Claude Code server file should still be placed: %v", paths)
	}
	if !has(notes, "csaw mcp sync codex --from team --apply") {
		t.Errorf("with Codex in use the notes should say how the servers reach it: %v", notes)
	}

	claude, err := ToolsByName([]string{"claude"})
	if err != nil {
		t.Fatal(err)
	}
	paths, notes = placed(ExpandToolTargets(entries, claude))
	if has(paths, "mcp/codex.toml") || has(notes, "mcp sync") {
		t.Errorf("without Codex the file is neither mounted nor mentioned: %v %v", paths, notes)
	}
	if paths, _ = placed(ExpandToolTargets(entries, nil)); has(paths, "mcp/codex.toml") {
		t.Errorf("with no tools the file is still not one to mount: %v", paths)
	}

	// An earlier lock that lists the file is reproduced as written.
	paths, notes = placed(ExpandToolTargetsWith(entries, codex, ProjectionOptions{KeepCodexServerList: true}))
	if !has(paths, "mcp/codex.toml") || has(notes, "mcp sync") {
		t.Errorf("kept for an earlier lock, the file is mounted and not called unmounted: %v %v", paths, notes)
	}

	if KindOfProjectPath(".codex/config.toml") != KindMCP {
		t.Errorf("what csaw merges into .codex/config.toml is MCP, got %q", KindOfProjectPath(".codex/config.toml"))
	}
}
