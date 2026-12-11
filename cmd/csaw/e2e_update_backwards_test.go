package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// onMachine moves the test to a machine it has been on before: that
// machine's csaw home and its clone of the project.
func (e *e2eEnv) onMachine(csawHome string, project string) {
	e.t.Helper()
	e.csawHome = csawHome
	os.Setenv("CSAW_HOME", csawHome)
	e.chdir(project)
}

// A teammate has a commit of their own in csaw's checkout of the source,
// and has not pushed it. The author moves a rule on and commits the lock.
// csaw sync gives the teammate the new rule without touching the checkout,
// which still has the old one. That checkout is not ahead of the mount, so
// csaw update must not copy the old rule back in and point the lock at the
// teammate's commit, which is what it did; status and check must not call
// the old rule the newer version and send the teammate to csaw update.
func TestE2EUpdateDoesNotTakeAProjectBackToAnOlderCheckout(t *testing.T) {
	env := newE2EEnv(t)
	authorHome, authorProject := env.csawHome, env.projectDir
	work, _, _ := env.teamProject()

	env.teammate("teammate", authorProject)
	teammateHome, teammateProject := env.csawHome, env.projectDir
	env.run("sync", "--yes")
	checkout := filepath.Join(env.csawHome, "sources", "team")
	writeFile(t, filepath.Join(checkout, "rules", "mine.md"), "a rule of the teammate's own")
	runGit(t, checkout, "add", "-A")
	runGit(t, checkout, "commit", "-q", "-m", "a rule of my own, not pushed")
	ownCommit := gitOutput(t, checkout, "rev-parse", "HEAD")

	env.onMachine(authorHome, authorProject)
	newest := env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "rule v2")
	env.run("pull")
	env.run("update")
	runGit(t, env.projectDir, "commit", "-q", "-am", "move the context on")

	env.onMachine(teammateHome, teammateProject)
	runGit(t, env.projectDir, "pull", "-q", "origin", "main")
	env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("csaw sync mounted %q, not the locked rule", got)
	}
	if got := gitOutput(t, checkout, "rev-parse", "HEAD"); got != ownCommit {
		t.Fatalf("csaw sync moved a checkout that has a commit of its own: %s", got)
	}
	locked := env.readFile(".csaw/lock.yml")

	// What the checkout has for the rule is the old version, and csaw
	// says where the difference comes from and what settles it.
	status := env.said("status")
	if strings.Contains(status, "newer in source") || strings.Contains(status, "csaw update moves the project") {
		t.Errorf("csaw status calls an older checkout newer:\n%s", status)
	}
	for _, want := range []string{"does not include", "csaw pull team"} {
		if !strings.Contains(status, want) {
			t.Errorf("csaw status does not say %q:\n%s", want, status)
		}
	}
	check := env.said("check")
	if strings.Contains(check, "newer in source") || strings.Contains(check, "newer version in their source") {
		t.Errorf("csaw check calls an older checkout newer:\n%s", check)
	}
	if !strings.Contains(check, "csaw pull team") {
		t.Errorf("csaw check does not say to bring the checkout up to date:\n%s", check)
	}
	var flagged bool
	for _, source := range env.statusReport().Sources {
		if source.Name == "team" {
			flagged = source.LacksMountedCommit
		}
	}
	if !flagged {
		t.Errorf("csaw status --json does not set lacks_mounted_commit for team")
	}
	if raw := env.run("status", "--json"); !strings.Contains(raw, `"lacks_mounted_commit": true`) {
		t.Errorf("csaw status --json does not carry lacks_mounted_commit:\n%s", raw)
	}

	for _, args := range [][]string{{"update"}, {"update", "--dry-run"}} {
		name := strings.Join(args, " ")
		_, err := env.runAllowError(args...)
		if err == nil {
			t.Fatalf("csaw %s went ahead from a checkout that does not hold the mounted commit", name)
		}
		for _, want := range []string{newest[:12], ownCommit[:12], "does not include that commit", "csaw pull team", "csaw use team/backend"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("csaw %s does not say %q: %v", name, want, err)
			}
		}
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("csaw update put the older rule back: %q", got)
	}
	if got := env.readFile(".csaw/lock.yml"); got != locked {
		t.Fatalf("csaw update rewrote the lock it refused to move:\n%s", got)
	}
	doc, err := env.jsonRun("update")
	if exitCode(err) != 1 || at(doc, "error", "code") != "source.behind_mount" || at(doc, "error", "class") != "failed" {
		t.Fatalf("csaw update --json = exit %d, %v; want exit 1 and the code source.behind_mount", exitCode(err), doc)
	}

	// The teammate puts their commit on top of the remote's, which is
	// what csaw pull tells them how to do. The checkout then holds the
	// mounted commit, and the update goes forward: the newer rule stays
	// and their own rule arrives.
	runGit(t, checkout, "pull", "-q", "--rebase", "origin", "main")
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("after the checkout was brought up to date, the rule is %q", got)
	}
	if status := env.said("status"); strings.Contains(status, "does not include") {
		t.Errorf("csaw status still says the checkout lacks the mounted commit:\n%s", status)
	}
}

// The other way a checkout stops holding the mounted commit is the
// source's own author rewriting a commit nobody else has: amending it,
// say. What the checkout holds then is the newer version, and an update
// follows it as it always has.
func TestE2EUpdateFollowsACheckoutWhoseAuthorAmendedAnUnpushedCommit(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "team", url)
	checkout := filepath.Join(env.csawHome, "sources", "team")

	writeFile(t, filepath.Join(checkout, "rules", "go.md"), "a draft of rule v2")
	runGit(t, checkout, "commit", "-q", "-am", "draft")
	env.run("use", "team/backend", "--tools", "claude")

	writeFile(t, filepath.Join(checkout, "rules", "go.md"), "rule v2")
	runGit(t, checkout, "commit", "-q", "--amend", "-am", "rule v2")

	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("csaw update left %q after the author amended their commit", got)
	}
}
