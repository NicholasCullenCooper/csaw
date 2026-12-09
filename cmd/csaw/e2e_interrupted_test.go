package main

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

const sampleHooks = `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "echo hi"}]}]}}`

// A settings file with a typo in it stopped unmount after it had already
// put some of the project's files back. Run again, unmount took those files
// for its own copies and removed them. Now the file is checked before
// anything is removed, and a second run is safe whatever the first one did.
func TestE2EUnmountWithABrokenHooksFileChangesNothingAndCanBeRunAgain(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - AGENTS.md\n    - rules/**\n    - hooks/**\n",
		"AGENTS.md":        "team instructions\n",
		"rules/r1.md":      "rule one\n",
		"rules/r2.md":      "rule two, from the source\n",
		"hooks/hooks.json": sampleHooks,
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude")

	settings := filepath.Join(env.projectDir, ".claude", "settings.local.json")
	writeFile(t, filepath.Join(env.projectDir, ".claude", "rules", "r1.md"), "rule one\n") // the source's bytes
	writeFile(t, filepath.Join(env.projectDir, ".claude", "rules", "r2.md"), "my own rule two\n")
	writeFile(t, settings, `{"permissions": {"allow": ["Bash(ls:*)"]}}`)

	env.run("use", "reg/default", "--force")
	if got := env.readFile(".claude/rules/r2.md"); got != "rule two, from the source\n" {
		t.Fatalf("the test needs the source's rule mounted, got %q", got)
	}

	writeFile(t, settings, `{"permissions": {"allow": ["Bash(ls:*)"],}}}`)
	_, err := env.runAllowError("unmount")
	if err == nil {
		t.Fatal("unmount cannot edit a settings file that does not parse; it should say so")
	}
	if !strings.Contains(err.Error(), "Nothing was changed") {
		t.Errorf("the error should say nothing was changed:\n%v", err)
	}
	if got := env.readFile(".claude/rules/r2.md"); got != "rule two, from the source\n" {
		t.Fatalf("a failed unmount should leave the mount as it was, r2.md = %q", got)
	}
	if !env.fileExists("AGENTS.md") {
		t.Fatal("a failed unmount should leave the mount as it was; AGENTS.md is gone")
	}

	writeFile(t, settings, `{"permissions": {"allow": ["Bash(ls:*)"]}}`)
	env.run("unmount")

	if got := env.readFile(".claude/rules/r1.md"); got != "rule one\n" {
		t.Fatalf("the project's r1.md = %q", got)
	}
	if got := env.readFile(".claude/rules/r2.md"); got != "my own rule two\n" {
		t.Fatalf("the project's r2.md = %q", got)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("csaw's AGENTS.md should be gone")
	}
	if env.fileExists(runtime.StashDirName) {
		t.Fatal("nothing should be left in the stash")
	}
}

// A mount that could not be placed was found out only after the old mount
// had been removed, and the project was left with nothing mounted.
func TestE2EUseThatCannotBePlacedLeavesTheOldMountInPlace(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "lite:\n  include:\n    - AGENTS.md\ndefault:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions\n",
		"rules/go.md": "team rule\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "codex")
	env.run("use", "reg/lite")

	// The folder the rule would go into leads out of the project.
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(env.projectDir, ".agents")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	env.run("config", "set", "tools", "claude,codex")
	if err := os.Symlink(elsewhere, filepath.Join(env.projectDir, ".claude")); err != nil {
		t.Fatalf("Symlink() error = %v", err)
	}

	if _, err := env.runAllowError("use", "reg/default"); err == nil {
		t.Fatal("csaw must not mount through a folder that is a link out of the project")
	}
	if got := env.readFile("AGENTS.md"); got != "team instructions\n" {
		t.Fatalf("the old mount should still be in place, AGENTS.md = %q", got)
	}
	state, err := workspace.ReadMountState(env.projectDir)
	if err != nil || len(state.Entries) == 0 {
		t.Fatalf("the old mount's record should still be there: %#v, err %v", state.Entries, err)
	}
	if leaked, _ := os.ReadDir(elsewhere); len(leaked) != 0 {
		t.Fatalf("something was written outside the project: %v", leaked)
	}
}

// With csaw's record of it gone, an original was left in the stash and
// nothing said so. The next mount over the same path then overwrote it.
func TestE2EUnmountSaysWhenTheStashHoldsAFileItHasNoRecordOf(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "codex")

	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "my agents\n")
	env.run("use", "reg/default", "--force")
	if err := os.Remove(workspace.ManifestPath(env.projectDir)); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	env.run("unmount")

	warning := unrecordedStashWarning(env.projectDir)
	for _, want := range []string{"no record of", "AGENTS.md", "move it back by hand"} {
		if !strings.Contains(warning, want) {
			t.Errorf("the warning should mention %q: %q", want, warning)
		}
	}
	if got := env.readFile(runtime.StashDirName + "/AGENTS.md"); got != "my agents\n" {
		t.Fatalf("the original should still be in the stash, got %q", got)
	}

	// The user carries on without noticing: a new file, mounted over.
	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "my new agents\n")
	env.run("use", "reg/default", "--force")
	env.run("unmount")

	if got := env.readFile("AGENTS.md"); got != "my new agents\n" {
		t.Fatalf("AGENTS.md = %q", got)
	}
	if got := env.readFile(runtime.StashDirName + "/AGENTS.md.1"); got != "my agents\n" {
		t.Fatalf("the first original should have been kept under a name of its own, got %q", got)
	}
}

func TestE2EASecondSetOfKeptEditsDoesNotReplaceTheFirst(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "codex")

	env.run("use", "reg/default")
	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "team instructions\nfirst edit\n")
	env.run("use", "reg/default")
	writeFile(t, filepath.Join(env.projectDir, "AGENTS.md"), "team instructions\nsecond edit\n")
	env.run("unmount")

	kept := runtime.StashDirName + "/" + workspace.ModifiedDirName + "/AGENTS.md"
	if got := env.readFile(kept); !strings.Contains(got, "first edit") {
		t.Fatalf("the first kept edit holds %q", got)
	}
	if got := env.readFile(kept + ".1"); !strings.Contains(got, "second edit") {
		t.Fatalf("the second kept edit holds %q", got)
	}
}

// The prompt and the error used to promise that the file in the way "comes
// back on csaw unmount" whatever it was. That is true of the project's own
// file only.
func TestDescribeConflictSaysWhatHappensToTheFileInTheWay(t *testing.T) {
	cases := []struct {
		name     string
		conflict mount.Conflict
		want     []string
		not      []string
	}{
		{
			name:     "the project's own file",
			conflict: mount.Conflict{RelativePath: "AGENTS.md", SourceName: "team"},
			want:     []string{"csaw did not put", "on csaw unmount"},
		},
		{
			name:     "another source's file",
			conflict: mount.Conflict{RelativePath: "AGENTS.md", SourceName: "team", MountedFrom: "personal"},
			want:     []string{"already mounted from personal", "the one from team replaces it"},
			not:      []string{"csaw did not put", "comes back"},
		},
		{
			name:     "a file that goes with the kept edits",
			conflict: mount.Conflict{RelativePath: "AGENTS.md", SourceName: "team", KeptAsEdit: true},
			want:     []string{"other than what csaw mounted there", ".csaw-stash/modified"},
			not:      []string{"comes back"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			what, overwrite := describeConflict(tc.conflict)
			for _, text := range []string{what + " " + overwrite, conflictError(tc.conflict).Error()} {
				for _, want := range tc.want {
					if !strings.Contains(text, want) {
						t.Errorf("%q should contain %q", text, want)
					}
				}
				for _, not := range tc.not {
					if strings.Contains(text, not) {
						t.Errorf("%q should not contain %q", text, not)
					}
				}
				if !strings.Contains(conflictError(tc.conflict).Error(), "--skip-conflicts") {
					t.Errorf("the error should offer --skip-conflicts: %v", conflictError(tc.conflict))
				}
			}
		})
	}
}

// Each question made its own buffered reader, which read ahead and took
// the answers to the questions after it.
func TestStdinLinesKeepsAnswersForLaterQuestions(t *testing.T) {
	old := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("Pipe() error = %v", err)
	}
	os.Stdin = r
	defer func() { os.Stdin = old; r.Close() }()
	if _, err := w.WriteString("o\ns\n"); err != nil {
		t.Fatalf("WriteString() error = %v", err)
	}
	w.Close()

	first, err := stdinLines().ReadString('\n')
	if err != nil || first != "o\n" {
		t.Fatalf("first answer = %q, %v", first, err)
	}
	second, err := stdinLines().ReadString('\n')
	if err != nil || second != "s\n" {
		t.Fatalf("second answer = %q, %v: it was read ahead and dropped", second, err)
	}
}

// In symlink mode a plain file where csaw's link was is kept as an edit by
// the unmount that replaces the mount, so there is nothing to ask about
// and nothing to stop for. It used to be reported as a file in the way,
// with advice to rerun with --force, which then destroyed it.
func TestUnattendedConflictsDoesNotCountAFileSavedOverAMountedLink(t *testing.T) {
	project := t.TempDir()
	source := filepath.Join(t.TempDir(), "AGENTS.md")
	writeFile(t, source, "team instructions\n")
	writeFile(t, filepath.Join(project, "AGENTS.md"), "team instructions\nmy edits\n")

	state := workspace.MountState{Entries: []workspace.MountedStateEntry{{
		RelativePath: "AGENTS.md", SourceName: "team", SourcePath: source,
	}}}
	entries := []mount.SourceEntry{{SourceName: "team", RelativePath: "AGENTS.md", FullPath: source}}

	conflicts, err := unattendedConflicts(project, entries, state)
	if err != nil {
		t.Fatalf("unattendedConflicts() error = %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("unattendedConflicts() = %v, want none: unmount keeps the file", conflicts)
	}
}

// On a disk that ignores case, a source that renames rules/R1.md to
// rules/r1.md mounts the new name where the old one is. If the project had
// its own file there, removing the old mount brings it back and it is in
// the way of the new name. The check before the mount missed that, so the
// mount stopped half done instead of before it started.
func TestUnattendedConflictsSeesAnOriginalComingBackUnderAnotherSpelling(t *testing.T) {
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "CaseProbe"), "")
	if _, err := os.Stat(filepath.Join(project, "caseprobe")); err != nil {
		t.Skip("this disk tells names apart by case")
	}
	source := filepath.Join(t.TempDir(), "r1.md")
	writeFile(t, source, "team rule\n")

	// The project's own rule, set aside when the old name was mounted.
	writeFile(t, filepath.Join(project, ".claude", "rules", "R1.md"), "my rule\n")
	if err := workspace.StashFile(workspace.FileStateStore{}, project, ".claude/rules/R1.md", source); err != nil {
		t.Fatalf("StashFile() error = %v", err)
	}
	writeFile(t, filepath.Join(project, ".claude", "rules", "R1.md"), "team rule\n")
	mounted := workspace.MountedStateEntry{
		RelativePath: ".claude/rules/R1.md", SourceName: "team", SourcePath: source,
		Mode: string(mount.ModeCopy), ContentSHA256: workspace.ContentSHA256([]byte("team rule\n")),
	}
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{mounted}}
	renamed := []mount.SourceEntry{{SourceName: "team", RelativePath: ".claude/rules/r1.md", FullPath: source}}

	conflicts, err := unattendedConflicts(project, renamed, state)
	if err != nil {
		t.Fatalf("unattendedConflicts() error = %v", err)
	}
	if len(conflicts) != 1 || conflicts[0] != ".claude/rules/r1.md" {
		t.Fatalf("unattendedConflicts() = %v, want the renamed path", conflicts)
	}

	// With no original set aside, the old copy just goes and nothing is
	// in the way.
	if err := os.RemoveAll(workspace.StashDir(project)); err != nil {
		t.Fatalf("RemoveAll() error = %v", err)
	}
	conflicts, err = unattendedConflicts(project, renamed, state)
	if err != nil {
		t.Fatalf("unattendedConflicts() error = %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("unattendedConflicts() = %v, want none", conflicts)
	}
}

// Unmount leaves a link alone when it finds one where the settings file it
// merged hooks into used to be: csaw wrote a real file there, so the link
// came later and holds nothing of csaw's. The check that runs before
// anything is removed has to agree, or such a project could never be
// unmounted.
func TestE2EUnmountGoesAheadWhenTheHooksFileWasReplacedByALink(t *testing.T) {
	env := newE2EEnv(t)

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - AGENTS.md\n    - hooks/**\n",
		"AGENTS.md":        "team instructions\n",
		"hooks/hooks.json": sampleHooks,
	})
	env.run("source", "add", "reg", reg)
	env.run("config", "set", "tools", "claude")
	env.run("use", "reg/default")

	settings := filepath.Join(env.projectDir, ".claude", "settings.local.json")
	elsewhere := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, elsewhere, `{"permissions": {"allow": []}}`)
	if err := os.Remove(settings); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if err := os.Symlink(elsewhere, settings); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	env.run("unmount")

	if env.fileExists("AGENTS.md") {
		t.Fatal("the mount should be gone")
	}
	info, err := os.Lstat(settings)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the user's link should be left as it is (err %v)", err)
	}
	if got, _ := os.ReadFile(elsewhere); string(got) != `{"permissions": {"allow": []}}` {
		t.Fatalf("the file the link points at was changed: %q", got)
	}
}

// An update that fails part-way has still refreshed files. Their records
// and the lock move with them, so the next update finishes the job and
// the files already refreshed are not taken for edits.
func TestE2EUpdateThatFailsPartWayStillMovesTheLock(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops update with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":             "backend:\n  include:\n    - rules/**\n    - skills/**\n",
		"rules/go.md":          "rule v1",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: a demo skill\n---\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude")

	head := env.pushSource(work, map[string]string{
		"rules/go.md":          "rule v2",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: a changed skill\n---\n",
	}, "change both")
	env.run("pull", "team")

	locked := filepath.Join(env.projectDir, ".claude", "skills", "demo")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if out, err := env.runAllowError("update"); err == nil {
		t.Fatalf("the test needs update to fail at the skill:\n%s", out)
	}
	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("the test needs the rule refreshed before the failure, got %q", got)
	}
	if lockText := env.readFile(".csaw/lock.yml"); !strings.Contains(lockText, "ref_resolved: "+head) {
		t.Fatalf("the lock still names the old commit for a file that was refreshed:\n%s", lockText)
	}

	out := env.run("update")
	if strings.Contains(out, "left untouched") {
		t.Fatalf("the second update took csaw's own copy for an edit:\n%s", out)
	}
	if got := env.readFile(".claude/skills/demo/SKILL.md"); !strings.Contains(got, "a changed skill") {
		t.Fatalf("the second update did not refresh the skill: %q", got)
	}
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("audit should report lock.match once the update has finished:\n%s", out)
	}
}

// Unpinning copies each mounted file again from the default checkout and
// wrote the mount state once, at the end. When one file could not be
// replaced, the ones already copied kept the pinned version's hash on
// record, and after a second unpin csaw called them edited.
func TestE2EUnpinThatFailsPartWayCanBeRunAgain(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops unpin with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":             "backend:\n  include:\n    - rules/**\n    - skills/**\n",
		"rules/go.md":          "rule on main",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: on main\n---\n",
	})
	runGit(t, work, "checkout", "-q", "-b", "next")
	for rel, content := range map[string]string{
		"rules/go.md":          "rule on next",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: on next\n---\n",
	} {
		if err := os.WriteFile(filepath.Join(work, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, work, "add", "-A")
	runGit(t, work, "commit", "-q", "-m", "next")
	runGit(t, work, "push", "-q", "origin", "next")

	env.run("source", "add", "team", url)
	env.run("pin", "team@next")
	env.run("use", "team/backend", "--tools", "claude")
	if got := env.readFile(".claude/rules/go.md"); got != "rule on next" {
		t.Fatalf("the test needs the pinned version mounted, got %q", got)
	}

	locked := filepath.Join(env.projectDir, ".claude", "skills", "demo")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if out, err := env.runAllowError("unpin", "team"); err == nil {
		t.Fatalf("the test needs unpin to fail at the skill:\n%s", out)
	}
	if err := os.Chmod(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule on main" {
		t.Fatalf("the test needs the rule copied from main before the failure, got %q", got)
	}

	env.run("unpin", "team")
	if got := env.readFile(".claude/skills/demo/SKILL.md"); !strings.Contains(got, "on main") {
		t.Fatalf("the second unpin did not copy the skill from main: %q", got)
	}
	state, err := workspace.ReadMountState(env.projectDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range drift.InspectMountState(env.projectDir, state, linkmode.Detect()) {
		if !status.Healthy {
			t.Fatalf("%s is %q after the second unpin; csaw took its own copy for an edit", status.RelativePath, status.Issue)
		}
	}
}
