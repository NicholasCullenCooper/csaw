package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sourceWithCodexServers registers a local source that lists one MCP
// server for Codex, and for Claude Code.
func sourceWithCodexServers(env *e2eEnv) string {
	root := env.createRegistry("team", map[string]string{
		"csaw.yml":             "default:\n  include: [AGENTS.md, rules/**, mcp/**]\nplain:\n  include: [AGENTS.md]\n",
		"AGENTS.md":            "instructions",
		"rules/go.md":          "go",
		"mcp/claude-code.json": `{"mcpServers": {"docs": {"command": "docs-server"}}}`,
		"mcp/codex.toml":       "[mcp_servers.docs]\ncommand = \"docs-server\"\n",
	})
	env.run("source", "add", "team", root)
	return root
}

// An edit made inside csaw's section of .codex/config.toml was overwritten
// by the next --apply with nothing said. --remove refused it, and the
// --force its message and the help pointed to answered "not yet wired".
func TestE2EMCPSyncLeavesAnEditInsideItsSection(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	sourceWithCodexServers(env)
	writeProjectFile(t, env, ".codex/config.toml", "model = \"x\"\n")
	env.run("mcp", "sync", "codex", "--from", "team", "--apply")

	written := readProjectFile(t, env, ".codex/config.toml")
	edited := strings.Replace(written, "docs-server", "docs-server-mine", 1)
	writeProjectFile(t, env, ".codex/config.toml", edited)

	if out := env.said("mcp", "sync", "codex", "--from", "team"); !strings.Contains(out, "edited by hand") {
		t.Errorf("the dry run should say the section was edited:\n%s", out)
	}
	for _, args := range [][]string{
		{"mcp", "sync", "codex", "--from", "team", "--apply"},
		{"mcp", "sync", "codex", "--remove"},
	} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "edited by hand") || !strings.Contains(err.Error(), "--force") {
			t.Errorf("csaw %s = %v, want the edit left alone and --force named", strings.Join(args, " "), err)
		}
		if got := readProjectFile(t, env, ".codex/config.toml"); got != edited {
			t.Fatalf("csaw %s changed the file:\n%s", strings.Join(args, " "), got)
		}
	}

	env.run("mcp", "sync", "codex", "--from", "team", "--apply", "--force")
	if got := readProjectFile(t, env, ".codex/config.toml"); got != written {
		t.Errorf("--apply --force should write the source's servers again:\n%s", got)
	}
	writeProjectFile(t, env, ".codex/config.toml", edited)
	env.run("mcp", "sync", "codex", "--remove", "--force")
	if got := readProjectFile(t, env, ".codex/config.toml"); got != "model = \"x\"\n" {
		t.Errorf("--remove --force should leave the user's own settings and nothing else:\n%s", got)
	}

	if _, err := env.runAllowError("mcp", "sync", "codex", "--from", "team", "--force"); err == nil || !strings.Contains(err.Error(), "--force goes with --apply or --remove") {
		t.Errorf("--force on a dry run = %v", err)
	}
}

// csaw kept one record of the section it wrote for all projects, so with a
// section in two projects the first could not have its own removed: csaw
// said it had been modified.
func TestE2EMCPSectionComesOutOfEachOfTwoProjects(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	root := sourceWithCodexServers(env)
	first := env.projectDir
	env.run("mcp", "sync", "codex", "--from", "team", "--apply")

	second := filepath.Join(filepath.Dir(first), "second")
	if err := os.MkdirAll(second, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, second, "init", "-q")
	writeIn(t, root, "mcp/codex.toml", "[mcp_servers.docs]\ncommand = \"docs-server\"\nargs = [\"--v2\"]\n")
	env.chdir(second)
	env.run("mcp", "sync", "codex", "--from", "team", "--apply")

	env.chdir(first)
	env.run("mcp", "sync", "codex", "--remove")
	// The section was all the file held, so the file went with it.
	if env.fileExists(".codex/config.toml") {
		t.Errorf("the first project still has the file csaw made for its section:\n%s", readProjectFile(t, env, ".codex/config.toml"))
	}
	env.chdir(second)
	if got := readProjectFile(t, env, ".codex/config.toml"); !strings.Contains(got, "--v2") {
		t.Errorf("the second project's section should be untouched:\n%s", got)
	}
	env.run("mcp", "sync", "codex", "--remove")
}

