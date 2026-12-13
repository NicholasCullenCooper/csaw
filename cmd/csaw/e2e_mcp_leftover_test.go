package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// csaw mcp sync codex --apply in a project with no Codex config made
// .codex/config.toml, which git showed, and --remove then left the file
// there empty, in a folder the project never had. Applying and removing
// did not give the project back as it was.
func TestE2EMCPSyncRemoveTakesAwayAFileItLeavesEmpty(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	sourceWithCodexServers(env)
	before := gitOutput(t, env.projectDir, "status", "--short")

	out := env.said("mcp", "sync", "codex", "--from", "team", "--apply")
	if !strings.Contains(out, "git shows it") || !strings.Contains(out, "--remove") {
		t.Errorf("--apply made a file git shows and did not say so:\n%s", out)
	}
	if got := gitOutput(t, env.projectDir, "status", "--short"); !strings.Contains(got, ".codex") {
		t.Fatalf("this test expects git to show the new file: %q", got)
	}

	plan := env.dryRun("mcp", "sync", "codex", "--remove")
	steps := at(plan, "result", "plan").([]any)
	if len(steps) != 1 || !strings.Contains(at(steps[0], "detail").(string), "the file goes too") {
		t.Errorf("the plan of --remove does not say the file goes: %v", steps)
	}
	if !env.fileExists(".codex/config.toml") {
		t.Fatal("a dry run removed the file")
	}

	doc, err := env.jsonRun("mcp", "sync", "codex", "--remove")
	if err != nil || at(doc, "result", "removed") != true || at(doc, "result", "file_removed") != true {
		t.Fatalf("--remove = %v (%v); want the section and the file reported removed", doc, err)
	}
	if _, err := os.Stat(filepath.Join(env.projectDir, ".codex")); !os.IsNotExist(err) {
		t.Errorf("--remove left .codex behind: %v", err)
	}
	if got := gitOutput(t, env.projectDir, "status", "--short"); got != before {
		t.Errorf("after --apply and --remove git shows %q, and before it showed %q", got, before)
	}
}

// What --remove takes away is only a file with nothing in it that git
// does not track. A file with settings of the project's own stays, so
// does an empty one the project has committed, and so does a folder that
// holds anything else.
func TestE2EMCPSyncRemoveKeepsAFileThatIsTheProjects(t *testing.T) {
	t.Run("settings of the project's own", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		sourceWithCodexServers(env)
		writeProjectFile(t, env, ".codex/config.toml", "model = \"x\"\n")
		if out := env.said("mcp", "sync", "codex", "--from", "team", "--apply"); strings.Contains(out, "git shows it") {
			t.Errorf("--apply into a file the project had spoke of a new file:\n%s", out)
		}
		doc, err := env.jsonRun("mcp", "sync", "codex", "--remove")
		if err != nil || at(doc, "result", "file_removed") != false {
			t.Fatalf("--remove = %v (%v)", doc, err)
		}
		if got := readProjectFile(t, env, ".codex/config.toml"); got != "model = \"x\"\n" {
			t.Errorf("the project's settings after --remove: %q", got)
		}
	})
	t.Run("an empty file git tracks", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		sourceWithCodexServers(env)
		writeProjectFile(t, env, ".codex/config.toml", "")
		runGit(t, env.projectDir, "add", ".codex/config.toml")
		runGit(t, env.projectDir, "commit", "-q", "-m", "an empty Codex config")
		env.run("mcp", "sync", "codex", "--from", "team", "--apply")
		env.run("mcp", "sync", "codex", "--remove")
		if !env.fileExists(".codex/config.toml") {
			t.Fatal("--remove deleted a file git tracks")
		}
		if got := gitOutput(t, env.projectDir, "status", "--short"); got != "" {
			t.Errorf("git shows a change after --apply and --remove: %q", got)
		}
	})
	t.Run("a folder with something else in it", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		sourceWithCodexServers(env)
		writeProjectFile(t, env, ".codex/notes.md", "mine")
		env.run("mcp", "sync", "codex", "--from", "team", "--apply")
		env.run("mcp", "sync", "codex", "--remove")
		if env.fileExists(".codex/config.toml") || !env.fileExists(".codex/notes.md") {
			t.Errorf("--remove should take the emptied config and leave the rest of the folder")
		}
	})
}
