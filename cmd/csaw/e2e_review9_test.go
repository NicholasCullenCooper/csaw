package main

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
)

// The tests here are for what the ninth review found in update and unpin.

// Unpin moves each mounted file to the default checkout. When that checkout
// does not have one of them, unpin used to stop there, after it had moved
// the files before it, with the pin still in place, and it stopped the same
// way every time it was run again. It now looks first and changes nothing.
func TestE2EUnpinChangesNothingWhenTheDefaultCheckoutLacksAMountedFile(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":         "backend:\n  include:\n    - rules/**\n    - hooks/**\n",
		"rules/go.md":      "rule at v1",
		"hooks/hooks.json": stopHook("echo at v1"),
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	runGit(t, work, "rm", "-q", "hooks/hooks.json")
	env.pushSource(work, map[string]string{"rules/go.md": "rule after v1"}, "no hooks any more")

	env.run("source", "add", "team", url)
	env.run("pin", "team@v1")
	env.run("use", "team/backend", "--tools", "claude,codex")

	for round := 1; round <= 2; round++ {
		_, err := env.runAllowError("unpin", "team")
		if err == nil {
			t.Fatalf("round %d: unpin should stop when the default checkout has no hooks file", round)
		}
		for _, want := range []string{"does not have hooks/hooks.json", "Nothing was changed", "csaw unmount"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("round %d: the error should hold %q, got: %v", round, want, err)
			}
		}
		if got := env.readFile(".claude/rules/go.md"); got != "rule at v1" {
			t.Fatalf("round %d: unpin moved the rule before it stopped: %q", round, got)
		}
		for _, file := range hooksFiles {
			if content := env.readFile(file); !strings.Contains(content, "echo at v1") {
				t.Fatalf("round %d: %s should hold the pinned hook still:\n%s", round, file, content)
			}
		}
		if pins := env.readFile(".csaw-stash/pins.json"); !strings.Contains(pins, `"v1"`) {
			t.Fatalf("round %d: the pin should still be there:\n%s", round, pins)
		}
		env.run("check")
	}

	// The way through that the error names.
	env.run("unmount")
	env.run("unpin", "team")
	env.run("use", "team/backend", "--tools", "claude,codex")
	if got := env.readFile(".claude/rules/go.md"); got != "rule after v1" {
		t.Fatalf("mounted again, the rule should be the default checkout's, got %q", got)
	}
	for _, file := range hooksFiles {
		if env.fileExists(file) && strings.Contains(env.readFile(file), "echo at v1") {
			t.Fatalf("%s still holds the pinned hook:\n%s", file, env.readFile(file))
		}
	}
}

// A project mounted from the default checkout and pinned afterwards has
// nothing mounted from the pin. Unpinning it is not a reason to take a
// newer hook: that used to happen, and the lock unpin then wrote named the
// source's new commit with the old rule's hash under it, which no teammate
// could sync.
func TestE2EUnpinLeavesHooksThatWereNotMountedFromThePin(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":         "backend:\n  include:\n    - rules/**\n    - hooks/**\n",
		"rules/go.md":      "rule at v1",
		"hooks/hooks.json": stopHook("echo at v1"),
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")

	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	env.commitLock()
	env.run("pin", "team@v1")

	env.pushSource(work, map[string]string{
		"rules/go.md":      "rule after v1",
		"hooks/hooks.json": stopHook("echo after v1"),
	}, "move on")
	env.run("pull", "team")
	lockBefore := env.readFile(".csaw/lock.yml")

	out := printed(t, func() { env.run("unpin", "team") })
	for _, file := range hooksFiles {
		content := env.readFile(file)
		if !strings.Contains(content, "echo at v1") || strings.Contains(content, "echo after v1") {
			t.Fatalf("%s should hold the hook that was mounted, not a newer one:\n%s", file, content)
		}
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule at v1" {
		t.Fatalf("the rule should be as it was mounted, got %q", got)
	}
	if strings.Contains(out, codexTrustNote) {
		t.Fatalf("unpin changed no hook and should not say Codex asks again:\n%s", out)
	}
	if lockNow := env.readFile(".csaw/lock.yml"); lockNow != lockBefore {
		t.Fatalf("unpin moved nothing and should leave the lock as it was:\n%s", lockNow)
	}

	// The committed lock is still one a teammate can reproduce.
	env.teammate("mate", env.projectDir)
	env.run("sync", "--yes")
	for _, file := range hooksFiles {
		if content := env.readFile(file); !strings.Contains(content, "echo at v1") {
			t.Fatalf("the teammate's %s should hold the locked hook:\n%s", file, content)
		}
	}
}

// Hooks csaw has on record and that are not in their file are for csaw
// update to put back. Unpin leaves them, and says so: an unpin that was
// stopped while it brought hooks over leaves exactly this behind.
func TestE2EUnpinSaysWhenHooksItDidNotMoveAreMissing(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":         "backend:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": stopHook("echo at v1"),
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "codex")
	env.run("pin", "team@v1")
	if err := os.WriteFile(filepath.Join(env.projectDir, ".codex", "hooks.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := printed(t, func() { env.run("unpin", "team") })
	if !strings.Contains(out, "the hooks from team are not in .codex/hooks.json") || !strings.Contains(out, "csaw update") {
		t.Fatalf("unpin should say the hooks are missing and how to put them in:\n%s", out)
	}
	env.run("update")
	if content := env.readFile(".codex/hooks.json"); !strings.Contains(content, "echo at v1") {
		t.Fatalf("update should put the hook back:\n%s", content)
	}
}

// An unpin stopped at a later file has already moved the hooks' record, and
// a record that has moved is not moved again. So the hooks are brought over
// in the run that moved the record, stopped or not, and running unpin again
// ends with everything from the default checkout.
func TestE2EUnpinStoppedAtALaterFileStillBringsTheHooksOver(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops unpin with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	env := newE2EEnv(t)
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":             "backend:\n  include:\n    - hooks/**\n    - skills/**\n",
		"hooks/hooks.json":     stopHook("echo on main"),
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: on main\n---\n",
	})
	runGit(t, work, "checkout", "-q", "-b", "next")
	for rel, content := range map[string]string{
		"hooks/hooks.json":     stopHook("echo on next"),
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
	if content := env.readFile(".claude/settings.local.json"); !strings.Contains(content, "echo on next") {
		t.Fatalf("the test needs the pinned hook mounted:\n%s", content)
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
	if content := env.readFile(".claude/settings.local.json"); !strings.Contains(content, "echo on main") || strings.Contains(content, "echo on next") {
		t.Fatalf("the hooks' record moved, so the hooks should have been brought over before unpin stopped:\n%s", content)
	}

	env.run("unpin", "team")
	if got := env.readFile(".claude/skills/demo/SKILL.md"); !strings.Contains(got, "on main") {
		t.Fatalf("the second unpin did not copy the skill from main: %q", got)
	}
	env.run("check")
	for _, file := range env.statusReport().Files {
		if file.Needs != inspect.FileOK {
			t.Fatalf("%s needs %q after unpin was run again", file.Path, file.Needs)
		}
	}
}

// An update that changes a hook in Codex's file and then stops on a later
// file has still changed the hook, and Codex will ask about it. The note
// used to be lost with the error.
func TestE2EUpdateSaysCodexAsksAgainWhenItStopsAfterChangingAHook(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops update with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":           "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json":   stopHook("echo first"),
		"hooks/scripts/a.sh": "#!/bin/sh\necho one\n",
	})
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "codex")

	for rel, content := range map[string]string{
		"hooks/hooks.json":   stopHook("echo second"),
		"hooks/scripts/a.sh": "#!/bin/sh\necho two\n",
	} {
		if err := os.WriteFile(filepath.Join(reg, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	locked := filepath.Join(env.projectDir, ".codex", "hooks", "scripts")
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	var err error
	out := printed(t, func() { _, err = env.runAllowError("update") })
	if err == nil {
		t.Fatalf("the test needs update to fail at the script:\n%s", out)
	}
	if content := env.readFile(".codex/hooks.json"); !strings.Contains(content, "echo second") {
		t.Fatalf("the test needs the hook changed before the failure:\n%s", content)
	}
	if !strings.Contains(out, codexTrustNote) {
		t.Fatalf("update changed a hook in Codex's file before it stopped and should say Codex asks again:\n%s", out)
	}
}

// The same for a mount that stops after it merged hooks: the hooks are in
// Codex's file, and what Codex does with them is said before the error.
func TestE2EMountSaysCodexAsksWhenItStopsAfterMergingHooks(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops the mount with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":           "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json":   stopHook("echo first"),
		"hooks/scripts/a.sh": "#!/bin/sh\necho one\n",
	})
	env.run("source", "add", "reg", reg)
	locked := filepath.Join(env.projectDir, ".codex", "hooks", "scripts")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	var err error
	out := printed(t, func() { _, err = env.runAllowError("mount", "--profile", "reg/default", "--tools", "codex") })
	if err == nil {
		t.Fatalf("the test needs the mount to fail at the script:\n%s", out)
	}
	if !env.fileExists(".codex/hooks.json") || !strings.Contains(env.readFile(".codex/hooks.json"), "echo first") {
		t.Fatalf("the test needs the hooks merged before the failure:\n%s", out)
	}
	if !strings.Contains(out, codexTrustNote) {
		t.Fatalf("the mount put hooks in Codex's file before it stopped and should say Codex asks:\n%s", out)
	}
}

// And for a sync that stops the same way on a teammate's machine.
func TestE2ESyncSaysCodexAsksWhenItStopsAfterMergingHooks(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("the test stops the sync with a folder it may not write to")
	}
	if os.Geteuid() == 0 {
		t.Skip("root may write to any folder")
	}
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":           "backend:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json":   stopHook("echo first"),
		"hooks/scripts/a.sh": "#!/bin/sh\necho one\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "codex")
	env.commitLock()

	env.teammate("mate", authorProject)
	locked := filepath.Join(env.projectDir, ".codex", "hooks", "scripts")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	var err error
	out := printed(t, func() { _, err = env.runAllowError("sync", "--yes") })
	if err == nil {
		t.Fatalf("the test needs the sync to fail at the script:\n%s", out)
	}
	if !env.fileExists(".codex/hooks.json") || !strings.Contains(env.readFile(".codex/hooks.json"), "echo first") {
		t.Fatalf("the test needs the hooks merged before the failure:\n%s", out)
	}
	if !strings.Contains(out, codexTrustNote) {
		t.Fatalf("the sync put hooks in Codex's file before it stopped and should say Codex asks:\n%s", out)
	}
}

// When the hooks an update takes out were the only thing mounted, nothing
// is mounted any more, and the project is left as a full unmount leaves it.
// The lock used to stay, listing a hooks file no source could give, and
// csaw sync failed on it.
func TestE2EUpdateThatTakesOutTheLastThingMountedLeavesNothingBehind(t *testing.T) {
	notForCodex := `{"hooks":{"Notification":[{"hooks":[{"type":"command","command":"echo note"}]}]}}`
	setUp := func(t *testing.T) (*e2eEnv, string) {
		env := newE2EEnv(t)
		env.seedProject()
		reg := env.createRegistry("reg", map[string]string{
			"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
			"hooks/hooks.json": stopHook("echo first"),
		})
		env.run("source", "add", "reg", reg)
		env.run("mount", "--profile", "reg/default", "--tools", "codex")
		return env, filepath.Join(reg, "hooks", "hooks.json")
	}

	t.Run("a lock of one's own goes", func(t *testing.T) {
		env, sourceFile := setUp(t)
		if err := os.WriteFile(sourceFile, []byte(notForCodex), 0o644); err != nil {
			t.Fatal(err)
		}
		out := printed(t, func() { env.run("update") })
		if !strings.Contains(out, "took csaw's hooks out of 1 file(s)") || !strings.Contains(out, "csaw use <profile> again") {
			t.Fatalf("update should say the hooks went and how they would come back:\n%s", out)
		}
		for _, left := range []string{".csaw/lock.yml", ".csaw", ".csaw-stash", ".codex/hooks.json", ".codex"} {
			if env.fileExists(left) {
				t.Errorf("%s was left behind", left)
			}
		}
		exclude, _ := os.ReadFile(filepath.Join(env.projectDir, ".git", "info", "exclude"))
		if strings.Contains(string(exclude), ".csaw") || strings.Contains(string(exclude), ".codex") {
			t.Errorf("git's exclude file still holds csaw's lines:\n%s", exclude)
		}
		if out := env.run("status"); !strings.Contains(out, "mounted:       0") || strings.Contains(out, "lock:") {
			t.Errorf("status should show nothing mounted and no lock:\n%s", out)
		}
	})

	t.Run("a committed lock stays and update says what is wrong with it", func(t *testing.T) {
		env, sourceFile := setUp(t)
		env.commitLock()
		if err := os.WriteFile(sourceFile, []byte(notForCodex), 0o644); err != nil {
			t.Fatal(err)
		}
		out := printed(t, func() { env.run("update") })
		if !env.fileExists(".csaw/lock.yml") {
			t.Fatal("a lock the project committed is not csaw's to delete")
		}
		if !strings.Contains(out, "still lists what was taken out") {
			t.Fatalf("update should say the committed lock no longer holds:\n%s", out)
		}
	})
}

// A source's hooks file that does not parse is a mistake, and an update
// leaves the mounted hooks in until it is mended. It used to take them out
// of every tool, and they stayed out after the source was put right.
func TestE2EUpdateLeavesHooksInWhenTheSourcesHooksFileDoesNotParse(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - hooks/**\n",
		"hooks/hooks.json": stopHook("echo first"),
	})
	sourceFile := filepath.Join(reg, "hooks", "hooks.json")
	env.run("source", "add", "reg", reg)
	env.run("mount", "--profile", "reg/default", "--tools", "claude,codex")

	if err := os.WriteFile(sourceFile, []byte(`{"hooks":`), 0o644); err != nil {
		t.Fatal(err)
	}
	out := printed(t, func() { env.run("update") })
	for _, file := range hooksFiles {
		if content := env.readFile(file); !strings.Contains(content, "echo first") {
			t.Fatalf("%s lost its hook over a source file that does not parse:\n%s", file, content)
		}
		if !strings.Contains(out, "The hooks in "+file+" were left as they are") {
			t.Fatalf("update should say it left the hooks in %s:\n%s", file, out)
		}
	}
	if strings.Contains(out, "took csaw's hooks out") || strings.Contains(out, "refreshed") {
		t.Fatalf("update changed nothing and should not say it did:\n%s", out)
	}

	if err := os.WriteFile(sourceFile, []byte(stopHook("echo mended")), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("update")
	for _, file := range hooksFiles {
		content := env.readFile(file)
		if !strings.Contains(content, "echo mended") || strings.Contains(content, "echo first") {
			t.Fatalf("%s should hold the mended hook:\n%s", file, content)
		}
	}
	env.run("check")
}

// The help for csaw mcp sync named "$VAR" as a way to pass a secret, which
// the command itself warns about: Codex gives a server that text as it is.
func TestMcpSyncHelpNamesOnlyTheFormsCodexReads(t *testing.T) {
	env := newE2EEnv(t)
	out := env.run("mcp", "sync", "--help")
	if strings.Contains(out, `"$VAR"`) || strings.Contains(out, "${env:") {
		t.Fatalf("the help recommends a form Codex does not read:\n%s", out)
	}
	for _, want := range []string{"env_vars", "bearer_token_env_var"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the help should name %s:\n%s", want, out)
		}
	}
}
