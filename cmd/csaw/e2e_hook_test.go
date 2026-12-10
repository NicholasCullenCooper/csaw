package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// toolHomes points Claude Code's and Codex's own folders at scratch
// folders for the test, and returns them. Neither exists yet.
func toolHomes(t *testing.T) (claude string, codex string) {
	t.Helper()
	home := t.TempDir()
	claude, codex = filepath.Join(home, "claude-home"), filepath.Join(home, "codex-home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLAUDE_CONFIG_DIR", claude)
	t.Setenv("CODEX_HOME", codex)
	return claude, codex
}

func readJSONFile(t *testing.T, path string) map[string]any {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", path, err, content)
	}
	return doc
}

// sessionStartCommands lists the commands a hooks file runs at SessionStart.
func sessionStartCommands(t *testing.T, path string) []string {
	t.Helper()
	var commands []string
	groups, _ := at(readJSONFile(t, path), "hooks", "SessionStart").([]any)
	for _, group := range groups {
		handlers, _ := at(group, "hooks").([]any)
		for _, handler := range handlers {
			command, _ := at(handler, "command").(string)
			commands = append(commands, command)
		}
	}
	return commands
}

func TestE2EHookInstallAddsOneHookAndRemoveTakesOutOnlyThat(t *testing.T) {
	env := newE2EEnv(t)
	claude, codex := toolHomes(t)

	// With neither tool's folder there, csaw does not guess.
	if _, err := env.runAllowError("hook", "install"); exitCode(err) != 2 {
		t.Fatalf("hook install with no tool on the machine: exit %d (%v), want 2", exitCode(err), err)
	}

	// A person's own settings and hooks, which have to come through.
	writeFile(t, filepath.Join(claude, "settings.json"), `{
  "model": "opus",
  "hooks": {
    "SessionStart": [{"hooks": [{"type": "command", "command": "echo mine"}]}],
    "Stop": [{"hooks": [{"type": "command", "command": "echo done"}]}]
  }
}
`)
	if err := os.MkdirAll(codex, 0o755); err != nil {
		t.Fatal(err)
	}

	// A dry run says what it would add, and adds nothing.
	before := env.readOutside(filepath.Join(claude, "settings.json"))
	doc, err := env.jsonRun("hook", "install", "--dry-run")
	if err != nil {
		t.Fatalf("hook install --dry-run: %v", err)
	}
	planned, _ := at(doc, "result", "hooks").([]any)
	if len(planned) != 2 || len(at(doc, "result", "plan").([]any)) != 2 {
		t.Fatalf("hook install --dry-run = %v", doc)
	}
	// Each tool's hook says which tool runs it, and the dry run gives the
	// hook itself, for a settings file somebody else manages.
	for index, tool := range []string{"claude", "codex"} {
		want := "csaw hook session-start --tool " + tool
		handlers, _ := at(planned[index], "hook", "hooks", "SessionStart").([]any)
		if at(planned[index], "command") != want || len(handlers) != 1 {
			t.Fatalf("hook install --dry-run, for %s = %v", tool, planned[index])
		}
	}
	if env.readOutside(filepath.Join(claude, "settings.json")) != before {
		t.Fatal("a dry run changed the settings file")
	}
	if _, err := os.Stat(filepath.Join(codex, "hooks.json")); !os.IsNotExist(err) {
		t.Fatal("a dry run wrote Codex's hooks file")
	}

	out := env.run("hook", "install")
	if !strings.Contains(out, "Claude Code: added") || !strings.Contains(out, "Codex: added") || !strings.Contains(out, "/hooks") {
		t.Fatalf("hook install said:\n%s", out)
	}
	if got := sessionStartCommands(t, filepath.Join(claude, "settings.json")); len(got) != 2 || got[0] != "echo mine" || got[1] != "csaw hook session-start --tool claude" {
		t.Fatalf("Claude Code's SessionStart hooks = %v", got)
	}
	settings := readJSONFile(t, filepath.Join(claude, "settings.json"))
	if at(settings, "model") != "opus" || len(at(settings, "hooks", "Stop").([]any)) != 1 {
		t.Fatalf("the person's own settings did not come through: %v", settings)
	}
	if got := sessionStartCommands(t, filepath.Join(codex, "hooks.json")); len(got) != 1 || got[0] != "csaw hook session-start --tool codex" {
		t.Fatalf("Codex's SessionStart hooks = %v", got)
	}

	// Installing again adds nothing.
	if out := env.run("hook", "install"); !strings.Contains(out, "already has the hook") {
		t.Fatalf("a second hook install said:\n%s", out)
	}
	if got := sessionStartCommands(t, filepath.Join(claude, "settings.json")); len(got) != 2 {
		t.Fatalf("a second install added the hook again: %v", got)
	}

	status, err := env.jsonRun("hook", "status")
	if err != nil {
		t.Fatalf("hook status: %v", err)
	}
	for _, hook := range at(status, "hooks").([]any) {
		tool, _ := at(hook, "tool").(string)
		if at(hook, "installed") != true || at(hook, "command") != "csaw hook session-start --tool "+tool {
			t.Fatalf("hook status = %v", status)
		}
	}

	// Remove for one tool, then the other.
	env.run("hook", "remove", "--tool", "codex")
	if got := sessionStartCommands(t, filepath.Join(codex, "hooks.json")); len(got) != 0 {
		t.Fatalf("Codex still runs %v", got)
	}
	if got := sessionStartCommands(t, filepath.Join(claude, "settings.json")); len(got) != 2 {
		t.Fatalf("removing Codex's hook touched Claude Code's: %v", got)
	}
	env.run("hook", "remove")
	if got := sessionStartCommands(t, filepath.Join(claude, "settings.json")); len(got) != 1 || got[0] != "echo mine" {
		t.Fatalf("after remove, Claude Code's SessionStart hooks = %v", got)
	}
	settings = readJSONFile(t, filepath.Join(claude, "settings.json"))
	if at(settings, "model") != "opus" || len(at(settings, "hooks", "Stop").([]any)) != 1 {
		t.Fatalf("remove took out more than csaw's hook: %v", settings)
	}

	if _, err := env.runAllowError("hook", "install", "--tool", "cursor"); exitCode(err) != 2 {
		t.Fatalf("an unknown tool: exit %d (%v), want 2", exitCode(err), err)
	}
}

