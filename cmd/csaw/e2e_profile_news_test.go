package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// said runs a csaw command and returns everything it printed: what the
// command wrote and csaw's own notes.
func (e *e2eEnv) said(args ...string) string {
	e.t.Helper()
	var returned string
	notes := printed(e.t, func() { returned, _ = e.runAllowError(args...) })
	return returned + notes
}

func teamSourceWithRules(env *e2eEnv) (work string) {
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "go v1",
		"rules/py.md": "py v1",
	})
	env.run("source", "add", "team", url)
	return work
}

// A teammate adds a rule to the profile, drops another, and changes a
// third. csaw update refreshed the third and said nothing of the first,
// and for the second csaw check kept saying to run csaw update, which
// leaves it where it is. Now each is named with the command that deals
// with it.
func TestE2EUpdateSaysWhatTheProfileGainedAndLost(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work := teamSourceWithRules(env)
	env.run("use", "team/default", "--tools", "claude")

	if err := os.Remove(filepath.Join(work, "rules", "py.md")); err != nil {
		t.Fatal(err)
	}
	env.pushSource(work, map[string]string{"rules/go.md": "go v2", "rules/ts.md": "ts v1"}, "gain ts, lose py, change go")
	env.run("pull")

	status := env.said("status")
	for _, want := range []string{"1 stale (csaw update)", "1 no longer in the source (csaw use team/default)"} {
		if !strings.Contains(status, want) {
			t.Errorf("csaw status does not say %q:\n%s", want, status)
		}
	}
	check := env.said("check")
	for _, want := range []string{"Refresh:", "No longer in the source:", "csaw use team/default"} {
		if !strings.Contains(check, want) {
			t.Errorf("csaw check does not say %q:\n%s", want, check)
		}
	}

	update := env.said("update")
	for _, want := range []string{
		"refreshed 1 mounted file",
		"1 new file in the source that profile team/default covers",
		".claude/rules/ts.md",
		"csaw use team/default mounts the profile as it is now",
		"No longer in the source:",
	} {
		if !strings.Contains(update, want) {
			t.Errorf("csaw update does not say %q:\n%s", want, update)
		}
	}
	if strings.Contains(update, "Refresh:") {
		t.Errorf("csaw update sends the user back to csaw update:\n%s", update)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "go v2" {
		t.Errorf("the changed rule holds %q", got)
	}
	if env.fileExists(".claude/rules/ts.md") {
		t.Error("csaw update mounted the new rule; it only says so")
	}

	// The file that is gone is no longer something csaw update is said to
	// fix, in either command.
	for _, args := range [][]string{{"check"}, {"status"}} {
		out := env.said(args...)
		if strings.Contains(out, "Refresh:") || strings.Contains(out, "(csaw update)") {
			t.Errorf("csaw %s still points at csaw update for a file that is gone from the source:\n%s", args[0], out)
		}
		if !strings.Contains(out, "csaw use team/default") {
			t.Errorf("csaw %s does not name the command that takes the file out:\n%s", args[0], out)
		}
	}

	// And that command does what was said.
	env.run("use", "team/default", "--tools", "claude")
	if got := env.readFile(".claude/rules/ts.md"); got != "ts v1" {
		t.Errorf("after csaw use the new rule holds %q", got)
	}
	if env.fileExists(".claude/rules/py.md") {
		t.Error("after csaw use the rule that is gone from the source is still mounted")
	}
	env.run("check")
	if again := env.said("update"); strings.Contains(again, "new file") {
		t.Errorf("with everything mounted csaw update still reports a new file:\n%s", again)
	}
}

// When a new file is all that changed, every mounted file is up to date
// and the update had nothing else to say.
func TestE2EUpdateWithNothingToRefreshStillNamesANewFile(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work := teamSourceWithRules(env)
	env.run("use", "team/default", "--tools", "claude,codex")

	env.pushSource(work, map[string]string{"rules/ts.md": "ts v1", "skills/review/SKILL.md": "---\nname: review\ndescription: Review a change.\n---\n"}, "gain ts and a skill the profile does not cover")
	env.run("pull")

	update := env.said("update")
	for _, want := range []string{"already up to date", "1 new file in the source", ".claude/rules/ts.md"} {
		if !strings.Contains(update, want) {
			t.Errorf("csaw update does not say %q:\n%s", want, update)
		}
	}
	if strings.Contains(update, "review") {
		t.Errorf("csaw update names a file the profile does not cover:\n%s", update)
	}
}

// What was left out when the mount was made is not news: a file the user
// excluded, one they unmounted by name, and a file of a source that is
// pinned to an older version.
func TestE2EUpdateDoesNotCallAFileNewThatWasLeftOutOnPurpose(t *testing.T) {
	t.Run("excluded", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		work := teamSourceWithRules(env)
		env.run("use", "team/default", "--tools", "claude", "--exclude", "rules/py.md")
		env.pushSource(work, map[string]string{"rules/go.md": "go v2"}, "change go")
		env.run("pull")
		if update := env.said("update"); strings.Contains(update, "new file") || !strings.Contains(update, "refreshed 1") {
			t.Errorf("csaw update after --exclude:\n%s", update)
		}
	})
	t.Run("unmounted by name", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		work := teamSourceWithRules(env)
		env.run("use", "team/default", "--tools", "claude")
		env.run("unmount", ".claude/rules/py.md")
		env.pushSource(work, map[string]string{"rules/go.md": "go v2"}, "change go")
		env.run("pull")
		if update := env.said("update"); strings.Contains(update, "new file") || !strings.Contains(update, "refreshed 1") {
			t.Errorf("csaw update after unmounting one file:\n%s", update)
		}
	})
	t.Run("skipped as a conflict", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		work := teamSourceWithRules(env)
		own := filepath.Join(env.projectDir, ".claude", "rules", "py.md")
		if err := os.MkdirAll(filepath.Dir(own), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(own, []byte("the project's own"), 0o644); err != nil {
			t.Fatal(err)
		}
		env.run("use", "team/default", "--tools", "claude", "--skip-conflicts")
		env.pushSource(work, map[string]string{"rules/go.md": "go v2"}, "change go")
		env.run("pull")
		if update := env.said("update"); strings.Contains(update, "new file") || !strings.Contains(update, "refreshed 1") {
			t.Errorf("csaw update after --skip-conflicts:\n%s", update)
		}
		if got := env.readFile(".claude/rules/py.md"); got != "the project's own" {
			t.Errorf("the project's own file holds %q", got)
		}
	})
	t.Run("pinned", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		work := teamSourceWithRules(env)
		runGit(t, work, "tag", "v1")
		runGit(t, work, "push", "-q", "origin", "v1")
		env.run("pin", "team@v1")
		env.run("use", "team/default", "--tools", "claude")
		env.pushSource(work, map[string]string{"rules/ts.md": "ts v1"}, "gain ts after v1")
		env.run("pull")
		if update := env.said("update"); strings.Contains(update, "new file") {
			t.Errorf("csaw update names a file the pinned version does not have:\n%s", update)
		}
	})
}