// MCP servers csaw merged into Codex's settings are in no mount record, so
// csaw audit passed over them: a policy that blocks MCP reported "no
// blocked kinds are active", and one that allows only some sources said
// nothing about the source the servers came from.
func TestE2EAuditSeesMCPServersMergedForCodex(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	sourceWithCodexServers(env)
	env.run("mcp", "sync", "codex", "--from", "team", "--apply")

	out := env.said("audit")
	if !strings.Contains(out, "mcp.merged") || !strings.Contains(out, "1 server from team merged into .codex/config.toml") {
		t.Errorf("audit should list what csaw merged:\n%s", out)
	}

	writeProjectFile(t, env, ".csaw/policy.yml", "blocked_kinds: [mcp]\nallowed_sources: [\"git@example.com:org/approved.git\"]\n")
	out = env.said("audit")
	for _, want := range []string{"kind.blocked.active", ".codex/config.toml", "source.allowed.unlisted", `source "team" is not on the allowlist`} {
		if !strings.Contains(out, want) {
			t.Errorf("audit should say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "kind.blocked.clear") || strings.Contains(out, "source.allowed.clear") {
		t.Errorf("audit calls the project clear with merged servers in it:\n%s", out)
	}
	if _, err := env.runAllowError("audit"); err == nil {
		t.Error("audit should fail")
	}

	// An edit inside the section means it is no longer what the source gave.
	text := readProjectFile(t, env, ".codex/config.toml")
	writeProjectFile(t, env, ".codex/config.toml", strings.Replace(text, "docs-server", "another", 1))
	if out := env.said("audit"); !strings.Contains(out, "mcp.merged.edited") {
		t.Errorf("audit should say the section was edited:\n%s", out)
	}

	// With the section gone the rules have nothing to object to.
	env.run("mcp", "sync", "codex", "--remove", "--force")
	out = env.said("audit")
	if strings.Contains(out, "kind.blocked.active") || strings.Contains(out, "mcp.merged") {
		t.Errorf("audit still reports servers that were removed:\n%s", out)
	}
}

// A profile that includes mcp/** put the source's list for Codex at
// mcp/codex.toml in the project, where nothing reads it, and never said
// how the servers reach Codex.
func TestE2ECodexServerListIsNotMountedAsAFile(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	sourceWithCodexServers(env)

	out := env.said("use", "team/default", "--tools", "codex")
	if env.fileExists("mcp/codex.toml") {
		t.Error("mcp/codex.toml was written into the project")
	}
	if !strings.Contains(out, "csaw mcp sync codex --from team --apply") {
		t.Errorf("the mount should say how the servers get to Codex:\n%s", out)
	}
	if !env.fileExists(".mcp.json") {
		t.Error("the Claude Code server file should still be mounted")
	}

	env.run("unmount")
	out = env.said("use", "team/default", "--tools", "claude")
	if env.fileExists("mcp/codex.toml") {
		t.Error("mcp/codex.toml was written into the project")
	}
	if strings.Contains(out, "mcp sync") {
		t.Errorf("someone who does not use Codex is told about it:\n%s", out)
	}
}

// csaw status counted nothing for the merged section, and a full unmount
// left it without a word.
func TestE2EStatusAndUnmountSayWhatMCPSyncLeft(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	sourceWithCodexServers(env)
	env.run("use", "team/plain", "--tools", "codex")
	env.run("mcp", "sync", "codex", "--from", "team", "--apply")

	if out := env.said("status"); !strings.Contains(out, "codex mcp:") || !strings.Contains(out, "1 server from team, merged into .codex/config.toml") {
		t.Errorf("status should show the merged servers:\n%s", out)
	}
	out := env.said("unmount")
	if !strings.Contains(out, ".codex/config.toml still has 1 server from team") || !strings.Contains(out, "csaw mcp sync codex --remove") {
		t.Errorf("unmount should say what it left and how to take it out:\n%s", out)
	}
	if got := readProjectFile(t, env, ".codex/config.toml"); !strings.Contains(got, "docs-server") {
		t.Errorf("unmount is not what removes the section:\n%s", got)
	}
	if out := env.said("status"); !strings.Contains(out, "codex mcp:") {
		t.Errorf("status with nothing mounted should still show the merged servers:\n%s", out)
	}
}

// CLAUDE.md, which csaw writes so that Claude Code loads AGENTS.md, was
// compared with the source's AGENTS.md: the diff read as if an update
// would replace the two-line file with the instructions.
func TestE2EDiffOfAFileCsawWritesSaysSo(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	sourceWithCodexServers(env)
	env.run("use", "team/plain", "--tools", "claude")

	out := env.said("diff", "CLAUDE.md")
	if !strings.Contains(out, "CLAUDE.md is written by csaw") {
		t.Errorf("diff of a generated file should say what it is:\n%s", out)
	}
	if strings.Contains(out, "+instructions") || strings.Contains(out, "diff --git") {
		t.Errorf("a generated file was compared with a source file it is no copy of:\n%s", out)
	}
}

// The servers are read from csaw's checkout of the source, and a checkout
// that is a clone of another repository is not that source.
func TestE2EMCPSyncDoesNotReadACheckoutOfAnotherRepository(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":       "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md":      "instructions",
		"mcp/codex.toml": "[mcp_servers.docs]\ncommand = \"docs-server\"\n",
	})
	env.run("source", "add", "team", url)
	checkout := filepath.Join(env.csawHome, "sources", "team")
	other := strings.TrimSuffix(url, "team.git") + "elsewhere.git"
	runGit(t, checkout, "remote", "set-url", "origin", other)

	_, err := env.runAllowError("mcp", "sync", "codex", "--from", "team", "--apply")
	if err == nil || !strings.Contains(err.Error(), "is a clone of "+other) {
		t.Fatalf("mcp sync = %v, want the checkout refused", err)
	}
	if env.fileExists(".codex/config.toml") {
		t.Error("servers were merged from a checkout of another repository")
	}
}
