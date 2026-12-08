package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// The first use the README names: your own context in a repository that is
// not yours. Such a repository usually commits an AGENTS.md of its own, and
// the two ways past it end differently for git. An unattended mount must
// say so before the choice is made, not after.
func TestE2EUseSaysWhenGitTracksTheFileInTheWay(t *testing.T) {
	env := newE2EEnv(t)

	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "their own instructions\n")
	runGit(t, env.projectDir, "add", "-A")
	runGit(t, env.projectDir, "commit", "-q", "-m", "A project with its own instructions")
	// Not tracked, and in the way as well.
	writeFile(t, filepath.Join(env.projectDir, ".claude", "rules", "go.md"), "a rule of my own\n")

	reg := env.createRegistry("mine", map[string]string{
		"csaw.yml":               "default:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/**\n",
		"AGENTS.md":              "my instructions\n",
		"rules/go.md":            "my rule\n",
		"skills/review/SKILL.md": "---\nname: review\ndescription: Review a change\n---\nReview it.\n",
	})
	env.run("source", "add", "mine", reg)
	env.run("config", "set", "tools", "claude")

	_, err := env.runAllowError("use", "mine/default")
	if err == nil {
		t.Fatal("two files csaw did not place are in the way; an unattended mount must stop")
	}
	for _, want := range []string{"Nothing was changed", "--force", "--skip-conflicts", "Git tracks AGENTS.md", "git status shows it as changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal should contain %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "Git tracks AGENTS.md, .claude") || strings.Contains(err.Error(), "tracks .claude/rules/go.md") {
		t.Errorf("git does not track the rule, and the refusal should not say it does:\n%v", err)
	}
	if got := env.readFile("AGENTS.md"); got != "their own instructions\n" {
		t.Fatalf("the project's file must be untouched, got: %s", got)
	}

	// Keeping the project's own: the rest mounts, and git has nothing to show.
	env.run("use", "mine/default", "--skip-conflicts")
	if got := env.readFile("AGENTS.md"); got != "their own instructions\n" {
		t.Fatalf("--skip-conflicts must leave the project's AGENTS.md, got: %s", got)
	}
	if !env.fileExists(".claude/skills/review/SKILL.md") {
		t.Fatal("--skip-conflicts should mount what was not in the way")
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); !onlyTheRuleOfMyOwn(status) {
		t.Fatalf("with the project's file kept, git should show nothing of csaw's, got:\n%s", status)
	}
	env.run("unmount")

	// Mounting over it: git shows the change, as the refusal said it would.
	env.run("use", "mine/default", "--force")
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); !strings.Contains(status, "M AGENTS.md") {
		t.Fatalf("a copy mounted over a tracked file shows in git status, got:\n%s", status)
	}
	env.run("unmount")
	if got := env.readFile("AGENTS.md"); got != "their own instructions\n" {
		t.Fatalf("unmount should put the project's AGENTS.md back, got: %s", got)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "a rule of my own\n" {
		t.Fatalf("unmount should put the rule back, got: %s", got)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); !onlyTheRuleOfMyOwn(status) {
		t.Fatalf("after unmount git should show the project as it was, got:\n%s", status)
	}
}

// onlyTheRuleOfMyOwn reports whether git shows nothing but the untracked
// rule the test itself put in the project.
func onlyTheRuleOfMyOwn(status string) bool {
	for _, line := range strings.Split(strings.TrimSpace(status), "\n") {
		if line != "" && !strings.HasPrefix(line, "?? .claude/") {
			return false
		}
	}
	return true
}

// A file in the way that git does not track gets no such sentence: there
// csaw's exclude entry hides the mounted copy, and saying otherwise would
// send the user looking for a change that is not there.
func TestE2EUseSaysNothingOfGitWhenTheFileInTheWayIsUntracked(t *testing.T) {
	env := newE2EEnv(t)
	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "a file nobody committed\n")

	reg := env.createRegistry("mine", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "my instructions\n",
	})
	env.run("source", "add", "mine", reg)
	env.run("config", "set", "tools", "claude")

	_, err := env.runAllowError("use", "mine/default")
	if err == nil {
		t.Fatal("a file csaw did not place is in the way; an unattended mount must stop")
	}
	if strings.Contains(err.Error(), "Git tracks") {
		t.Errorf("git does not track the file, and the refusal should not say it does:\n%v", err)
	}
}

func TestGitTrackedNote(t *testing.T) {
	env := newE2EEnv(t)
	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "one\n")
	writeFile(t, filepath.Join(env.projectDir, "CLAUDE.md"), "two\n")
	runGit(t, env.projectDir, "add", "-A")
	runGit(t, env.projectDir, "commit", "-q", "-m", "Two files")
	writeFile(t, filepath.Join(env.projectDir, "notes.md"), "untracked\n")

	cases := []struct {
		name  string
		root  string
		paths []string
		want  []string
		empty bool
	}{
		{name: "one tracked file", root: env.projectDir, paths: []string{"AGENTS.md", "notes.md"}, want: []string{"Git tracks AGENTS.md,", "a copy mounted over it", "shows it as changed"}},
		{name: "two tracked files", root: env.projectDir, paths: []string{"CLAUDE.md", "AGENTS.md"}, want: []string{"Git tracks AGENTS.md, CLAUDE.md,", "copies mounted over them", "shows them as changed"}},
		{name: "none tracked", root: env.projectDir, paths: []string{"notes.md"}, empty: true},
		{name: "no paths", root: env.projectDir, empty: true},
		{name: "no project", root: "", paths: []string{"AGENTS.md"}, empty: true},
		{name: "not a git checkout", root: t.TempDir(), paths: []string{"AGENTS.md"}, empty: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := gitTrackedNote(tc.root, tc.paths)
			if tc.empty {
				if got != "" {
					t.Fatalf("want nothing, got %q", got)
				}
				return
			}
			for _, want := range tc.want {
				if !strings.Contains(got, want) {
					t.Errorf("%q should contain %q", got, want)
				}
			}
		})
	}
}

// What an attended mount asks carries the same sentence, before the answer.
func TestConflictQuestionSaysWhenGitTracksTheFile(t *testing.T) {
	plain := conflictQuestion("AGENTS.md is already here and csaw did not put it there.", "", "yours is kept")
	if strings.Contains(plain, "Git tracks") || !strings.Contains(plain, "[o]verwrite (yours is kept)  [s]kip  [d]iff") {
		t.Errorf("the plain question changed: %q", plain)
	}
	tracked := conflictQuestion("AGENTS.md is already here and csaw did not put it there.", "Git tracks AGENTS.md, so it shows", "yours is kept")
	first, _, _ := strings.Cut(tracked, "\n")
	if first != "AGENTS.md is already here and csaw did not put it there. Git tracks AGENTS.md, so it shows." {
		t.Errorf("the note belongs on the line before the choices, got %q", first)
	}
}
