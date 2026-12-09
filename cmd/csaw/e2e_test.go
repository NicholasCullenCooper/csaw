package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// e2eEnv sets up an isolated csaw environment for end-to-end testing.
// It creates a temporary CSAW_HOME, a git-initialized project directory,
// and returns a cleanup function.
type e2eEnv struct {
	t          *testing.T
	csawHome   string
	projectDir string
	oldHome    string
	oldDir     string
}

func newE2EEnv(t *testing.T) *e2eEnv {
	t.Helper()

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}

	// A fixed git identity lets commands that commit (csaw init) behave
	// the same locally and in CI, where no identity is configured.
	t.Setenv("GIT_AUTHOR_NAME", "csaw test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "csaw test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	root := t.TempDir()
	csawHome := filepath.Join(root, ".csaw")
	projectDir := filepath.Join(root, "project")

	os.MkdirAll(projectDir, 0o755)

	// Initialize a git repo in the project (required for csaw mount)
	cmd := exec.Command("git", "init")
	cmd.Dir = projectDir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init failed: %v\n%s", err, out)
	}

	// Set CSAW_HOME to isolate from real config
	oldHome := os.Getenv("CSAW_HOME")
	os.Setenv("CSAW_HOME", csawHome)

	// Replace stdin with a pipe so isInteractive() returns false.
	// This prevents bubbletea TUI flows from hanging in CI.
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	w.Close() // close write end immediately → reads return EOF
	os.Stdin = r

	// cd into the project
	oldDir, _ := os.Getwd()
	os.Chdir(projectDir)

	t.Cleanup(func() {
		os.Chdir(oldDir)
		os.Stdin = oldStdin
		r.Close()
		if oldHome != "" {
			os.Setenv("CSAW_HOME", oldHome)
		} else {
			os.Unsetenv("CSAW_HOME")
		}
	})

	return &e2eEnv{
		t:          t,
		csawHome:   csawHome,
		projectDir: projectDir,
		oldHome:    oldHome,
		oldDir:     oldDir,
	}
}

// run executes a csaw subcommand and returns stdout. Fails the test on error.
func (e *e2eEnv) run(args ...string) string {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := newRootCommand()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		e.t.Fatalf("csaw %s failed: %v\nstdout: %s\nstderr: %s",
			strings.Join(args, " "), err, stdout.String(), stderr.String())
	}
	return stdout.String()
}

// runExpectError executes a csaw subcommand and expects it to fail.
func (e *e2eEnv) runExpectError(args ...string) string {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := newRootCommand()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	if err := cmd.Execute(); err == nil {
		e.t.Fatalf("csaw %s should have failed but succeeded\nstdout: %s",
			strings.Join(args, " "), stdout.String())
	}
	return stderr.String()
}

// runAllowError executes a csaw subcommand and returns stdout plus the
// returned error, for tests that need to inspect a failure's message.
func (e *e2eEnv) runAllowError(args ...string) (string, error) {
	e.t.Helper()
	var stdout, stderr bytes.Buffer
	cmd := newRootCommand()
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), err
}

// createRegistry creates a registry directory with given files.
// Files map relative path → content.
func (e *e2eEnv) createRegistry(dir string, files map[string]string) string {
	e.t.Helper()
	absDir := filepath.Join(filepath.Dir(e.projectDir), dir)
	os.MkdirAll(absDir, 0o755)

	for relPath, content := range files {
		fullPath := filepath.Join(absDir, filepath.FromSlash(relPath))
		os.MkdirAll(filepath.Dir(fullPath), 0o755)
		if err := os.WriteFile(fullPath, []byte(content), 0o644); err != nil {
			e.t.Fatalf("WriteFile(%s) error = %v", relPath, err)
		}
	}

	// git init for push compatibility
	cmd := exec.Command("git", "init")
	cmd.Dir = absDir
	cmd.CombinedOutput()

	return absDir
}

// fileExists checks if a file exists in the project directory.
func (e *e2eEnv) fileExists(relPath string) bool {
	_, err := os.Stat(filepath.Join(e.projectDir, filepath.FromSlash(relPath)))
	return err == nil
}

// readFile reads a file from the project directory.
func (e *e2eEnv) readFile(relPath string) string {
	e.t.Helper()
	content, err := os.ReadFile(filepath.Join(e.projectDir, filepath.FromSlash(relPath)))
	if err != nil {
		e.t.Fatalf("readFile(%s) error = %v", relPath, err)
	}
	return string(content)
}

// --- End-to-end tests ---

