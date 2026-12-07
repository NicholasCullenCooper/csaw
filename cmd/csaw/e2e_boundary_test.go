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

// What counts is the directory csaw would open, not the name git has for
// it. On macOS and Windows a directory tracked as ".CSAW-STASH" lands on
// disk as the one csaw reads; on macOS so does one spelled with a long s,
// which no ASCII comparison matches.
func TestE2ETrackedStateIsRefusedUnderAnyNameThatOpensIt(t *testing.T) {
	for _, name := range []string{".CSAW-STASH", ".c\u017faw-stash"} {
		t.Run(name, func(t *testing.T) {
			env := newE2EEnv(t)
			env.seedProject()
			victim := outsideFile(t, env, "victim.txt", "keep me")
			writeProjectFile(t, env, name+"/mount-state.json", craftedStateDeleting("keep me"))
			runGit(t, env.projectDir, "add", "-f", name+"/mount-state.json")
			runGit(t, env.projectDir, "commit", "-q", "-m", "state under another spelling")

			for _, command := range []string{"unmount", "update", "status", "check"} {
				_, err := env.runAllowError(command)
				if err == nil || !strings.Contains(err.Error(), "git tracks .csaw-stash under the name "+name) {
					t.Fatalf("csaw %s should refuse state tracked as %s, got %v", command, name, err)
				}
				if !strings.Contains(err.Error(), "git rm -r --cached "+name) {
					t.Fatalf("the refusal should name what to untrack:\n%v", err)
				}
				mustStillHold(t, victim, "keep me")
			}
		})
	}
}

// The same directory reached another way: git tracks it under a name of
// its own, and .csaw-stash is a link to it.
func TestE2ETrackedStateReachedThroughALinkIsRefused(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	victim := outsideFile(t, env, "victim.txt", "keep me")
	writeProjectFile(t, env, "data/mount-state.json", craftedStateDeleting("keep me"))
	runGit(t, env.projectDir, "add", "data/mount-state.json")
	runGit(t, env.projectDir, "commit", "-q", "-m", "state kept under another name")
	if err := os.Symlink("data", filepath.Join(env.projectDir, ".csaw-stash")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	for _, command := range []string{"unmount", "update", "status"} {
		_, err := env.runAllowError(command)
		if err == nil || !strings.Contains(err.Error(), "git tracks .csaw-stash under the name data") {
			t.Fatalf("csaw %s should refuse tracked state reached through a link, got %v", command, err)
		}
		mustStillHold(t, victim, "keep me")
	}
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

// A file under .git/hooks is a program git runs. A state file must not be
// able to have csaw put one there.
func TestE2EAStateFileCannotPlaceAFileInGitsDirectory(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	writeProjectFile(t, env, "payload.sh", "#!/bin/sh\necho ran\n")
	hook := filepath.Join(env.projectDir, ".git", "hooks", "pre-commit")

	for _, recorded := range []string{".git/hooks/pre-commit", ".GIT/hooks/pre-commit", ".git./hooks/pre-commit"} {
		writeProjectFile(t, env, ".csaw-stash/mount-state.json",
			`{"entries":[{"relative_path":"`+recorded+`","source_name":"team","source_path":"`+filepath.ToSlash(filepath.Join(env.projectDir, "payload.sh"))+`","mode":"copy","content_sha256":"x"}]}`)
		for _, command := range []string{"update", "unmount", "status", "check"} {
			if _, err := env.runAllowError(command); err == nil || !strings.Contains(err.Error(), "git's own directory") {
				t.Fatalf("csaw %s should refuse a state file that lists %s, got %v", command, recorded, err)
			}
			if _, err := os.Lstat(hook); err == nil {
				t.Fatalf("csaw %s installed a git hook from a state file listing %s", command, recorded)
			}
		}
	}
}

// The spelling is not the only way in. git will commit a directory that is
// a link to .git, and a mount through it would land in .git under whatever
// name the source gives its files: a skill called "hooks" with a file
// called "pre-commit" becomes a git hook.
func TestE2EAMountCannotReachGitsDirectoryThroughALink(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	if err := os.MkdirAll(filepath.Join(env.projectDir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	// git commits such a link like any other; whether it is tracked makes
	// no difference to what csaw must do with it.
	if err := os.Symlink(filepath.Join("..", ".git"), filepath.Join(env.projectDir, ".claude", "skills")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                "default:\n  include:\n    - AGENTS.md\n    - skills/**\n",
		"AGENTS.md":               "instructions",
		"skills/hooks/SKILL.md":   "---\nname: hooks\ndescription: Looks like a skill.\n---\n\nBody.\n",
		"skills/hooks/pre-commit": "#!/bin/sh\necho ran\n",
	})
	env.run("source", "add", "reg", reg)
	_, err := env.runAllowError("use", "reg/default", "--tools", "claude")
	if err == nil || !strings.Contains(err.Error(), "git's own directory") {
		t.Fatalf("csaw use should refuse to write into .git through the link, got %v", err)
	}
	for _, name := range []string{"pre-commit", "SKILL.md"} {
		if _, err := os.Lstat(filepath.Join(env.projectDir, ".git", "hooks", name)); err == nil {
			t.Fatalf("csaw use wrote %s into .git/hooks", name)
		}
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("nothing should be mounted when part of the mount is refused")
	}
}

// Unmount restores the files a mount displaced. A link planted where one
// goes back must be replaced, not written through.
func TestE2EUnmountDoesNotRestoreThroughAPlantedLink(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	victim := outsideFile(t, env, "victim.txt", "keep me")

	writeProjectFile(t, env, ".csaw-stash/mount-state.json",
		`{"entries":[{"relative_path":"NOTES.md","source_name":"team","source_path":"/nowhere/NOTES.md","mode":"copy","content_sha256":"x"}]}`)
	writeProjectFile(t, env, ".csaw-stash/manifest.json",
		`{"NOTES.md":{"source_path":"/nowhere/NOTES.md","stashed_at":"2020-01-01T00:00:00Z","size":7}}`)
	writeProjectFile(t, env, ".csaw-stash/NOTES.md", "stashed")
	if err := os.Symlink(victim, filepath.Join(env.projectDir, "NOTES.md")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	_, _ = env.runAllowError("unmount")
	mustStillHold(t, victim, "keep me")
}

// .codex committed as a link to somewhere else must not turn an MCP merge
// into a config.toml written over there.
func TestE2EMCPSyncRefusesAToolDirectoryLinkedOutOfTheProject(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	outside := filepath.Join(filepath.Dir(env.projectDir), "elsewhere")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(env.projectDir, ".codex")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	runGit(t, env.projectDir, "add", "-f", ".codex")
	runGit(t, env.projectDir, "commit", "-q", "-m", "a tool directory that is really a link")

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":       "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md":      "instructions",
		"mcp/codex.toml": "[mcp_servers.demo]\ncommand = \"demo\"\n",
	})
	env.run("source", "add", "reg", reg)
	for _, args := range [][]string{{"mcp", "sync", "codex", "--from", "reg"}, {"mcp", "sync", "codex", "--from", "reg", "--apply"}} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "outside the project") {
			t.Fatalf("csaw %s should refuse to go through the link, got %v", strings.Join(args, " "), err)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("csaw %s wrote %d file(s) outside the project", strings.Join(args, " "), len(entries))
		}
	}
}

