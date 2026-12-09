package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// csaw init is the first command of many tools, and typed on reflex it runs
// where the person stands. In a project it wrote starter files among
// theirs and called the project a source.
func TestE2EInitWithNoFolderNamedWorksOnlyInAnEmptyOne(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()

	_, err := env.runAllowError("init")
	if err == nil {
		t.Fatal("csaw init with no folder named ran in a project that has files")
	}
	for _, want := range []string{"already has files in it", "csaw init ~/ai-config", "csaw init ."} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal should say %q:\n%v", want, err)
		}
	}
	for _, file := range []string{"csaw.yml", ".csawignore", "skills"} {
		if _, err := os.Lstat(filepath.Join(env.projectDir, file)); !os.IsNotExist(err) {
			t.Errorf("%s was written although the command refused (stat error = %v)", file, err)
		}
	}
	if _, err := env.runAllowError("init", "--adopt"); err == nil {
		t.Error("csaw init --adopt with no folder named would make the project its own source")
	}

	// Named, the folder is the person's choice, and in a repository that
	// was there before, committing is left to them.
	out := env.said("init", ".")
	for _, want := range []string{"created source", "committing is left to you", "csaw wrote: .csawignore, AGENTS.md, csaw.yml"} {
		if !strings.Contains(out, want) {
			t.Errorf("csaw init . should say %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "committed the scaffold") {
		t.Errorf("csaw init committed in a repository that was already there:\n%s", out)
	}

	// An empty folder needs no name.
	empty := filepath.Join(filepath.Dir(env.projectDir), "ai-config")
	if err := os.MkdirAll(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(empty)
	if out := env.said("init"); !strings.Contains(out, "committed the scaffold") {
		t.Errorf("csaw init in an empty folder should create and commit the source:\n%s", out)
	}
}

// Outside a repository init runs git init, and it committed every file in
// the folder. In a folder of documents that is their whole content; named
// as the home folder it is everything the person has.
func TestE2EInitCommitsOnlyItsOwnFilesAndRefusesTheHomeFolder(t *testing.T) {
	env := newE2EEnv(t)
	docs := filepath.Join(filepath.Dir(env.projectDir), "documents")
	writeIn(t, docs, "letter.txt", "a draft")
	writeIn(t, docs, "notes/todo.md", "mine")

	out := env.said("init", docs)
	for _, want := range []string{"committed the scaffold", "2 other files or folders were here already and are not in that commit"} {
		if !strings.Contains(out, want) {
			t.Errorf("csaw init should say %q:\n%s", want, out)
		}
	}
	tracked := gitOutput(t, docs, "ls-files")
	if strings.Contains(tracked, "letter.txt") || strings.Contains(tracked, "todo.md") {
		t.Errorf("init committed files that were in the folder before it ran:\n%s", tracked)
	}

	home := filepath.Join(filepath.Dir(env.projectDir), "home")
	writeIn(t, home, "Documents/tax.txt", "private")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	_, err := env.runAllowError("init", home)
	if err == nil {
		t.Fatal("csaw init made a source of the home folder")
	}
	if !strings.Contains(err.Error(), "is your home folder") || !strings.Contains(err.Error(), "csaw init ~/ai-config") {
		t.Errorf("refusal should say it is the home folder and what to run:\n%v", err)
	}
	for _, file := range []string{".git", "csaw.yml"} {
		if _, err := os.Lstat(filepath.Join(home, file)); !os.IsNotExist(err) {
			t.Errorf("%s was created in the home folder (stat error = %v)", file, err)
		}
	}
}

// With nothing set up, each command should say so in its own terms.
func TestE2ECommandsSayWhenThereIsNothingToActOn(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()

	if out := env.said("update"); !strings.Contains(out, "nothing is mounted in this project") || strings.Contains(out, "already up to date") {
		t.Errorf("update with nothing mounted:\n%s", out)
	}
	if out := env.said("pull"); !strings.Contains(out, "no sources to pull") {
		t.Errorf("pull with no sources:\n%s", out)
	}
	_, err := env.runAllowError("diff", "nosuch.md")
	if err == nil || !strings.Contains(err.Error(), "nosuch.md is not there") || !strings.Contains(err.Error(), "csaw inspect") {
		t.Errorf("diff of a path that is not there: %v", err)
	}
	_, err = env.runAllowError("source", "add", "my team", "https://example.com/org/team.git")
	if err == nil || !strings.Contains(err.Error(), "may not hold a slash, a backslash, or a space") {
		t.Errorf("a source name with a space: %v", err)
	}

	plain := filepath.Join(filepath.Dir(env.projectDir), "plain")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(plain)
	_, err = env.runAllowError("use", "team/default")
	if err == nil || !strings.Contains(err.Error(), "not inside a git repository") || !strings.Contains(err.Error(), "git init") {
		t.Errorf("use outside a repository: %v", err)
	}
}

// csaw export --force empties the folder it writes to. With --out . in a
// project it deleted the project and its repository and said a plugin was
// written.
func TestE2EExportForceLeavesAFolderThatIsNotAnExport(t *testing.T) {
	env := newE2EEnv(t)
	_, _ = teamCheckout(env)
	writeIn(t, env.projectDir, "src/main.go", "package main")

	_, err := env.runAllowError("export", "plugin", "team", "--out", ".", "--force")
	if err == nil {
		t.Fatal("export --force emptied the project it was pointed at")
	}
	if !strings.Contains(err.Error(), "is not a plugin csaw exported") {
		t.Errorf("refusal should say the folder is not an export:\n%v", err)
	}
	for _, kept := range []string{"README.md", "src/main.go", ".git", "AGENTS.md"} {
		if _, err := os.Lstat(filepath.Join(env.projectDir, filepath.FromSlash(kept))); err != nil {
			t.Errorf("%s should be left alone: %v", kept, err)
		}
	}

	// Over an earlier export it replaces, as before.
	out := filepath.Join(filepath.Dir(env.projectDir), "dist")
	env.run("export", "plugin", "team", "--out", out)
	writeIn(t, out, "skills/gone/SKILL.md", "left from an earlier export")
	env.run("export", "plugin", "team", "--out", out, "--force")
	if _, err := os.Stat(filepath.Join(out, "skills", "gone")); !os.IsNotExist(err) {
		t.Errorf("--force should replace an earlier export (stat error = %v)", err)
	}
}