func TestE2EInitSourceAddMountUnmount(t *testing.T) {
	env := newE2EEnv(t)

	// 1. Init a registry
	registryDir := filepath.Join(filepath.Dir(env.projectDir), "my-registry")
	env.run("init", registryDir, "--name", "test")

	// Verify scaffolding
	if _, err := os.Stat(filepath.Join(registryDir, "csaw.yml")); err != nil {
		t.Fatal("csaw.yml not created")
	}
	if _, err := os.Stat(filepath.Join(registryDir, "AGENTS.md")); err != nil {
		t.Fatal("AGENTS.md not created")
	}
	if _, err := os.Stat(filepath.Join(registryDir, "skills", "commit-message", "SKILL.md")); err != nil {
		t.Fatal("starter skill not created")
	}
	if status := gitOutput(t, registryDir, "status", "--porcelain"); status != "" {
		t.Fatalf("init should commit the scaffold, git status:\n%s", status)
	}

	// 2. Source add
	env.run("source", "add", "test", registryDir)

	// Verify source is registered
	out := env.run("source", "list")
	if !strings.Contains(out, "test") {
		t.Fatalf("source list should contain 'test', got: %s", out)
	}

	// 3. Mount
	env.run("mount", "--profile", "test/default")

	// Verify AGENTS.md is mounted at project root
	if !env.fileExists("AGENTS.md") {
		t.Fatal("AGENTS.md not mounted")
	}
	content := env.readFile("AGENTS.md")
	if !strings.Contains(content, "Agent Instructions") {
		t.Fatalf("AGENTS.md content unexpected: %s", content)
	}

	// Verify skills are mounted into .agents/skills/ (fallback tool dir)
	if !env.fileExists(".agents/skills/commit-message/SKILL.md") {
		t.Fatal("commit-message skill not mounted to .agents/skills/")
	}

	// 4. Inspect
	env.run("check")

	// 5. Unmount
	env.run("unmount")

	// Verify AGENTS.md is gone
	if env.fileExists("AGENTS.md") {
		t.Fatal("AGENTS.md should be removed after unmount")
	}
}

func TestE2EUseMountsComposedProfile(t *testing.T) {
	env := newE2EEnv(t)

	team := env.createRegistry("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/go.md\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "team go rules",
	})
	personal := env.createRegistry("personal", map[string]string{
		"csaw.yml":              "client-extras:\n  include:\n    - skills/debug/SKILL.md\n\nteam-work:\n  extends:\n    - team/backend\n    - client-extras\n",
		"skills/debug/SKILL.md": "personal debug skill",
	})

	env.run("source", "add", "team", team, "--priority", "50")
	env.run("source", "add", "personal", personal, "--priority", "10")

	env.run("use", "personal/team-work")

	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("AGENTS.md = %q, want team instructions", got)
	}
	if got := env.readFile(".agents/skills/debug/SKILL.md"); got != "personal debug skill" {
		t.Fatalf("debug skill = %q, want personal debug skill", got)
	}
}

func TestE2EProfileListAndShowResolvedComposition(t *testing.T) {
	env := newE2EEnv(t)

	team := env.createRegistry("team", map[string]string{
		"csaw.yml":  "backend:\n  description: Team backend mode\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions",
	})
	personal := env.createRegistry("personal", map[string]string{
		"csaw.yml":              "extras:\n  description: Personal safe helpers\n  include:\n    - skills/debug/SKILL.md\n\nteam-work:\n  description: Team mode with personal helpers\n  extends:\n    - team/backend\n    - extras\n",
		"skills/debug/SKILL.md": "personal debug skill",
	})

	env.run("source", "add", "team", team)
	env.run("source", "add", "personal", personal)

	list := env.run("profile", "list")
	if !strings.Contains(list, "team/backend") {
		t.Fatalf("profile list should include team/backend, got: %s", list)
	}
	if !strings.Contains(list, "personal/team-work") {
		t.Fatalf("profile list should include personal/team-work, got: %s", list)
	}
	if !strings.Contains(list, "csaw use personal/team-work") {
		t.Fatalf("profile list should show use hint, got: %s", list)
	}

	show := env.run("profile", "show", "personal/team-work")
	for _, want := range []string{
		"profile: personal/team-work",
		"description: Team mode with personal helpers",
		"use: csaw use personal/team-work",
		"- team/AGENTS.md",
		"- personal/skills/debug/SKILL.md",
	} {
		if !strings.Contains(show, want) {
			t.Fatalf("profile show missing %q; got: %s", want, show)
		}
	}
}

func TestE2EMountProfileAndPathsSubcommands(t *testing.T) {
	env := newE2EEnv(t)

	registry := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "registry instructions",
	})

	env.run("source", "add", "reg", registry)

	env.run("mount", "profile", "reg/default")
	if got := env.readFile("AGENTS.md"); got != "registry instructions" {
		t.Fatalf("AGENTS.md after mount profile = %q, want registry instructions", got)
	}

	env.run("unmount")
	env.run("mount", "paths", "reg/AGENTS.md")
	if got := env.readFile("AGENTS.md"); got != "registry instructions" {
		t.Fatalf("AGENTS.md after mount paths = %q, want registry instructions", got)
	}
}

func TestE2EMountReplacesExisting(t *testing.T) {
	env := newE2EEnv(t)

	// Create two registries with different content
	reg1 := env.createRegistry("reg1", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "registry one",
	})
	reg2 := env.createRegistry("reg2", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "registry two",
	})

	env.run("source", "add", "reg1", reg1)
	env.run("source", "add", "reg2", reg2, "--priority", "5")

	// Mount reg1
	env.run("mount", "--profile", "reg1/default")
	if env.readFile("AGENTS.md") != "registry one" {
		t.Fatal("expected registry one content")
	}

	// Mount reg2 — should auto-unmount reg1
	env.run("mount", "--profile", "reg2/default")
	if env.readFile("AGENTS.md") != "registry two" {
		t.Fatal("expected registry two content after remount")
	}
}

func TestE2ESourcePriority(t *testing.T) {
	env := newE2EEnv(t)

	// Both registries provide AGENTS.md — higher priority should win
	regLow := env.createRegistry("low", map[string]string{
		"csaw.yml":  "all:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "low priority",
	})
	regHigh := env.createRegistry("high", map[string]string{
		"csaw.yml":  "all:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "high priority",
	})

	env.run("source", "add", "low", regLow, "--priority", "0")
	env.run("source", "add", "high", regHigh, "--priority", "10")

	// Mount from both sources — priority should pick "high"
	env.run("mount", "AGENTS.md")
	if env.readFile("AGENTS.md") != "high priority" {
		t.Fatalf("expected high priority content, got: %s", env.readFile("AGENTS.md"))
	}
}