func TestE2EHookInstallChangesALinkedSettingsFileWhereItPoints(t *testing.T) {
	env := newE2EEnv(t)
	claude, _ := toolHomes(t)
	// Settings kept in a dotfiles folder and linked into place.
	dotfiles := filepath.Join(filepath.Dir(claude), "dotfiles")
	writeFile(t, filepath.Join(dotfiles, "claude-settings.json"), `{"model": "opus"}`+"\n")
	if err := os.MkdirAll(claude, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dotfiles, "claude-settings.json"), filepath.Join(claude, "settings.json")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}

	env.run("hook", "install", "--tool", "claude")
	info, err := os.Lstat(filepath.Join(claude, "settings.json"))
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced by a file (%v)", err)
	}
	if got := sessionStartCommands(t, filepath.Join(dotfiles, "claude-settings.json")); len(got) != 1 {
		t.Fatalf("the file the link points at holds %v", got)
	}
}

func TestE2ESessionStartSyncsWhatItCanAndNeverStopsASession(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	work, url, _ := env.teamProject()

	// Already in sync: nothing to say.
	if out := env.run("hook", "session-start"); strings.TrimSpace(out) != "" {
		t.Fatalf("session-start on a project in sync said:\n%s", out)
	}

	// A teammate's machine that has never seen the source. The hook does
	// not register it, mounts nothing, says why in one line, and exits 0.
	env.teammate("teammate", authorProject)
	gitBefore := gitOutput(t, env.projectDir, "status", "--porcelain", "--ignored")
	out, err := env.runAllowError("hook", "session-start")
	if err != nil {
		t.Fatalf("session-start failed, and a hook that fails is a session that does not start cleanly: %v", err)
	}
	if strings.Count(strings.TrimSpace(out), "\n") != 0 || !strings.Contains(out, "has not registered (team)") || strings.Contains(out, "--yes") {
		t.Fatalf("session-start with an unregistered source said:\n%s", out)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("session-start mounted from a source nobody registered")
	}
	if gitAfter := gitOutput(t, env.projectDir, "status", "--porcelain", "--ignored"); gitAfter != gitBefore {
		t.Fatalf("session-start with an unregistered source changed the project:\n%s", gitAfter)
	}
	sources, _ := env.jsonRun("source", "list")
	if len(at(sources, "sources").([]any)) != 0 {
		t.Fatal("session-start registered a source")
	}
	doc, err := env.jsonRun("hook", "session-start")
	if err != nil || at(doc, "ok") != true || at(doc, "result", "synced") != false || at(doc, "result", "code") != "sync.sources_unregistered" {
		t.Fatalf("session-start --json = %v (%v)", doc, err)
	}

	// Once the person has registered the source, the hook mounts.
	env.run("source", "add", "team", url)
	out = env.run("hook", "session-start")
	if !strings.Contains(out, "csaw: mounted this project's AI context") || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("session-start said:\n%s", out)
	}
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("AGENTS.md = %q", got)
	}
	if out := env.run("hook", "session-start"); strings.TrimSpace(out) != "" {
		t.Fatalf("a second session-start said:\n%s", out)
	}

	// The lock moves on (a teammate pulled a newer lock): the next session
	// start brings the files with it.
	env.chdir(authorProject)
	env.csawHome = filepath.Join(filepath.Dir(authorProject), ".csaw")
	os.Setenv("CSAW_HOME", env.csawHome)
	env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "newer rule")
	env.run("pull", "team")
	env.run("update")
	env.commitLock()
	teammateProject := filepath.Join(filepath.Dir(authorProject), "teammate", "project")
	runGit(t, teammateProject, "pull", "-q")
	env.csawHome = filepath.Join(filepath.Dir(authorProject), "teammate", ".csaw")
	os.Setenv("CSAW_HOME", env.csawHome)
	env.chdir(teammateProject)
	env.run("hook", "session-start")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("after the lock moved, the rule is %q", got)
	}

	// A file in the way is left alone, and said.
	env.run("unmount")
	writeProjectFile(t, env, "AGENTS.md", "the project's own instructions")
	out, err = env.runAllowError("hook", "session-start")
	if err != nil || !strings.Contains(out, "in the way") {
		t.Fatalf("session-start with a file in the way: %v\n%s", err, out)
	}
	if got := env.readFile("AGENTS.md"); got != "the project's own instructions" {
		t.Fatalf("session-start replaced a file that was in the way: %q", got)
	}
}

