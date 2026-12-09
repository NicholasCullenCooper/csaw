package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
)

// The path most people arrive by: a project that already commits its AI
// files. Adopting them into a source and mounting that source back must
// work without flags, must say that git still tracks the files, and must
// leave the project exactly as it was after unmount.
func TestE2EAdoptThenUseThenUnmountPutsATrackedProjectBack(t *testing.T) {
	env := newE2EEnv(t)

	agents := "# Project instructions\n"
	skill := "---\nname: review\ndescription: Review a change\n---\nReview it.\n"
	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), agents)
	writeFile(t, filepath.Join(env.projectDir, ".claude", "skills", "review", "SKILL.md"), skill)
	runGit(t, env.projectDir, "add", "-A")
	runGit(t, env.projectDir, "commit", "-q", "-m", "Project with its own AI files")

	sourceDir := filepath.Join(filepath.Dir(env.projectDir), "ai-context")
	env.run("init", sourceDir, "--adopt")
	env.run("source", "add", "ai-context", sourceDir)
	env.run("config", "set", "tools", "claude")

	// No --force: the files in the way hold exactly what is being mounted.
	out := env.run("use", "ai-context/default")
	for _, want := range []string{"git tracks 2 files", "AGENTS.md", ".claude/skills/review/SKILL.md", "git rm --cached"} {
		if !strings.Contains(out, want) {
			t.Errorf("the mount should say git still tracks what it mounted over; missing %q in:\n%s", want, out)
		}
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("mounting identical files should leave git with nothing to show, got:\n%s", status)
	}

	// The same command again is not a new question.
	env.run("use", "ai-context/default")

	// The source moves on and the project follows it.
	writeFile(t, filepath.Join(sourceDir, "AGENTS.md"), agents+"\n- A rule added in the source.\n")
	runGit(t, sourceDir, "commit", "-q", "-am", "Add a rule")
	env.run("update")
	if got := env.readFile("AGENTS.md"); !strings.Contains(got, "A rule added in the source") {
		t.Fatalf("update should refresh the mounted copy, got:\n%s", got)
	}
	// Replacing the mount keeps the originals aside without asking again.
	env.run("use", "ai-context/default")

	env.run("unmount")
	if got := env.readFile("AGENTS.md"); got != agents {
		t.Fatalf("unmount should put back the project's AGENTS.md, got:\n%s", got)
	}
	if got := env.readFile(".claude/skills/review/SKILL.md"); got != skill {
		t.Fatalf("unmount should put back the project's skill, got:\n%s", got)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("after unmount the project should be exactly as committed, got:\n%s", status)
	}
	if _, err := os.Lstat(filepath.Join(env.projectDir, ".csaw-stash")); !os.IsNotExist(err) {
		t.Fatalf("nothing of csaw's should be left behind (err %v)", err)
	}
}

