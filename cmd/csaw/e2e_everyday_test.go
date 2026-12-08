package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A source's checkout and its remote each hold a commit the other lacks:
// someone committed in the checkout, or the remote's history was rewritten.
// csaw moves nothing and gives the way out for each case, whether the
// source was named or every source was pulled. Pulling them all used to
// say only that the source had diverged.
func TestE2EPullOfADivergedSourceGivesBothWaysOutAndMovesNothing(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{"AGENTS.md": "one"})
	env.run("source", "add", "team", url)
	checkout := filepath.Join(env.csawHome, "sources", "team")

	if err := os.WriteFile(filepath.Join(checkout, "AGENTS.md"), []byte("committed here"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, checkout, "commit", "-q", "-am", "a commit made in the checkout")
	env.pushSource(work, map[string]string{"AGENTS.md": "pushed by a teammate"}, "a commit on the remote")
	before := gitOutput(t, checkout, "rev-parse", "HEAD")

	for _, args := range [][]string{{"pull"}, {"pull", "team"}} {
		out := env.said(args...)
		for _, want := range []string{
			"team has diverged (1 local, 1 remote commits)",
			"git pull --rebase, then csaw push team",
			"git reset --hard origin/main, which drops the commit that is only there",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("csaw %s should say %q:\n%s", strings.Join(args, " "), want, out)
			}
		}
		if _, err := env.runAllowError(args...); err == nil {
			t.Errorf("csaw %s reported success for a source it could not pull", strings.Join(args, " "))
		}
	}
	if after := gitOutput(t, checkout, "rev-parse", "HEAD"); after != before {
		t.Errorf("pull moved a diverged checkout from %s to %s", before, after)
	}
	if got, err := os.ReadFile(filepath.Join(checkout, "AGENTS.md")); err != nil || string(got) != "committed here" {
		t.Errorf("the checkout's file is %q (%v), want it left as committed there", got, err)
	}
}

func TestShellQuoteWrapsOnlyWhatAShellWouldSplit(t *testing.T) {
	for path, want := range map[string]string{
		"/home/dev/.csaw/sources/team":      "/home/dev/.csaw/sources/team",
		`C:\Users\dev\.csaw\sources\team`:   `C:\Users\dev\.csaw\sources\team`,
		"/home/dev/my sources/team":         `"/home/dev/my sources/team"`,
		`C:\Users\A Dev\.csaw\sources\team`: `"C:\Users\A Dev\.csaw\sources\team"`,
		"/home/dev/it's here/team":          `"/home/dev/it's here/team"`,
		"/home/dev/cost $5/team":            `'/home/dev/cost $5/team'`,
		"/home/dev/it's $5/team":            `'/home/dev/it'\''s $5/team'`,
	} {
		if got := shellQuote(path); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", path, got, want)
		}
	}
}

// Every mounted file is what its source holds, and the committed lock
// describes an older mount: the branch that moved the lock is not the one
// checked out. status and audit said so while check said only that the
// files were healthy.
func TestE2ECheckSaysWhenTheLockDescribesAnotherMount(t *testing.T) {
	env := newE2EEnv(t)
	work, _, _ := env.teamProject()
	const note = "describes a different mount"
	if out := env.said("check"); strings.Contains(out, note) {
		t.Fatalf("check speaks of a different mount when the lock matches:\n%s", out)
	}

	env.pushSource(work, map[string]string{"AGENTS.md": "instructions, second version"}, "second version")
	env.run("pull")
	env.run("update")
	// Back to the lock as committed, with the newer files still mounted.
	runGit(t, env.projectDir, "checkout", "-q", "--", ".csaw/lock.yml")

	out, err := env.runAllowError("check")
	if err != nil {
		t.Fatalf("check failed with every file healthy: %v", err)
	}
	out += printed(t, func() { env.run("check") })
	for _, want := range []string{"files healthy", ".csaw/lock.yml " + note, "csaw sync restores what it describes", "csaw update moves it to this"} {
		if !strings.Contains(out, want) {
			t.Errorf("check should say %q:\n%s", want, out)
		}
	}

	env.run("sync", "--yes")
	if out := env.said("check"); strings.Contains(out, note) {
		t.Errorf("check still speaks of a different mount after sync:\n%s", out)
	}
}

// csaw audit --init writes a policy with every list empty. Until one is
// filled in the audit has nothing to check against it, and it passed
// without a word, --strict included.
func TestE2EAuditSaysWhenThePolicyItWroteSetsNoRules(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()

	// The team's project has a policy already; --force puts the starter in its place.
	if out := env.run("audit", "--init", "--force"); !strings.Contains(out, "sets no rules yet") {
		t.Errorf("audit --init should say the policy it wrote sets no rules:\n%s", out)
	}
	if out := env.said("audit"); !strings.Contains(out, "policy.empty") {
		t.Errorf("audit should warn that the policy sets no rules:\n%s", out)
	}
	if _, err := env.runAllowError("audit", "--strict"); err == nil {
		t.Error("audit --strict passed against a policy that checks nothing")
	}
	if _, err := env.runAllowError("audit", "--lock", "--strict"); err == nil {
		t.Error("audit --lock --strict passed against a policy that checks nothing")
	}

	writeProjectFile(t, env, ".csaw/policy.yml", "blocked_kinds: [hooks]\n")
	if out := env.said("audit"); strings.Contains(out, "policy.empty") {
		t.Errorf("a policy with a rule was called empty:\n%s", out)
	}
}