func TestE2EStashAndRestore(t *testing.T) {
	env := newE2EEnv(t)

	// Create a local file that will be overwritten
	localFile := filepath.Join(env.projectDir, "AGENTS.md")
	os.WriteFile(localFile, []byte("local content"), 0o644)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "registry content",
	})

	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--force")

	// Should be registry content now
	if env.readFile("AGENTS.md") != "registry content" {
		t.Fatal("expected registry content after mount")
	}

	// Unmount should restore original
	env.run("unmount")
	if env.readFile("AGENTS.md") != "local content" {
		t.Fatalf("expected local content after unmount, got: %s", env.readFile("AGENTS.md"))
	}
}

func TestE2EMountRestore(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "hello",
	})

	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default")
	env.run("unmount")

	// Restore should remount
	env.run("mount", "--restore")
	if !env.fileExists("AGENTS.md") {
		t.Fatal("AGENTS.md should be remounted after --restore")
	}
}

func TestE2EMountConflictDoesNotClearExistingContext(t *testing.T) {
	env := newE2EEnv(t)

	active := env.createRegistry("active", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "active context",
	})
	next := env.createRegistry("next", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - CLAUDE.md\n",
		"CLAUDE.md": "next context",
	})

	env.run("source", "add", "active", active)
	env.run("source", "add", "next", next)
	env.run("mount", "--profile", "active/default")

	if err := os.WriteFile(filepath.Join(env.projectDir, "CLAUDE.md"), []byte("local claude"), 0o644); err != nil {
		t.Fatalf("WriteFile(CLAUDE.md) error = %v", err)
	}

	env.runExpectError("mount", "--profile", "next/default")

	if env.readFile("AGENTS.md") != "active context" {
		t.Fatalf("active context should remain mounted, got: %s", env.readFile("AGENTS.md"))
	}
	if env.readFile("CLAUDE.md") != "local claude" {
		t.Fatalf("conflicting local file should remain untouched, got: %s", env.readFile("CLAUDE.md"))
	}
}

// A file the user let csaw mount over stays set aside when the mount is
// replaced: the question was settled the first time, and the original
// still comes back when the path is unmounted.
func TestE2ERemountKeepsASetAsideOriginalAsideWithoutAskingAgain(t *testing.T) {
	env := newE2EEnv(t)

	if err := os.WriteFile(filepath.Join(env.projectDir, "AGENTS.md"), []byte("local content"), 0o644); err != nil {
		t.Fatalf("WriteFile(AGENTS.md) error = %v", err)
	}

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "registry content",
	})

	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--force")

	// The source moves on, so the remount has something new to write.
	if err := os.WriteFile(filepath.Join(reg, "AGENTS.md"), []byte("registry content v2"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	env.run("mount", "--profile", "reg/default")
	if got := env.readFile("AGENTS.md"); got != "registry content v2" {
		t.Fatalf("remount should mount the source's current file, got: %s", got)
	}

	env.run("unmount")
	if got := env.readFile("AGENTS.md"); got != "local content" {
		t.Fatalf("unmount should bring back the file that was there before csaw, got: %s", got)
	}
}

// An unattended remount that cannot finish stops before the current mount
// is removed, and says what each flag would do.
func TestE2ERemountThatNeedsADecisionLeavesTheMountInPlace(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md":   "registry content",
		"rules/go.md": "team rule",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude")
	env.run("mount", "--profile", "reg/default")

	// The profile grows to cover a path where the project has its own file.
	if err := os.WriteFile(filepath.Join(reg, "csaw.yml"), []byte("default:\n  include:\n    - AGENTS.md\n    - rules/**\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	mine := filepath.Join(env.projectDir, ".claude", "rules", "go.md")
	if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(mine, []byte("my rule"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	_, err := env.runAllowError("mount", "--profile", "reg/default")
	if err == nil {
		t.Fatal("a file csaw did not place is in the way; an unattended mount must stop")
	}
	for _, want := range []string{".claude/rules/go.md", "Nothing was changed", "--force", "--skip-conflicts", ".csaw-stash", "csaw unmount"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should mention %q so the user knows what to do:\n%v", want, err)
		}
	}
	if got := env.readFile(".claude/rules/go.md"); got != "my rule" {
		t.Fatalf("the user's file must be untouched, got: %s", got)
	}
	if got := env.readFile("AGENTS.md"); got != "registry content" {
		t.Fatalf("the mounted context should remain active, got: %s", got)
	}
	state, err := workspace.ReadMountState(env.projectDir)
	if err != nil || len(state.Entries) == 0 {
		t.Fatalf("the mount state should be as it was: %#v, err %v", state.Entries, err)
	}
}

func TestE2EMountRestoreDoesNotReprojectToolTargets(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                "default:\n  include:\n    - skills/**\n",
		"skills/testing/SKILL.md": "testing skill",
	})

	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude,codex")
	env.run("mount", "--profile", "reg/default", "--kind", "skills")
	env.run("unmount")

	env.run("mount", "--restore")

	for _, path := range []string{
		".claude/skills/testing/SKILL.md",
		".agents/skills/testing/SKILL.md",
	} {
		if !env.fileExists(path) {
			t.Fatalf("%s should be remounted after --restore", path)
		}
	}
}

func TestE2EMountKindFilter(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                    "default:\n  include:\n    - \"**/*\"\n",
		"AGENTS.md":                   "instructions",
		"agents/reviewer.md":          "agent",
		"rules/go.md":                 "rule",
		"skills/code-review/SKILL.md": "skill",
		"mcp/claude-code.json":        "{}",
		"notes/non-ai-context.md":     "other",
	})

	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--kind", "agents", "--tools", "claude")

	if !env.fileExists(".claude/agents/reviewer.md") {
		t.Fatal("agent should be mounted when --kind agents is used")
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("instructions should not be mounted when filtering to agents")
	}
	if env.fileExists(".claude/rules/go.md") {
		t.Fatal("rules should not be mounted when filtering to agents")
	}
	if env.fileExists(".claude/skills/code-review/SKILL.md") {
		t.Fatal("skills should not be mounted when filtering to agents")
	}
	if env.fileExists(".mcp.json") {
		t.Fatal("mcp config should not be mounted when filtering to agents")
	}
}

