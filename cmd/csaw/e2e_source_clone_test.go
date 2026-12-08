package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// teamCheckout adds a remote source named team, mounts its profile, and
// returns the working copy that pushes to its remote and csaw's own
// checkout of it.
func teamCheckout(env *e2eEnv) (work string, checkout string) {
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "go v1",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/default", "--tools", "claude")
	return work, filepath.Join(env.csawHome, "sources", "team")
}

func writeIn(t *testing.T, dir string, rel string, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// csaw source clone puts a clone of your own in the place of csaw's
// checkout and removes the checkout. It removed it whatever was in it: a
// commit made there and never pushed, an edit not committed, a stash. Each
// was gone for good, and the command said "cloned".
func TestE2ESourceCloneLeavesACheckoutThatHoldsWorkNowhereElse(t *testing.T) {
	for name, tc := range map[string]struct {
		leave func(t *testing.T, checkout string)
		says  string
	}{
		"an edit not committed": {
			leave: func(t *testing.T, checkout string) { writeIn(t, checkout, "rules/go.md", "go, edited here") },
			says:  "1 file(s) not committed",
		},
		"a commit not pushed": {
			leave: func(t *testing.T, checkout string) {
				writeIn(t, checkout, "rules/go.md", "go, committed here")
				runGit(t, checkout, "commit", "-q", "-am", "only here")
			},
			says: "1 commit(s) not pushed",
		},
		"a commit on another branch": {
			leave: func(t *testing.T, checkout string) {
				runGit(t, checkout, "checkout", "-q", "-b", "side")
				writeIn(t, checkout, "rules/side.md", "side")
				runGit(t, checkout, "add", "-A")
				runGit(t, checkout, "commit", "-q", "-m", "on a branch of its own")
				runGit(t, checkout, "checkout", "-q", "main")
			},
			says: "1 commit(s) not pushed",
		},
		"a stash": {
			leave: func(t *testing.T, checkout string) {
				writeIn(t, checkout, "rules/go.md", "go, set aside")
				runGit(t, checkout, "stash", "-q")
			},
			says: "1 stash(es)",
		},
	} {
		t.Run(name, func(t *testing.T) {
			env := newE2EEnv(t)
			_, checkout := teamCheckout(env)
			tc.leave(t, checkout)
			target := filepath.Join(filepath.Dir(env.projectDir), "my-team")

			_, err := env.runAllowError("source", "clone", "team", target)
			if err == nil {
				t.Fatal("source clone went ahead over a checkout that holds work nowhere else")
			}
			for _, want := range []string{"holds work that is nowhere else", tc.says, checkout} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("refusal should say %q:\n%v", want, err)
				}
			}
			if _, err := os.Stat(filepath.Join(checkout, ".git")); err != nil {
				t.Errorf("the checkout is gone: %v", err)
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Errorf("a clone was made although the command refused (stat error = %v)", err)
			}
			if out := env.run("source", "list"); !strings.Contains(out, "(remote)") {
				t.Errorf("the source should still be the remote one:\n%s", out)
			}
		})
	}
}