// A source of one's own, edited in place and not yet committed: the new
// file is new all the same.
func TestE2EUpdateNamesANewFileInALocalSourceNotYetCommitted(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("mine", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - rules/**\n",
		"rules/go.md": "go v1",
	})
	runGit(t, reg, "add", "-A")
	runGit(t, reg, "commit", "-q", "-m", "seed")
	env.run("source", "add", "mine", reg)
	env.run("use", "mine/default", "--tools", "claude")

	if err := os.WriteFile(filepath.Join(reg, "rules", "ts.md"), []byte("ts v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	update := env.said("update")
	for _, want := range []string{"1 new file in the source that profile mine/default covers", ".claude/rules/ts.md"} {
		if !strings.Contains(update, want) {
			t.Errorf("csaw update does not say %q:\n%s", want, update)
		}
	}
}

func TestMountAgainNamesEachProfileInOrder(t *testing.T) {
	cases := map[string][]string{
		"csaw use <profile>":    nil,
		"csaw use team/backend": {"team/backend"},
		"csaw use team/backend, then csaw use me/extras --keep": {"team/backend", "me/extras"},
	}
	for want, profiles := range cases {
		if got := mountAgain(profiles); got != want {
			t.Errorf("mountAgain(%v) = %q, want %q", profiles, got, want)
		}
	}
	if note := profileAdditionsNote([]string{"team/backend"}, nil); note != "" {
		t.Errorf("a note with nothing added: %q", note)
	}
	note := profileAdditionsNote([]string{"team/backend", "me/extras"}, []string{"a", "b"})
	for _, want := range []string{"2 new files", "the mounted profiles cover", "a, b", "csaw use team/backend, then csaw use me/extras --keep mounts the profiles as they are now"} {
		if !strings.Contains(note, want) {
			t.Errorf("note = %q, want it to say %q", note, want)
		}
	}
}

// Hooks merged from a hooks file the source no longer has, and a link to a
// source file that is gone, are not csaw update's either: it leaves both,
// and the advice is the same as for a copy.
func TestE2EWhatIsGoneFromTheSourceIsNeverSentToUpdate(t *testing.T) {
	t.Run("merged hooks", func(t *testing.T) {
		env := newE2EEnv(t)
		reg := env.createRegistry("reg", map[string]string{
			"csaw.yml":         "default:\n  include:\n    - AGENTS.md\n    - hooks/**\n",
			"AGENTS.md":        "instructions",
			"hooks/hooks.json": `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo done"}]}]}}`,
		})
		env.run("source", "add", "reg", reg)
		env.run("use", "reg/default", "--tools", "claude")
		if err := os.Remove(filepath.Join(reg, "hooks", "hooks.json")); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"status"}, {"check"}, {"update"}} {
			out := env.said(args...)
			if strings.Contains(out, "Refresh:") || strings.Contains(out, "(csaw update)") {
				t.Errorf("csaw %s points at csaw update for hooks whose file is gone:\n%s", args[0], out)
			}
			if !strings.Contains(out, "csaw use reg/default") {
				t.Errorf("csaw %s does not name the command that takes the hooks out:\n%s", args[0], out)
			}
		}
		env.run("use", "reg/default", "--tools", "claude")
		if env.fileExists(".claude/settings.json") && strings.Contains(env.readFile(".claude/settings.json"), "echo done") {
			t.Errorf("after csaw use the hook is still there:\n%s", env.readFile(".claude/settings.json"))
		}
		env.run("check")
	})
	t.Run("a link", func(t *testing.T) {
		if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
			t.Skip(reason)
		}
		env := newE2EEnv(t)
		reg := env.createRegistry("reg", map[string]string{
			"csaw.yml":    "default:\n  include:\n    - rules/**\n",
			"rules/go.md": "go",
			"rules/py.md": "py",
		})
		env.run("source", "add", "reg", reg)
		env.run("use", "reg/default", "--tools", "claude", "--mode", "symlink")
		if err := os.Remove(filepath.Join(reg, "rules", "py.md")); err != nil {
			t.Fatal(err)
		}
		// status, check and audit used to stop here with a bare error from
		// hashing the file that is gone.
		if out, err := env.runAllowError("status"); err != nil || !strings.Contains(out, "1 unhealthy (csaw check)") {
			t.Errorf("csaw status: err = %v\n%s", err, out)
		}
		if out, err := env.runAllowError("status", "--json"); err != nil || !strings.Contains(out, `"detail": "missing-source"`) {
			t.Errorf("csaw status --json: err = %v\n%s", err, out)
		}
		if out, err := env.runAllowError("audit"); err == nil || !strings.Contains(err.Error(), "audit found") || !strings.Contains(out, "its source file is gone") {
			t.Errorf("csaw audit: err = %v\n%s", err, out)
		}
		for _, args := range [][]string{{"check"}, {"update"}} {
			out := env.said(args...)
			if strings.Contains(out, "Refresh:") {
				t.Errorf("csaw %s points at csaw update for a link to a file that is gone:\n%s", args[0], out)
			}
			if !strings.Contains(out, "No longer in the source:") || !strings.Contains(out, "csaw use reg/default") {
				t.Errorf("csaw %s does not name the command that takes the link out:\n%s", args[0], out)
			}
		}
	})
}

// With a committed lock that matches the mount, a file gone from the source
// is on offer like a newer version: check exits zero, and names it for what
// it is with the command that moves the lock.
func TestE2ECheckUnderACommittedLockNamesWhatIsGoneFromTheSource(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work := teamSourceWithRules(env)
	env.run("use", "team/default", "--tools", "claude")
	env.commitLock()

	if err := os.Remove(filepath.Join(work, "rules", "py.md")); err != nil {
		t.Fatal(err)
	}
	env.pushSource(work, map[string]string{"rules/go.md": "go v2"}, "lose py, change go")
	env.run("pull")

	check, err := env.runAllowError("check")
	if err != nil {
		t.Fatalf("csaw check under a committed lock that matches: %v\n%s", err, check)
	}
	for _, want := range []string{
		".claude/rules/py.md no longer in the source",
		".claude/rules/go.md newer in source",
		"1 match the committed lock and have a newer version in their source; csaw update moves",
		"1 match the committed lock and are no longer in their source; csaw use team/default mounts without them",
	} {
		if !strings.Contains(check, want) {
			t.Errorf("csaw check does not say %q:\n%s", want, check)
		}
	}
	status := env.said("status")
	for _, want := range []string{"1 newer in source (csaw update moves the project and the lock)", "1 no longer in the source (csaw use team/default)"} {
		if !strings.Contains(status, want) {
			t.Errorf("csaw status does not say %q:\n%s", want, status)
		}
	}
}
