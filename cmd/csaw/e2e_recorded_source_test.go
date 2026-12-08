package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const notRegisteredSource = "not a file in a source registered on this machine"

// pointRecordAt rewrites the mount record in projectDir so the entry for
// relativePath says it came from sourcePath, as a record in a folder that
// came from somewhere else could. source_rel is set to the file's name, so
// the record is consistent with itself.
func pointRecordAt(t *testing.T, projectDir string, relativePath string, sourcePath string) {
	t.Helper()
	statePath := filepath.Join(projectDir, ".csaw-stash", "mount-state.json")
	content, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(content, &state); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, raw := range state["entries"].([]any) {
		entry := raw.(map[string]any)
		if entry["relative_path"] == relativePath {
			entry["source_path"] = sourcePath
			entry["source_rel"] = filepath.Base(sourcePath)
			found = true
		}
	}
	if !found {
		t.Fatalf("the record has no entry for %s:\n%s", relativePath, content)
	}
	writeJSON(t, statePath, state)
}

// csaw update takes each mounted file again from where the project's
// record says it came from, and the record is a file in the project
// folder. One that names a file outside every registered source, here a
// credentials file in the user's home, must not have that file copied into
// the project.
func TestE2EUpdateWillNotCopyAFileTheRecordNamesOutsideEverySource(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")

	secret := filepath.Join(filepath.Dir(env.projectDir), "home", ".aws", "credentials")
	if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("aws_secret_access_key = hunter2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pointRecordAt(t, env.projectDir, ".claude/rules/go.md", secret)

	_, err := env.runAllowError("update")
	if err == nil || !strings.Contains(err.Error(), notRegisteredSource) || !strings.Contains(err.Error(), ".claude/rules/go.md") {
		t.Fatalf("csaw update should refuse to read the file, got %v", err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("the mounted file now holds %q", got)
	}

	// csaw diff shows a mounted file beside its source, and would print
	// the file the record names.
	out, err := env.runAllowError("diff", filepath.Join(env.projectDir, ".claude", "rules", "go.md"))
	if err == nil || !strings.Contains(err.Error(), notRegisteredSource) {
		t.Fatalf("csaw diff should refuse to read the file, got %v", err)
	}
	if strings.Contains(out, "hunter2") {
		t.Fatalf("csaw diff printed the file:\n%s", out)
	}

	// What the message says to do works: the mount comes out, and the
	// file outside is still not read.
	env.run("unmount")
	if env.fileExists(".claude/rules/go.md") {
		t.Fatal("unmount left the mounted file")
	}
	if content, _ := os.ReadFile(secret); string(content) != "aws_secret_access_key = hunter2\n" {
		t.Fatalf("the file outside was changed: %q", content)
	}
}

// A source that is the user's own folder is registered too, and update
// still reads from it, as it does from a clone under csaw's home.
func TestE2EUpdateStillReadsFromALocalSource(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - rules/**\n",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")
	if err := os.WriteFile(filepath.Join(reg, "rules", "go.md"), []byte("rule v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("update left %q", got)
	}

	// Once the source is no longer registered, its folder is like any
	// other on the disk.
	if err := os.WriteFile(filepath.Join(reg, "rules", "go.md"), []byte("rule v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("source", "remove", "reg")
	_, err := env.runAllowError("update")
	if err == nil || !strings.Contains(err.Error(), notRegisteredSource) {
		t.Fatalf("update from a source that was removed should be refused, got %v", err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("the mounted file now holds %q", got)
	}
}

// csaw sync in a linked worktree with no lock mounts what the main
// checkout's record lists. That record is held to the same rule.
func TestE2ESyncInAWorktreeWillNotCopyWhatTheMainRecordNamesOutsideEverySource(t *testing.T) {
	env := newE2EEnv(t)
	mainDir := env.projectDir
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	secret := filepath.Join(filepath.Dir(mainDir), "home", ".ssh", "id_ed25519")
	if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("a private key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pointRecordAt(t, mainDir, ".claude/rules/go.md", secret)

	linked := filepath.Join(filepath.Dir(mainDir), "linked")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "feature")
	env.chdir(linked)

	_, err := env.runAllowError("sync")
	if err == nil || !strings.Contains(err.Error(), notRegisteredSource) || !strings.Contains(err.Error(), "main checkout") {
		t.Fatalf("csaw sync should refuse to copy from that record, got %v", err)
	}
	for _, path := range []string{".claude/rules/go.md", "AGENTS.md", ".csaw/lock.yml"} {
		if env.fileExists(path) {
			t.Errorf("%s was mounted in the worktree", path)
		}
	}
}

// csaw keeps a copy of the project's record under its own home, for
// csaw mount --restore. Entries kept from an earlier mount go into it with
// the rest, so a record that came with the folder reaches it through
// csaw use --keep. Restoring reads every file the copy names, and is held
// to the same rule.
func TestE2ERestoreWillNotCopyAFileTheRecordNamesOutsideEverySource(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - rules/**\nextra:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude")

	secret := filepath.Join(filepath.Dir(env.projectDir), "home", "secrets", "key.txt")
	if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("a private key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pointRecordAt(t, env.projectDir, ".claude/rules/go.md", secret)

	// Another profile on top of what the record says is mounted.
	env.run("use", "reg/extra", "--keep", "--tools", "claude")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("the kept file now holds %q", got)
	}

	for _, step := range []string{"with the mount in place", "after an unmount"} {
		_, err := env.runAllowError("mount", "--restore")
		if err == nil || !strings.Contains(err.Error(), notRegisteredSource) || !strings.Contains(err.Error(), "cannot restore") {
			t.Fatalf("%s: csaw mount --restore should refuse to read the file, got %v", step, err)
		}
		if env.fileExists(".claude/rules/go.md") {
			if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
				t.Fatalf("%s: the file now holds %q", step, got)
			}
		}
		env.run("unmount")
	}
}

// csaw unpin moves each record from the pinned checkout to the same path in
// the default one and takes the file from there. The path is the record's
// word. One spelled under the pinned checkout's folder as .git/config
// lands on the clone's own git config, which can hold a credential, and in
// a mount made of links the project got a link to it.
func TestE2EUnpinWillNotLinkToTheSourcesGitConfig(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - rules/**\n",
		"rules/go.md": "rule at v1",
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	env.pushSource(work, map[string]string{"rules/go.md": "rule after v1"}, "move on")

	env.run("source", "add", "team", url)
	env.run("pin", "team@v1")
	env.run("use", "team/backend", "--tools", "claude", "--mode", "symlink")

	// Where the pinned checkout is, from the record itself.
	statePath := filepath.Join(env.projectDir, ".csaw-stash", "mount-state.json")
	content, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state struct {
		Entries []struct {
			RelativePath string `json:"relative_path"`
			SourcePath   string `json:"source_path"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(content, &state); err != nil {
		t.Fatal(err)
	}
	worktree := ""
	for _, entry := range state.Entries {
		if entry.RelativePath == ".claude/rules/go.md" {
			worktree = filepath.Dir(filepath.Dir(entry.SourcePath))
		}
	}
	if !strings.Contains(filepath.ToSlash(worktree), "/.worktrees/") {
		t.Fatalf("the rule should be mounted from the pinned checkout, got %q", worktree)
	}
	pointRecordAt(t, env.projectDir, ".claude/rules/go.md", filepath.Join(worktree, ".git", "config"))

	_, err = env.runAllowError("unpin", "team")
	if err == nil || !strings.Contains(err.Error(), "git's own files") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("csaw unpin should refuse the record, got %v", err)
	}
	target, linkErr := os.Readlink(filepath.Join(env.projectDir, ".claude", "rules", "go.md"))
	if linkErr == nil && strings.Contains(filepath.ToSlash(target), "/.git/") {
		t.Fatalf("the project file is now a link to %s", target)
	}
}

// The default branch can hold a link out of the source at a path where the
// pinned tag held a file. A fresh mount refuses such a link, and so does a
// copy taken on unpin; the link made on unpin in symlink mode did not.
func TestE2EUnpinWillNotLinkThroughALinkOutOfTheSource(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - rules/**\n",
		"rules/go.md": "rule at v1",
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")

	secret := filepath.Join(filepath.Dir(env.projectDir), "home", "secrets", "key.txt")
	if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("a private key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(work, "rules", "go.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(work, "rules", "go.md")); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "add", "-A")
	runGit(t, work, "commit", "-q", "-m", "a link out")
	runGit(t, work, "push", "-q", "origin", "main")

	env.run("source", "add", "team", url)
	env.run("pin", "team@v1")
	env.run("use", "team/backend", "--tools", "claude", "--mode", "symlink")
	inDefault := filepath.Join(env.csawHome, "sources", "team", "rules", "go.md")
	if info, err := os.Lstat(inDefault); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Skipf("git here checks a link out as a file, so the default branch holds no link (%v)", err)
	}

	_, err := env.runAllowError("unpin", "team")
	if err == nil || !strings.Contains(err.Error(), "outside its source") {
		t.Fatalf("csaw unpin should refuse the link, got %v", err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule at v1" {
		t.Fatalf("the project file now reads %q", got)
	}
}
