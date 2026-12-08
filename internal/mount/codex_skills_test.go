package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// Codex passes over a skill whose SKILL.md is a symbolic link. Only such a
// file counts: not a copy, not a plain file standing where a link was asked
// for (a hard link, where symbolic ones are not allowed), not the other
// files of a skill, and not a skill under another tool's folder.
func TestSkillsCodexSkipsNamesOnlySkillsWhoseSkillFileIsALink(t *testing.T) {
	project := t.TempDir()
	source := t.TempDir()
	original := filepath.Join(source, "SKILL.md")
	if err := os.WriteFile(original, []byte("---\nname: x\ndescription: y\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := func(rel string) {
		t.Helper()
		target := filepath.Join(project, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(original, target); err != nil {
			t.Skipf("symbolic links are not allowed here: %v", err)
		}
	}
	plain := func(rel string) {
		t.Helper()
		target := filepath.Join(project, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("plain"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	link(".agents/skills/review/SKILL.md")
	link(".agents/skills/deploy/SKILL.md")
	link(".agents/skills/deploy/scripts/go.sh")
	link(".agents/skills/group/inner/SKILL.md")
	link(".claude/skills/deploy/SKILL.md")
	plain(".agents/skills/hardlinked/SKILL.md")
	plain(".agents/skills/copied/SKILL.md")
	link(".agents/skills/SKILL.md")

	entry := func(rel string, mode string) workspace.MountedStateEntry {
		return workspace.MountedStateEntry{RelativePath: rel, SourcePath: original, Mode: mode}
	}
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{
		entry(".agents/skills/review/SKILL.md", "symlink"),
		entry(".agents/skills/deploy/SKILL.md", "symlink"),
		entry(".agents/skills/deploy/scripts/go.sh", "symlink"),
		entry(".agents/skills/group/inner/SKILL.md", "symlink"),
		entry(".claude/skills/deploy/SKILL.md", "symlink"),
		entry(".agents/skills/hardlinked/SKILL.md", "symlink"),
		entry(".agents/skills/copied/SKILL.md", "copy"),
		entry(".agents/skills/SKILL.md", "symlink"),
		entry(".agents/skills/gone/SKILL.md", "symlink"),
		entry("../outside/.agents/skills/x/SKILL.md", "symlink"),
	}}

	got := strings.Join(SkillsCodexSkips(project, state), " ")
	if want := "deploy group/inner review"; got != want {
		t.Fatalf("SkillsCodexSkips() = %q, want %q", got, want)
	}
	if got := SkillsCodexSkips(project, workspace.MountState{}); len(got) != 0 {
		t.Fatalf("an empty mount named %v", got)
	}
}
