package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// jsonRun runs a csaw command with --json and returns the one document it
// printed and the error it returned. Anything on standard output beside a
// single JSON document fails the test: that is the promise.
func (e *e2eEnv) jsonRun(args ...string) (map[string]any, error) {
	e.t.Helper()
	var doc map[string]any
	var runErr error
	var stdout string
	// What csaw says to a person goes to the process's standard output;
	// with --json none of it may.
	loose := printed(e.t, func() {
		stdout, runErr = e.runAllowError(append(args, "--json")...)
	})
	if strings.TrimSpace(loose) != "" {
		e.t.Fatalf("csaw %s --json printed outside its document:\n%s", strings.Join(args, " "), loose)
	}
	decoder := json.NewDecoder(strings.NewReader(stdout))
	if err := decoder.Decode(&doc); err != nil {
		e.t.Fatalf("csaw %s --json did not print a JSON document: %v\n%s", strings.Join(args, " "), err, stdout)
	}
	if decoder.More() {
		e.t.Fatalf("csaw %s --json printed more than one document:\n%s", strings.Join(args, " "), stdout)
	}
	return doc, runErr
}

// at reads a value from a decoded document by keys: at(doc, "error", "code").
func at(doc any, keys ...string) any {
	for _, key := range keys {
		object, ok := doc.(map[string]any)
		if !ok {
			return nil
		}
		doc = object[key]
	}
	return doc
}