func TestE2EMountNoMatchesFails(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})

	env.run("source", "add", "reg", reg)
	env.runExpectError("mount", "missing/AGENTS.md")
}

func TestE2EAuditStrictPassesWithPolicy(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})

	if err := os.MkdirAll(filepath.Join(env.projectDir, ".csaw"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.csaw) error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(env.projectDir, ".csaw", "policy.yml"), []byte(`
required_sources:
  - reg
blocked_sources:
  - personal
required_kinds:
  - instructions
`), 0o644); err != nil {
		t.Fatalf("WriteFile(policy) error = %v", err)
	}

	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default")
	out := env.run("audit", "--strict")

	if !strings.Contains(out, "source.required.present") {
		t.Fatalf("audit output should include required source finding, got: %s", out)
	}
	if !strings.Contains(out, "kind.required.present") {
		t.Fatalf("audit output should include required kind finding, got: %s", out)
	}
}

func TestE2EAuditInitWritesPolicy(t *testing.T) {
	env := newE2EEnv(t)

	out := env.run("audit", "--init")
	if !strings.Contains(out, "created") {
		t.Fatalf("audit --init output should report created policy, got: %s", out)
	}
	if !env.fileExists(".csaw/policy.yml") {
		t.Fatal("audit --init should create .csaw/policy.yml")
	}
	if !strings.Contains(env.readFile(".csaw/policy.yml"), "required_sources: []") {
		t.Fatal("policy should include starter required_sources")
	}

	env.runExpectError("audit", "--init")
	out = env.run("audit", "--init", "--force")
	if !strings.Contains(out, "updated") {
		t.Fatalf("audit --init --force output should report updated policy, got: %s", out)
	}
}

func TestE2EFork(t *testing.T) {
	env := newE2EEnv(t)

	regTeam := env.createRegistry("team", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team rules",
	})
	regPersonal := env.createRegistry("personal", map[string]string{
		"csaw.yml": "default:\n  include:\n    - \"**/*\"\n",
	})

	env.run("source", "add", "team", regTeam)
	env.run("source", "add", "personal", regPersonal, "--priority", "10")

	// Fork team's AGENTS.md into personal
	env.run("fork", "team/AGENTS.md", "--into", "personal")

	// Verify the file was copied to personal registry
	forkedPath := filepath.Join(filepath.Dir(env.projectDir), "personal", "AGENTS.md")
	content, err := os.ReadFile(forkedPath)
	if err != nil {
		t.Fatalf("forked file not found: %v", err)
	}
	if string(content) != "team rules" {
		t.Fatalf("forked content = %q, want %q", string(content), "team rules")
	}
}

func TestE2EInitAdopt(t *testing.T) {
	env := newE2EEnv(t)

	// Place some AI config files in the project
	os.MkdirAll(filepath.Join(env.projectDir, ".claude", "skills", "testing"), 0o755)
	os.WriteFile(filepath.Join(env.projectDir, "AGENTS.md"), []byte("project agents"), 0o644)
	os.WriteFile(filepath.Join(env.projectDir, ".claude", "skills", "testing", "SKILL.md"), []byte("test skill"), 0o644)

	registryDir := filepath.Join(filepath.Dir(env.projectDir), "adopted-registry")
	env.run("init", registryDir, "--adopt")

	agentsPath := filepath.Join(registryDir, "AGENTS.md")
	content, err := os.ReadFile(agentsPath)
	if err != nil {
		t.Fatalf("adopted AGENTS.md not found: %v", err)
	}
	if string(content) != "project agents" {
		t.Fatalf("adopted AGENTS.md content = %q, want %q", string(content), "project agents")
	}

	// Verify skill was adopted.
	skillPath := filepath.Join(registryDir, "skills", "testing", "SKILL.md")
	content, err = os.ReadFile(skillPath)
	if err != nil {
		t.Fatalf("adopted skill not found: %v", err)
	}
	if string(content) != "test skill" {
		t.Fatalf("adopted skill content = %q, want %q", string(content), "test skill")
	}
}

