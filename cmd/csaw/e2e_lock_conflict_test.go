package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// conflictedTeamProject sets up what two teammates do to each other: each
// moves the project's context on a branch, and git cannot merge the two
// locks. It returns the lock as git left it.
func conflictedTeamProject(t *testing.T, env *e2eEnv) string {
	t.Helper()
	work, _, _ := env.teamProject()

	runGit(t, env.projectDir, "checkout", "-q", "-b", "other")
	env.pushSource(work, map[string]string{"rules/go.md": "rule from the other branch"}, "the other branch's rule")
	env.run("pull")
	env.run("update")
	runGit(t, env.projectDir, "commit", "-q", "-am", "context on the other branch")

	runGit(t, env.projectDir, "checkout", "-q", "main")
	env.run("sync")
	env.pushSource(work, map[string]string{"rules/go.md": "rule from main"}, "main's rule")
	env.run("pull")
	env.run("update")
	runGit(t, env.projectDir, "commit", "-q", "-am", "context on main")

	merge := exec.Command("git", "merge", "other")
	merge.Dir = env.projectDir
	if out, err := merge.CombinedOutput(); err == nil {
		t.Fatalf("git merged the two locks, and this test needs it not to:\n%s", out)
	}
	conflicted := env.readFile(".csaw/lock.yml")
	if !strings.Contains(conflicted, "<<<<<<< ") || !strings.Contains(conflicted, ">>>>>>> ") {
		t.Fatalf("the lock has no conflict markers after the merge:\n%s", conflicted)
	}
	return conflicted
}

// A lock git could not merge is named as that by every command that reads
// it, and no command writes a new lock over it. Before this was refused,
// csaw use wrote one from scratch: on a machine with no tools set that
// dropped the team's Claude Code files from the lock without a word.
func TestE2EALockGitCouldNotMergeIsNamedAndLeftAsItIs(t *testing.T) {
	env := newE2EEnv(t)
	conflicted := conflictedTeamProject(t, env)

	for _, args := range [][]string{
		{"use", "team/backend"},
		{"use", "team/backend", "--tools", "claude,codex"},
		{"use", "team/backend", "--dry-run"},
		{"mount", "--profile", "team/backend"},
		{"update"},
		{"update", "--dry-run"},
		{"pin", "team@main"},
		{"unpin", "team"},
		{"sync"},
		{"status"},
		{"check"},
		{"audit"},
		{"audit", "--lock"},
		{"verify"},
		{"lock", "digest"},
	} {
		name := strings.Join(args, " ")
		_, err := env.runAllowError(args...)
		if err == nil {
			t.Errorf("csaw %s went ahead with a lock git could not merge", name)
			continue
		}
		for _, want := range []string{"could not merge", "git checkout --theirs .csaw/lock.yml"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("csaw %s does not say %q: %v", name, want, err)
			}
		}
	}

	if got := env.readFile(".csaw/lock.yml"); got != conflicted {
		t.Fatalf("a command wrote over the lock git is waiting on:\n%s", got)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule from main" {
		t.Fatalf("the mounted rule changed under a lock nobody has settled: %q", got)
	}
	for _, rel := range []string{"CLAUDE.md", "AGENTS.md", ".claude/skills/demo/SKILL.md", ".agents/skills/demo/SKILL.md"} {
		if !env.fileExists(rel) {
			t.Errorf("%s was taken out under a lock nobody has settled", rel)
		}
	}

	doc, err := env.jsonRun("use", "team/backend")
	if exitCode(err) != 1 || at(doc, "ok") != false || at(doc, "error", "code") != "lock.conflict" || at(doc, "error", "class") != "failed" {
		t.Fatalf("csaw use --json = exit %d, %v; want exit 1 and the code lock.conflict", exitCode(err), doc)
	}

	// The way out the message gives is the one that works.
	runGit(t, env.projectDir, "checkout", "--theirs", ".csaw/lock.yml")
	runGit(t, env.projectDir, "add", ".csaw/lock.yml")
	env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule from the other branch" {
		t.Fatalf("after taking the other side, csaw sync mounted %q", got)
	}
	env.run("verify")
}

// Taking the mount out must always work, a merge in progress included, and
// it leaves the lock for the person to settle.
func TestE2EUnmountWorksUnderALockGitCouldNotMerge(t *testing.T) {
	env := newE2EEnv(t)
	conflicted := conflictedTeamProject(t, env)

	env.run("unmount")
	for _, rel := range []string{"CLAUDE.md", "AGENTS.md", ".claude/rules/go.md"} {
		if env.fileExists(rel) {
			t.Errorf("%s is still mounted after csaw unmount", rel)
		}
	}
	if got := env.readFile(".csaw/lock.yml"); got != conflicted {
		t.Fatalf("csaw unmount changed the lock git is waiting on:\n%s", got)
	}
}

// A lock that is not a lock at all (edited by hand into something else) is
// still written again by csaw use, which is how such a lock is repaired.
// csaw now says that it did, and for which tools, because what the old
// lock said is gone with it.
func TestE2EUseSaysWhenItWritesAgainALockItCouldNotRead(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()

	if err := os.WriteFile(filepath.Join(env.projectDir, ".csaw", "lock.yml"), []byte("version: 1\ntools: [claude\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := env.said("use", "team/backend", "--tools", "claude,codex")
	for _, want := range []string{".csaw/lock.yml could not be read", "written again", "claude, codex", "git diff .csaw/lock.yml"} {
		if !strings.Contains(out, want) {
			t.Errorf("csaw use does not say %q after writing over a lock it could not read:\n%s", want, out)
		}
	}
	env.run("verify")

	// A lock it could read is written without that note.
	if out := env.said("use", "team/backend", "--tools", "claude,codex"); strings.Contains(out, "could not be read") {
		t.Fatalf("csaw use says the lock could not be read when it could:\n%s", out)
	}
}
