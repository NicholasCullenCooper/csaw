package main

import (
	"strings"
	"testing"
)

// csaw update reads the sources as they are on this machine and fetches
// nothing. Someone who expects it to fetch was told "all mounted files are
// already up to date" while the remote had a newer version, with no word
// of csaw pull.
func TestE2EUpdateSaysItReadTheSourcesAsThisMachineHasThem(t *testing.T) {
	env := newE2EEnv(t)
	work, _, _ := env.teamProject()
	env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "rule v2")

	out := env.said("update")
	if !strings.Contains(out, "already up to date") || !strings.Contains(out, "csaw pull") {
		t.Fatalf("csaw update before a pull does not say where newer versions come from:\n%s", out)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("csaw update fetched: the rule is %q", got)
	}

	env.run("pull")
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("csaw update after a pull left the rule at %q", got)
	}

	// A pinned source stays at its ref, so there is nothing to send
	// anyone to csaw pull for.
	env.run("pin", "team@main")
	if out := env.said("update"); !strings.Contains(out, "already up to date") || strings.Contains(out, "csaw pull") {
		t.Errorf("csaw update of a pinned source:\n%s", out)
	}
}

// A source that is a folder of the user's own has nothing to fetch.
func TestE2EUpdateOfAFolderSourceDoesNotSpeakOfPulling(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "mine", reg)
	env.run("use", "mine/default")
	if out := env.said("update"); !strings.Contains(out, "already up to date") || strings.Contains(out, "csaw pull") {
		t.Fatalf("csaw update of a folder source:\n%s", out)
	}
}