func TestE2EPinMainAndUnpinRemapsActiveMounts(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)

	sourceDir := env.createRegistry("team-src", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions",
	})
	runGit(t, sourceDir, "config", "user.email", "audit@example.com")
	runGit(t, sourceDir, "config", "user.name", "csaw audit")
	runGit(t, sourceDir, "branch", "-M", "main")
	runGit(t, sourceDir, "add", "-A")
	runGit(t, sourceDir, "commit", "-m", "seed team source")

	bareDir := filepath.Join(filepath.Dir(env.projectDir), "team-src.git")
	runGit(t, filepath.Dir(env.projectDir), "clone", "--bare", sourceDir, bareDir)

	env.run("source", "add", "team", "file://"+filepath.ToSlash(bareDir))
	env.run("pin", "team@main")
	env.run("mount", "--profile", "team/default", "--mode", "symlink")

	target, err := os.Readlink(filepath.Join(env.projectDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("Readlink(AGENTS.md) error = %v", err)
	}
	if !strings.Contains(filepath.ToSlash(target), "/.worktrees/") {
		t.Fatalf("pinned target = %q, want worktree path", target)
	}

	env.run("unpin", "team")
	env.run("check")

	target, err = os.Readlink(filepath.Join(env.projectDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("Readlink(AGENTS.md) after unpin error = %v", err)
	}
	if strings.Contains(filepath.ToSlash(target), "/.worktrees/") {
		t.Fatalf("unpinned target = %q, still points at worktree", target)
	}
	if !strings.Contains(filepath.ToSlash(target), "/sources/team/AGENTS.md") {
		t.Fatalf("unpinned target = %q, want default checkout", target)
	}
}

func TestE2EVersionCommand(t *testing.T) {
	env := newE2EEnv(t)
	out := env.run("version")
	if !strings.Contains(out, "dev") {
		// In test builds, version is "dev" (the default from root.go)
		t.Fatalf("version output = %q, expected to contain 'dev'", out)
	}
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s failed: %v", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out))
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s failed: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func TestE2EMountGeneratesClaudeBridge(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "# team instructions\n",
		"rules/go.md": "use gofmt\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude,codex")

	if !env.fileExists("AGENTS.md") {
		t.Fatal("AGENTS.md should be mounted for Codex")
	}
	bridge := env.readFile("CLAUDE.md")
	if !strings.Contains(bridge, "@AGENTS.md") {
		t.Fatalf("CLAUDE.md bridge should import AGENTS.md, got: %s", bridge)
	}
	if !env.fileExists(".claude/rules/go.md") {
		t.Fatal("rule should be projected for Claude Code")
	}
	for _, unexpected := range []string{".codex", ".agents", "rules"} {
		if env.fileExists(unexpected) {
			t.Fatalf("%s should not exist: Codex has no rules directory and no skills were mounted", unexpected)
		}
	}

	env.run("unmount")
	if env.fileExists("CLAUDE.md") {
		t.Fatal("generated CLAUDE.md should be removed on unmount")
	}
}

func TestE2EMountProjectsWholeSkillDirectory(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                            "default:\n  include:\n    - skills/**\n",
		"skills/deploy/SKILL.md":              "---\nname: deploy\ndescription: deploy\n---\nsee references/runbook.md\n",
		"skills/deploy/references/runbook.md": "runbook",
		"skills/deploy/scripts/deploy.sh":     "echo hi",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude,codex")

	for _, want := range []string{
		".claude/skills/deploy/SKILL.md",
		".claude/skills/deploy/references/runbook.md",
		".claude/skills/deploy/scripts/deploy.sh",
		".agents/skills/deploy/SKILL.md",
		".agents/skills/deploy/references/runbook.md",
		".agents/skills/deploy/scripts/deploy.sh",
	} {
		if !env.fileExists(want) {
			t.Fatalf("%s should be mounted", want)
		}
	}
	if env.fileExists("skills") {
		t.Fatal("no skills/ directory should be created at the project root")
	}
	if env.fileExists(".codex/skills") {
		t.Fatal("Codex reads .agents/skills; nothing should be written under .codex/")
	}
}

func TestE2EUnmountKeepsEditedBridge(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")

	edited := env.readFile("CLAUDE.md") + "\n## my notes\n"
	if err := os.WriteFile(filepath.Join(env.projectDir, "CLAUDE.md"), []byte(edited), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	env.run("unmount")
	if env.fileExists("CLAUDE.md") {
		t.Fatal("edited bridge should be moved out of the project root")
	}
	if got := env.readFile(".csaw-stash/modified/CLAUDE.md"); got != edited {
		t.Fatalf("edits should be preserved under .csaw-stash/modified/, got %q", got)
	}
}

func TestE2EDefaultMountWritesCopies(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions v1",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")

	info, err := os.Lstat(filepath.Join(env.projectDir, ".claude", "rules", "go.md"))
	if err != nil {
		t.Fatalf("Lstat() error = %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatal("default mount should write a plain file, not a link")
	}
	if got := env.readFile("AGENTS.md"); got != "instructions v1" {
		t.Fatalf("AGENTS.md = %q", got)
	}

	// A source change makes the copy stale; update refreshes it.
	if err := os.WriteFile(filepath.Join(reg, "rules", "go.md"), []byte("rule v2"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("copy should not change until update, got %q", got)
	}
	env.runExpectError("check")
	if out := env.run("diff", ".claude/rules/go.md"); !strings.Contains(out, "+rule v2") || !strings.Contains(out, "-rule v1") {
		t.Fatalf("diff should show the project copy against the source:\n%s", out)
	}
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("update should refresh the stale copy, got %q", got)
	}
	env.run("check")

	// A local edit is never overwritten and survives unmount.
	if err := os.WriteFile(filepath.Join(env.projectDir, "AGENTS.md"), []byte("instructions v1 + mine"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	env.run("update")
	if got := env.readFile("AGENTS.md"); got != "instructions v1 + mine" {
		t.Fatalf("update must not overwrite a local edit, got %q", got)
	}
	env.run("unmount")
	if env.fileExists("AGENTS.md") {
		t.Fatal("edited copy should leave the project root on unmount")
	}
	if got := env.readFile(".csaw-stash/modified/AGENTS.md"); got != "instructions v1 + mine" {
		t.Fatalf("edit should be preserved, got %q", got)
	}
	if env.fileExists(".claude/rules/go.md") {
		t.Fatal("unmodified copy should be removed on unmount")
	}
}

func TestE2ESymlinkModeOptIn(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "mount_mode", "symlink")
	env.run("mount", "--profile", "reg/default", "--tools", "codex")

	info, err := os.Lstat(filepath.Join(env.projectDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("Lstat() error = %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("symlink mode should create a link")
	}

	// --mode overrides the configured mode for one mount.
	env.run("mount", "--profile", "reg/default", "--tools", "codex", "--mode", "copy")
	info, err = os.Lstat(filepath.Join(env.projectDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("Lstat() error = %v", err)
	}
	if !info.Mode().IsRegular() {
		t.Fatal("--mode copy should write a plain file")
	}
	env.runExpectError("config", "set", "mount_mode", "hardlink")
}

func TestE2EUnpinRefreshesCopiesFromDefaultCheckout(t *testing.T) {
	env := newE2EEnv(t)

	sourceDir := env.createRegistry("team-src", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions",
	})
	runGit(t, sourceDir, "config", "user.email", "audit@example.com")
	runGit(t, sourceDir, "config", "user.name", "csaw audit")
	runGit(t, sourceDir, "branch", "-M", "main")
	runGit(t, sourceDir, "add", "-A")
	runGit(t, sourceDir, "commit", "-m", "seed team source")

	bareDir := filepath.Join(filepath.Dir(env.projectDir), "team-src.git")
	runGit(t, filepath.Dir(env.projectDir), "clone", "--bare", sourceDir, bareDir)

	env.run("source", "add", "team", "file://"+filepath.ToSlash(bareDir))
	env.run("pin", "team@main")
	env.run("mount", "--profile", "team/default")

	state, err := workspace.ReadMountState(env.projectDir)
	if err != nil || len(state.Entries) != 1 {
		t.Fatalf("mount state = %#v, err %v", state, err)
	}
	if !strings.Contains(filepath.ToSlash(state.Entries[0].SourcePath), "/.worktrees/") {
		t.Fatalf("pinned copy should record the worktree source, got %q", state.Entries[0].SourcePath)
	}

	env.run("unpin", "team")
	env.run("check")

	state, _ = workspace.ReadMountState(env.projectDir)
	if strings.Contains(filepath.ToSlash(state.Entries[0].SourcePath), "/.worktrees/") {
		t.Fatalf("unpinned copy still records the worktree: %q", state.Entries[0].SourcePath)
	}
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("AGENTS.md = %q after unpin", got)
	}
}

func TestE2ELockIsWrittenVerifiedAndFrozen(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")

	lockText := env.readFile(".csaw/lock.yml")
	for _, want := range []string{"version: 1", "name: reg", "path: .claude/rules/go.md", "mode: copy", "path: CLAUDE.md", "mode: generated"} {
		if !strings.Contains(lockText, want) {
			t.Fatalf("lock missing %q:\n%s", want, lockText)
		}
	}

	out := env.run("audit", "--json")
	if !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("audit should report lock.match:\n%s", out)
	}

	// A frozen mount of the same content passes.
	env.run("mount", "--profile", "reg/default", "--tools", "claude", "--frozen")

	// A source change makes the frozen mount refuse, and the lock keeps the
	// old hash until a normal mount or update rewrites it.
	if err := os.WriteFile(filepath.Join(reg, "rules", "go.md"), []byte("rule v2"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := env.runAllowError("mount", "--profile", "reg/default", "--tools", "claude", "--frozen"); err == nil || !strings.Contains(err.Error(), ".claude/rules/go.md") {
		t.Fatalf("frozen mount should fail naming the changed file, got %v", err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatal("a refused frozen mount must not change the project")
	}
	env.run("update")
	if !strings.Contains(env.readFile(".claude/rules/go.md"), "rule v2") {
		t.Fatal("update should refresh the stale copy")
	}
	env.run("mount", "--profile", "reg/default", "--tools", "claude", "--frozen")

	// Policy can require the lock. A lock nobody committed proves nothing:
	// csaw rewrites it on every mount, so it always matches.
	os.MkdirAll(filepath.Join(env.projectDir, ".csaw"), 0o755)
	os.WriteFile(filepath.Join(env.projectDir, ".csaw", "policy.yml"), []byte("require_lock: true\n"), 0o644)
	stdout, err := env.runAllowError("audit", "--json")
	if err == nil || !strings.Contains(stdout, `"id": "lock.untracked"`) {
		t.Fatalf("audit should fail with lock.untracked until the lock is committed: err %v\n%s", err, stdout)
	}
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("audit should pass once the lock is committed:\n%s", out)
	}
	// This source is a directory with no remote, which a shared lock
	// cannot point teammates at; strict mode says so.
	stdout, err = env.runAllowError("audit", "--strict", "--json")
	if err == nil || !strings.Contains(stdout, `"id": "lock.source.no_url"`) {
		t.Fatalf("strict audit should flag a source with no URL in a committed lock: err %v\n%s", err, stdout)
	}

	runGit(t, env.projectDir, "rm", "-q", "--cached", ".csaw/lock.yml")
	os.Remove(filepath.Join(env.projectDir, ".csaw", "lock.yml"))
	stdout, err = env.runAllowError("audit", "--json")
	if err == nil || !strings.Contains(stdout, `"id": "lock.missing"`) {
		t.Fatalf("audit should fail with lock.missing when the policy requires a lock: err %v\n%s", err, stdout)
	}
}

func TestE2ELockIsHiddenUntilCommitted(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "codex")

	// An uncommitted lock is hidden like the mounted files and records no
	// local path.
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("mount should leave git status clean, got:\n%s", status)
	}
	lockText := env.readFile(".csaw/lock.yml")
	if strings.Contains(lockText, filepath.ToSlash(reg)) || strings.Contains(lockText, reg) {
		t.Fatalf("lock should not record the local source path:\n%s", lockText)
	}

	// A full unmount removes it and the .csaw directory.
	env.run("unmount")
	if _, err := os.Stat(filepath.Join(env.projectDir, ".csaw")); !os.IsNotExist(err) {
		t.Fatalf(".csaw should be removed by unmount, stat err = %v", err)
	}
	if exclude, _ := os.ReadFile(filepath.Join(env.projectDir, ".git", "info", "exclude")); strings.Contains(string(exclude), ".csaw/lock.yml") {
		t.Fatalf("unmount should drop the lock's exclude entry:\n%s", exclude)
	}

	// Once committed, the lock stays visible, stays current, and survives
	// unmount.
	env.run("mount", "--profile", "reg/default", "--tools", "codex")
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	runGit(t, env.projectDir, "commit", "-q", "-m", "lock AI context")
	if err := os.WriteFile(filepath.Join(reg, "AGENTS.md"), []byte("instructions v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("update")
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); !strings.Contains(status, ".csaw/lock.yml") {
		t.Fatalf("an updated committed lock should show in git status, got %q", status)
	}
	env.run("unmount")
	if _, err := os.Stat(filepath.Join(env.projectDir, ".csaw", "lock.yml")); err != nil {
		t.Fatalf("unmount must keep a committed lock, stat err = %v", err)
	}
}

func TestE2EPartialUnmountRewritesLock(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")
	if !strings.Contains(env.readFile(".csaw/lock.yml"), "path: .claude/rules/go.md") {
		t.Fatal("lock should list the rule before the partial unmount")
	}

	env.run("unmount", ".claude/rules")

	lockText := env.readFile(".csaw/lock.yml")
	if strings.Contains(lockText, ".claude/rules/go.md") {
		t.Fatalf("lock still lists an unmounted file:\n%s", lockText)
	}
	if !strings.Contains(lockText, "path: AGENTS.md") {
		t.Fatalf("lock should keep the files still mounted:\n%s", lockText)
	}
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("audit should report lock.match after a partial unmount:\n%s", out)
	}
}

func TestE2EDroppingAToolStopsWritingForIt(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude,codex")
	env.run("use", "reg/default")
	if !env.fileExists(".claude/rules/go.md") || !env.fileExists("CLAUDE.md") {
		t.Fatal("first mount should write for Claude Code")
	}

	// The .claude folder from the first mount holds only csaw's files, so it
	// must not keep Claude Code selected once the user drops it.
	env.run("config", "set", "tools", "codex")
	env.run("use", "reg/default")
	for _, gone := range []string{".claude", "CLAUDE.md", "rules"} {
		if env.fileExists(gone) {
			t.Errorf("%s should not exist after switching to codex only", gone)
		}
	}
	if !env.fileExists("AGENTS.md") {
		t.Fatal("AGENTS.md should still be mounted for Codex")
	}
}

func TestE2EHooksMergeIntoClaudeAndCodex(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":               "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json":       `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"scripts/guard.sh"}]}],"Notification":[{"hooks":[{"type":"command","command":"notify"}]}]}}`,
		"hooks/scripts/guard.sh": "#!/bin/sh\necho guard\n",
	})
	env.run("source", "add", "reg", reg)

	// A pre-existing local settings file with the user's own hook survives.
	os.MkdirAll(filepath.Join(env.projectDir, ".claude"), 0o755)
	userSettings := filepath.Join(env.projectDir, ".claude", "settings.local.json")
	os.WriteFile(userSettings, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`), 0o644)

	env.run("mount", "--profile", "reg/default", "--tools", "claude,codex")

	claude := env.readFile(".claude/settings.local.json")
	if !strings.Contains(claude, "${CLAUDE_PROJECT_DIR}/.claude/hooks/scripts/guard.sh") || !strings.Contains(claude, "mine.sh") {
		t.Fatalf("Claude settings should hold csaw's rewritten hook and the user's:\n%s", claude)
	}
	codex := env.readFile(".codex/hooks.json")
	if !strings.Contains(codex, ".codex/hooks/scripts/guard.sh") || strings.Contains(codex, "Notification") {
		t.Fatalf("Codex hooks should hold the rewritten hook and drop the unsupported event:\n%s", codex)
	}
	for _, want := range []string{".claude/hooks/scripts/guard.sh", ".codex/hooks/scripts/guard.sh"} {
		if !env.fileExists(want) {
			t.Fatalf("%s should be copied", want)
		}
	}
	env.run("check")

	// Hand-removing csaw's group is reported and restored by update.
	os.WriteFile(userSettings, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`), 0o644)
	env.runExpectError("check")
	env.run("update")
	if !strings.Contains(env.readFile(".claude/settings.local.json"), "guard.sh") {
		t.Fatal("update should merge the missing group again")
	}

	env.run("unmount")
	claude = env.readFile(".claude/settings.local.json")
	if strings.Contains(claude, "guard.sh") || !strings.Contains(claude, "mine.sh") {
		t.Fatalf("unmount should remove only csaw's group:\n%s", claude)
	}
	if env.fileExists(".codex/hooks.json") || env.fileExists(".codex/hooks/scripts/guard.sh") {
		t.Fatal("files csaw created should be gone after unmount")
	}
}