// An untracked file that happens to match the source is the same case
// without git to fall back on: before the fix unmount deleted it.
func TestE2EAnUntrackedFileThatMatchedTheSourceSurvivesUnmount(t *testing.T) {
	env := newE2EEnv(t)

	rule := "Use tabs.\n"
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - rules/**\n",
		"rules/go.md": rule,
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude")

	// Copied in by hand some time ago, the way people share context
	// before they have a tool for it.
	writeFile(t, filepath.Join(env.projectDir, ".claude", "rules", "go.md"), rule)

	env.run("use", "reg/default")
	env.run("unmount")

	if got := env.readFile(".claude/rules/go.md"); got != rule {
		t.Fatalf("the user's own copy should still be there, got %q", got)
	}
}

func TestE2EStatusReportsMountedFilesGitTracks(t *testing.T) {
	env := newE2EEnv(t)

	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "# Project\n")
	runGit(t, env.projectDir, "add", "-A")
	runGit(t, env.projectDir, "commit", "-q", "-m", "init")

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "# Team\n",
		"rules/go.md": "rule\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude")
	env.run("use", "reg/default", "--force")

	var report inspect.Report
	if err := json.Unmarshal([]byte(env.run("status", "--json")), &report); err != nil {
		t.Fatalf("status --json is not JSON: %v", err)
	}
	tracked := map[string]bool{}
	for _, file := range report.Files {
		tracked[file.Path] = file.TrackedByGit
	}
	if !tracked["AGENTS.md"] {
		t.Errorf("AGENTS.md is committed in the project and should be reported as tracked: %#v", report.Files)
	}
	if tracked[".claude/rules/go.md"] || tracked["CLAUDE.md"] {
		t.Errorf("files git does not track must not be reported as tracked: %#v", report.Files)
	}

	human := env.run("status")
	if !strings.Contains(human, "git:") || !strings.Contains(human, "tracks 1 mounted path") || !strings.Contains(human, "AGENTS.md") {
		t.Errorf("status should say which mounted path git tracks:\n%s", human)
	}

	// A project with nothing tracked says nothing about git.
	env.run("unmount")
	runGit(t, env.projectDir, "rm", "-q", "AGENTS.md")
	runGit(t, env.projectDir, "commit", "-q", "-m", "Take AGENTS.md from the source")
	out := env.run("use", "reg/default")
	if strings.Contains(out, "git tracks") {
		t.Errorf("nothing mounted is tracked now, so there is nothing to say:\n%s", out)
	}
	if strings.Contains(env.run("status"), "git:") {
		t.Error("status should not have a git line when git tracks none of the mounted paths")
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("a project that handed its files to a source should have a clean git status while mounted, got:\n%s", status)
	}
}

func TestE2EStatusSaysWhatToDoNextWhenNothingIsSetUp(t *testing.T) {
	env := newE2EEnv(t)

	out := env.run("status")
	if !strings.Contains(out, "csaw init") || !strings.Contains(out, "csaw source add") {
		t.Errorf("with no sources, status should say how to get one:\n%s", out)
	}

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "# Team\n",
	})
	env.run("source", "add", "reg", reg)
	out = env.run("status")
	if !strings.Contains(out, "csaw profile list") || !strings.Contains(out, "csaw use") {
		t.Errorf("with a source and nothing mounted, status should say how to mount:\n%s", out)
	}

	env.run("use", "reg/default")
	if out = env.run("status"); strings.Contains(out, "csaw profile list") || strings.Contains(out, "csaw init") {
		t.Errorf("with context mounted there is no setup step to suggest:\n%s", out)
	}
}

// A project that used to have a file, let csaw mount over it, and later
// removed the file must not get it back from the stash on a later unmount.
func TestE2EAFileTheProjectRemovedDoesNotComeBackOnALaterUnmount(t *testing.T) {
	env := newE2EEnv(t)

	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "# Old project file\n")
	runGit(t, env.projectDir, "add", "-A")
	runGit(t, env.projectDir, "commit", "-q", "-m", "init")

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "# Team\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "codex")

	env.run("use", "reg/default", "--force")
	env.run("unmount")
	if got := env.readFile("AGENTS.md"); got != "# Old project file\n" {
		t.Fatalf("unmount should restore the project's file, got %q", got)
	}
	if _, err := os.Lstat(filepath.Join(env.projectDir, ".csaw-stash")); !os.IsNotExist(err) {
		t.Fatalf("after unmount nothing of csaw's should be left in the project (err %v)", err)
	}

	// The project hands the file over to the source.
	runGit(t, env.projectDir, "rm", "-q", "AGENTS.md")
	runGit(t, env.projectDir, "commit", "-q", "-m", "Take AGENTS.md from the team source")

	env.run("use", "reg/default")
	env.run("unmount")
	if env.fileExists("AGENTS.md") {
		t.Fatalf("AGENTS.md was not in the project before this mount and must not be there after it, got %q", env.readFile("AGENTS.md"))
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status should be clean, got:\n%s", status)
	}
}

func TestE2EInitSaysWhatToRunNext(t *testing.T) {
	env := newE2EEnv(t)
	sourceDir := filepath.Join(filepath.Dir(env.projectDir), "ai-config")

	out := env.run("init", sourceDir)
	for _, want := range []string{"csaw source add ai-config", "csaw use ai-config/default"} {
		if !strings.Contains(out, want) {
			t.Errorf("init should name the next command %q:\n%s", want, out)
		}
	}

	help := env.run("init", "--help")
	for _, want := range []string{"--adopt", "csaw source add", "csaw use", "never overwrites"} {
		if !strings.Contains(help, want) {
			t.Errorf("init --help should mention %q:\n%s", want, help)
		}
	}
}

// A source whose csaw.yml was already there may have no profile called
// default, so init must not send the user to one.
func TestE2EInitDoesNotSuggestAProfileTheSourceLacks(t *testing.T) {
	env := newE2EEnv(t)
	sourceDir := filepath.Join(filepath.Dir(env.projectDir), "existing")
	writeFile(t, filepath.Join(sourceDir, "csaw.yml"), "backend:\n  include:\n    - AGENTS.md\n")

	out := env.run("init", sourceDir)
	if strings.Contains(out, "existing/default") {
		t.Errorf("there is no default profile in this source:\n%s", out)
	}
	if !strings.Contains(out, "csaw profile list") {
		t.Errorf("init should point at the profile list instead:\n%s", out)
	}
}

// writeFile writes content to path, creating the folders above it.
func writeFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%s) error = %v", path, err)
	}
}

// An unattended mount with no tools set writes the neutral layout. It must
// say so, or a Claude Code user finds nothing where Claude Code looks.
func TestE2EUnattendedMountSaysWhenNoToolsAreSet(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "# Team\n",
	})
	env.run("source", "add", "reg", reg)

	out := env.run("use", "reg/default")
	if !strings.Contains(out, "no tools are set") || !strings.Contains(out, "csaw config set tools") {
		t.Errorf("the mount should say it wrote the neutral layout and how to choose tools:\n%s", out)
	}
	if env.fileExists("CLAUDE.md") {
		t.Error("with no tools set, nothing is written for Claude Code")
	}

	env.run("config", "set", "tools", "claude,codex")
	out = env.run("use", "reg/default")
	if strings.Contains(out, "no tools are set") {
		t.Errorf("tools are set now, so there is nothing to say:\n%s", out)
	}
	if !env.fileExists("CLAUDE.md") {
		t.Error("with claude among the tools, CLAUDE.md should be written")
	}
}

func TestE2EUnknownProfileSaysWhatToDo(t *testing.T) {
	env := newE2EEnv(t)

	_, err := env.runAllowError("use", "team/default")
	if err == nil || !strings.Contains(err.Error(), "csaw source add") {
		t.Fatalf("with no sources, use should say how to register one, got: %v", err)
	}

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "# Team\n",
	})
	env.run("source", "add", "reg", reg)
	_, err = env.runAllowError("use", "reg/defualt")
	if err == nil || !strings.Contains(err.Error(), "reg/default") {
		t.Fatalf("a mistyped profile should be answered with the ones that exist, got: %v", err)
	}
}
