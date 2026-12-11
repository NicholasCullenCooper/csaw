package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skillsSource registers a team source with two skills, one of them not in
// the profile, and mounts the profile.
func skillsSource(env *e2eEnv) (work string, commit string) {
	env.t.Helper()
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":                    "backend:\n  include:\n    - AGENTS.md\n    - skills/code-review/**\n",
		"AGENTS.md":                   "# Team instructions\n",
		"skills/code-review/SKILL.md": "---\nname: code-review\ndescription: Review a change before it is merged\n---\n\n1. Read the diff.\n",
		"skills/deploy/SKILL.md":      "---\nname: deploy\ndescription: Ship a build to staging\n---\n\n1. Run `make image`.\n",
		"skills/deploy/push.sh":       "#!/bin/sh\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	return work, gitOutput(env.t, work, "rev-parse", "HEAD")
}

func TestE2EFindSearchesTheSourcesWithoutFetching(t *testing.T) {
	env := newE2EEnv(t)
	work, _ := skillsSource(env)

	out := env.run("find", "staging")
	if !strings.Contains(out, "team/skills/deploy") || !strings.Contains(out, `csaw mount paths "team/skills/deploy/**" --keep`) {
		t.Fatalf("find did not offer the skill that is not mounted:\n%s", out)
	}

	doc, err := env.jsonRun("find", "review", "--kind", "skill")
	if err != nil {
		t.Fatalf("find --json: %v", err)
	}
	matches := at(doc, "matches").([]any)
	if len(matches) != 1 || at(matches[0], "name") != "code-review" || at(matches[0], "source") != "team" ||
		at(matches[0], "mount") != "team/skills/code-review/**" || at(doc, "sources").(float64) != 1 {
		t.Fatalf("find --json = %v", doc)
	}
	// The file is where an agent can read it as it is.
	file := at(matches[0], "file").(string)
	if content, err := os.ReadFile(file); err != nil || !strings.Contains(string(content), "name: code-review") {
		t.Fatalf("the match's file %s cannot be read as the skill: %v", file, err)
	}

	// A skill pushed upstream is not found until csaw pull: find reads
	// what is on this machine and fetches nothing.
	env.pushSource(work, map[string]string{"skills/rollback/SKILL.md": "---\nname: rollback\ndescription: Undo a deploy\n---\n"}, "add rollback")
	doc, _ = env.jsonRun("find", "rollback")
	if len(at(doc, "matches").([]any)) != 0 {
		t.Fatal("find saw a skill that was never fetched")
	}
	env.run("pull", "team")
	doc, _ = env.jsonRun("find", "rollback")
	if len(at(doc, "matches").([]any)) != 1 {
		t.Fatalf("after csaw pull, find does not see the new skill: %v", doc)
	}

	if out := env.run("find", "kubernetes"); !strings.Contains(out, "nothing matches") {
		t.Fatalf("find with no match said:\n%s", out)
	}
	if _, err := env.runAllowError("find", "x", "--kind", "nonsense"); exitCode(err) != 2 {
		t.Fatalf("an unknown kind: exit %d (%v), want 2", exitCode(err), err)
	}
}

func TestE2EAnAgentFindsMountsAndIdentifiesASkill(t *testing.T) {
	env := newE2EEnv(t)
	_, commit := skillsSource(env)
	if env.fileExists(".claude/skills/deploy/SKILL.md") {
		t.Fatal("the deploy skill is mounted before it was asked for")
	}

	// What the find-skills skill tells an agent to do: search, then mount
	// the match beside what is already there.
	doc, err := env.jsonRun("find", "staging", "--kind", "skill")
	if err != nil {
		t.Fatalf("find --json: %v", err)
	}
	pattern := at(at(doc, "matches").([]any)[0], "mount").(string)
	result, err := env.jsonRun("mount", "paths", pattern, "--keep")
	if err != nil {
		t.Fatalf("mount paths --keep --json: %v", err)
	}
	if at(result, "ok") != true {
		t.Fatalf("mount paths --keep = %v", result)
	}
	for _, path := range []string{".claude/skills/deploy/SKILL.md", ".claude/skills/deploy/push.sh", ".claude/skills/code-review/SKILL.md", "AGENTS.md"} {
		if !env.fileExists(path) {
			t.Errorf("%s is not there after mounting the found skill with --keep", path)
		}
	}

	// And the skill's version is on record for whoever asks.
	for _, name := range []string{"deploy", ".claude/skills/deploy", ".claude/skills/deploy/SKILL.md", filepath.Join(env.projectDir, ".agents", "skills", "deploy", "SKILL.md")} {
		which, err := env.jsonRun("which", name)
		if err != nil {
			t.Fatalf("which %s: %v", name, err)
		}
		if at(which, "skill") != "deploy" || at(which, "source") != "team" || at(which, "source_path") != "skills/deploy/SKILL.md" ||
			at(which, "commit") != commit || at(which, "from") != "mount" || at(which, "kind") != "skill" {
			t.Fatalf("which %s = %v, want the deploy skill from team at %s", name, which, commit)
		}
		if sha, _ := at(which, "content_sha256").(string); len(sha) != 64 {
			t.Fatalf("which %s gives content hash %q", name, sha)
		}
		if digest, _ := at(which, "lock_digest").(string); !digestShape.MatchString(digest) {
			t.Fatalf("which %s gives lock digest %q", name, digest)
		}
		// Mounted for two tools: both places are named.
		if paths := strs(at(which, "paths")); len(paths) != 2 {
			t.Fatalf("which %s gives paths %v, want one for each tool", name, paths)
		}
	}
	if out := env.run("which", "deploy"); !strings.Contains(out, "skill:") || !strings.Contains(out, commit) {
		t.Fatalf("which said:\n%s", out)
	}

	_, err = env.jsonRun("which", "README.md")
	if errorCode(err) != "which.not_mounted" || exitCode(err) != 1 {
		t.Fatalf("which on a file csaw did not mount: code %s, exit %d", errorCode(err), exitCode(err))
	}
}

func TestE2EWhichAnswersFromTheLockWhereNothingWasMountedHere(t *testing.T) {
	env := newE2EEnv(t)
	_, commit := skillsSource(env)
	// A checkout that has the files and the lock, and no record of a mount:
	// a build machine the context was copied to.
	if err := os.RemoveAll(filepath.Join(env.projectDir, ".csaw-stash")); err != nil {
		t.Fatal(err)
	}
	which, err := env.jsonRun("which", "code-review")
	if err != nil {
		t.Fatalf("which: %v", err)
	}
	if at(which, "from") != "lock" || at(which, "commit") != commit || at(which, "source") != "team" {
		t.Fatalf("which from the lock alone = %v", which)
	}
}

func TestE2ELintHoldsASourcesSkillsToTheRules(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()

	// The source csaw init makes passes, warnings and all.
	source := filepath.Join(filepath.Dir(env.projectDir), "ai-config")
	env.run("init", source)
	if out := env.run("lint", source, "--strict"); !strings.Contains(out, "every rule passes") {
		t.Fatalf("csaw lint --strict on a new source said:\n%s", out)
	}

	// A skill that breaks a style rule passes, and fails --strict.
	writeFile(t, filepath.Join(source, "skills", "vague", "SKILL.md"), "---\nname: vague\ndescription: Does things\n---\n\nDo the thing well.\n")
	out := env.run("lint", source)
	if !strings.Contains(out, "skill.steps.missing") || !strings.Contains(out, "0 errors") {
		t.Fatalf("lint on a vague skill said:\n%s", out)
	}
	if _, err := env.runAllowError("lint", source, "--strict"); exitCode(err) != 4 || errorCode(err) != "lint.failed" {
		t.Fatalf("lint --strict with warnings: exit %d, code %s", exitCode(err), errorCode(err))
	}

	// MCP configuration inside a skill fails without --strict.
	writeFile(t, filepath.Join(source, "skills", "vague", ".mcp.json"), `{"mcpServers": {"db": {"command": "db-mcp"}}}`)
	doc, err := env.jsonRun("lint", source)
	if exitCode(err) != 4 {
		t.Fatalf("lint with MCP configuration inside a skill: exit %d (%v)", exitCode(err), err)
	}
	inside := false
	for _, finding := range at(doc, "findings").([]any) {
		if at(finding, "rule") == "skill.mcp.inside" && at(finding, "severity") == "error" && at(finding, "path") == "skills/vague/.mcp.json" {
			inside = true
		}
	}
	if !inside || at(doc, "errors").(float64) != 1 {
		t.Fatalf("lint --json = %v", doc)
	}

	// By registered name, and from inside the folder.
	project := env.projectDir
	env.run("source", "add", "mine", source)
	if _, err := env.runAllowError("lint", "--source", "mine"); exitCode(err) != 4 {
		t.Fatalf("lint --source: exit %d (%v)", exitCode(err), err)
	}
	env.chdir(source)
	if _, err := env.runAllowError("lint"); exitCode(err) != 4 {
		t.Fatalf("lint in the source's folder: exit %d (%v)", exitCode(err), err)
	}

	// A folder that is no source is a mistake on the command line, and is
	// not walked.
	env.chdir(project)
	if _, err := env.runAllowError("lint"); exitCode(err) != 2 {
		t.Fatalf("lint in a project: exit %d (%v), want 2", exitCode(err), err)
	}

	rules, err := env.jsonRun("lint", "--rules")
	if err != nil || len(at(rules, "rules").([]any)) < 10 {
		t.Fatalf("lint --rules --json = %v (%v)", rules, err)
	}
}

func TestE2EExportCanLeaveMCPServersOut(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":             "all:\n  include:\n    - skills/**\n    - mcp/**\n",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: a demo skill\n---\n",
		"mcp/claude-code.json": `{"mcpServers": {"docs": {"command": "docs-mcp"}}}`,
	})
	env.run("source", "add", "team", reg)

	with := filepath.Join(filepath.Dir(env.projectDir), "with")
	env.run("export", "plugin", "team/all", "--out", with)
	if _, err := os.Stat(filepath.Join(with, ".mcp.json")); err != nil {
		t.Fatalf("a plain export does not carry the MCP servers: %v", err)
	}

	without := filepath.Join(filepath.Dir(env.projectDir), "without")
	doc, err := env.jsonRun("export", "plugin", "team/all", "--out", without, "--no-mcp")
	if err != nil {
		t.Fatalf("export --no-mcp: %v", err)
	}
	if _, err := os.Stat(filepath.Join(without, ".mcp.json")); !os.IsNotExist(err) {
		t.Fatalf("export --no-mcp wrote .mcp.json (%v)", err)
	}
	if _, err := os.Stat(filepath.Join(without, "skills", "demo", "SKILL.md")); err != nil {
		t.Fatalf("export --no-mcp left the skill out: %v", err)
	}
	said := strings.Join(strs(at(doc, "result", "omitted")), "\n")
	if !strings.Contains(said, "MCP servers left out") {
		t.Fatalf("export --no-mcp does not say what it left out: %v", doc)
	}
}