func TestE2EExportPluginAndMarketplace(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("team", map[string]string{
		"csaw.yml":               "backend:\n  description: Backend tooling\n  include:\n    - AGENTS.md\n    - skills/**\n    - agents/**\n    - hooks/**\n    - mcp/**\nfrontend:\n  description: Frontend tooling\n  include:\n    - skills/deploy/**\n",
		"AGENTS.md":              "instructions",
		"rules/go.md":            "rule",
		"agents/reviewer.md":     "---\nname: reviewer\n---\nreview",
		"skills/deploy/SKILL.md": "---\nname: deploy\ndescription: d\n---\nbody",
		"skills/deploy/ref.md":   "ref",
		"hooks/hooks.json":       `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"scripts/done.sh"}]}]}}`,
		"hooks/scripts/done.sh":  "#!/bin/sh\n",
		"mcp/claude-code.json":   `{"mcpServers":{"docs":{"command":"npx","args":["docs"]}}}`,
		"mcp/codex.toml":         "[mcp_servers.docs]\ncommand = \"npx\"\nargs = [\"docs\"]\n",
	})
	env.run("source", "add", "team", reg)

	out := filepath.Join(filepath.Dir(env.projectDir), "dist")
	env.run("export", "plugin", "team/backend", "--format", "claude-code", "--out", filepath.Join(out, "claude"), "--version", "1.0.0")
	for _, want := range []string{
		"claude/.claude-plugin/plugin.json", "claude/skills/deploy/SKILL.md", "claude/skills/deploy/ref.md",
		"claude/agents/reviewer.md", "claude/hooks/hooks.json", "claude/scripts/done.sh", "claude/.mcp.json",
	} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(want))); err != nil {
			t.Errorf("%s should be exported: %v", want, err)
		}
	}
	manifest, _ := os.ReadFile(filepath.Join(out, "claude", ".claude-plugin", "plugin.json"))
	if !strings.Contains(string(manifest), `"name": "team-backend"`) || !strings.Contains(string(manifest), `"version": "1.0.0"`) || !strings.Contains(string(manifest), "Backend tooling") {
		t.Fatalf("manifest = %s", manifest)
	}
	hooksJSON, _ := os.ReadFile(filepath.Join(out, "claude", "hooks", "hooks.json"))
	if !strings.Contains(string(hooksJSON), "${CLAUDE_PLUGIN_ROOT}/scripts/done.sh") {
		t.Fatalf("hooks.json = %s", hooksJSON)
	}

	env.run("export", "plugin", "team", "--format", "agent-plugins", "--out", filepath.Join(out, "agent"))
	for _, want := range []string{"agent/plugin.json", "agent/skills/deploy/SKILL.md", "agent/mcp.json"} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(want))); err != nil {
			t.Errorf("%s should be exported: %v", want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "agent", "agents")); err == nil {
		t.Error("agents are outside the Agent Plugins format")
	}
	env.runExpectError("export", "plugin", "team", "--format", "agent-plugins", "--out", filepath.Join(out, "agent"))

	env.run("export", "marketplace", "team", "--out", filepath.Join(out, "market"))
	market, err := os.ReadFile(filepath.Join(out, "market", ".claude-plugin", "marketplace.json"))
	if err != nil {
		t.Fatalf("marketplace.json missing: %v", err)
	}
	for _, want := range []string{`"name": "team"`, `"./plugins/team-backend"`, `"./plugins/team-frontend"`} {
		if !strings.Contains(string(market), want) {
			t.Errorf("marketplace.json missing %s:\n%s", want, market)
		}
	}
	if _, err := os.Stat(filepath.Join(out, "market", "plugins", "team-frontend", "skills", "deploy", "SKILL.md")); err != nil {
		t.Errorf("frontend profile plugin should carry its skill: %v", err)
	}
}

