package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const claudeDeepSkillNote = "Claude Code will not load"

func skillFile(name string) string {
	return "---\nname: " + name + "\ndescription: What " + name + " is for.\n---\n\nSteps.\n"
}

// A source that sorts its skills into folders (skills/group/nested/) is
// mounted with the skill one folder down, where Claude Code does not look.
// v0.10.0 mounted such a skill at .claude/skills/nested/, so a source
// written for it loses the skill without a word unless csaw says so.
func TestE2EMountSaysWhichSkillsClaudeCodeWillNotLoad(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                           "default:\n  include:\n    - AGENTS.md\n    - skills/**\n",
		"AGENTS.md":                          "instructions",
		"skills/review/SKILL.md":             skillFile("review"),
		"skills/review/scripts/run.sh":       "#!/bin/sh\necho run\n",
		"skills/group/nested/SKILL.md":       skillFile("nested"),
		"skills/group/nested/scripts/run.sh": "#!/bin/sh\necho run\n",
	})
	env.run("source", "add", "reg", reg)

	out := printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "claude,codex")
	})
	for _, want := range []string{claudeDeepSkillNote + " this skill: group/nested.", ".claude/skills/<name>/SKILL.md", "directly under skills/"} {
		if !strings.Contains(out, want) {
			t.Errorf("the mount should say %q:\n%s", want, out)
		}
	}
	// Said, not left out: the files are mounted as before, and Codex walks
	// its folder further down than Claude Code does.
	for _, path := range []string{".claude/skills/group/nested/SKILL.md", ".agents/skills/group/nested/SKILL.md", ".claude/skills/review/SKILL.md"} {
		if !env.fileExists(path) {
			t.Errorf("%s was not mounted", path)
		}
	}

	// Still true of the mount when it is made again.
	out = printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "claude,codex")
	})
	if !strings.Contains(out, claudeDeepSkillNote) {
		t.Fatalf("mounting the same files again should still say so:\n%s", out)
	}

	// A mount for Codex alone puts nothing where Claude Code looks.
	out = printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "codex")
	})
	if strings.Contains(out, claudeDeepSkillNote) {
		t.Fatalf("a mount for Codex alone spoke of Claude Code:\n%s", out)
	}

	// The fix the note names: the skill in its own folder under skills/.
	if err := os.Rename(filepath.Join(reg, "skills", "group", "nested"), filepath.Join(reg, "skills", "nested")); err != nil {
		t.Fatal(err)
	}
	out = printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "claude,codex")
	})
	if strings.Contains(out, claudeDeepSkillNote) {
		t.Fatalf("a skill at the top of its folder was said not to load:\n%s", out)
	}
	if !env.fileExists(".claude/skills/nested/SKILL.md") || env.fileExists(".claude/skills/group/nested/SKILL.md") {
		t.Fatalf("the moved skill should be at .claude/skills/nested/ and nowhere else")
	}
}

// A teammate who syncs a lock that holds such a skill gets the same files,
// and is told the same.
func TestE2ESyncSaysWhichSkillsClaudeCodeWillNotLoad(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":                     "backend:\n  include:\n    - AGENTS.md\n    - skills/**\n",
		"AGENTS.md":                    "team instructions",
		"skills/group/nested/SKILL.md": skillFile("nested"),
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	env.commitLock()

	env.teammate("teammate", authorProject)
	out := printed(t, func() { env.run("sync", "--yes") })
	if !strings.Contains(out, claudeDeepSkillNote+" this skill: group/nested.") {
		t.Fatalf("sync should say Claude Code will not load the skill:\n%s", out)
	}
}

// One skill reads as one.
func TestDeepSkillsNote(t *testing.T) {
	if got := deepSkillsNote(nil); got != "" {
		t.Fatalf("no skills gave %q", got)
	}
	if got := deepSkillsNote([]string{"group/nested"}); !strings.Contains(got, "this skill: group/nested. ") || !strings.Contains(got, "this one sits further down") {
		t.Fatalf("one skill gave %q", got)
	}
	got := deepSkillsNote([]string{"a/v", "a/w", "a/x", "b/y", "b/z"})
	if !strings.Contains(got, "these 5 skills: a/v, a/w, a/x, and 2 more. ") || !strings.Contains(got, "these sit further down") {
		t.Fatalf("five skills gave %q", got)
	}
}