func TestE2ESessionStartIsSilentWhereThereIsNothingToSync(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	// A git repository with no lock.
	if out, err := env.runAllowError("hook", "session-start"); err != nil || strings.TrimSpace(out) != "" {
		t.Fatalf("session-start in a project with no lock: %v\n%s", err, out)
	}
	// Not a git repository at all.
	outside := t.TempDir()
	env.chdir(outside)
	if out, err := env.runAllowError("hook", "session-start"); err != nil || strings.TrimSpace(out) != "" {
		t.Fatalf("session-start outside a repository: %v\n%s", err, out)
	}
	doc, err := env.jsonRun("hook", "session-start")
	if err != nil || at(doc, "ok") != true || at(doc, "result", "synced") != false {
		t.Fatalf("session-start --json outside a repository = %v (%v)", doc, err)
	}
}

// readOutside reads a file that is not in the project.
func (e *e2eEnv) readOutside(path string) string {
	e.t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		e.t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}

// What the hook prints is put in front of the agent, so it prints its one
// line and nothing else: not the warnings a sync gives a person.
func TestE2ESessionStartPrintsItsOneLineAndNothingBesides(t *testing.T) {
	env := newE2EEnv(t)
	authorProject, authorHome := env.projectDir, env.csawHome
	work, url, _ := env.teamProject()
	env.teammate("teammate", authorProject)
	teammateProject, teammateHome := env.projectDir, env.csawHome
	env.run("source", "add", "team", url)
	env.run("sync")
	writeProjectFile(t, env, ".claude/rules/go.md", "an edit made in the project")

	env.chdir(authorProject)
	env.csawHome = authorHome
	os.Setenv("CSAW_HOME", authorHome)
	env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "newer rule")
	env.run("pull", "team")
	env.run("update")
	env.commitLock()
	runGit(t, teammateProject, "pull", "-q")
	env.chdir(teammateProject)
	env.csawHome = teammateHome
	os.Setenv("CSAW_HOME", teammateHome)

	var out string
	var err error
	loose := printed(t, func() { out, err = env.runAllowError("hook", "session-start") })
	if err != nil {
		t.Fatalf("session-start failed: %v", err)
	}
	if strings.TrimSpace(loose) != "" {
		t.Fatalf("session-start printed beside its one line:\n%s", loose)
	}
	if strings.TrimSpace(out) == "" || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("session-start said:\n%s", out)
	}
	// An edited copy the sync set aside is said in that line, with where.
	if !strings.Contains(out, "mounted this project's AI context") || !strings.Contains(out, "1 file edited in this project was replaced") || !strings.Contains(out, ".csaw-stash/modified") {
		t.Fatalf("session-start said:\n%s", out)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("the rule is %q", got)
	}
}

