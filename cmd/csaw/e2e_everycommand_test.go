package main

import (
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// runnable lists every command a person can run, by its full name.
func runnable(root *cobra.Command) map[string]*cobra.Command {
	found := map[string]*cobra.Command{}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		if cmd.RunE != nil || cmd.Run != nil {
			found[cmd.CommandPath()] = cmd
		}
		for _, child := range cmd.Commands() {
			walk(child)
		}
	}
	walk(root)
	return found
}

// The contract is by list: a command that changes something is in writes
// and takes --dry-run, and one that only reports is in reads. A command
// added without being put in one of them would have neither.
func TestEveryCommandIsAWriterOrAReader(t *testing.T) {
	commands := runnable(newRootCommand())
	for name, cmd := range commands {
		switch {
		case writes[name] && reads[name]:
			t.Errorf("%s is listed as both a command that writes and one that reads", name)
		case writes[name]:
			if cmd.Flags().Lookup("dry-run") == nil {
				t.Errorf("%s changes something and has no --dry-run", name)
			}
		case reads[name]:
			if cmd.Flags().Lookup("dry-run") != nil {
				t.Errorf("%s only reads, and has a --dry-run", name)
			}
		default:
			t.Errorf("%s is in neither list in contract.go: say whether it writes or reads", name)
		}
		if cmd.Root().PersistentFlags().Lookup("json") == nil {
			t.Fatalf("--json is not on every command")
		}
	}
	for _, list := range []map[string]bool{writes, reads} {
		for name := range list {
			if commands[name] == nil {
				t.Errorf("contract.go lists %s, and there is no such command to run", name)
			}
		}
	}
}

// dryRun runs a command with --dry-run and --json, and checks that it says
// it was a dry run, lists what it would do, and changed nothing: not in the
// project, not in csaw's home, not in any source.
func (e *e2eEnv) dryRun(args ...string) map[string]any {
	e.t.Helper()
	before := e.snapshot()
	doc, err := e.jsonRun(append(append([]string{}, args...), "--dry-run")...)
	what := "csaw " + strings.Join(args, " ") + " --dry-run"
	if err != nil {
		e.t.Fatalf("%s: %v\n%v", what, err, doc)
	}
	if at(doc, "ok") != true || at(doc, "dry_run") != true {
		e.t.Fatalf("%s did not say it was a dry run: %v", what, doc)
	}
	if steps, _ := at(doc, "result", "plan").([]any); len(steps) == 0 {
		e.t.Fatalf("%s lists nothing it would do: %v", what, doc)
	}
	e.unchangedSince(before, what)
	return doc
}