// With nothing of its own in the checkout the clone takes its place, and
// what was mounted from the checkout is named: a mount record gives the
// file it came from by path, and that path is gone.
func TestE2ESourceCloneSaysMountedFilesNameTheCheckoutItReplaced(t *testing.T) {
	env := newE2EEnv(t)
	_, checkout := teamCheckout(env)
	target := filepath.Join(filepath.Dir(env.projectDir), "my-team")

	out := env.said("source", "clone", "team", target)
	for _, want := range []string{"cloned team", "3 files mounted here came from the checkout this replaced", "csaw use team/default mounts from the clone"} {
		if !strings.Contains(out, want) {
			t.Errorf("source clone should say %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(checkout); !os.IsNotExist(err) {
		t.Errorf("csaw's checkout should be gone once the clone has its place (stat error = %v)", err)
	}
	if _, err := os.Stat(filepath.Join(target, "rules", "go.md")); err != nil {
		t.Errorf("the clone should hold the source: %v", err)
	}
	if out := env.run("source", "list"); !strings.Contains(out, "(local)") || !strings.Contains(out, "my-team") {
		t.Errorf("the source should now be the clone:\n%s", out)
	}

	env.run("use", "team/default", "--tools", "claude")
	if _, err := env.runAllowError("check"); err != nil {
		t.Errorf("check after mounting from the clone: %v", err)
	}
}

// A project that pins the source mounts from a worktree under csaw's
// checkout, so an edit there goes with the checkout too. And once the
// source is a folder of your own the pin is on record and not in force:
// csaw status said "pinned to v1" over files from the folder's branch.
func TestE2ESourceCloneCountsAPinsWorktreeAndStatusSaysThePinIsNotInForce(t *testing.T) {
	env := newE2EEnv(t)
	work, checkout := teamCheckout(env)
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	env.pushSource(work, map[string]string{"rules/py.md": "py, after v1"}, "after v1")
	env.run("pull")
	env.run("pin", "team@v1")
	env.run("use", "team/default", "--tools", "claude")

	worktrees, err := filepath.Glob(filepath.Join(checkout, ".worktrees", "*"))
	if err != nil || len(worktrees) != 1 {
		t.Fatalf("expected one pin worktree, got %v (%v)", worktrees, err)
	}
	writeIn(t, worktrees[0], "rules/go.md", "go, edited in the pinned files")
	target := filepath.Join(filepath.Dir(env.projectDir), "my-team")

	_, err = env.runAllowError("source", "clone", "team", target)
	if err == nil {
		t.Fatal("source clone went ahead over a pin's worktree with an edit in it")
	}
	if !strings.Contains(err.Error(), "1 file(s) not committed") || !strings.Contains(err.Error(), filepath.Base(worktrees[0])) {
		t.Errorf("refusal should count the edit and name the worktree it is in:\n%v", err)
	}

	runGit(t, worktrees[0], "checkout", "-q", "--", "rules/go.md")
	out := env.said("source", "clone", "team", target)
	if !strings.Contains(out, "1 project pins team") || !strings.Contains(out, "csaw unpin team") {
		t.Errorf("source clone should say a project pins the source and how to drop the pin:\n%s", out)
	}

	env.run("use", "team/default", "--tools", "claude")
	status := env.said("status")
	if !strings.Contains(status, "the pin is not in force") || !strings.Contains(status, "csaw unpin team") {
		t.Errorf("status should say the pin is not in force:\n%s", status)
	}
	if strings.Contains(status, "team@v1") {
		t.Errorf("status still shows the source as pinned:\n%s", status)
	}
	if out := env.run("status", "--json"); !strings.Contains(out, `"pin_ignored": true`) {
		t.Errorf("status --json should carry pin_ignored:\n%s", out)
	}
	// The files are the folder's, with the rule added after v1.
	if _, err := os.Stat(filepath.Join(env.projectDir, ".claude", "rules", "py.md")); err != nil {
		t.Errorf("a local source mounts as the folder stands: %v", err)
	}

	env.run("unpin", "team")
	if status := env.said("status"); strings.Contains(status, "not in force") {
		t.Errorf("status speaks of a pin after unpin:\n%s", status)
	}
}

// csaw source remove takes the source out of the configuration and nothing
// else, and said only "removed".
func TestE2ESourceRemoveSaysWhatItLeaves(t *testing.T) {
	env := newE2EEnv(t)
	_, checkout := teamCheckout(env)

	out := env.said("source", "remove", "team")
	for _, want := range []string{"removed source", "checkout of it is left at " + checkout, "files mounted from team in a project stay where they are until csaw unmount"} {
		if !strings.Contains(out, want) {
			t.Errorf("source remove should say %q:\n%s", want, out)
		}
	}
	if _, err := os.Stat(filepath.Join(checkout, ".git")); err != nil {
		t.Errorf("source remove should leave the checkout: %v", err)
	}
	if _, err := os.Stat(filepath.Join(env.projectDir, "AGENTS.md")); err != nil {
		t.Errorf("source remove should leave what is mounted: %v", err)
	}
}

// A push the remote refuses leaves the change as a commit in the checkout.
// The next csaw push found nothing to commit and said "nothing to push",
// so after the rebase csaw pull advises, the commit never left.
func TestE2EPushSendsACommitThatIsAlreadyMade(t *testing.T) {
	env := newE2EEnv(t)
	work, checkout := teamCheckout(env)
	env.pushSource(work, map[string]string{"rules/py.md": "py, a teammate's"}, "a teammate's rule")

	writeIn(t, checkout, "rules/go.md", "go, mine")
	_, err := env.runAllowError("push", "team", "-m", "Mine")
	if err == nil {
		t.Fatal("the remote has a commit the checkout lacks; the push should be refused")
	}
	for _, want := range []string{"is committed in " + checkout, "has not been pushed", "csaw pull team", "csaw push team"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("a refused push should say %q:\n%v", want, err)
		}
	}
	if got := gitOutput(t, checkout, "log", "-1", "--format=%s"); got != "Mine" {
		t.Fatalf("the change should be a commit in the checkout, got %q", got)
	}

	// The way csaw pull gives for commits of your own.
	runGit(t, checkout, "pull", "-q", "--rebase")
	out := env.said("push")
	if !strings.Contains(out, "pushed team, with 1 commit made in the checkout earlier") {
		t.Fatalf("csaw push should send the commit that is waiting, and say it did:\n%s", out)
	}
	runGit(t, work, "pull", "-q", "origin", "main")
	if got := gitOutput(t, work, "log", "-1", "--format=%s"); got != "Mine" {
		t.Errorf("the remote should have the commit, its newest is %q", got)
	}
	if out := env.said("push", "team"); !strings.Contains(out, "nothing to push in team") {
		t.Errorf("with the commit sent there is nothing to push:\n%s", out)
	}
}
