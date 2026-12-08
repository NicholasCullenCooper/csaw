package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// teamAndPersonal registers a team source with a protected AGENTS.md and a
// rule, and an empty source of the user's own, and mounts the team's
// profile as copies. It returns the personal source's folder.
func teamAndPersonal(t *testing.T, env *e2eEnv) string {
	t.Helper()
	env.seedProject()
	team := env.createRegistry("team", map[string]string{
		"csaw.yml":    "csaw:\n  protected:\n    - AGENTS.md\ndefault:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "the team's go rule",
	})
	personal := env.createRegistry("personal", map[string]string{"csaw.yml": "default:\n  include:\n    - rules/**\n"})
	env.run("source", "add", "team", team)
	env.run("source", "add", "personal", personal, "--priority", "10")
	env.run("use", "team/default", "--tools", "claude", "--mode", "copy")
	return personal
}

// csaw check sends an edited copy to csaw fork "to keep the edit", and
// csaw fork <source>/<path> takes the source's file, without the edit.
// Naming the mounted file takes the copy as it stands in the project.
func TestE2EForkOfAMountedFileTakesTheEditMadeInTheProject(t *testing.T) {
	env := newE2EEnv(t)
	personal := teamAndPersonal(t, env)
	mine := filepath.Join(personal, "rules", "go.md")
	writeProjectFile(t, env, ".claude/rules/go.md", "the team's go rule, with my edit")

	hints := env.said("check")
	if !strings.Contains(hints, "csaw fork <path> --into <a source of yours> to keep the edit") {
		t.Errorf("check should name the fork that keeps the edit:\n%s", hints)
	}

	out := env.said("fork", ".claude/rules/go.md", "--into", "personal")
	if !strings.Contains(out, "forked team/rules/go.md into personal, as it stands in .claude/rules/go.md") {
		t.Errorf("fork should say what it took and from where:\n%s", out)
	}
	if got, err := os.ReadFile(mine); err != nil || string(got) != "the team's go rule, with my edit" {
		t.Fatalf("the fork holds %q (%v), want the edited copy", got, err)
	}

	// Again with nothing changed: the same file is already there.
	if out := env.said("fork", ".claude/rules/go.md", "--into", "personal"); !strings.Contains(out, "personal already has rules/go.md, and it is the same file") {
		t.Errorf("a second fork of the same bytes should say so:\n%s", out)
	}

	// Edited further: the fork in the personal source is not written over.
	writeProjectFile(t, env, ".claude/rules/go.md", "a later edit")
	_, err := env.runAllowError("fork", ".claude/rules/go.md", "--into", "personal")
	if err == nil || !strings.Contains(err.Error(), "does not write over a file of yours") {
		t.Fatalf("fork over a differing file = %v, want it refused", err)
	}
	if got, _ := os.ReadFile(mine); string(got) != "the team's go rule, with my edit" {
		t.Fatalf("the refused fork changed the personal source's file to %q", got)
	}

	// The source's own version is still what <source>/<path> names, and it
	// is refused the same way while a different file is there.
	if _, err := env.runAllowError("fork", "team/rules/go.md", "--into", "personal"); err == nil || !strings.Contains(err.Error(), `source "personal" already has rules/go.md`) {
		t.Fatalf("fork team/rules/go.md over a differing file = %v, want it refused", err)
	}
}

// What a mounted file is forked as comes from csaw's record, which is a
// file in the project. The fork goes only where this csaw would place the
// file from, and never for a file csaw writes itself or one its source
// protects.
func TestE2EForkOfAMountedFileGoesOnlyWhereThisCsawPlacesIt(t *testing.T) {
	env := newE2EEnv(t)
	personal := teamAndPersonal(t, env)

	if _, err := env.runAllowError("fork", "CLAUDE.md", "--into", "personal"); err == nil || !strings.Contains(err.Error(), "is not a copy of a source file") {
		t.Errorf("fork of the generated CLAUDE.md = %v, want it refused", err)
	}
	if _, err := env.runAllowError("fork", "AGENTS.md", "--into", "personal"); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Errorf("fork of a protected mounted file = %v, want it refused", err)
	}

	// A record that says the rule came from somewhere else in the source.
	statePath := filepath.Join(env.projectDir, ".csaw-stash", "mount-state.json")
	state, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	doctored := strings.Replace(string(state), `"source_rel": "rules/go.md"`, `"source_rel": "skills/deploy/SKILL.md"`, 1)
	if doctored == string(state) {
		t.Fatalf("the record does not name rules/go.md as expected:\n%s", state)
	}
	if err := os.WriteFile(statePath, []byte(doctored), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = env.runAllowError("fork", ".claude/rules/go.md", "--into", "personal")
	if err == nil || !strings.Contains(err.Error(), "which this csaw does not place there") {
		t.Fatalf("fork under a doctored record = %v, want it refused", err)
	}
	if !strings.Contains(err.Error(), "csaw fork team/skills/deploy/SKILL.md --into personal") {
		t.Errorf("the refusal should give the form that names the source's file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(personal, "skills")); err == nil {
		t.Fatal("the fork wrote where the doctored record pointed")
	}
}

// A restore writes what the record names, for the tools it names. With no
// tools setting it still said it had written only what Codex reads.
func TestE2ERestoreDoesNotSayItWroteForCodexOnly(t *testing.T) {
	env := newE2EEnv(t)
	teamAndPersonal(t, env)
	env.run("unmount")

	out := env.said("mount", "--restore")
	if strings.Contains(out, "no tools are set") {
		t.Errorf("restore says no tools are set, and it wrote for the recorded ones:\n%s", out)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "the team's go rule" {
		t.Errorf("restore did not put the Claude Code rule back: %q", got)
	}
}

// git's exclude file hides nothing git already tracks. hide said it had
// hidden such a path.
func TestE2EHideSaysWhenGitTracksThePath(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	exclude := filepath.Join(env.projectDir, ".git", "info", "exclude")

	out := env.said("hide", "README.md")
	if !strings.Contains(out, "git tracks README.md, so it cannot be hidden") || !strings.Contains(out, "git rm --cached README.md") {
		t.Errorf("hide of a tracked file should say why it cannot be hidden:\n%s", out)
	}
	if content, _ := os.ReadFile(exclude); strings.Contains(string(content), "README.md") {
		t.Errorf("hide wrote an exclude entry for a tracked file:\n%s", content)
	}

	writeProjectFile(t, env, "notes.md", "scratch")
	if out := env.said("hide", "notes.md"); !strings.Contains(out, "notes.md is now hidden from git") {
		t.Errorf("hide of an untracked file:\n%s", out)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); strings.Contains(status, "notes.md") {
		t.Errorf("git still shows the hidden file:\n%s", status)
	}
}