// A tool may read a project's instructions and skills as a session starts,
// before the hook has finished (Claude Code does). The session the hook
// mounts files in then has only the hook's line, so the line says so: read
// the instructions now, and a new session loads the rest.
func TestE2ESessionStartTellsTheAgentWhatThisSessionMayHaveMissed(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	_, url, _ := env.teamProject()
	env.teammate("teammate", authorProject)
	env.run("source", "add", "team", url)

	if _, err := env.runAllowError("hook", "session-start", "--tool", "cursor"); exitCode(err) != 2 {
		t.Fatalf("session-start for a tool csaw has no hook for: exit %d (%v), want 2", exitCode(err), err)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("session-start for a tool csaw has no hook for mounted the project's context")
	}
	out := env.run("hook", "session-start", "--tool", "codex")
	for _, want := range []string{"csaw: mounted this project's AI context", "may not have loaded them", "read AGENTS.md now", "a new session loads the rest"} {
		if !strings.Contains(out, want) {
			t.Fatalf("session-start does not say %q:\n%s", want, out)
		}
	}
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("session-start said more than one line:\n%s", out)
	}
	// A session that starts in sync missed nothing, and is told nothing.
	if out := env.run("hook", "session-start"); strings.TrimSpace(out) != "" {
		t.Fatalf("a second session-start said:\n%s", out)
	}
}

// The file the line names is one of two fixed names, and only when the
// project has it mounted: nothing a lock says is put in front of the agent.
func TestE2ESessionStartNamesNoFileWhereNoInstructionsAreMounted(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	_, url := env.remoteSource("rules", map[string]string{
		"csaw.yml":    "only-rules:\n  include:\n    - rules/**\n",
		"rules/go.md": "a rule",
	})
	env.run("source", "add", "rules", url)
	env.run("use", "rules/only-rules", "--tools", "claude")
	env.commitLock()
	env.teammate("teammate", authorProject)
	env.run("source", "add", "rules", url)

	out := env.run("hook", "session-start")
	if !strings.Contains(out, "may not have loaded them") || !strings.Contains(out, "a new session will") {
		t.Fatalf("session-start said:\n%s", out)
	}
	if strings.Contains(out, "read ") || strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Fatalf("session-start names a file to read where no instructions are mounted:\n%s", out)
	}
}

// claudeHookOutput reads what the hook printed for Claude Code: one line
// of JSON in the form Claude Code takes from a SessionStart hook. It
// returns the text Claude Code adds to the agent's context, and whether
// the hook asked for the skills to be looked for again.
func claudeHookOutput(t *testing.T, out string) (context string, reloadSkills bool) {
	t.Helper()
	line := strings.TrimSpace(out)
	if line == "" || strings.Count(line, "\n") != 0 {
		t.Fatalf("for Claude Code the hook prints one line of JSON, and printed:\n%s", out)
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		t.Fatalf("for Claude Code the hook prints JSON: %v\n%s", err, out)
	}
	if at(doc, "hookSpecificOutput", "hookEventName") != "SessionStart" {
		t.Fatalf("the hook's JSON does not name its event: %s", out)
	}
	context, _ = at(doc, "hookSpecificOutput", "additionalContext").(string)
	reloadSkills, _ = at(doc, "hookSpecificOutput", "reloadSkills").(bool)
	return context, reloadSkills
}

