package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A worktree that is removed with its files mounted (git worktree remove
// does not object: the files are ignored) left its entries in the
// repository's exclude file. A file the user later wrote at one of those
// paths in the main checkout did not show in git status.
func TestE2EARemovedWorktreeDoesNotLeaveAPathHiddenFromGit(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	mainDir := env.projectDir
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":               "default:\n  include: [AGENTS.md, rules/**]\nfull:\n  include: [AGENTS.md, rules/**, skills/**]\n",
		"AGENTS.md":              "team",
		"rules/go.md":            "rule",
		"skills/review/SKILL.md": "---\nname: review\ndescription: review\n---\nReview.\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	linked := filepath.Join(filepath.Dir(mainDir), "task")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "task")
	env.chdir(linked)
	env.run("use", "reg/full", "--tools", "claude")
	env.chdir(mainDir)
	runGit(t, mainDir, "worktree", "remove", linked)

	exclude := filepath.Join(mainDir, ".git", "info", "exclude")
	skill := ".claude/skills/review/SKILL.md"
	if content, _ := os.ReadFile(exclude); !strings.Contains(string(content), skill) {
		t.Fatalf("the removed worktree's entry should still be there before csaw runs again:\n%s", content)
	}

	// The next command that changes mounts anywhere in the repository
	// clears it and says so.
	out := env.said("use", "reg/default", "--tools", "claude")
	if !strings.Contains(out, "cleared 1 entry from git's exclude file") || !strings.Contains(out, skill) {
		t.Errorf("use should say which entry it cleared:\n%s", out)
	}
	if content, _ := os.ReadFile(exclude); strings.Contains(string(content), skill) {
		t.Errorf("the entry no checkout uses is still in the exclude file:\n%s", content)
	}

	writeProjectFile(t, env, skill, "a skill of my own")
	status := gitOutput(t, mainDir, "status", "--porcelain", "--untracked-files=all")
	if !strings.Contains(status, skill) {
		t.Errorf("git status should show a file of the user's own at the path:\n%s", status)
	}
	for _, mounted := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md"} {
		if strings.Contains(status, mounted) {
			t.Errorf("git status shows %s, which is still mounted here:\n%s", mounted, status)
		}
	}
}

// csaw hide wrote an entry for a path where nothing was. It hid nothing
// then, and the first file written there later.
func TestE2EHideNeedsSomethingToHide(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "team",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")
	exclude := filepath.Join(env.projectDir, ".git", "info", "exclude")

	out := env.said("hide", "not-here.md")
	if !strings.Contains(out, "nothing is at not-here.md and nothing is mounted there") {
		t.Errorf("hide of a path with nothing there:\n%s", out)
	}
	if content, _ := os.ReadFile(exclude); strings.Contains(string(content), "not-here.md") {
		t.Errorf("hide wrote an entry for a path with nothing there:\n%s", content)
	}

	// A file of the user's, a pattern, and a mounted file made visible
	// and hidden again are all hidden as before, and stay hidden through
	// later commands.
	writeProjectFile(t, env, "notes.md", "scratch")
	env.run("hide", "notes.md")
	env.run("hide", "*.log")
	env.run("show", "AGENTS.md")
	if err := os.Remove(filepath.Join(env.projectDir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if out := env.said("hide", "AGENTS.md"); !strings.Contains(out, "AGENTS.md is now hidden from git") {
		t.Errorf("hide of a mounted path whose file is missing:\n%s", out)
	}
	env.run("use", "reg/default", "--tools", "claude")
	content, _ := os.ReadFile(exclude)
	for _, want := range []string{"\n/notes.md\n", "\n*.log\n", "\n/AGENTS.md\n"} {
		if !strings.Contains(string(content), want) {
			t.Errorf("the exclude file lost %q:\n%s", want, content)
		}
	}
}

// csaw's entry for the AGENTS.md it mounts at the project root was the
// bare name, which git reads as that name in every folder. A monorepo's
// own packages/api/AGENTS.md, new and not yet committed, did not show in
// git status, and git add -A passed it by.
func TestE2EAMountedRootFileDoesNotHideOneOfTheSameNameInASubfolder(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "team",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	writeProjectFile(t, env, "packages/api/AGENTS.md", "the api package's own")
	writeProjectFile(t, env, "packages/api/CLAUDE.md", "the api package's own")
	status := "\n" + gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all") + "\n"
	for _, shown := range []string{"packages/api/AGENTS.md", "packages/api/CLAUDE.md"} {
		if !strings.Contains(status, "?? "+shown+"\n") {
			t.Errorf("git status does not show %s, which csaw did not mount:\n%s", shown, status)
		}
	}
	for _, hidden := range []string{"AGENTS.md", "CLAUDE.md"} {
		if strings.Contains(status, "?? "+hidden+"\n") {
			t.Errorf("git status shows the mounted %s:\n%s", hidden, status)
		}
	}
	runGit(t, env.projectDir, "add", "-A")
	if staged := gitOutput(t, env.projectDir, "diff", "--cached", "--name-only"); !strings.Contains(staged, "packages/api/AGENTS.md") || strings.Contains(staged, "\nAGENTS.md") || strings.HasPrefix(staged, "AGENTS.md") {
		t.Errorf("git add -A should take the package's file and leave the mounted one:\n%s", staged)
	}
}

// A project mounted by an earlier release has the bare names in its
// exclude file. The next command that changes mounts rewrites them and
// says what changes in git status; unmount then takes them out as before.
func TestE2EEntriesAnEarlierReleaseWroteStopHidingSubfolders(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "team",
	})
	env.run("source", "add", "reg", reg)
	exclude := filepath.Join(env.projectDir, ".git", "info", "exclude")
	before, _ := os.ReadFile(exclude)
	env.run("use", "reg/default", "--tools", "claude")

	// What the earlier release left: the same entries without the slash.
	content, err := os.ReadFile(exclude)
	if err != nil {
		t.Fatal(err)
	}
	earlier := strings.NewReplacer("\n/AGENTS.md\n", "\nAGENTS.md\n", "\n/CLAUDE.md\n", "\nCLAUDE.md\n", "\n/.csaw-stash\n", "\n.csaw-stash\n").Replace(string(content))
	if earlier == string(content) || strings.Contains(earlier, "\n/") {
		t.Fatalf("setup: expected entries with a leading slash to rewrite:\n%s", content)
	}
	if err := os.WriteFile(exclude, []byte(earlier), 0o644); err != nil {
		t.Fatal(err)
	}
	writeProjectFile(t, env, "packages/api/AGENTS.md", "the api package's own")
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); strings.Contains(status, "packages/api/AGENTS.md") {
		t.Fatalf("setup: the earlier entries should hide the nested file:\n%s", status)
	}

	out := env.said("use", "reg/default", "--tools", "claude")
	if !strings.Contains(out, "git's exclude file hid AGENTS.md, CLAUDE.md in every folder") || strings.Contains(out, ".csaw-stash") {
		t.Errorf("use should say which entries it rewrote, and leave its own stash folder out of it:\n%s", out)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); !strings.Contains(status, "?? packages/api/AGENTS.md") || strings.Contains(status, "?? AGENTS.md") {
		t.Errorf("git status should show the nested file and not the mounted one:\n%s", status)
	}
	if out := env.said("use", "reg/default", "--tools", "claude"); strings.Contains(out, "in every folder") {
		t.Errorf("the note is for the one time the entries are rewritten:\n%s", out)
	}

	env.run("unmount")
	if after, _ := os.ReadFile(exclude); string(after) != string(before) {
		t.Errorf("unmount should leave git's exclude file as it was before the mount:\n%q\nwant:\n%q", after, before)
	}
}
