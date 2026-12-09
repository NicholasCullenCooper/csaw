package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A worktree that is removed with its files mounted (git worktree remove
// does not object: the files are ignored) left its entries in the
// repository's exclude file. A file the user later wrote at one of those
// paths in the main checkout did not show in git status.
func TestE2EARemovedWorktreeDoesNotLeaveAPathHiddenFromGit(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	mainDir := env.projectDir
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":               "default:\n  include: [AGENTS.md, rules/**]\nfull:\n  include: [AGENTS.md, rules/**, skills/**]\n",
		"AGENTS.md":              "team",
		"rules/go.md":            "rule",
		"skills/review/SKILL.md": "---\nname: review\ndescription: review\n---\nReview.\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	linked := filepath.Join(filepath.Dir(mainDir), "task")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "task")
	env.chdir(linked)
	env.run("use", "reg/full", "--tools", "claude")
	env.chdir(mainDir)
	runGit(t, mainDir, "worktree", "remove", linked)

	exclude := filepath.Join(mainDir, ".git", "info", "exclude")
	skill := ".claude/skills/review/SKILL.md"
	if content, _ := os.ReadFile(exclude); !strings.Contains(string(content), skill) {
		t.Fatalf("the removed worktree's entry should still be there before csaw runs again:\n%s", content)
	}

	// The next command that changes mounts anywhere in the repository
	// clears it and says so.
	out := env.said("use", "reg/default", "--tools", "claude")
	if !strings.Contains(out, "cleared 1 entry from git's exclude file") || !strings.Contains(out, skill) {
		t.Errorf("use should say which entry it cleared:\n%s", out)
	}
	if content, _ := os.ReadFile(exclude); strings.Contains(string(content), skill) {
		t.Errorf("the entry no checkout uses is still in the exclude file:\n%s", content)
	}

	writeProjectFile(t, env, skill, "a skill of my own")
	status := gitOutput(t, mainDir, "status", "--porcelain", "--untracked-files=all")
	if !strings.Contains(status, skill) {
		t.Errorf("git status should show a file of the user's own at the path:\n%s", status)
	}
	for _, mounted := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md"} {
		if strings.Contains(status, mounted) {
			t.Errorf("git status shows %s, which is still mounted here:\n%s", mounted, status)
		}
	}
}

// csaw hide wrote an entry for a path where nothing was. It hid nothing
// then, and the first file written there later.
func TestE2EHideNeedsSomethingToHide(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "team",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")
	exclude := filepath.Join(env.projectDir, ".git", "info", "exclude")

	out := env.said("hide", "not-here.md")
	if !strings.Contains(out, "nothing is at not-here.md and nothing is mounted there") {
		t.Errorf("hide of a path with nothing there:\n%s", out)
	}
	if content, _ := os.ReadFile(exclude); strings.Contains(string(content), "not-here.md") {
		t.Errorf("hide wrote an entry for a path with nothing there:\n%s", content)
	}

	// A file of the user's, a pattern, and a mounted file made visible
	// and hidden again are all hidden as before, and stay hidden through
	// later commands.
	writeProjectFile(t, env, "notes.md", "scratch")
	env.run("hide", "notes.md")
	env.run("hide", "*.log")
	env.run("show", "AGENTS.md")
	if err := os.Remove(filepath.Join(env.projectDir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if out := env.said("hide", "AGENTS.md"); !strings.Contains(out, "AGENTS.md is now hidden from git") {
		t.Errorf("hide of a mounted path whose file is missing:\n%s", out)
	}
	env.run("use", "reg/default", "--tools", "claude")
	content, _ := os.ReadFile(exclude)
	for _, want := range []string{"\nnotes.md\n", "\n*.log\n", "\nAGENTS.md\n"} {
		if !strings.Contains(string(content), want) {
			t.Errorf("the exclude file lost %q:\n%s", want, content)
		}
	}
}
