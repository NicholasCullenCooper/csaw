package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A team that sorts its rules by area has a style.md for the backend and
// one for the frontend. They mount side by side, in their folders, the lock
// names them there, and a teammate's sync reproduces them. The mount used
// to stop: both were placed at .claude/rules/style.md.
func TestE2ERulesAndAgentsOfOneNameInTwoFoldersMountSideBySide(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	authorProject := env.projectDir
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":                "default:\n  include:\n    - rules/**\n    - agents/**\n",
		"rules/top.md":            "top",
		"rules/backend/style.md":  "backend style",
		"rules/frontend/style.md": "frontend style",
		"agents/reviewer.md":      "---\nname: reviewer\ndescription: Reviews.\n---\n",
		"agents/ops/reviewer.md":  "---\nname: ops-reviewer\ndescription: Reviews ops.\n---\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/default", "--tools", "claude,codex")

	want := map[string]string{
		".claude/rules/top.md":            "top",
		".claude/rules/backend/style.md":  "backend style",
		".claude/rules/frontend/style.md": "frontend style",
	}
	for path, content := range want {
		if got := env.readFile(path); got != content {
			t.Errorf("%s holds %q, want %q", path, got, content)
		}
	}
	for _, path := range []string{".claude/agents/reviewer.md", ".claude/agents/ops/reviewer.md"} {
		if !env.fileExists(path) {
			t.Errorf("%s is not mounted", path)
		}
	}
	if env.fileExists(".claude/rules/style.md") {
		t.Error("a rule was placed by its file name alone")
	}
	env.run("check")
	lock := env.readFile(".csaw/lock.yml")
	for _, path := range []string{".claude/rules/backend/style.md", ".claude/rules/frontend/style.md", ".claude/agents/ops/reviewer.md"} {
		if !strings.Contains(lock, "path: "+path) {
			t.Errorf("the lock does not name %s:\n%s", path, lock)
		}
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); status != "" {
		t.Errorf("git sees mounted files:\n%s", status)
	}

	env.commitLock()
	env.teammate("teammate", authorProject)
	env.run("sync", "--yes")
	for path, content := range want {
		if got := env.readFile(path); got != content {
			t.Errorf("after the teammate's sync %s holds %q, want %q", path, got, content)
		}
	}
	env.run("check")

	// Unmounting takes the folders it made with it.
	env.run("unmount")
	if env.fileExists(".claude") {
		t.Error("unmount left .claude behind")
	}
}

// Adopting a project that keeps rules and agents in folders takes them all,
// and mounting the new source puts each back where it was.
func TestE2EAdoptTakesRulesAndAgentsFromTheirFolders(t *testing.T) {
	env := newE2EEnv(t)
	files := map[string]string{
		".claude/rules/top.md":           "top",
		".claude/rules/backend/api.md":   "api",
		".claude/rules/frontend/api.md":  "frontend api",
		".claude/agents/ops/reviewer.md": "---\nname: ops-reviewer\ndescription: Reviews ops.\n---\n",
	}
	for rel, content := range files {
		full := filepath.Join(env.projectDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	sourceDir := filepath.Join(filepath.Dir(env.projectDir), "adopted")
	env.run("init", sourceDir, "--adopt")
	for _, rel := range []string{"rules/top.md", "rules/backend/api.md", "rules/frontend/api.md", "agents/ops/reviewer.md"} {
		if _, err := os.Stat(filepath.Join(sourceDir, filepath.FromSlash(rel))); err != nil {
			t.Errorf("the new source has no %s: %v", rel, err)
		}
	}

	// Hand the files over, then mount: each comes back at its own path.
	if err := os.RemoveAll(filepath.Join(env.projectDir, ".claude")); err != nil {
		t.Fatal(err)
	}
	env.run("source", "add", "adopted", sourceDir)
	env.run("use", "adopted/default", "--tools", "claude")
	for rel, content := range files {
		if got := env.readFile(rel); got != content {
			t.Errorf("%s holds %q after the mount, want %q", rel, got, content)
		}
	}
}

// A lock from a csaw that placed rules by file name alone (builds before
// the folders were kept) names a rule where this csaw does not put it. Sync
// stops, as it must, and says the two versions differ; it used to say the
// source had no such file and that the lock was written from files that
// were never committed.
func TestE2ESyncSaysWhenTheLockPlacesAFileWhereThisCsawDoesNot(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	authorProject := env.projectDir
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":               "default:\n  include:\n    - rules/**\n",
		"rules/top.md":           "top",
		"rules/backend/style.md": "backend style",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/default", "--tools", "claude", "--mode", "copy")

	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	content, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	older := strings.Replace(string(content), "path: .claude/rules/backend/style.md", "path: .claude/rules/style.md", 1)
	if older == string(content) {
		t.Fatalf("the lock does not name the rule in its folder:\n%s", content)
	}
	if err := os.WriteFile(lockPath, []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	env.commitLock()

	env.teammate("teammate", authorProject)
	_, err = env.runAllowError("sync", "--yes")
	if err == nil {
		t.Fatal("sync reproduced a lock that names a path this csaw does not use")
	}
	for _, want := range []string{
		".claude/rules/style.md: this csaw places rules/backend/style.md from source team at .claude/rules/backend/style.md",
		"another version of csaw",
		"csaw use team/default",
		"Nothing was changed.",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal should say %q:\n%s", want, err)
		}
	}
	for _, wrong := range []string{"has no rules/backend/style.md", "not committed"} {
		if strings.Contains(err.Error(), wrong) {
			t.Errorf("the refusal blames the source (%q), which holds the file as locked:\n%s", wrong, err)
		}
	}
	if env.fileExists(".claude") {
		t.Error("sync placed files it then refused")
	}
}