// Claude Code reads a project's instructions and looks for its skills as a
// session starts, before the hook has finished. So for Claude Code the hook
// gives what the session started without: the text of the instructions it
// just wrote, and a request to look for skills again. Rules are loaded
// once, so those it can only name.
func TestE2ESessionStartGivesClaudeCodeWhatTheSessionStartedWithout(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	work, url, _ := env.teamProject()
	env.teammate("teammate", authorProject)

	// What the hook could not do is said in the same form.
	context, reload := claudeHookOutput(t, env.run("hook", "session-start", "--tool", "claude"))
	if !strings.Contains(context, "has not registered") || reload {
		t.Fatalf("with an unregistered source the hook gave Claude Code (reload skills: %v):\n%s", reload, context)
	}

	env.run("source", "add", "team", url)
	context, reload = claudeHookOutput(t, env.run("hook", "session-start", "--tool", "claude"))
	for _, want := range []string{"csaw: mounted this project's AI context", "AGENTS.md", "team instructions", "1 rule file", "a new session"} {
		if !strings.Contains(context, want) {
			t.Fatalf("after mounting, the hook did not give Claude Code %q:\n%s", want, context)
		}
	}
	if !reload {
		t.Fatal("the hook mounted a skill and did not ask Claude Code to look for skills again")
	}
	// A session that starts in sync started with everything.
	if out := env.run("hook", "session-start", "--tool", "claude"); strings.TrimSpace(out) != "" {
		t.Fatalf("a second session-start said:\n%s", out)
	}

	// The lock moves on, twice: a rule, then a skill.
	teammateProject := filepath.Join(filepath.Dir(authorProject), "teammate", "project")
	moveLock := func(files map[string]string) {
		t.Helper()
		env.chdir(authorProject)
		env.csawHome = filepath.Join(filepath.Dir(authorProject), ".csaw")
		os.Setenv("CSAW_HOME", env.csawHome)
		env.pushSource(work, files, "a newer file")
		env.run("pull", "team")
		env.run("update")
		env.commitLock()
		runGit(t, teammateProject, "pull", "-q")
		env.csawHome = filepath.Join(filepath.Dir(authorProject), "teammate", ".csaw")
		os.Setenv("CSAW_HOME", env.csawHome)
		env.chdir(teammateProject)
	}

	// The session started with the instructions as they still are, so they
	// are not given again. The rule it started with is the old one.
	moveLock(map[string]string{"rules/go.md": "rule v2"})
	context, _ = claudeHookOutput(t, env.run("hook", "session-start", "--tool", "claude"))
	if !strings.Contains(context, "1 rule file") || strings.Contains(context, "team instructions") {
		t.Fatalf("after a rule changed, the hook gave Claude Code:\n%s", context)
	}

	// Skills are looked for again, and there is nothing else to say.
	moveLock(map[string]string{"skills/demo/SKILL.md": "---\nname: demo\ndescription: a newer demo skill\n---\n"})
	context, reload = claudeHookOutput(t, env.run("hook", "session-start", "--tool", "claude"))
	if !reload || !strings.Contains(context, "csaw: mounted") || strings.Contains(context, "rule file") || strings.Contains(context, "team instructions") || strings.Contains(context, "AGENTS.md") {
		t.Fatalf("after a skill changed, the hook gave Claude Code (reload skills: %v):\n%s", reload, context)
	}
}

// Claude Code takes a limited amount of text from a hook. Instructions
// longer than that are not cut short: the agent is told to read the file.
func TestE2ESessionStartHasClaudeCodeReadInstructionsTooLongToGive(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	long := "# Instructions\n\n" + strings.Repeat("Keep every function short and say what it is for.\n", 300) + "THE-LAST-LINE\n"
	_, url := env.remoteSource("long", map[string]string{
		"csaw.yml":  "all:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": long,
	})
	env.run("source", "add", "long", url)
	env.run("use", "long/all", "--tools", "claude")
	env.commitLock()
	env.teammate("teammate", authorProject)
	env.run("source", "add", "long", url)

	context, _ := claudeHookOutput(t, env.run("hook", "session-start", "--tool", "claude"))
	if !strings.Contains(context, "read AGENTS.md now") || strings.Contains(context, "THE-LAST-LINE") || strings.Contains(context, "Keep every function short") {
		t.Fatalf("with long instructions the hook gave Claude Code %d bytes:\n%.600s", len(context), context)
	}
}

// A source may give Claude Code its own CLAUDE.md. Then that file is the
// instructions, and its text is what the session started without.
func TestE2ESessionStartGivesClaudeCodeItsOwnInstructionFile(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	_, url := env.remoteSource("own", map[string]string{
		"csaw.yml":  "all:\n  include:\n    - CLAUDE.md\n",
		"CLAUDE.md": "instructions written for Claude Code",
	})
	env.run("source", "add", "own", url)
	env.run("use", "own/all", "--tools", "claude")
	env.commitLock()
	env.teammate("teammate", authorProject)
	env.run("source", "add", "own", url)

	context, _ := claudeHookOutput(t, env.run("hook", "session-start", "--tool", "claude"))
	if !strings.Contains(context, "CLAUDE.md") || !strings.Contains(context, "instructions written for Claude Code") || strings.Contains(context, "AGENTS.md") {
		t.Fatalf("the hook gave Claude Code:\n%s", context)
	}
}
