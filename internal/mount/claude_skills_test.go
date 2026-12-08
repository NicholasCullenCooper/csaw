package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// Claude Code takes a skill from the top of a folder in .claude/skills.
// Only a mounted SKILL.md below that counts, and only where the folder has
// none at its top: not a skill's other files, not a file under Codex's
// folder, not a record whose file is gone, and not a path out of the
// project.
func TestSkillsClaudeSkipsNamesOnlySkillsBelowTheTopOfAFolder(t *testing.T) {
	project := t.TempDir()
	plain := func(rel string) {
		t.Helper()
		target := filepath.Join(project, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("---\nname: x\ndescription: y\n---\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	plain(".claude/skills/review/SKILL.md")
	plain(".claude/skills/group/inner/SKILL.md")
	plain(".claude/skills/group/inner/scripts/run.sh")
	plain(".claude/skills/group/other/SKILL.md")
	plain(".claude/skills/deep/a/b/SKILL.md")
	plain(".claude/skills/whole/SKILL.md")
	plain(".claude/skills/whole/parts/SKILL.md")
	// The project's own skill, with a file of csaw's below it.
	plain(".claude/skills/own/SKILL.md")
	plain(".claude/skills/own/parts/SKILL.md")
	plain(".claude/skills/SKILL.md")
	plain(".agents/skills/group/inner/SKILL.md")

	entry := func(rel string) workspace.MountedStateEntry {
		return workspace.MountedStateEntry{RelativePath: rel, Mode: "copy"}
	}
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{
		entry(".claude/skills/review/SKILL.md"),
		entry(".claude/skills/group/other/SKILL.md"),
		entry(".claude/skills/group/inner/SKILL.md"),
		entry(".claude/skills/group/inner/SKILL.md"),
		entry(".claude/skills/group/inner/scripts/run.sh"),
		entry(".claude/skills/deep/a/b/SKILL.md"),
		entry(".claude/skills/whole/SKILL.md"),
		entry(".claude/skills/whole/parts/SKILL.md"),
		entry(".claude/skills/own/parts/SKILL.md"),
		entry(".claude/skills/SKILL.md"),
		entry(".agents/skills/group/inner/SKILL.md"),
		entry(".claude/skills/gone/inner/SKILL.md"),
		entry("../outside/.claude/skills/x/y/SKILL.md"),
	}}

	got := strings.Join(SkillsClaudeSkips(project, state), " ")
	if want := "deep/a/b group/inner group/other"; got != want {
		t.Fatalf("SkillsClaudeSkips() = %q, want %q", got, want)
	}
	if got := SkillsClaudeSkips(project, workspace.MountState{}); len(got) != 0 {
		t.Fatalf("an empty mount named %v", got)
	}
}
