package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A team does not upgrade csaw on the same day. A lock one teammate's
// newer csaw wrote, in a format this one does not read, is refused with
// what to do about it, and nothing this csaw does writes over it.
func TestE2EALockFromANewerCsawIsRefusedAndLeftAsItIs(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "team", url)

	newer := "version: 2\ntools: [claude]\nsomething_new: true\nentries: []\n"
	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, []byte(newer), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	runGit(t, env.projectDir, "commit", "-q", "-m", "lock from a newer csaw")

	for _, args := range [][]string{
		{"sync", "--yes"},
		{"audit", "--lock", "--strict"},
		{"audit"},
		{"status"},
		{"check"},
		{"use", "team/backend", "--tools", "claude"},
		{"mount", "--profile", "team/backend", "--tools", "claude"},
		{"update"},
		{"pin", "team@main"},
		{"unpin", "team"},
	} {
		name := strings.Join(args, " ")
		_, err := env.runAllowError(args...)
		if err == nil {
			t.Errorf("csaw %s went ahead with a lock it cannot read", name)
			continue
		}
		if !strings.Contains(err.Error(), "written by a newer csaw") || !strings.Contains(err.Error(), "Upgrade csaw") {
			t.Errorf("csaw %s does not say the lock is from a newer csaw and what to do: %v", name, err)
		}
	}

	if got := env.readFile(".csaw/lock.yml"); got != newer {
		t.Fatalf("a csaw that cannot read the lock rewrote it:\n%s", got)
	}
	for _, rel := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md"} {
		if env.fileExists(rel) {
			t.Errorf("%s was mounted under a lock this csaw cannot read", rel)
		}
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status should be clean after every refusal:\n%s", status)
	}
}

// The lock can change under a mount: a teammate upgrades csaw, rewrites
// the lock, and the change arrives with git pull. Taking the mount out
// still works, and leaves the lock as it arrived.
func TestE2EUnmountWorksUnderALockFromANewerCsawAndLeavesIt(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
		"rules/db.md": "rule",
	})
	env.run("source", "add", "team", reg)
	env.run("use", "team/backend", "--tools", "claude")
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	runGit(t, env.projectDir, "commit", "-q", "-m", "lock")

	newer := "version: 2\ntools: [claude]\nsomething_new: true\nentries: []\n"
	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	if err := os.WriteFile(lockPath, []byte(newer), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, env.projectDir, "commit", "-q", "-am", "lock from a newer csaw")

	// Part of the mount: the lock would be rewritten for what is left.
	env.run("unmount", ".claude/rules/db.md")
	if env.fileExists(".claude/rules/db.md") {
		t.Fatal("the file was not unmounted")
	}
	if got := env.readFile(".csaw/lock.yml"); got != newer {
		t.Fatalf("a partial unmount rewrote a lock this csaw cannot read:\n%s", got)
	}

	// All of it.
	env.run("unmount")
	for _, rel := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md"} {
		if env.fileExists(rel) {
			t.Errorf("%s is still there after unmount", rel)
		}
	}
	if got := env.readFile(".csaw/lock.yml"); got != newer {
		t.Fatalf("unmount changed a committed lock this csaw cannot read:\n%s", got)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status after unmount:\n%s", status)
	}
}
