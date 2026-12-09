package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const codexTrustNote = "Codex runs a hook only after you trust it"

// Codex runs a hook only once its user has trusted that hook as it now
// reads. csaw cannot do that for anyone, so it says so whenever it has put
// hooks into Codex's file, and says nothing when it changed nothing there.
func TestE2EMountSaysCodexAsksBeforeItRunsNewOrChangedHooks(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo done"}]}]}}`,
	})
	env.run("source", "add", "reg", reg)

	out := printed(t, func() { env.run("mount", "--profile", "reg/default", "--tools", "claude,codex") })
	if !strings.Contains(out, codexTrustNote) || !strings.Contains(out, ".codex/hooks.json") {
		t.Fatalf("the first mount should say Codex asks before it runs the hooks:\n%s", out)
	}
	if strings.Contains(out, "linked worktree") {
		t.Fatalf("an ordinary checkout was called a linked worktree:\n%s", out)
	}

	// Mounting the same thing again changes nothing in the file.
	out = printed(t, func() { env.run("mount", "--profile", "reg/default", "--tools", "claude,codex") })
	if strings.Contains(out, codexTrustNote) {
		t.Fatalf("a mount that put no hook in the file should not say so:\n%s", out)
	}

	// The source's hook changes: Codex will ask again, and update says so.
	changed := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo done, differently"}]}]}}`
	if err := os.WriteFile(filepath.Join(reg, "hooks", "hooks.json"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	out = printed(t, func() { env.run("update") })
	if !strings.Contains(env.readFile(".codex/hooks.json"), "differently") {
		t.Fatalf("update did not bring the changed hook in:\n%s", env.readFile(".codex/hooks.json"))
	}
	if !strings.Contains(out, codexTrustNote) {
		t.Fatalf("update that changed a hook should say Codex asks again:\n%s", out)
	}

	// Hooks for Claude Code alone are no business of Codex's.
	env.run("unmount")
	out = printed(t, func() { env.run("mount", "--profile", "reg/default", "--tools", "claude") })
	if strings.Contains(out, codexTrustNote) {
		t.Fatalf("a mount for Claude Code alone spoke of Codex:\n%s", out)
	}
}

// In a linked worktree Codex takes hook declarations from the main
// checkout's .codex folder, not the worktree's. Hooks mounted in the
// worktree go into a file Codex does not read there, and csaw says so.
func TestE2EMountInALinkedWorktreeSaysWhereCodexTakesHooksFrom(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo done"}]}]}}`,
	})
	env.run("source", "add", "reg", reg)

	main := env.projectDir
	worktree := filepath.Join(filepath.Dir(main), "feature")
	runGit(t, main, "worktree", "add", "-q", "-b", "feature", worktree)
	env.chdir(worktree)

	out := printed(t, func() { env.run("mount", "--profile", "reg/default", "--tools", "codex") })
	if !strings.Contains(out, codexTrustNote) {
		t.Fatalf("the mount should say Codex asks before it runs the hooks:\n%s", out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	if !strings.Contains(flat, "this is a linked worktree") || !strings.Contains(flat, "from the main checkout") || !strings.Contains(flat, filepath.Base(main)) {
		t.Fatalf("the mount should say Codex takes this worktree's hooks from the main checkout:\n%s", out)
	}
	if !env.fileExists(".codex/hooks.json") {
		t.Fatal("the hooks were not mounted in the worktree")
	}
}

// Codex hands an env value to an MCP server as it is written. A fragment
// that names a variable the way other tools expand one would start the
// server with that text for a secret, and csaw says so before it writes.
func TestE2EMCPSyncSaysWhenCodexWouldTakeAVariableAsText(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"mcp/codex.toml": "[mcp_servers.github]\ncommand = \"npx\"\nenv = { GITHUB_TOKEN = \"$GITHUB_TOKEN\" }\n",
	})
	env.run("source", "add", "reg", reg)

	for _, args := range [][]string{{"mcp", "sync", "codex", "--from", "reg"}, {"mcp", "sync", "codex", "--from", "reg", "--apply"}} {
		out := printed(t, func() { env.run(args...) })
		flat := strings.Join(strings.Fields(out), " ")
		if !strings.Contains(flat, "[mcp_servers.github].env.GITHUB_TOKEN") || !strings.Contains(flat, `env_vars = ["GITHUB_TOKEN"]`) {
			t.Fatalf("csaw %s should say Codex takes the value as text:\n%s", strings.Join(args, " "), out)
		}
	}
	if !strings.Contains(env.readFile(".codex/config.toml"), "[mcp_servers.github]") {
		t.Fatal("the fragment should still be written: the value is no secret")
	}

	// A fragment that names the variable the way Codex reads it says nothing.
	if err := os.WriteFile(filepath.Join(reg, "mcp", "codex.toml"), []byte("[mcp_servers.github]\ncommand = \"npx\"\nenv_vars = [\"GITHUB_TOKEN\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := printed(t, func() { env.run("mcp", "sync", "codex", "--from", "reg", "--apply") })
	if strings.Contains(out, "[mcp_servers.github].env") || strings.Contains(out, "as it is") {
		t.Fatalf("nothing to say about a variable passed by name:\n%s", out)
	}
}
