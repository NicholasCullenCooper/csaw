package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
)

// stopHook is a source's hooks file with one hook, run when a session stops.
func stopHook(command string) string {
	return `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"` + command + `"}]}]}}`
}

var hooksFiles = []string{".claude/settings.local.json", ".codex/hooks.json"}

// A hook is context like any other file of a source: when the source
// changes it, status says the project is behind, update takes the new one,
// and the lock update writes is one a teammate can reproduce. Before, update
// left the old hook in and still moved the lock to the source's new commit,
// so the lock named a commit whose hooks it did not hold and no one could
// sync it.
func TestE2EUpdateTakesAChangedHookAndTheLockStillSyncs(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":         "backend:\n  include:\n    - rules/**\n    - hooks/**\n",
		"rules/go.md":      "rule",
		"hooks/hooks.json": stopHook("echo first"),
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	env.commitLock()

	head := env.pushSource(work, map[string]string{
		"rules/go.md":      "rule v2",
		"hooks/hooks.json": stopHook("echo second"),
	}, "change the rule and the hook")
	env.run("pull", "team")

	needs := map[string]string{}
	for _, file := range env.statusReport().Files {
		needs[file.Path] = file.Needs
	}
	for _, file := range hooksFiles {
		if needs[file] != inspect.FileBehind {
			t.Fatalf("%s should be behind its source after the hook changed there, got %q", file, needs[file])
		}
	}

	env.run("update")
	for _, file := range hooksFiles {
		content := env.readFile(file)
		if !strings.Contains(content, "echo second") || strings.Contains(content, "echo first") {
			t.Fatalf("update should put the source's hook in %s and take the old one out:\n%s", file, content)
		}
	}
	if lockText := env.readFile(".csaw/lock.yml"); !strings.Contains(lockText, "ref_resolved: "+head) {
		t.Fatalf("update should move the lock to %s:\n%s", head, lockText)
	}
	for _, file := range env.statusReport().Files {
		if file.Needs != inspect.FileOK {
			t.Fatalf("%s needs %q after update", file.Path, file.Needs)
		}
	}
	env.run("check")

	// A teammate reproduces the lock update wrote.
	env.commitLock()
	env.teammate("mate", env.projectDir)
	env.run("sync", "--yes")
	for _, file := range hooksFiles {
		if content := env.readFile(file); !strings.Contains(content, "echo second") {
			t.Fatalf("the teammate's %s should hold the hook the lock names:\n%s", file, content)
		}
	}
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("the teammate's mount should match the lock:\n%s", out)
	}
}

// The source moves its hook to an event Codex does not have. update takes
// csaw's hooks out of Codex's file, as mounting the profile again would, and
// the lock it writes has no entry for that file.
func TestE2EUpdateTakesHooksOutWhenTheSourceGivesAToolNone(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":         "backend:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": stopHook("echo first"),
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	env.commitLock()

	env.pushSource(work, map[string]string{
		"hooks/hooks.json": `{"hooks":{"Notification":[{"hooks":[{"type":"command","command":"echo note"}]}]}}`,
	}, "run the hook on a notification")
	env.run("pull", "team")

	out := printed(t, func() { env.run("update") })
	if env.fileExists(".codex/hooks.json") {
		t.Fatalf("csaw made .codex/hooks.json and has nothing left in it, so it should be gone:\n%s", env.readFile(".codex/hooks.json"))
	}
	flat := strings.Join(strings.Fields(out), " ")
	if !strings.Contains(flat, "took csaw's hooks out of 1 file(s)") || !strings.Contains(flat, "Notification") {
		t.Fatalf("update should say it took the hooks out and why:\n%s", out)
	}
	if strings.Contains(out, codexTrustNote) {
		t.Fatalf("no hook went into Codex's file, so there is none to trust:\n%s", out)
	}
	claude := env.readFile(".claude/settings.local.json")
	if !strings.Contains(claude, "echo note") || strings.Contains(claude, "echo first") {
		t.Fatalf("Claude Code's file should hold the new hook alone:\n%s", claude)
	}
	for _, file := range env.statusReport().Files {
		if file.Path == ".codex/hooks.json" {
			t.Fatalf("csaw still has %s on record", file.Path)
		}
	}
	if lockText := env.readFile(".csaw/lock.yml"); strings.Contains(lockText, ".codex/hooks.json") {
		t.Fatalf("the lock still lists .codex/hooks.json:\n%s", lockText)
	}
	exclude, err := os.ReadFile(filepath.Join(env.projectDir, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(exclude), ".codex/hooks.json") {
		t.Fatalf("git's exclude file still hides a file csaw took away:\n%s", exclude)
	}
	env.run("check")

	env.commitLock()
	env.teammate("mate", env.projectDir)
	env.run("sync", "--yes")
	if env.fileExists(".codex/hooks.json") {
		t.Fatal("the teammate got a Codex hooks file the lock does not name")
	}
	if content := env.readFile(".claude/settings.local.json"); !strings.Contains(content, "echo note") {
		t.Fatalf("the teammate's Claude Code file should hold the hook the lock names:\n%s", content)
	}
}

// update changes csaw's hooks only. A hook the project had in the file
// before the mount is there afterwards, and unmount still leaves it.
func TestE2EUpdateKeepsTheProjectsOwnHooksWhenItTakesAChangedOne(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": stopHook("echo first"),
	})
	env.run("source", "add", "reg", reg)
	writeProjectFile(t, env, ".codex/hooks.json", stopHook("mine.sh"))
	env.run("mount", "--profile", "reg/default", "--tools", "codex")

	if err := os.WriteFile(filepath.Join(reg, "hooks", "hooks.json"), []byte(stopHook("echo second")), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("update")
	content := env.readFile(".codex/hooks.json")
	if !strings.Contains(content, "mine.sh") || !strings.Contains(content, "echo second") || strings.Contains(content, "echo first") {
		t.Fatalf("update should swap csaw's hook and keep the project's:\n%s", content)
	}

	env.run("unmount")
	content = env.readFile(".codex/hooks.json")
	if !strings.Contains(content, "mine.sh") || strings.Contains(content, "echo second") {
		t.Fatalf("unmount should take out csaw's hook and leave the project's:\n%s", content)
	}
}

// A hook someone deleted from the file comes back on update, and it comes
// back as the source has it now, not as it was when it was mounted.
func TestE2EUpdatePutsBackAMissingHookAsTheSourceNowHasIt(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": stopHook("echo first"),
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "codex")

	writeProjectFile(t, env, ".codex/hooks.json", "{}")
	if err := os.WriteFile(filepath.Join(reg, "hooks", "hooks.json"), []byte(stopHook("echo second")), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("update")
	content := env.readFile(".codex/hooks.json")
	if !strings.Contains(content, "echo second") || strings.Contains(content, "echo first") {
		t.Fatalf("update should merge the hook the source has now:\n%s", content)
	}
	env.run("check")
}

// The project had its own hooks file, and someone deleted it after the
// mount. The file update writes in its place holds csaw's hooks alone, so
// csaw hides it from git like any file it makes, and unmount removes it.
func TestE2EUpdateHidesAHooksFileItWritesAfresh(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": stopHook("echo first"),
	})
	env.run("source", "add", "reg", reg)
	writeProjectFile(t, env, ".codex/hooks.json", stopHook("mine.sh"))
	env.run("mount", "--profile", "reg/default", "--tools", "codex")

	if err := os.Remove(filepath.Join(env.projectDir, ".codex", "hooks.json")); err != nil {
		t.Fatal(err)
	}
	env.run("update")
	if content := env.readFile(".codex/hooks.json"); !strings.Contains(content, "echo first") {
		t.Fatalf("update should write the hooks file again:\n%s", content)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); strings.Contains(status, ".codex/hooks.json") {
		t.Fatalf("git shows the file csaw wrote:\n%s", status)
	}

	env.run("unmount")
	if env.fileExists(".codex/hooks.json") {
		t.Fatal("unmount left the file csaw wrote")
	}
	exclude, err := os.ReadFile(filepath.Join(env.projectDir, ".git", "info", "exclude"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(exclude), ".codex/hooks.json") {
		t.Fatalf("git's exclude file still hides a file csaw removed:\n%s", exclude)
	}
}

// update takes a source's changed files and none that are new to the
// profile. Hooks that now call a script added in the same commit would fail
// until the profile is mounted again, so update says which script is missing.
func TestE2EUpdateSaysWhenChangedHooksCallAScriptThatIsNotMounted(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":               "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json":       stopHook("scripts/done.sh"),
		"hooks/scripts/done.sh":  "#!/bin/sh\n",
		"hooks/scripts/other.sh": "#!/bin/sh\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "codex")

	// A change that calls a script already mounted needs no note.
	if err := os.WriteFile(filepath.Join(reg, "hooks", "hooks.json"), []byte(stopHook("scripts/other.sh")), 0o644); err != nil {
		t.Fatal(err)
	}
	out := printed(t, func() { env.run("update") })
	if strings.Contains(out, "not mounted") {
		t.Fatalf("the script is mounted, so there is nothing to say:\n%s", out)
	}

	// One that calls a script new to the source does.
	if err := os.WriteFile(filepath.Join(reg, "hooks", "scripts", "new.sh"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(reg, "hooks", "hooks.json"), []byte(stopHook("scripts/new.sh")), 0o644); err != nil {
		t.Fatal(err)
	}
	out = printed(t, func() { env.run("update") })
	flat := strings.Join(strings.Fields(out), " ")
	if !strings.Contains(flat, ".codex/hooks/scripts/new.sh, which is not mounted") || !strings.Contains(flat, "csaw use") {
		t.Fatalf("update should say the hooks call a script that is not mounted:\n%s", out)
	}
	if !strings.Contains(env.readFile(".codex/hooks.json"), "scripts/new.sh") {
		t.Fatalf("the changed hook should be in all the same:\n%s", env.readFile(".codex/hooks.json"))
	}

	// Mounting the profile again brings the script.
	env.run("mount", "--profile", "reg/default", "--tools", "codex")
	if !env.fileExists(".codex/hooks/scripts/new.sh") {
		t.Fatal("mounting again should bring the new script")
	}
}

// A project pinned to a release, with hooks mounted from it, can be
// unpinned: the hooks move to what the default checkout has, as the files
// do. Before, unpin took a hooks file for a link it had made, stopped with
// "target is no longer the expected csaw link" after it had already moved
// the files, and could not be finished without unmounting first.
func TestE2EUnpinMovesMergedHooksToTheDefaultCheckout(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":         "backend:\n  include:\n    - rules/**\n    - hooks/**\n",
		"rules/go.md":      "rule at v1",
		"hooks/hooks.json": stopHook("echo at v1"),
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	head := env.pushSource(work, map[string]string{
		"rules/go.md":      "rule after v1",
		"hooks/hooks.json": stopHook("echo after v1"),
	}, "move on")

	env.run("source", "add", "team", url)
	env.run("pin", "team@v1")
	env.run("use", "team/backend", "--tools", "claude,codex")
	for _, file := range hooksFiles {
		if content := env.readFile(file); !strings.Contains(content, "echo at v1") {
			t.Fatalf("%s should hold the pinned hook:\n%s", file, content)
		}
	}

	out := printed(t, func() { env.run("unpin", "team") })
	if got := env.readFile(".claude/rules/go.md"); got != "rule after v1" {
		t.Fatalf("the rule should come from the default checkout, got %q", got)
	}
	for _, file := range hooksFiles {
		content := env.readFile(file)
		if !strings.Contains(content, "echo after v1") || strings.Contains(content, "echo at v1") {
			t.Fatalf("%s should hold the default checkout's hook and not the pinned one:\n%s", file, content)
		}
	}
	if !strings.Contains(out, codexTrustNote) {
		t.Fatalf("unpin changed a hook in Codex's file and should say Codex asks again:\n%s", out)
	}
	if env.fileExists(".csaw-stash/pins.json") {
		if pins := env.readFile(".csaw-stash/pins.json"); strings.Contains(pins, `"v1"`) {
			t.Fatalf("the pin should be gone:\n%s", pins)
		}
	}
	lockText := env.readFile(".csaw/lock.yml")
	if strings.Contains(lockText, "ref_requested: v1") || !strings.Contains(lockText, "ref_resolved: "+head) {
		t.Fatalf("the lock should name the default checkout's commit %s and no pin:\n%s", head, lockText)
	}
	for _, file := range env.statusReport().Files {
		if file.Needs != inspect.FileOK {
			t.Fatalf("%s needs %q after unpin", file.Path, file.Needs)
		}
	}
	env.run("check")

	// The lock unpin wrote is one a teammate can reproduce.
	env.commitLock()
	env.teammate("mate", env.projectDir)
	env.run("sync", "--yes")
	for _, file := range hooksFiles {
		if content := env.readFile(file); !strings.Contains(content, "echo after v1") {
			t.Fatalf("the teammate's %s should hold the hook the lock names:\n%s", file, content)
		}
	}
}

// Unpinning one source leaves the others as they are: a newer hook waiting
// in another source is a decision for csaw update, not for this command.
func TestE2EUnpinLeavesAnotherSourcesHooksAlone(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - rules/**\n",
		"rules/go.md": "rule at v1",
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	env.pushSource(work, map[string]string{"rules/go.md": "rule after v1"}, "move on")
	mine := env.createRegistry("mine", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": stopHook("echo mine first"),
	})

	env.run("source", "add", "team", url)
	env.run("source", "add", "mine", mine)
	env.run("pin", "team@v1")
	env.run("use", "team/backend", "--tools", "claude,codex")
	env.run("mount", "--keep", "--profile", "mine/default", "--tools", "claude,codex")
	if err := os.WriteFile(filepath.Join(mine, "hooks", "hooks.json"), []byte(stopHook("echo mine second")), 0o644); err != nil {
		t.Fatal(err)
	}

	env.run("unpin", "team")
	if got := env.readFile(".claude/rules/go.md"); got != "rule after v1" {
		t.Fatalf("the rule should come from the default checkout, got %q", got)
	}
	if content := env.readFile(".codex/hooks.json"); !strings.Contains(content, "echo mine first") || strings.Contains(content, "echo mine second") {
		t.Fatalf("unpinning team should not take a newer hook from mine:\n%s", content)
	}
}