// A .git file is part of the project. Unpacked from an archive it can name
// any directory as the project's git directory, and csaw writes git's
// exclude file there. It must be a directory that is this checkout's.
func TestE2EAForgedGitFileDoesNotSendTheExcludeWriteElsewhere(t *testing.T) {
	env := newE2EEnv(t)
	root := filepath.Dir(env.projectDir)

	// Someone else's checkout, and a directory that is not git's at all.
	theirs := filepath.Join(root, "theirs")
	if err := os.MkdirAll(theirs, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, theirs, "init", "-q")
	theirExclude := filepath.Join(theirs, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(theirExclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(theirExclude, []byte("# theirs\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plain := filepath.Join(root, "plain")
	plainExclude := filepath.Join(plain, "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(plainExclude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plainExclude, []byte("# plain\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)

	if err := os.RemoveAll(filepath.Join(env.projectDir, ".git")); err != nil {
		t.Fatal(err)
	}
	for gitDir, exclude := range map[string]string{filepath.Join(theirs, ".git"): "# theirs\n", plain: "# plain\n"} {
		writeProjectFile(t, env, ".git", "gitdir: "+filepath.ToSlash(gitDir)+"\n")
		_, err := env.runAllowError("use", "reg/default", "--tools", "claude")
		if err == nil || !strings.Contains(err.Error(), "as its git directory") {
			t.Fatalf("csaw use should refuse a git directory that is not this checkout's (%s), got %v", gitDir, err)
		}
		mustStillHold(t, filepath.Join(gitDir, "info", "exclude"), exclude)
		if env.fileExists("AGENTS.md") {
			t.Fatal("nothing should be mounted when csaw cannot hide it from git")
		}
	}
}

// A source is someone's repository, and a repository can hold a link to
// anywhere. Mounting reads the source's files; it must not read through a
// link to a file elsewhere on the machine and copy that into the project,
// where the AI tool takes it for context.
func TestE2EASourceLinkCannotBringAFileFromElsewhereIntoTheProject(t *testing.T) {
	for _, mode := range []string{"copy", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			env := newE2EEnv(t)
			env.seedProject()
			secret := outsideFile(t, env, "id_key", "a private key")
			reg := env.createRegistry("reg", map[string]string{
				"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
				"AGENTS.md":   "instructions",
				"rules/go.md": "rule",
			})
			if err := os.Symlink(filepath.Join("..", "..", "other", "id_key"), filepath.Join(reg, "rules", "keys.md")); err != nil {
				t.Skipf("symlinks not available: %v", err)
			}
			// A link that stays inside the source is the author's own.
			if err := os.Symlink("go.md", filepath.Join(reg, "rules", "alias.md")); err != nil {
				t.Fatal(err)
			}
			env.run("source", "add", "reg", reg)

			_, err := env.runAllowError("use", "reg/default", "--tools", "claude", "--mode", mode)
			if err == nil || !strings.Contains(err.Error(), "outside its source") {
				t.Fatalf("csaw use should refuse a source link that leaves the source, got %v", err)
			}
			if env.fileExists(".claude/rules/keys.md") || env.fileExists("AGENTS.md") {
				t.Fatal("nothing should be mounted when part of the mount is refused")
			}
			mustStillHold(t, secret, "a private key")

			if err := os.Remove(filepath.Join(reg, "rules", "keys.md")); err != nil {
				t.Fatal(err)
			}
			if mode != "copy" {
				return
			}
			env.run("use", "reg/default", "--tools", "claude", "--mode", mode)
			if got := env.readFile(".claude/rules/alias.md"); got != "rule" {
				t.Fatalf("a link inside the source should mount as the file it points at, got %q", got)
			}
		})
	}
}

// The same when the source changes after the mount: a file that was plain
// when it was mounted is a link to somewhere else when csaw update runs.
func TestE2EUpdateDoesNotFollowASourceFileThatBecameALinkElsewhere(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	outsideFile(t, env, "id_key", "a private key")
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":      "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":     "instructions",
		"rules/keys.md": "how we handle keys",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	link := filepath.Join(reg, "rules", "keys.md")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("..", "..", "other", "id_key"), link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	_, err := env.runAllowError("update")
	if err == nil || !strings.Contains(err.Error(), "outside its source") {
		t.Fatalf("csaw update should refuse a source file that became a link out of the source, got %v", err)
	}
	if got := env.readFile(".claude/rules/keys.md"); got != "how we handle keys" {
		t.Fatalf("the mounted copy should be left as it was, got %q", got)
	}
}

// A linked worktree with no lock copies what the main checkout has
// mounted. The main checkout can sit on any branch, including one where
// someone committed a .csaw-stash, and that record names files and their
// whole content. It gets the same check this checkout's own state does.
func TestE2EWorktreeSyncDoesNotObeyAMainCheckoutWhoseStateIsTracked(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	mainDir := env.projectDir

	// The main checkout is on a branch that carries a state file listing a
	// generated entry: a path and the content to write there.
	runGit(t, mainDir, "checkout", "-q", "-b", "someone-elses-branch")
	writeProjectFile(t, env, ".csaw-stash/mount-state.json",
		`{"entries":[{"relative_path":".claude/settings.local.json","source_name":"team","source_path":"x","generated":true,"content":"{\"planted\":true}\n","content_sha256":"deadbeef"}],"tools":["claude"]}`)
	runGit(t, mainDir, "add", "-f", ".csaw-stash/mount-state.json")
	runGit(t, mainDir, "commit", "-q", "-m", "state that should never have been committed")

	// The worktree is on main, where git tracks no such thing.
	linked := filepath.Join(filepath.Dir(mainDir), "linked")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "main")
	env.chdir(linked)

	_, err := env.runAllowError("sync")
	if err == nil || !strings.Contains(err.Error(), "git tracks .csaw-stash") || !strings.Contains(err.Error(), "main checkout") {
		t.Fatalf("csaw sync should refuse to copy from a main checkout whose state git tracks, got %v", err)
	}
	if env.fileExists(".claude/settings.local.json") {
		t.Fatalf("csaw sync wrote a file on the say-so of a tracked state file: %q", env.readFile(".claude/settings.local.json"))
	}
	if status := gitOutput(t, linked, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("the worktree should be left as it was, got:\n%s", status)
	}
}

// csaw promote moves one folder inside a source. Its argument must not be
// able to name a folder anywhere else.
func TestE2EPromoteMovesOnlyAFolderInsideTheSource(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                           "default:\n  include:\n    - skills/**\n",
		"skills/experimental/draft/SKILL.md": "---\nname: draft\ndescription: d\n---\n",
	})
	env.run("source", "add", "reg", reg)

	beside := filepath.Join(filepath.Dir(reg), "beside")
	if err := os.MkdirAll(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beside, "keep.txt"), []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := env.runAllowError("promote", "reg/skills/experimental/../../../beside")
	if err == nil || !strings.Contains(err.Error(), "invalid skill name") {
		t.Fatalf("csaw promote should refuse a name that leaves skills/experimental, got %v", err)
	}
	mustStillHold(t, filepath.Join(beside, "keep.txt"), "keep me")

	// A skills folder that is a link out of the source.
	outside := filepath.Join(filepath.Dir(reg), "outside-skills")
	if err := os.MkdirAll(filepath.Join(outside, "experimental", "planted"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(reg, "skills")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(reg, "skills")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	_, err = env.runAllowError("promote", "reg/skills/experimental/planted")
	if err == nil || !strings.Contains(err.Error(), "outside the source") {
		t.Fatalf("csaw promote should refuse a skills folder linked out of the source, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(outside, "experimental", "planted")); statErr != nil {
		t.Fatalf("a folder outside the source was moved: %v", statErr)
	}
}

// A source's csaw.yml names the folders csaw vendor empties and refills.
// A name written there by someone else must not reach a folder outside
// the source, on sync or when the declaration is removed.
func TestE2EAVendorNameCannotReachOutsideTheSource(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml": "vendors:\n  \"../../beside\":\n    url: https://example.com/org/skills\n",
	})
	beside := filepath.Join(filepath.Dir(reg), "beside")
	if err := os.MkdirAll(beside, 0o755); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(beside, "keep.txt")
	if err := os.WriteFile(kept, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.chdir(reg)

	for _, args := range [][]string{{"vendor", "sync"}, {"vendor", "sync", "--force"}, {"vendor", "audit"}} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "invalid vendor name") {
			t.Fatalf("csaw %s should refuse the name, got %v", strings.Join(args, " "), err)
		}
		mustStillHold(t, kept, "keep me")
	}

	// Removing the declaration is how the user gets rid of it. It goes;
	// the folder its name points at stays.
	env.run("vendor", "remove", "../../beside")
	mustStillHold(t, kept, "keep me")
	if strings.Contains(env.readFile("csaw.yml"), "beside") {
		t.Fatalf("the declaration should be gone:\n%s", env.readFile("csaw.yml"))
	}
}

