package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// printed runs fn and returns what it printed to standard output, where
// csaw's warnings go.
func printed(t *testing.T, fn func()) string {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout := os.Stdout
	os.Stdout = write
	done := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, read)
		done <- buf.String()
	}()
	defer func() { os.Stdout = stdout }()
	fn()
	os.Stdout = stdout
	_ = write.Close()
	return <-done
}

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

// A source's csaw.yml is written by hand. A misspelled field reads as one
// csaw does not know and is ignored, so the mount goes ahead with more
// files than its author meant, or with nothing protected. csaw says so.
func TestE2EMountSaysWhatASourcesCsawYmlHoldsThatCsawDoesNotRead(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("typos", map[string]string{
		"csaw.yml":         "csaw:\n  protect: [AGENTS.md]\nbackend:\n  include: [AGENTS.md, rules/**]\n  exclud: [rules/private.md]\n",
		"AGENTS.md":        "instructions",
		"rules/go.md":      "rule",
		"rules/private.md": "meant to be left out",
	})
	env.run("source", "add", "typos", reg)

	saidMu.Lock()
	said = map[string]bool{}
	saidMu.Unlock()
	out := printed(t, func() { env.run("use", "typos/backend", "--tools", "claude") })

	for _, want := range []string{
		`profile backend in source typos's csaw.yml has a field csaw does not read, "exclud"`,
		`the csaw block in source typos's csaw.yml has a key csaw does not read, "protect"`,
	} {
		if got := strings.Count(out, want); got != 1 {
			t.Errorf("printed %d times, want once: %s\n%s", got, want, out)
		}
	}
	// The mount went ahead; the warning is how the author finds out why
	// the file is there.
	if !env.fileExists(".claude/rules/private.md") {
		t.Fatal("the mount did not go ahead")
	}

	saidMu.Lock()
	said = map[string]bool{}
	saidMu.Unlock()
	if out := printed(t, func() { env.run("profile", "list") }); !strings.Contains(out, `"exclud"`) {
		t.Errorf("csaw profile list does not mention the field:\n%s", out)
	}
}

func TestE2EASourceWhoseProtectedListCannotBeReadStopsTheMount(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("broken", map[string]string{
		"csaw.yml":  "csaw:\n  protected: {AGENTS.md: true}\nbackend:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "broken", reg)

	_, err := env.runAllowError("use", "broken/backend", "--tools", "claude")
	if err == nil {
		t.Fatal("csaw mounted from a source whose protected list it could not read, with nothing protected")
	}
	for _, want := range []string{"source broken", "csaw.protected", "list of paths"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("a file was mounted")
	}
}
