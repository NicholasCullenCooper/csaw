package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The latest release is v0.10.0, so the first thing this csaw meets on a
// machine that already uses csaw is what v0.10.0 left there: a config.yml
// that may name tools csaw no longer mounts for, and projects mounted as
// links with a record that has no mode, no hashes, and no lock. These tests
// hold the way across. The shapes below were taken from a v0.10.0 binary
// built from its tag and run against a scratch home.

// A setting written by v0.10.0 can name a tool this csaw does not mount
// for. Passing it by without a word would make files that used to be
// mounted just stop appearing.
func TestE2EUseSaysWhichConfiguredToolsItLeavesOut(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":               "default:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/**\n",
		"AGENTS.md":              "# Team\n",
		"rules/go.md":            "Wrap errors.\n",
		"skills/review/SKILL.md": "---\nname: review\ndescription: Review a change\n---\nReview it.\n",
	})
	env.run("source", "add", "team", reg)
	config := filepath.Join(env.csawHome, "config.yml")

	// As v0.10.0's `csaw config set tools claude,cursor,codex` wrote it.
	appendFile(t, config, "tools:\n    - claude\n    - cursor\n    - codex\n")
	out := printed(t, func() { env.run("use", "team/default") })
	for _, want := range []string{"config.yml names cursor", "through v0.10.0", "Nothing is mounted for it", "csaw config set tools claude,codex"} {
		if !strings.Contains(out, want) {
			t.Errorf("the mount should say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "leaves no tool configured") {
		t.Errorf("two tools csaw mounts for are still configured:\n%s", out)
	}
	for _, path := range []string{".claude/rules/go.md", ".claude/skills/review/SKILL.md", ".agents/skills/review/SKILL.md", "CLAUDE.md"} {
		if !env.fileExists(path) {
			t.Errorf("%s should be mounted for the tools that are left", path)
		}
	}
	if env.fileExists(".cursor") {
		t.Error("nothing should be written for cursor")
	}
	env.run("unmount")

	// Taking the name out of the setting ends the note.
	env.run("config", "set", "tools", "claude,codex")
	if out := printed(t, func() { env.run("use", "team/default") }); strings.Contains(out, "cursor") {
		t.Errorf("the setting no longer names cursor, so there is nothing to say:\n%s", out)
	}
	env.run("unmount")

	// Only a tool csaw no longer mounts for: nothing is configured, and
	// the note says that this is why.
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	before, _, found := strings.Cut(string(data), "tools:")
	if !found {
		t.Fatalf("config.yml has no tools setting:\n%s", data)
	}
	writeFile(t, config, before+"tools:\n    - cursor\n    - made-up\n")
	out = printed(t, func() { env.run("use", "team/default") })
	for _, want := range []string{"names cursor, made-up", "through v0.10.0", `"made-up" is not a tool csaw knows`, "Nothing is mounted for them", "leaves no tool configured", "csaw config set tools claude,codex"} {
		if !strings.Contains(out, want) {
			t.Errorf("the mount should say %q:\n%s", want, out)
		}
	}
}

// A name given by hand is a mistake to say before anything changes.
func TestE2EUseRefusesAToolItDoesNotMountFor(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "# Team\n",
	})
	env.run("source", "add", "team", reg)

	cases := []struct {
		tools string
		want  []string
	}{
		{"cursor", []string{"--tools", "csaw mounted for cursor through v0.10.0 and no longer does", "the tools are claude, codex"}},
		{"claude,windsurf", []string{"--tools", `"windsurf" is not a tool csaw knows`, "the tools are claude, codex"}},
	}
	for _, tc := range cases {
		_, err := env.runAllowError("use", "team/default", "--tools", tc.tools)
		if err == nil {
			t.Fatalf("--tools %s should be refused", tc.tools)
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("--tools %s: the refusal should contain %q, got: %v", tc.tools, want, err)
			}
		}
		for _, path := range []string{"AGENTS.md", ".csaw-stash", ".csaw"} {
			if env.fileExists(path) {
				t.Errorf("--tools %s was refused, so nothing should be written, but %s is there", tc.tools, path)
			}
		}
	}

	// Spaces around a name are no part of it.
	env.run("use", "team/default", "--tools", " claude , codex ")
	if !env.fileExists("CLAUDE.md") || !env.fileExists("AGENTS.md") {
		t.Error("--tools ' claude , codex ' should mount for both")
	}
}

// `csaw config set tools "claude, codex"` checked the names without their
// spaces and saved them with: the mount then knew no tool called " codex"
// and left Codex out without a word.
func TestE2EConfigSetToolsSavesTheNamesItChecked(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":               "default:\n  include:\n    - AGENTS.md\n    - skills/**\n",
		"AGENTS.md":              "# Team\n",
		"skills/review/SKILL.md": "---\nname: review\ndescription: Review a change\n---\nReview it.\n",
	})
	env.run("source", "add", "team", reg)

	env.run("config", "set", "tools", "claude, codex")
	if got := strings.TrimSpace(env.run("config", "get", "tools")); got != "claude,codex" {
		t.Fatalf("config get tools = %q, want claude,codex", got)
	}
	if out := printed(t, func() { env.run("use", "team/default") }); strings.Contains(out, "config.yml names") {
		t.Errorf("both names are tools csaw mounts for:\n%s", out)
	}
	for _, path := range []string{".claude/skills/review/SKILL.md", ".agents/skills/review/SKILL.md"} {
		if !env.fileExists(path) {
			t.Errorf("%s should be mounted: both claude and codex were set", path)
		}
	}
	env.run("unmount")

	// A config.yml already saved with the space is read without it.
	config := filepath.Join(env.csawHome, "config.yml")
	data, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	before, _, _ := strings.Cut(string(data), "tools:")
	writeFile(t, config, before+"tools:\n    - claude\n    - ' codex'\n")
	env.run("use", "team/default")
	if !env.fileExists(".agents/skills/review/SKILL.md") {
		t.Error("a name saved with a space in front should still be the tool")
	}
	env.run("unmount")

	for value, want := range map[string]string{
		"cursor":       "csaw mounted for cursor through v0.10.0 and no longer does; valid tools: claude, codex",
		"claude,bogus": `"bogus" is not a tool csaw knows; valid tools: claude, codex`,
		" , ":          "name at least one tool; valid tools: claude, codex",
	} {
		_, err := env.runAllowError("config", "set", "tools", value)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("config set tools %q: error = %v, want one containing %q", value, err, want)
		}
	}
	if got := strings.TrimSpace(env.run("config", "get", "tools")); got != "claude, codex" {
		t.Errorf("a refused value must not be saved; config get tools = %q", got)
	}
}

// v0100Project makes the project look the way `csaw use team/default
// --force` of v0.10.0 left it, with tools claude, cursor, and codex set: the
// project's own AGENTS.md set aside, seven links into the source, a record
// of them with no mode and no hashes, a line in git's exclude file for
// each, and no lock. It returns the exclude file as it was before.
func v0100Project(t *testing.T, env *e2eEnv, reg string) string {
	t.Helper()
	if ok, reason := canCreateDiffSymlink(); !ok {
		t.Skipf("v0.10.0 mounted links, which cannot be made here: %s", reason)
	}
	project := env.projectDir

	writeFile(t, filepath.Join(project, "AGENTS.md"), "their own instructions\n")
	writeFile(t, filepath.Join(project, "main.go"), "package main\n")
	runGit(t, project, "add", "-A")
	runGit(t, project, "commit", "-q", "-m", "A project with its own instructions")
	excludePath := filepath.Join(project, ".git", "info", "exclude")
	exclude := "# git ls-files --others --exclude-from=.git/info/exclude\n# *~\n"
	writeFile(t, excludePath, exclude)

	mounted := map[string]string{ // project path -> source path
		".agents/skills/review/SKILL.md": "skills/review/SKILL.md",
		".claude/rules/go.md":            "rules/go.md",
		".claude/skills/review/SKILL.md": "skills/review/SKILL.md",
		".codex/skills/review/SKILL.md":  "skills/review/SKILL.md",
		".cursor/rules/go.md":            "rules/go.md",
		"AGENTS.md":                      "AGENTS.md",
	}
	var paths []string
	for path := range mounted {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	// The original, set aside the way v0.10.0 recorded it.
	stash := filepath.Join(project, ".csaw-stash")
	if err := os.MkdirAll(stash, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(project, "AGENTS.md"), filepath.Join(stash, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"AGENTS.md": map[string]any{
			"source_path": filepath.Join(reg, "AGENTS.md"),
			"stashed_at":  "2026-06-10T01:12:42Z",
			"size":        len("their own instructions\n"),
		},
	}
	writeJSON(t, filepath.Join(stash, "manifest.json"), manifest)

	type entry struct {
		RelativePath string `json:"relative_path"`
		SourceName   string `json:"source_name"`
		SourcePath   string `json:"source_path"`
	}
	var entries []entry
	for _, path := range paths {
		source := filepath.Join(reg, filepath.FromSlash(mounted[path]))
		target := filepath.Join(project, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(source, target); err != nil {
			t.Fatalf("Symlink(%s) error = %v", path, err)
		}
		entries = append(entries, entry{RelativePath: path, SourceName: "team", SourcePath: source})
		exclude += "\n# csaw-managed\n" + path + "\n"
	}
	writeJSON(t, filepath.Join(stash, "mount-state.json"), map[string]any{"entries": entries})
	writeFile(t, excludePath, exclude+"\n# csaw-managed\n.csaw-stash\n")

	if status := gitOutput(t, project, "status", "--porcelain"); status != "M AGENTS.md" && status != "T AGENTS.md" {
		t.Fatalf("the project as v0.10.0 left it should show only its AGENTS.md as changed, got:\n%s", status)
	}
	return "# git ls-files --others --exclude-from=.git/info/exclude\n# *~\n"
}

func v0100Registry(env *e2eEnv) string {
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":               "default:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/**\n",
		"AGENTS.md":              "# Team\n",
		"rules/go.md":            "Wrap errors.\n",
		"skills/review/SKILL.md": "---\nname: review\ndescription: Review a change\n---\nReview it.\n",
	})
	env.run("source", "add", "team", reg)
	appendFile(env.t, filepath.Join(env.csawHome, "config.yml"), "tools:\n    - claude\n    - cursor\n    - codex\n")
	return reg
}

func writeJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data)+"\n")
}

func appendFile(t *testing.T, path string, content string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, string(data)+content)
}

// isLink reports whether the project path is a symbolic link.
func (e *e2eEnv) isLink(relPath string) bool {
	info, err := os.Lstat(filepath.Join(e.projectDir, filepath.FromSlash(relPath)))
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// A project v0.10.0 mounted reads as healthy, and unmounting it with this
// csaw puts everything back: the links go, those for tools csaw no longer
// mounts for included, the project's own file returns, and git's exclude
// file is as it was.
func TestE2EAProjectMountedByV0100ReadsAndUnmounts(t *testing.T) {
	env := newE2EEnv(t)
	reg := v0100Registry(env)
	exclude := v0100Project(t, env, reg)

	report := env.statusReport()
	if len(report.Files) != 6 || report.Summary.Mounted != 6 {
		t.Fatalf("status should list the six links v0.10.0 mounted, got %d files, summary %+v", len(report.Files), report.Summary)
	}
	env.run("check")
	env.run("update")
	for _, path := range []string{"AGENTS.md", ".cursor/rules/go.md", ".codex/skills/review/SKILL.md"} {
		if !env.isLink(path) {
			t.Errorf("update has nothing to change, so %s should still be the link v0.10.0 made", path)
		}
	}

	env.run("unmount")
	if env.isLink("AGENTS.md") || env.readFile("AGENTS.md") != "their own instructions\n" {
		t.Fatalf("unmount should put the project's own AGENTS.md back, got link=%v content=%q", env.isLink("AGENTS.md"), env.readFile("AGENTS.md"))
	}
	for _, path := range []string{".agents", ".claude", ".codex", ".cursor", ".csaw-stash", ".csaw"} {
		if _, err := os.Lstat(filepath.Join(env.projectDir, path)); err == nil {
			t.Errorf("%s should be gone after unmount", path)
		}
	}
	if got, err := os.ReadFile(filepath.Join(env.projectDir, ".git", "info", "exclude")); err != nil || string(got) != exclude {
		t.Errorf("git's exclude file = %q (err %v), want it as it was before v0.10.0 mounted: %q", got, err, exclude)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); status != "" {
		t.Errorf("git status should be clean after unmount, got:\n%s", status)
	}
	if got := env.readFile(filepath.ToSlash(filepath.Join("..", "reg", "AGENTS.md"))); got != "# Team\n" {
		t.Errorf("the source's file must be untouched, got %q", got)
	}
}

// Mounting again with this csaw takes the project over from v0.10.0: its
// links are replaced by copies, the folders of tools csaw no longer mounts
// for go, a lock is written, and the project's own file stays aside until
// unmount brings it back.
func TestE2EAProjectMountedByV0100IsTakenOverByUse(t *testing.T) {
	env := newE2EEnv(t)
	reg := v0100Registry(env)
	exclude := v0100Project(t, env, reg)

	out := printed(t, func() { env.run("use", "team/default") })
	if !strings.Contains(out, "config.yml names cursor") {
		t.Errorf("the mount should say cursor is left out:\n%s", out)
	}
	for _, path := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md", ".claude/skills/review/SKILL.md", ".agents/skills/review/SKILL.md", ".csaw/lock.yml"} {
		if !env.fileExists(path) {
			t.Errorf("%s should be there after csaw use", path)
		}
		if env.isLink(path) {
			t.Errorf("%s should be a copy now, not v0.10.0's link", path)
		}
	}
	for _, path := range []string{".cursor", ".codex"} {
		if _, err := os.Lstat(filepath.Join(env.projectDir, path)); err == nil {
			t.Errorf("%s was v0.10.0's, for a tool or a folder csaw no longer writes; it should be gone", path)
		}
	}
	if got := env.readFile("AGENTS.md"); got != "# Team\n" {
		t.Errorf("AGENTS.md should be the team's copy, got %q", got)
	}
	if got := env.readFile(".csaw-stash/AGENTS.md"); got != "their own instructions\n" {
		t.Errorf("the project's own AGENTS.md should still be set aside, got %q", got)
	}
	env.run("check")
	if got := env.readFile(filepath.ToSlash(filepath.Join("..", "reg", "AGENTS.md"))); got != "# Team\n" {
		t.Errorf("replacing a link must not write through it into the source, got %q", got)
	}

	env.run("unmount")
	if got := env.readFile("AGENTS.md"); got != "their own instructions\n" {
		t.Fatalf("unmount should put the project's own AGENTS.md back, got %q", got)
	}
	if got, err := os.ReadFile(filepath.Join(env.projectDir, ".git", "info", "exclude")); err != nil || string(got) != exclude {
		t.Errorf("git's exclude file = %q (err %v), want %q", got, err, exclude)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); status != "" {
		t.Errorf("git status should be clean after unmount, got:\n%s", status)
	}
}
