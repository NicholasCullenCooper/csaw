package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
)

// A mount of links moves with its sources: an edit in the source is in the
// project at once, and no file is ever refreshed. csaw status then said the
// lock differs and that csaw update moves it, and csaw update said all was
// up to date and left the lock, and the commit on record, where they were.
func TestE2EUpdateMovesTheLockForAMountOfLinks(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)
	reg := env.createRegistry("mine", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - rules/**\n",
		"rules/go.md": "go v1",
	})
	runGit(t, reg, "add", "-A")
	runGit(t, reg, "commit", "-q", "-m", "seed")
	env.run("source", "add", "mine", reg)
	env.run("use", "mine/default", "--tools", "claude", "--mode", "symlink")

	if err := os.WriteFile(filepath.Join(reg, "rules", "go.md"), []byte("go v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "go v2" {
		t.Fatalf("the linked rule holds %q", got)
	}
	if report := env.statusReport(); report.Lock.State != inspect.LockDiffers {
		t.Fatalf("lock state = %q after the source changed, want it to differ", report.Lock.State)
	}

	update := env.said("update")
	if !strings.Contains(update, "moved .csaw/lock.yml to match") {
		t.Errorf("csaw update does not say it moved the lock:\n%s", update)
	}
	if report := env.statusReport(); report.Lock.State != inspect.LockMatch {
		t.Errorf("lock state = %q after csaw update, want a match: %v", report.Lock.State, report.Lock.Differences)
	}
	if again := env.said("update"); !strings.Contains(again, "already up to date") {
		t.Errorf("a second csaw update should have nothing to do:\n%s", again)
	}

	// The commit on record moves with the source as well.
	runGit(t, reg, "commit", "-q", "-a", "-m", "v2")
	before := env.statusReport()
	if len(before.Sources) != 1 || before.Sources[0].Commit == before.Sources[0].MountedCommit {
		t.Fatalf("sources = %+v, want the checkout ahead of the commit on record", before.Sources)
	}
	env.said("update")
	after := env.statusReport()
	if after.Sources[0].Commit != after.Sources[0].MountedCommit {
		t.Errorf("after csaw update the record says %s and the checkout is at %s", after.Sources[0].MountedCommit, after.Sources[0].Commit)
	}
	env.run("check")
}
