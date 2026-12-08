package main

import (
	"strings"
	"testing"
)

const codexLinkedSkillNote = "Codex will not load"

// Codex passes over a skill whose SKILL.md is a link, and symlink mode
// places links. Such a mount looks whole and gives Codex no skill, so csaw
// says which skills, and how to mount them so Codex reads them.
func TestE2ESymlinkModeSaysWhichSkillsCodexWillNotLoad(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)
	skill := func(name string) string {
		return "---\nname: " + name + "\ndescription: What " + name + " is for.\n---\n\nSteps.\n"
	}
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                    "default:\n  include:\n    - AGENTS.md\n    - skills/**\n",
		"AGENTS.md":                   "instructions",
		"skills/deploy/SKILL.md":      skill("deploy"),
		"skills/deploy/scripts/go.sh": "#!/bin/sh\necho go\n",
		"skills/review/SKILL.md":      skill("review"),
	})
	env.run("source", "add", "reg", reg)

	out := printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "claude,codex", "--mode", "symlink")
	})
	if !strings.Contains(out, codexLinkedSkillNote) {
		t.Fatalf("a symlink mount for Codex should say Codex will not load its skills:\n%s", out)
	}
	for _, want := range []string{"these 2 skills: deploy, review", "--mode copy"} {
		if !strings.Contains(out, want) {
			t.Errorf("the note should hold %q:\n%s", want, out)
		}
	}

	// Still true of the mount when it is made again.
	out = printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "claude,codex", "--mode", "symlink")
	})
	if !strings.Contains(out, codexLinkedSkillNote) {
		t.Fatalf("mounting the same links again should still say so:\n%s", out)
	}

	// Claude Code follows the links, so a mount for it alone says nothing.
	out = printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "claude", "--mode", "symlink")
	})
	if strings.Contains(out, codexLinkedSkillNote) {
		t.Fatalf("a mount for Claude Code alone spoke of Codex:\n%s", out)
	}

	// Copies are real files, which Codex reads.
	out = printed(t, func() {
		env.run("mount", "--profile", "reg/default", "--tools", "claude,codex", "--mode", "copy")
	})
	if strings.Contains(out, codexLinkedSkillNote) {
		t.Fatalf("a copy mount was said to give Codex no skills:\n%s", out)
	}
}

// A teammate who syncs a lock written in symlink mode gets the same links,
// and is told the same.
func TestE2ESyncOfASymlinkLockSaysWhichSkillsCodexWillNotLoad(t *testing.T) {
	if canSymlink, reason := canCreateDiffSymlink(); !canSymlink {
		t.Skip(reason)
	}
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":             "backend:\n  include:\n    - AGENTS.md\n    - skills/**\n",
		"AGENTS.md":            "team instructions",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: a demo skill\n---\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex", "--mode", "symlink")
	env.commitLock()

	env.teammate("teammate", authorProject)
	out := printed(t, func() { env.run("sync", "--yes") })
	if !strings.Contains(out, codexLinkedSkillNote) || !strings.Contains(out, "this skill: demo") {
		t.Fatalf("sync of a symlink lock should say Codex will not load the skill:\n%s", out)
	}
}

// One skill reads as one.
func TestLinkedSkillsNote(t *testing.T) {
	if got := linkedSkillsNote(nil); got != "" {
		t.Fatalf("no skills gave %q", got)
	}
	if got := linkedSkillsNote([]string{"deploy"}); !strings.Contains(got, "this skill: deploy.") {
		t.Fatalf("one skill gave %q", got)
	}
	got := linkedSkillsNote([]string{"a", "b", "c", "d", "e"})
	if !strings.Contains(got, "these 5 skills: a, b, c, and 2 more.") {
		t.Fatalf("five skills gave %q", got)
	}
}
