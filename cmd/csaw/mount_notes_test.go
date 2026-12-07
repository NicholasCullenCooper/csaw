package main

import (
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func TestPartWayErrorSaysTheEarlierMountIsGone(t *testing.T) {
	stopped := errors.New("open .claude/skills/demo/SKILL.md: permission denied")
	cases := []struct {
		name            string
		result          mount.Result
		replacedEarlier bool
		want            []string
		notWant         string
		unchanged       bool
	}{
		{name: "nothing had changed", unchanged: true},
		{name: "a first mount, part-way", result: mount.Result{Linked: 2}, unchanged: true},
		{
			name:            "the earlier mount is gone and nothing new is there",
			replacedEarlier: true,
			want:            []string{"had already been removed to make room", "nothing is mounted now", "run the same command again"},
		},
		{
			name:            "the earlier mount is gone and some of the new one is there",
			result:          mount.Result{Linked: 1},
			replacedEarlier: true,
			want:            []string{"had already been removed to make room", "run the same command again"},
			notWant:         "nothing is mounted now",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := partWayError(stopped, c.result, c.replacedEarlier)
			if !errors.Is(err, stopped) {
				t.Fatalf("the cause is lost: %v", err)
			}
			if c.unchanged {
				if err.Error() != stopped.Error() {
					t.Fatalf("an error with nothing to add was changed: %v", err)
				}
				return
			}
			for _, want := range c.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error should say %q:\n%v", want, err)
				}
			}
			if c.notWant != "" && strings.Contains(err.Error(), c.notWant) {
				t.Errorf("error should not say %q:\n%v", c.notWant, err)
			}
		})
	}
	if partWayError(nil, mount.Result{Linked: 3}, true) != nil {
		t.Fatal("no error in, no error out")
	}
}

// "all requested files were already mounted" was printed when every file
// had been skipped instead.
func TestNothingNewLineDoesNotCallSkippedFilesMounted(t *testing.T) {
	cases := []struct {
		name   string
		result mount.Result
		want   string
	}{
		{"files were placed", mount.Result{Linked: 1, Skipped: 2}, ""},
		{"everything was already there", mount.Result{AlreadyLinked: 3}, "all requested files were already mounted"},
		{"everything was skipped", mount.Result{Skipped: 2}, "nothing was mounted: 2 files were left as they are"},
		{"one skipped, the rest already there", mount.Result{Skipped: 1, AlreadyLinked: 1}, "nothing new was mounted: 1 file was left as it is, and the rest were already mounted"},
		{"nothing at all", mount.Result{}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := nothingNewLine(c.result); got != c.want {
				t.Fatalf("nothingNewLine() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestMountNotesNameSkippedPathsAndReplacedHooks(t *testing.T) {
	if notes := mountNotes(mount.Result{Linked: 4}); len(notes) != 0 {
		t.Fatalf("a mount with nothing to remark on said %v", notes)
	}
	notes := mountNotes(mount.Result{
		SkippedPaths:  []string{"AGENTS.md"},
		ReplacedHooks: []mount.HooksReplaced{{RelativePath: ".claude/settings.local.json", From: "team", By: "other"}},
	})
	if len(notes) != 2 {
		t.Fatalf("want two notes, got %v", notes)
	}
	for _, want := range []string{"AGENTS.md", "left as it is", "--force"} {
		if !strings.Contains(notes[0], want) {
			t.Errorf("the skip note should say %q: %s", want, notes[0])
		}
	}
	for _, want := range []string{"hooks from team", ".claude/settings.local.json", "hooks from other", "one source's hooks at a time"} {
		if !strings.Contains(notes[1], want) {
			t.Errorf("the hooks note should say %q: %s", want, notes[1])
		}
	}
}

// The warning pointed at a file in the stash for an original that was a
// link, which is recorded and never copied: there was no such file.
func TestNotRestoredWarningsPointAtAStashFileOnlyWhenThereIsOne(t *testing.T) {
	project := t.TempDir()
	stashed := filepath.Join(workspace.StashDir(project), "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(stashed), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stashed, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	warnings := notRestoredWarnings(project, mount.Result{NotRestored: []string{"AGENTS.md", ".claude/rules/go.md"}})
	if len(warnings) != 2 {
		t.Fatalf("want two warnings, got %v", warnings)
	}
	if !strings.Contains(warnings[0], "Your file is kept at .csaw-stash/AGENTS.md") {
		t.Errorf("a stashed file should be pointed at: %s", warnings[0])
	}
	if strings.Contains(warnings[1], "kept at") || !strings.Contains(warnings[1], "was a link") {
		t.Errorf("no file is in the stash for this path, and the warning should not name one: %s", warnings[1])
	}
}

// A use that fails while placing files, past what the check beforehand can
// see, has already removed the mount that was there. It said only what
// stopped it.
func TestE2EUseThatFailsWhilePlacingSaysTheOldMountIsGone(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops the mount with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":             "lite:\n  include:\n    - rules/**\nfull:\n  include:\n    - rules/**\n    - skills/**\n",
		"rules/go.md":          "team rule\n",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: the team's skill\n---\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude")

	// A skill of the project's own, in a folder that cannot be written.
	skill := filepath.Join(env.projectDir, ".claude", "skills", "demo", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skill), 0o755); err != nil {
		t.Fatal(err)
	}
	mine := "---\nname: demo\ndescription: the project's skill\n---\n"
	if err := os.WriteFile(skill, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("use", "reg/lite")

	locked := filepath.Dir(skill)
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	_, err := env.runAllowError("use", "reg/full", "--force")
	if err == nil {
		t.Fatal("the test needs the mount to fail at the skill")
	}
	for _, want := range []string{"had already been removed to make room", "run the same command again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should say %q:\n%v", want, err)
		}
	}
	if got := env.readFile(".claude/skills/demo/SKILL.md"); got != mine {
		t.Fatalf("the project's skill = %q", got)
	}

	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	env.run("use", "reg/full", "--force")
	if got := env.readFile(".claude/skills/demo/SKILL.md"); !strings.Contains(got, "the team's skill") {
		t.Fatalf("the same command run again did not finish the mount: %q", got)
	}
	env.run("unmount")
	if got := env.readFile(".claude/skills/demo/SKILL.md"); got != mine {
		t.Fatalf("after unmount the project's skill = %q", got)
	}
	if env.fileExists(".claude/rules/go.md") {
		t.Fatal("the team's rule is still there after unmount")
	}
}