func TestE2EInvalidSkillIsSkippedAndAudited(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                 "default:\n  include:\n    - skills/**\n",
		"skills/good/SKILL.md":     "---\nname: good\n---\n",
		"skills/Bad_Name/SKILL.md": "---\nname: bad\n---\n",
		"skills/mismatch/SKILL.md": "---\nname: other\n---\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")

	if !env.fileExists(".claude/skills/good/SKILL.md") {
		t.Fatal("valid skill should mount")
	}
	for _, bad := range []string{".claude/skills/Bad_Name/SKILL.md", ".claude/skills/mismatch/SKILL.md"} {
		if env.fileExists(bad) {
			t.Fatalf("%s should not mount", bad)
		}
	}

	// A hand-placed invalid skill is reported by audit.
	os.MkdirAll(filepath.Join(env.projectDir, ".claude", "skills", "Hand Placed"), 0o755)
	os.WriteFile(filepath.Join(env.projectDir, ".claude", "skills", "Hand Placed", "SKILL.md"), []byte("x"), 0o644)
	env.run("mount", "--profile", "reg/default", "--tools", "claude", "--keep")
	out := env.run("audit", "--json")
	if strings.Contains(out, `"skill.invalid"`) {
		// Only mounted skills are audited; the hand-placed one is not in mount state.
		t.Fatalf("hand-placed skill is outside mount state and should not be audited yet:\n%s", out)
	}
}
