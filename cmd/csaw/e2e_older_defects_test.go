package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A local source registered through a folder that is a link (a "current"
// link, a folder kept on another disk) listed its profiles, and every
// mount from it said no source file matched.
func TestE2EUseMountsFromASourceRegisteredThroughALinkedFolder(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)
	reg := env.createRegistry("real-team", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule v1",
	})
	link := filepath.Join(filepath.Dir(reg), "current")
	if err := os.Symlink(reg, link); err != nil {
		t.Fatal(err)
	}
	env.run("source", "add", "team", link)
	env.run("use", "team/default", "--tools", "claude")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("the rule holds %q", got)
	}

	// The record names the files under the link, and an update reads them
	// from there: the link's folder is the registered source.
	if err := os.WriteFile(filepath.Join(reg, "rules", "go.md"), []byte("rule v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("after csaw update the rule holds %q", got)
	}
	env.run("check")
	env.run("unmount")
	if env.fileExists(".claude/rules/go.md") || env.fileExists("AGENTS.md") {
		t.Fatal("csaw unmount left mounted files behind")
	}
}

// csaw status lists the files changed in a source and not committed. The
// first one was listed without the first letter of its name.
func TestE2EStatusNamesTheFirstChangedSourceFileWhole(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	runGit(t, reg, "add", "-A")
	runGit(t, reg, "commit", "-q", "-m", "seed")
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")
	for _, rel := range []string{"AGENTS.md", "rules/go.md"} {
		if err := os.WriteFile(filepath.Join(reg, filepath.FromSlash(rel)), []byte("edited"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	out := env.run("status")
	for _, want := range []string{"M AGENTS.md", "M rules/go.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("csaw status should list %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "M GENTS.md") {
		t.Errorf("csaw status cut the first letter off a name:\n%s", out)
	}
}

// --tools "" and --tools "," name no tool. A script whose variable is empty
// gives the flag that way, and csaw used to mount for the configured tools
// as if the flag had been left out.
func TestE2EToolsFlagThatNamesNoToolIsRefused(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "codex")

	for _, value := range []string{"", ",", " , "} {
		for _, command := range []string{"use", "mount"} {
			args := []string{command, "reg/default", "--tools", value}
			if command == "mount" {
				args = []string{command, "--profile", "reg/default", "--tools", value}
			}
			_, err := env.runAllowError(args...)
			if err == nil || !strings.Contains(err.Error(), "--tools names no tool") {
				t.Errorf("csaw %s --tools %q: error = %v, want the flag refused", command, value, err)
			}
			if env.fileExists("AGENTS.md") {
				t.Fatalf("csaw %s --tools %q mounted all the same", command, value)
			}
		}
	}

	// Left out, the configured tools are used, as before.
	env.run("use", "reg/default")
	if got := env.readFile("AGENTS.md"); got != "instructions" {
		t.Fatalf("AGENTS.md = %q", got)
	}
}

// A source folder registered again under another spelling of its name, on
// a disk that does not tell upper case from lower, is the same source. An
// update used to refuse every mounted file as one from another machine,
// right after csaw status had said to run it.
func TestE2EUpdateKnowsASourceFolderRegisteredUnderAnotherSpelling(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("Team", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "one",
	})
	other := filepath.Join(filepath.Dir(reg), "team")
	if _, err := os.Stat(other); err != nil {
		t.Skip("this disk tells upper case from lower, so the two spellings are two folders")
	}
	env.run("source", "add", "team", reg)
	env.run("use", "team/default", "--tools", "codex")
	env.run("source", "remove", "team")
	env.run("source", "add", "team", other)

	if err := os.WriteFile(filepath.Join(reg, "AGENTS.md"), []byte("two"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := env.runAllowError("update"); err != nil {
		t.Fatalf("csaw update: %v\n%s", err, out)
	}
	if got := env.readFile("AGENTS.md"); got != "two" {
		t.Fatalf("after csaw update AGENTS.md holds %q", got)
	}
	env.run("check")
}

// A command given the wrong number of arguments says what it takes. The
// bare "accepts 1 arg(s), received 0" left the user to guess.
func TestE2EAWrongNumberOfArgumentsNamesWhatTheCommandTakes(t *testing.T) {
	env := newE2EEnv(t)
	_, err := env.runAllowError("use")
	if err == nil || !strings.Contains(err.Error(), "csaw use <source>/<profile>") || !strings.Contains(err.Error(), "csaw profile list") {
		t.Errorf("csaw use with no profile: %v", err)
	}
	for args, want := range map[string]string{
		"diff":       "Usage: csaw diff",
		"use a b":    "Usage: csaw use <profile>",
		"pin":        "Usage: csaw pin",
		"source add": "Usage: csaw source add",
	} {
		_, err := env.runAllowError(strings.Fields(args)...)
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "--help says more") {
			t.Errorf("csaw %s: error = %v, want it to give %q", args, err, want)
		}
	}
}