func strs(value any) []string {
	list, _ := value.([]any)
	out := make([]string, 0, len(list))
	for _, item := range list {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// snapshot records every file under the test's root: the project, csaw's
// home and the sources. Git's own bookkeeping is left out, except the
// exclude file, which csaw writes.
func (e *e2eEnv) snapshot() map[string]string {
	e.t.Helper()
	root := filepath.Dir(e.projectDir)
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if strings.Contains("/"+rel+"/", "/.git/") && !strings.HasSuffix(rel, ".git/info/exclude") {
			if entry.IsDir() && !strings.HasSuffix(rel, "/.git") && !strings.HasSuffix(rel, ".git/info") {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		switch {
		case info.IsDir():
			files[rel+"/"] = "dir"
		case info.Mode()&os.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			files[rel] = "link " + target
		default:
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(content)
			files[rel] = hex.EncodeToString(sum[:8])
		}
		return nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return files
}

// unchangedSince fails the test if any file was added, removed or changed
// since before was taken.
func (e *e2eEnv) unchangedSince(before map[string]string, what string) {
	e.t.Helper()
	after := e.snapshot()
	var diffs []string
	for path, was := range before {
		now, ok := after[path]
		switch {
		case !ok:
			diffs = append(diffs, "removed "+path)
		case now != was:
			diffs = append(diffs, "changed "+path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			diffs = append(diffs, "added "+path)
		}
	}
	if len(diffs) > 0 {
		sort.Strings(diffs)
		e.t.Fatalf("%s changed files:\n  %s", what, strings.Join(diffs, "\n  "))
	}
}

func planActions(doc map[string]any) map[string]string {
	actions := map[string]string{}
	steps, _ := at(doc, "result", "plan").([]any)
	for _, step := range steps {
		path, _ := at(step, "path").(string)
		action, _ := at(step, "action").(string)
		actions[path] = action
	}
	return actions
}

func twoSources(env *e2eEnv) {
	team := env.createRegistry("team", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "team go rules",
	})
	personal := env.createRegistry("personal", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "my instructions",
		"rules/me.md": "my rules",
	})
	env.run("source", "add", "team", team, "--priority", "50")
	env.run("source", "add", "personal", personal, "--priority", "10")
}

func TestE2EUseWithJSONPrintsOneResultDocument(t *testing.T) {
	env := newE2EEnv(t)
	twoSources(env)

	doc, err := env.jsonRun("use", "team/default", "--tools", "claude")
	if err != nil {
		t.Fatalf("use failed: %v", err)
	}
	if at(doc, "ok") != true || at(doc, "command") != "csaw use" || at(doc, "dry_run") != false {
		t.Fatalf("envelope: %v", doc)
	}
	files := strs(at(doc, "result", "files"))
	for _, want := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md"} {
		if !contains(files, want) {
			t.Errorf("result.files %v does not list %s", files, want)
		}
	}
	if placed, _ := at(doc, "result", "placed").(float64); int(placed) != len(files) {
		t.Errorf("placed = %v, want %d", at(doc, "result", "placed"), len(files))
	}
	digest, _ := at(doc, "result", "lock", "digest").(string)
	if !strings.HasPrefix(digest, "sha256:") || at(doc, "result", "lock", "present") != true {
		t.Errorf("result.lock = %v", at(doc, "result", "lock"))
	}
	if _, ok := at(doc, "messages").([]any); !ok {
		t.Errorf("messages is not a list: %v", at(doc, "messages"))
	}
	if got := strs(at(doc, "result", "tools")); len(got) != 1 || got[0] != "claude" {
		t.Errorf("result.tools = %v", got)
	}
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

func TestE2EDryRunOfUseChangesNothingAndListsThePlan(t *testing.T) {
	env := newE2EEnv(t)
	twoSources(env)
	before := env.snapshot()

	doc, err := env.jsonRun("use", "team/default", "--tools", "claude", "--dry-run")
	if err != nil {
		t.Fatalf("dry run failed: %v", err)
	}
	env.unchangedSince(before, "csaw use --dry-run")
	if at(doc, "dry_run") != true {
		t.Errorf("dry_run = %v", at(doc, "dry_run"))
	}
	actions := planActions(doc)
	for _, path := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md"} {
		if actions[path] != "add" {
			t.Errorf("plan for %s = %q, want add (%v)", path, actions[path], actions)
		}
	}

	// The text form says the same and says that nothing was changed.
	text := env.said("use", "team/default", "--tools", "claude", "--dry-run")
	if !strings.Contains(text, "nothing was changed") || !strings.Contains(text, "add AGENTS.md") {
		t.Errorf("dry run text:\n%s", text)
	}
	env.unchangedSince(before, "csaw use --dry-run")

	// After the mount, the same dry run has nothing to add, and a dry run
	// of another profile says what goes and what comes.
	env.run("use", "team/default", "--tools", "claude")
	mounted := env.snapshot()
	doc, err = env.jsonRun("use", "personal/default", "--tools", "claude", "--dry-run")
	if err != nil {
		t.Fatalf("dry run failed: %v", err)
	}
	env.unchangedSince(mounted, "csaw use --dry-run over a mount")
	actions = planActions(doc)
	if actions["AGENTS.md"] != "replace" || actions[".claude/rules/me.md"] != "add" || actions[".claude/rules/go.md"] != "remove" {
		t.Errorf("plan over a mount = %v", actions)
	}
}

// A mount that would have asked about a file stops, and the error says
// which flags answer the question.
func TestE2EAFileInTheWayIsADecisionWithItsFlags(t *testing.T) {
	env := newE2EEnv(t)
	twoSources(env)
	writeProjectFile(t, env, "AGENTS.md", "the project's own")
	before := env.snapshot()

	for _, args := range [][]string{
		{"use", "team/default", "--tools", "claude"},
		{"use", "team/default", "--tools", "claude", "--dry-run"},
	} {
		doc, err := env.jsonRun(args...)
		if err == nil {
			t.Fatalf("csaw %s passed over a file in the way", strings.Join(args, " "))
		}
		env.unchangedSince(before, "a mount that stopped at a file in the way")
		if exitCode(err) != 3 {
			t.Errorf("exit status = %d, want 3", exitCode(err))
		}
		if at(doc, "ok") != false || at(doc, "error", "code") != "mount.conflict" || at(doc, "error", "class") != "decision" || at(doc, "error", "exit") != float64(3) {
			t.Fatalf("error = %v", at(doc, "error"))
		}
		if paths := strs(at(doc, "error", "decision", "paths")); len(paths) != 1 || paths[0] != "AGENTS.md" {
			t.Errorf("decision.paths = %v", paths)
		}
		var flags []string
		options, _ := at(doc, "error", "decision", "options").([]any)
		for _, option := range options {
			flag, _ := at(option, "flag").(string)
			flags = append(flags, flag)
			if does, _ := at(option, "does").(string); does == "" {
				t.Errorf("option %s does not say what it does", flag)
			}
		}
		if strings.Join(flags, " ") != "--force --skip-conflicts" {
			t.Errorf("decision flags = %v", flags)
		}
	}

	// The dry run still shows its plan beside the error.
	doc, _ := env.jsonRun("use", "team/default", "--tools", "claude", "--dry-run")
	if planActions(doc)["AGENTS.md"] != "ask" {
		t.Errorf("plan = %v", planActions(doc))
	}
	// And with the flag the error named, the mount goes through.
	doc, err := env.jsonRun("use", "team/default", "--tools", "claude", "--force")
	if err != nil || at(doc, "result", "stashed") != float64(1) {
		t.Fatalf("use --force: %v, %v", err, doc)
	}
}

func TestE2EMountSaysWhichSourceWonAPath(t *testing.T) {
	env := newE2EEnv(t)
	twoSources(env)

	text := env.said("mount", "team/**", "personal/**", "--tools", "claude", "--dry-run")
	if !strings.Contains(text, "AGENTS.md: mounted from team, not from personal") {
		t.Errorf("dry run does not say which AGENTS.md wins:\n%s", text)
	}

	doc, err := env.jsonRun("mount", "team/**", "personal/**", "--tools", "claude")
	if err != nil {
		t.Fatal(err)
	}
	shadowed, _ := at(doc, "result", "shadowed").([]any)
	if len(shadowed) != 1 {
		t.Fatalf("shadowed = %v", shadowed)
	}
	if at(shadowed[0], "path") != "AGENTS.md" || at(shadowed[0], "from") != "team" || at(shadowed[0], "why") != "priority" || strings.Join(strs(at(shadowed[0], "over")), ",") != "personal" {
		t.Errorf("shadowed[0] = %v", shadowed[0])
	}
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Errorf("AGENTS.md = %q", got)
	}

	// Said in words too, once.
	env.run("unmount")
	text = env.said("mount", "team/**", "personal/**", "--tools", "claude")
	if strings.Count(text, "mounted from team, not from personal") != 1 {
		t.Errorf("mount does not say once which AGENTS.md won:\n%s", text)
	}
}

// A mistake on the command line is its own class, and with --json it is a
// document like any other failure.
func TestRunCLIReportsUsageErrorsAsDocuments(t *testing.T) {
	newE2EEnv(t)
	for _, args := range [][]string{
		{"use", "--json"},
		{"status", "--no-such-flag", "--json"},
		{"no-such-command", "--json"},
	} {
		var stdout, stderr bytes.Buffer
		code := runCLI(args, &stdout, &stderr)
		if code != 2 {
			t.Errorf("csaw %s: exit %d, want 2\n%s", strings.Join(args, " "), code, stderr.String())
		}
		var doc map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil {
			t.Fatalf("csaw %s: stdout is not one JSON document: %v\n%s", strings.Join(args, " "), err, stdout.String())
		}
		if at(doc, "ok") != false || at(doc, "error", "class") != "usage" || at(doc, "error", "code") != "usage" {
			t.Errorf("csaw %s: %v", strings.Join(args, " "), doc)
		}
		if strings.TrimSpace(stderr.String()) == "" {
			t.Errorf("csaw %s: nothing on standard error for a person", strings.Join(args, " "))
		}
	}

	// Without --json nothing is printed on standard output.
	var stdout, stderr bytes.Buffer
	if code := runCLI([]string{"use"}, &stdout, &stderr); code != 2 || stdout.Len() != 0 {
		t.Errorf("csaw use: exit %d, stdout %q", code, stdout.String())
	}
}

func TestVersionWithJSON(t *testing.T) {
	env := newE2EEnv(t)
	doc, err := env.jsonRun("version")
	if err != nil {
		t.Fatal(err)
	}
	if at(doc, "version") != version || at(doc, "lock_version") != float64(1) || at(doc, "contract") != float64(1) {
		t.Errorf("version --json = %v", doc)
	}
	if got := strings.TrimSpace(env.run("version")); got != version {
		t.Errorf("version = %q", got)
	}
}

// Where csaw would ask a person, a run with nobody to ask says what it
// needs to know as data: the question, and each answer as what to pass.
func TestE2EAQuestionNobodyCanAnswerComesBackAsItsAnswers(t *testing.T) {
	flagsOf := func(doc map[string]any) []string {
		var flags []string
		options, _ := at(doc, "error", "decision", "options").([]any)
		for _, option := range options {
			flag, _ := at(option, "flag").(string)
			flags = append(flags, flag)
			if does, _ := at(option, "does").(string); does == "" {
				t.Errorf("option %s does not say what it does", flag)
			}
		}
		return flags
	}

	t.Run("which profile", func(t *testing.T) {
		env := newE2EEnv(t)
		twoSources(env)
		before := env.snapshot()
		doc, err := env.jsonRun("mount")
		if exitCode(err) != 3 || at(doc, "error", "code") != "mount.profile_needed" || at(doc, "error", "class") != "decision" {
			t.Fatalf("csaw mount with nothing named: exit %d, %v", exitCode(err), doc)
		}
		if question, _ := at(doc, "error", "decision", "question").(string); question == "" {
			t.Error("the decision asks no question")
		}
		flags := flagsOf(doc)
		if !contains(flags, "team/default") || !contains(flags, "personal/default") {
			t.Fatalf("the decision's answers = %v, want every profile as the argument that picks it", flags)
		}
		env.unchangedSince(before, "a mount that had to ask which profile")
		// An answer it gave is one it takes.
		if _, err := env.jsonRun("use", "team/default", "--tools", "claude"); err != nil {
			t.Fatalf("csaw use team/default: %v", err)
		}
	})

	t.Run("whether to trust the sources a lock names", func(t *testing.T) {
		env := newE2EEnv(t)
		authorProject := env.projectDir
		env.teamProject()
		env.teammate("newcomer", authorProject)
		// csaw makes its own empty folders the first time it runs.
		env.run("status")
		before := env.snapshot()

		for _, args := range [][]string{{"sync"}, {"sync", "--dry-run"}} {
			doc, err := env.jsonRun(args...)
			if exitCode(err) != 3 || at(doc, "error", "code") != "sync.sources_unregistered" {
				t.Fatalf("csaw %s on a machine without the lock's source: exit %d, %v", strings.Join(args, " "), exitCode(err), doc)
			}
			if named := strs(at(doc, "error", "decision", "sources")); len(named) != 1 || named[0] != "team" {
				t.Errorf("decision.sources = %v", named)
			}
			if flags := flagsOf(doc); len(flags) != 1 || flags[0] != "--yes" {
				t.Errorf("the decision's answers = %v", flags)
			}
		}
		env.unchangedSince(before, "a sync that had to ask before trusting a source")
		if _, err := env.jsonRun("sync", "--yes"); err != nil {
			t.Fatalf("csaw sync --yes: %v", err)
		}
		if !env.fileExists("AGENTS.md") {
			t.Fatal("csaw sync --yes mounted nothing")
		}
	})
}

// A command that did part of its work and then failed says which part: a
// program that ran it has nothing else to tell what moved.
func TestE2EAFailedRunStillSaysWhatItDid(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	work, url := env.remoteSource("other", map[string]string{"AGENTS.md": "other"})
	env.run("source", "add", "other", url)
	if err := os.RemoveAll(filepath.Join(filepath.Dir(work), "other.git")); err != nil {
		t.Fatal(err)
	}

	doc, err := env.jsonRun("pull")
	if err == nil || at(doc, "ok") != false {
		t.Fatalf("pull with a source that cannot be reached: %v (%v)", doc, err)
	}
	if pulled, failed := strs(at(doc, "result", "pulled")), strs(at(doc, "result", "failed")); !contains(pulled, "team") || !contains(failed, "other") {
		t.Fatalf("result = %v, want team pulled and other failed", at(doc, "result"))
	}

	// A command that failed before it did anything has nothing to say.
	doc, err = env.jsonRun("config", "set", "no-such-key", "x")
	if err == nil || at(doc, "result") != nil {
		t.Fatalf("a refused config set: %v (%v)", doc, err)
	}
}

// The plan for a path that changes hands names the source that has it now
// as the one it is taken from, not as the one it will come from.
func TestE2EAPlanSaysWhichSourceAPathIsTakenFrom(t *testing.T) {
	env := newE2EEnv(t)
	twoSources(env)
	env.run("use", "team/default", "--tools", "claude")
	doc, err := env.jsonRun("use", "personal/default", "--tools", "claude", "--dry-run")
	if err != nil {
		t.Fatalf("dry run failed: %v", err)
	}
	steps, _ := at(doc, "result", "plan").([]any)
	for _, step := range steps {
		if at(step, "path") != "AGENTS.md" {
			continue
		}
		if at(step, "source") != "personal" || at(step, "detail") != "in place of the one mounted from team" {
			t.Fatalf("the step for AGENTS.md = %v", step)
		}
		return
	}
	t.Fatalf("no step for AGENTS.md in %v", steps)
}

func TestE2EVendorAddDoesNotEchoWhatSignsInToAURL(t *testing.T) {
	env := newE2EEnv(t)
	vendoringSource(env, map[string]string{"skills/pdf/SKILL.md": "version one"})
	for _, flag := range []string{"--dry-run", ""} {
		args := []string{"vendor", "add", "community", "https://a-token@example.com/org/skills"}
		if flag != "" {
			args = append(args, flag)
		}
		doc, err := env.jsonRun(args...)
		if err != nil {
			t.Fatalf("vendor add %s: %v", flag, err)
		}
		text, _ := json.Marshal(doc)
		if strings.Contains(string(text), "a-token") || at(doc, "result", "url") != "https://example.com/org/skills" {
			t.Fatalf("vendor add %s printed what signs in to the URL: %s", flag, text)
		}
	}
}