func TestE2EADryRunOfEveryWritingCommandChangesNothing(t *testing.T) {
	covered := map[string]bool{}
	try := func(env *e2eEnv, command string, args ...string) {
		t.Helper()
		if !writes[command] {
			t.Fatalf("%s is not in the list of commands that write", command)
		}
		covered[command] = true
		env.dryRun(args...)
	}

	t.Run("in a project with a team's context mounted", func(t *testing.T) {
		env := newE2EEnv(t)
		work, url, lockedCommit := env.teamProject()
		root := filepath.Dir(env.projectDir)
		writeProjectFile(t, env, "notes.md", "my notes")

		try(env, "csaw unmount", "unmount")
		try(env, "csaw use", "use", "team/backend", "--tools", "claude")
		try(env, "csaw mount", "mount", "team/rules/**")
		try(env, "csaw mount paths", "mount", "paths", "team/rules/**", "--keep")
		try(env, "csaw mount profile", "mount", "profile", "team/backend")
		try(env, "csaw pin", "pin", "team@"+lockedCommit)
		try(env, "csaw show", "show", "AGENTS.md")
		try(env, "csaw hide", "hide", "notes.md")
		try(env, "csaw config set", "config", "set", "tools", "claude")
		try(env, "csaw bundle", "bundle", "-o", filepath.Join(root, "context.csawbundle"))
		try(env, "csaw source add", "source", "add", "other", url)
		try(env, "csaw source remove", "source", "remove", "team")
		try(env, "csaw source clone", "source", "clone", "team", filepath.Join(root, "team-working-copy"))
		try(env, "csaw init", "init", filepath.Join(root, "new-source"))
		try(env, "csaw sync", "sync")
		try(env, "csaw hook session-start", "hook", "session-start")

		// A source that has moved on: something to pull, then to update.
		env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "newer rule")
		try(env, "csaw pull", "pull", "team")
		env.run("pull", "team")
		try(env, "csaw update", "update")

		// An edited copy: something to propose. An edit in the source's
		// checkout: something to push.
		writeProjectFile(t, env, ".claude/rules/go.md", "rule v1, edited here")
		try(env, "csaw propose", "propose")
		writeFile(t, filepath.Join(env.csawHome, "sources", "team", "rules", "extra.md"), "a new rule")
		try(env, "csaw push", "push", "team")

		env.run("pin", "team@"+lockedCommit)
		try(env, "csaw unpin", "unpin", "team")
	})

	t.Run("in a project with no policy", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		try(env, "csaw audit", "audit", "--init")
	})

	t.Run("with sources to write to", func(t *testing.T) {
		env := newE2EEnv(t)
		env.seedProject()
		root := filepath.Dir(env.projectDir)
		team := env.createRegistry("team", map[string]string{
			"csaw.yml":                           "default:\n  include: [AGENTS.md, skills/**, mcp/**]\n",
			"AGENTS.md":                          "team rules",
			"skills/demo/SKILL.md":               "---\nname: demo\ndescription: a demo skill\n---\n",
			"skills/experimental/debug/SKILL.md": "---\nname: debug\ndescription: debug things\n---\n",
			"mcp/codex.toml":                     "[mcp_servers.docs]\ncommand = \"docs-server\"\n",
		})
		personal := env.createRegistry("personal", map[string]string{"csaw.yml": "default:\n  include:\n    - \"**/*\"\n"})
		env.run("source", "add", "team", team)
		env.run("source", "add", "personal", personal, "--priority", "10")

		try(env, "csaw fork", "fork", "team/AGENTS.md", "--into", "personal")
		try(env, "csaw promote", "promote", "team/skills/experimental/debug")
		try(env, "csaw export plugin", "export", "plugin", "team", "--out", filepath.Join(root, "plugin"))
		try(env, "csaw export marketplace", "export", "marketplace", "team", "--out", filepath.Join(root, "market"))
		try(env, "csaw mcp sync", "mcp", "sync", "codex", "--from", "team", "--apply")
	})

	t.Run("in a source that vendors another", func(t *testing.T) {
		env := newE2EEnv(t)
		_, _, url := vendoringSource(env, map[string]string{"skills/pdf/SKILL.md": "version one"})
		try(env, "csaw vendor add", "vendor", "add", "community", url, "--include", "skills/**")
		env.run("vendor", "add", "community", url, "--include", "skills/**")
		try(env, "csaw vendor sync", "vendor", "sync", "community")
		env.run("vendor", "sync", "community")
		try(env, "csaw vendor promote", "vendor", "promote", "community/skills/pdf/SKILL.md", "--into", "skills/pdf/SKILL.md")
		try(env, "csaw vendor remove", "vendor", "remove", "community")
	})

	t.Run("with a tool's own settings", func(t *testing.T) {
		env := newE2EEnv(t)
		toolHomes(t)
		// Inside the test's root, so the check for changes sees it.
		claude := filepath.Join(filepath.Dir(env.projectDir), "claude-home")
		t.Setenv("CLAUDE_CONFIG_DIR", claude)
		writeFile(t, filepath.Join(claude, "settings.json"), "{}\n")
		try(env, "csaw hook install", "hook", "install", "--tool", "claude")
		env.run("hook", "install", "--tool", "claude")
		try(env, "csaw hook remove", "hook", "remove", "--tool", "claude")
	})

	var missed []string
	for name := range writes {
		if !covered[name] {
			missed = append(missed, name)
		}
	}
	sort.Strings(missed)
	if len(missed) > 0 {
		t.Errorf("no dry run was tried for: %s", strings.Join(missed, ", "))
	}
}