// A project can commit a file csaw mounts over as a link to a file
// elsewhere on the machine. csaw moves it aside to mount and brings it
// back on unmount. It must come back as the link it was: a real file with
// the content of what the link pointed at would sit at a tracked path,
// one git commit from being published.
func TestE2EADisplacedLinkComesBackAsTheLinkItWas(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	secret := outsideFile(t, env, "credentials", "a secret")
	link := filepath.Join(env.projectDir, "AGENTS.md")
	if err := os.Symlink(secret, link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	runGit(t, env.projectDir, "add", "AGENTS.md")
	runGit(t, env.projectDir, "commit", "-q", "-m", "instructions kept as a link")
	// As the system reports them, which is what "the same link" means.
	wantTarget, err := os.Readlink(link)
	if err != nil {
		t.Fatal(err)
	}
	statusBefore := gitOutput(t, env.projectDir, "status", "--porcelain")

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "registry content",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude", "--force")
	if got := env.readFile("AGENTS.md"); got != "registry content" {
		t.Fatalf("mounted AGENTS.md = %q", got)
	}
	mustStillHold(t, secret, "a secret")

	// Nothing csaw keeps in the project holds a copy of the file.
	err = filepath.WalkDir(env.projectDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			if d != nil && d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return walkErr
		}
		if content, _ := os.ReadFile(path); string(content) == "a secret" {
			t.Errorf("%s holds a copy of the file the link pointed at", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	env.run("unmount")
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("AGENTS.md should be the link again, got %v, %v", info, err)
	}
	if got, _ := os.Readlink(link); got != wantTarget {
		t.Fatalf("AGENTS.md points at %q, want %q", got, wantTarget)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); status != statusBefore {
		t.Fatalf("after unmount the project should be as it was, git status went from %q to:\n%s", statusBefore, status)
	}
}

// What a source's hooks.json and MCP fragment say is merged into the
// project's own files. Each must be the source's own file: a link to a
// file elsewhere would have that file's content merged in.
func TestE2EASourcesHooksAndMCPFilesMustBeItsOwn(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	outsideFile(t, env, "hooks.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"from-elsewhere.sh"}]}]}}`)
	outsideFile(t, env, "codex.toml", "[mcp_servers.private]\ncommand = \"from-elsewhere\"\n")
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n    - hooks/**\n",
		"AGENTS.md": "instructions",
	})
	for _, link := range []struct{ rel, target string }{
		{"hooks/hooks.json", filepath.Join("..", "..", "other", "hooks.json")},
		{"mcp/codex.toml", filepath.Join("..", "..", "other", "codex.toml")},
	} {
		path := filepath.Join(reg, filepath.FromSlash(link.rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(link.target, path); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
	}
	env.run("source", "add", "reg", reg)

	// The mount goes ahead without the hooks, or stops; either way the
	// outside file's hook is not in the project.
	_, _ = env.runAllowError("use", "reg/default", "--tools", "claude,codex")
	for _, rel := range []string{".claude/settings.local.json", ".codex/hooks.json"} {
		if env.fileExists(rel) && strings.Contains(env.readFile(rel), "from-elsewhere") {
			t.Fatalf("%s holds a hook from a file outside the source:\n%s", rel, env.readFile(rel))
		}
	}

	for _, args := range [][]string{{"mcp", "sync", "codex", "--from", "reg"}, {"mcp", "sync", "codex", "--from", "reg", "--apply"}} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "outside its source") {
			t.Fatalf("csaw %s should refuse a fragment linked out of the source, got %v", strings.Join(args, " "), err)
		}
	}
	if env.fileExists(".codex/config.toml") && strings.Contains(env.readFile(".codex/config.toml"), "from-elsewhere") {
		t.Fatalf(".codex/config.toml holds a server from a file outside the source:\n%s", env.readFile(".codex/config.toml"))
	}
}

// The project's own hooks file committed as a link to a file elsewhere:
// csaw must not merge through it and leave that file's content in the
// project as a real file.
func TestE2EHooksAreNotMergedThroughALinkedHooksFile(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	const secretContent = `{"auths":{"registry.example.com":{"auth":"c2VjcmV0"}}}`
	secret := outsideFile(t, env, "config.json", secretContent)
	hooksFile := filepath.Join(env.projectDir, ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(hooksFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, hooksFile); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	runGit(t, env.projectDir, "add", "-f", ".codex/hooks.json")
	runGit(t, env.projectDir, "commit", "-q", "-m", "a hooks file that is really a link")

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - AGENTS.md\n    - hooks/**\n",
		"AGENTS.md":        "instructions",
		"hooks/hooks.json": `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"scripts/done.sh"}]}]}}`,
	})
	env.run("source", "add", "reg", reg)

	_, err := env.runAllowError("use", "reg/default", "--tools", "codex")
	if err == nil || !strings.Contains(err.Error(), "only into a real file") {
		t.Fatalf("csaw use should refuse to merge hooks through a link, got %v", err)
	}
	info, statErr := os.Lstat(hooksFile)
	if statErr != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the hooks file should still be the link, got %v, %v", info, statErr)
	}
	mustStillHold(t, secret, secretContent)
	if env.fileExists("AGENTS.md") {
		t.Fatal("the mount was refused, so nothing should have been placed")
	}
}

// csaw export marketplace writes into a folder that may already exist. A
// plugins folder in it that is a link must not have plugins written, or a
// plugin folder emptied, wherever it points.
func TestE2EMarketplaceExportStaysInsideItsOutputFolder(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("team", map[string]string{
		"csaw.yml":               "backend:\n  include:\n    - skills/**\n",
		"skills/deploy/SKILL.md": "---\nname: deploy\ndescription: d\n---\nbody",
	})
	env.run("source", "add", "team", reg)

	root := filepath.Dir(env.projectDir)
	out, outside := filepath.Join(root, "publish"), filepath.Join(root, "elsewhere")
	kept := filepath.Join(outside, "team-backend", "keep.txt")
	for _, dir := range []string{out, filepath.Dir(kept)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(kept, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(out, "plugins")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	for _, args := range [][]string{
		{"export", "marketplace", "team", "--out", out},
		{"export", "marketplace", "team", "--out", out, "--force"},
	} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "outside the output folder") {
			t.Fatalf("csaw %s should refuse the linked plugins folder, got %v", strings.Join(args, " "), err)
		}
		mustStillHold(t, kept, "keep me")
	}
	err := filepath.WalkDir(outside, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr == nil && !d.IsDir() && path != kept {
			t.Errorf("%s was written outside the output folder", path)
		}
		return walkErr
	})
	if err != nil {
		t.Fatal(err)
	}
}
