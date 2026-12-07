package main

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// These tests cover the line between a project and the rest of the
// machine. Everything in a project can arrive from someone else: its lock,
// csaw's own state directory if someone force-added it, and links planted
// where csaw writes. None of it may take a write or a delete outside the
// project.

// outsideFile creates a file beside the project that nothing should touch.
func outsideFile(t *testing.T, env *e2eEnv, name string, content string) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(env.projectDir), "other")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustStillHold(t *testing.T, path string, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s is gone: %v", path, err)
	}
	if string(got) != want {
		t.Fatalf("%s was changed to %q", path, got)
	}
}

func writeProjectFile(t *testing.T, env *e2eEnv, rel string, content string) {
	t.Helper()
	path := filepath.Join(env.projectDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A mount state naming a file outside the project, with the hash of that
// file's content so unmount takes it for an untouched copy it placed.
func craftedStateDeleting(victimContent string) string {
	sum := sha256.Sum256([]byte(victimContent))
	return `{"entries":[{"relative_path":"../other/victim.txt","source_name":"team","source_path":"/nowhere/victim.txt","mode":"copy","content_sha256":"` + hex.EncodeToString(sum[:]) + `"}]}`
}

// csaw's state directory is one machine's record and is hidden from git.
// If git tracks it, it came with the checkout, and csaw must not delete,
// rewrite, or restore files on its say-so.
func TestE2ECsawDoesNotActOnStateThatArrivedWithTheCheckout(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	victim := outsideFile(t, env, "victim.txt", "keep me")
	writeProjectFile(t, env, ".csaw-stash/mount-state.json", craftedStateDeleting("keep me"))
	runGit(t, env.projectDir, "add", "-f", ".csaw-stash/mount-state.json")
	runGit(t, env.projectDir, "commit", "-q", "-m", "state that should never have been committed")

	for _, args := range [][]string{{"unmount"}, {"update"}, {"status"}, {"check"}, {"sync"}, {"audit"}, {"audit", "--lock"}} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "git tracks .csaw-stash") {
			t.Fatalf("csaw %s should refuse tracked state, got %v", strings.Join(args, " "), err)
		}
		if !strings.Contains(err.Error(), "git rm -r --cached .csaw-stash") {
			t.Fatalf("the refusal should say how to untrack it:\n%v", err)
		}
		mustStillHold(t, victim, "keep me")
	}
	// Commands that have nothing to do with a project still work there.
	env.run("version")
}

// The same state file without git's help: unpacked from an archive, or
// left by a tool. Nothing says it is not csaw's, except what it lists.
func TestE2EAStateFileCannotSendUnmountOrUpdateOutsideTheProject(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	victim := outsideFile(t, env, "victim.txt", "keep me")
	injected := filepath.Join(filepath.Dir(victim), "injected.sh")

	writeProjectFile(t, env, ".csaw-stash/mount-state.json", craftedStateDeleting("keep me"))
	for _, command := range []string{"unmount", "update", "status", "check"} {
		if _, err := env.runAllowError(command); err == nil || !strings.Contains(err.Error(), "outside the project") {
			t.Fatalf("csaw %s should refuse a state file that lists a path outside the project, got %v", command, err)
		}
		mustStillHold(t, victim, "keep me")
	}
	if _, err := os.Stat(filepath.Dir(victim)); err != nil {
		t.Fatalf("the directory outside the project was removed: %v", err)
	}

	// A "generated" entry carries its own content, so update would write it.
	writeProjectFile(t, env, ".csaw-stash/mount-state.json",
		`{"entries":[{"relative_path":"../other/injected.sh","source_name":"team","source_path":"/nowhere/x","generated":true,"content":"echo injected","content_sha256":"0"}]}`)
	if _, err := env.runAllowError("update"); err == nil {
		t.Fatal("csaw update should refuse a state file that lists a path outside the project")
	}
	if _, err := os.Stat(injected); err == nil {
		t.Fatal("csaw update wrote a file outside the project")
	}
}

// A link planted where csaw writes its lock must not redirect the write.
func TestE2EAPlantedLinkDoesNotRedirectTheLock(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	victim := outsideFile(t, env, "important.txt", "the user's file")
	if err := os.MkdirAll(filepath.Join(env.projectDir, ".csaw"), 0o755); err != nil {
		t.Fatal(err)
	}
	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	if err := os.Symlink(victim, lockPath); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	runGit(t, env.projectDir, "commit", "-q", "-m", "a lock that is really a link")

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)
	// The link reads as a lock that is not one; csaw may refuse it or
	// replace it, but it must not write through it.
	_, _ = env.runAllowError("use", "reg/default", "--tools", "claude")
	mustStillHold(t, victim, "the user's file")
	_, _ = env.runAllowError("unmount")
	mustStillHold(t, victim, "the user's file")
}

// A tool directory committed as a link to somewhere else (.claude pointing
// into the user's home) must not turn a mount into writes over there.
func TestE2EMountRefusesAToolDirectoryLinkedOutOfTheProject(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	outside := filepath.Join(filepath.Dir(env.projectDir), "elsewhere")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(env.projectDir, ".claude")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	runGit(t, env.projectDir, "add", "-f", ".claude")
	runGit(t, env.projectDir, "commit", "-q", "-m", "a tool directory that is really a link")

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	_, err := env.runAllowError("use", "reg/default", "--tools", "claude")
	if err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("csaw use should refuse to write through the link, got %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("csaw wrote %d file(s) outside the project", len(entries))
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("nothing should be mounted when part of the mount is refused")
	}
}