func TestE2EEveryReadingCommandPrintsOneReport(t *testing.T) {
	covered := map[string]bool{}
	// report runs a reading command with --json. It may fail as a check
	// that found something; it still has to print its report, alone.
	report := func(env *e2eEnv, command string, args ...string) map[string]any {
		t.Helper()
		if !reads[command] {
			t.Fatalf("%s is not in the list of commands that read", command)
		}
		covered[command] = true
		before := env.snapshot()
		doc, err := env.jsonRun(args...)
		if err != nil && exitCode(err) != 4 {
			t.Fatalf("csaw %s --json: %v", strings.Join(args, " "), err)
		}
		if len(doc) == 0 {
			t.Fatalf("csaw %s --json printed an empty report", strings.Join(args, " "))
		}
		// A report is the command's own document, not the one a command
		// that writes gets wrapped in.
		if _, wrapped := doc["dry_run"]; wrapped {
			t.Fatalf("csaw %s --json printed the wrapper for commands that write: %v", strings.Join(args, " "), doc)
		}
		env.unchangedSince(before, "csaw "+strings.Join(args, " ")+" --json")
		return doc
	}

	t.Run("in a project", func(t *testing.T) {
		env := newE2EEnv(t)
		env.teamProject()
		toolHomes(t)
		// csaw makes its own folders the first time anything needs them.
		env.run("status")

		report(env, "csaw status", "status")
		report(env, "csaw check", "check")
		report(env, "csaw inspect", "inspect")
		report(env, "csaw diff", "diff", "AGENTS.md")
		report(env, "csaw verify", "verify")
		report(env, "csaw which", "which", "demo")
		report(env, "csaw lock digest", "lock", "digest")
		report(env, "csaw lock diff", "lock", "diff")
		report(env, "csaw find", "find", "demo")
		report(env, "csaw lint", "lint", "--source", "team")
		report(env, "csaw config get", "config", "get", "tools")
		report(env, "csaw config list", "config", "list")
		report(env, "csaw source list", "source", "list")
		report(env, "csaw profile", "profile")
		report(env, "csaw profile list", "profile", "list")
		report(env, "csaw profile show", "profile", "show", "team/backend")
		report(env, "csaw hook status", "hook", "status")
		report(env, "csaw version", "version")

		// csaw report reads the project as the others do and changes
		// nothing in it. What it reports is a page, written under csaw's
		// home, so with --json it prints the result document that names
		// the file, and that file is the one thing that may appear.
		if !reads["csaw report"] {
			t.Fatal("csaw report is not in the list of commands that read")
		}
		covered["csaw report"] = true
		before := env.snapshot()
		doc, err := env.jsonRun("report")
		if err != nil {
			t.Fatalf("csaw report --json: %v", err)
		}
		written, _ := at(doc, "result", "report").(string)
		if at(doc, "ok") != true || at(doc, "command") != "csaw report" || written == "" {
			t.Fatalf("csaw report --json = %v, want a result document that names the page", doc)
		}
		page, err := filepath.Rel(filepath.Dir(env.projectDir), written)
		if err != nil || filepath.Dir(written) != filepath.Join(env.csawHome, "reports") {
			t.Fatalf("csaw report wrote %s, want a file in the reports folder of csaw's home (%v)", written, err)
		}
		after := env.snapshot()
		delete(after, filepath.ToSlash(page))
		delete(after, filepath.ToSlash(filepath.Dir(page))+"/")
		for path, was := range before {
			if now, ok := after[path]; !ok || now != was {
				t.Errorf("csaw report --json changed %s", path)
			}
			delete(after, path)
		}
		for path := range after {
			t.Errorf("csaw report --json added %s", path)
		}
	})

	t.Run("in a source that vendors another", func(t *testing.T) {
		env := newE2EEnv(t)
		_, _, url := vendoringSource(env, map[string]string{"skills/pdf/SKILL.md": "version one"})
		env.run("vendor", "add", "community", url, "--include", "skills/**")
		env.run("vendor", "sync", "community")
		report(env, "csaw vendor list", "vendor", "list")
		report(env, "csaw vendor audit", "vendor", "audit")
	})

	var missed []string
	for name := range reads {
		if !covered[name] {
			missed = append(missed, name)
		}
	}
	sort.Strings(missed)
	if len(missed) > 0 {
		t.Errorf("no report was asked of: %s", strings.Join(missed, ", "))
	}
}
