package main

import (
	"strings"
	"testing"
)

// teamSourceWithATag registers a team source whose tag v1 holds one rule
// and whose default branch has since changed it and gained another.
func teamSourceWithATag(t *testing.T, env *e2eEnv) {
	t.Helper()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - rules/**\n",
		"rules/go.md": "go v1",
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	env.pushSource(work, map[string]string{"rules/go.md": "go v2", "rules/py.md": "py v2"}, "second version")
	env.run("source", "add", "team", url)
}

// A pin says where the next mount reads from. Pinning under a mount left
// the files as the default branch had them, said "pinned team to v1", and
// status, check, and update all found nothing to do: only the guide said
// to mount again.
func TestE2EPinSaysWhatIsStillMountedFromBeforeIt(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	teamSourceWithATag(t, env)
	env.run("use", "team/default", "--tools", "claude")

	out := env.said("pin", "team@v1")
	for _, want := range []string{"pinned team to v1", "2 files mounted here from team were taken before the pin and stay as they are", "csaw use team/default mounts team at v1"} {
		if !strings.Contains(out, want) {
			t.Errorf("pin should say %q:\n%s", want, out)
		}
	}
	if got := env.readFile(".claude/rules/go.md"); got != "go v2" {
		t.Errorf("pin changed a mounted file: %q", got)
	}
	status := env.said("status")
	for _, want := range []string{"(team@v1)", "pinned to v1 at ", "(csaw use team/default mounts the pinned files)"} {
		if !strings.Contains(status, want) {
			t.Errorf("status should say %q:\n%s", want, status)
		}
	}

	env.run("use", "team/default", "--tools", "claude")
	if got := env.readFile(".claude/rules/go.md"); got != "go v1" {
		t.Errorf("after mounting at the pin the rule is %q, want the tag's", got)
	}
	status = env.said("status")
	if !strings.Contains(status, "(team@v1)") {
		t.Errorf("status should still name the pin:\n%s", status)
	}
	if strings.Contains(status, "mounts the pinned files") {
		t.Errorf("status still says to mount the pinned files after they were mounted:\n%s", status)
	}
}

// Pinned before anything is mounted, there is nothing from before the pin
// to speak of.
func TestE2EPinBeforeAMountSaysNothingOfOlderFiles(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	teamSourceWithATag(t, env)
	if out := env.said("pin", "team@v1"); strings.Contains(out, "before the pin") {
		t.Errorf("pin speaks of files from before it with nothing mounted:\n%s", out)
	}
	env.run("use", "team/default", "--tools", "claude")
	if out := env.said("pin", "team@v1"); strings.Contains(out, "before the pin") {
		t.Errorf("pinning again speaks of files from before the pin, and they were mounted from it:\n%s", out)
	}
}

// Unpin moves what was mounted to the default checkout and adds nothing.
// A file the default branch has and the pinned version did not is not
// mounted afterwards, and nothing said so: csaw update measures "new"
// against the commit on record, which unpin has just moved.
func TestE2EUnpinNamesWhatTheDefaultBranchHasThatThePinDidNot(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	teamSourceWithATag(t, env)
	env.run("pin", "team@v1")
	env.run("use", "team/default", "--tools", "claude")
	if env.fileExists(".claude/rules/py.md") {
		t.Fatal("the tag's mount holds a rule the tag does not have")
	}

	out := env.said("unpin", "team")
	for _, want := range []string{"unpinned team", "1 new file in the source that profile team/default covers and this mount does not have: .claude/rules/py.md", "csaw unpin moves what was mounted and adds nothing", "csaw use team/default mounts the profile as it is now"} {
		if !strings.Contains(out, want) {
			t.Errorf("unpin should say %q:\n%s", want, out)
		}
	}
	if got := env.readFile(".claude/rules/go.md"); got != "go v2" {
		t.Errorf("after unpin the rule is %q, want the default branch's", got)
	}

	env.run("use", "team/default", "--tools", "claude")
	if got := env.readFile(".claude/rules/py.md"); got != "py v2" {
		t.Errorf("after mounting again py.md is %q", got)
	}
}

// Unpin refuses when the default branch lost a file that is mounted from
// the pin, and names each command of the way round, the last one included.
func TestE2EUnpinRefusalNamesTheCommandThatMountsAgain(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":     "default:\n  include:\n    - rules/**\n",
		"rules/go.md":  "go v1",
		"rules/old.md": "old v1",
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	runGit(t, work, "rm", "-q", "rules/old.md")
	env.pushSource(work, map[string]string{"rules/go.md": "go v2"}, "drop a rule")
	env.run("source", "add", "team", url)
	env.run("pin", "team@v1")
	env.run("use", "team/default", "--tools", "claude")

	_, err := env.runAllowError("unpin", "team")
	if err == nil {
		t.Fatal("unpin moved a mount whose file the default branch does not have")
	}
	for _, want := range []string{"the default checkout does not have rules/old.md", "Nothing was changed", "csaw unmount, then csaw unpin team, then csaw use team/default"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal should say %q:\n%s", want, err)
		}
	}
	if got := env.readFile(".claude/rules/go.md"); got != "go v1" {
		t.Errorf("a refused unpin changed a file: %q", got)
	}
}
