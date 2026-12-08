package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A project's lock and policy come with its checkout, and git can carry a
// link where either is. csaw status, check, sync and audit read them before
// anything else, and read a link's target as if it were the project's own
// file: one outside the project, or a device whose content never ends,
// which left the command running until the machine had no memory. A link
// is now refused by name, and csaw use writes the lock again as a file.
func TestE2EALockOrPolicyThatIsALinkIsNotRead(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "codex")

	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	written, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(filepath.Dir(env.projectDir), "elsewhere")
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	otherLock := filepath.Join(elsewhere, "lock.yml")
	if err := os.WriteFile(otherLock, written, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{otherLock, os.DevNull} {
		if err := os.Remove(lockPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, lockPath); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"status"}, {"check"}, {"sync"}, {"audit", "--lock"}} {
			_, err := env.runAllowError(args...)
			if err == nil || !strings.Contains(err.Error(), "lock.yml is a link or a folder") {
				t.Errorf("csaw %s with the lock a link to %s: error = %v, want the link refused", strings.Join(args, " "), target, err)
			}
		}
	}

	// Mounting writes the lock again, as a file, and leaves what the link
	// pointed at alone.
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherLock, lockPath); err != nil {
		t.Fatal(err)
	}
	env.run("use", "reg/default", "--tools", "codex")
	if info, err := os.Lstat(lockPath); err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the lock is still not a plain file after csaw use: %v, %v", info, err)
	}
	if got, err := os.ReadFile(otherLock); err != nil || string(got) != string(written) {
		t.Fatalf("the file the link pointed at was changed: %v", err)
	}
	env.run("status")

	otherPolicy := filepath.Join(elsewhere, "policy.yml")
	if err := os.WriteFile(otherPolicy, []byte("blocked_sources: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	policyPath := filepath.Join(env.projectDir, ".csaw", "policy.yml")
	for _, target := range []string{otherPolicy, os.DevNull, filepath.Join(elsewhere, "gone")} {
		os.Remove(policyPath)
		if err := os.Symlink(target, policyPath); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"audit"}, {"audit", "--lock"}} {
			_, err := env.runAllowError(args...)
			if err == nil || !strings.Contains(err.Error(), "policy.yml is a link or a folder") {
				t.Errorf("csaw %s with the policy a link to %s: error = %v, want the link refused", strings.Join(args, " "), target, err)
			}
		}
	}
}

// The mount record, the pins and the list of what was set aside sit in the
// project's .csaw-stash. A link where csaw keeps one is not read: each
// command that needs the record stops and names the file, and the ones
// that can do without it carry on.
func TestE2EARecordThatIsALinkIsNotRead(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	use := []string{"use", "reg/default", "--tools", "codex"}
	cases := []struct {
		record  string
		refused [][]string
		runs    [][]string
	}{
		{"mount-state.json", [][]string{{"status"}, {"check"}, {"update"}, use, {"unmount"}}, nil},
		{"pins.json", [][]string{use}, [][]string{{"status"}, {"check"}}},
		{"manifest.json", [][]string{use, {"unmount"}}, [][]string{{"check"}}},
	}
	for _, tc := range cases {
		t.Run(tc.record, func(t *testing.T) {
			env := newE2EEnv(t)
			env.seedProject()
			reg := env.createRegistry("reg", map[string]string{
				"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
				"AGENTS.md": "instructions",
			})
			env.run("source", "add", "reg", reg)
			env.run(use...)

			path := filepath.Join(env.projectDir, ".csaw-stash", tc.record)
			os.Remove(path)
			if err := os.Symlink(os.DevNull, path); err != nil {
				t.Fatal(err)
			}
			for _, args := range tc.runs {
				if _, err := env.runAllowError(args...); err != nil {
					t.Errorf("csaw %s: error = %v, want it to run without the record", strings.Join(args, " "), err)
				}
			}
			for _, args := range tc.refused {
				_, err := env.runAllowError(args...)
				if err == nil || !strings.Contains(err.Error(), tc.record+" is a link or a folder") {
					t.Errorf("csaw %s: error = %v, want %s refused as a link", strings.Join(args, " "), err, tc.record)
				}
			}
			if got := env.readFile("AGENTS.md"); got != "instructions" {
				t.Fatalf("AGENTS.md = %q", got)
			}
		})
	}
}

// A mount that cannot read the project's pins stops. It used to carry on
// with no pins, and mounted each source's default branch where the project
// had asked for a tag.
func TestE2EAMountStopsWhenThePinsCannotBeRead(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - rules/**\n",
		"rules/go.md": "rule at v1",
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	env.pushSource(work, map[string]string{"rules/go.md": "rule after v1"}, "move on")
	env.run("source", "add", "team", url)
	env.run("pin", "team@v1")

	pins := filepath.Join(env.projectDir, ".csaw-stash", "pins.json")
	if err := os.WriteFile(pins, []byte(`{"pins": [{"source": "team", "ref": "v1"`), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := env.runAllowError("use", "team/backend", "--tools", "claude")
	if err == nil || !strings.Contains(err.Error(), "cannot read this project's pins") {
		t.Fatalf("csaw use should stop at pins it cannot read, got %v", err)
	}
	if env.fileExists(".claude/rules/go.md") {
		t.Fatalf("the rule was mounted all the same: %q", env.readFile(".claude/rules/go.md"))
	}
}
