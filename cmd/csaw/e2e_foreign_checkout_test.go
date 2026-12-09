package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// twoRepositories makes two remotes that hold the same profile with
// different content, the way a team's source looks before and after it
// moves to another repository.
func twoRepositories(env *e2eEnv) (oldURL string, newURL string, newWork string) {
	files := func(which string) map[string]string {
		return map[string]string{
			"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
			"AGENTS.md":   "instructions from the " + which + " repository",
			"rules/go.md": "rule from the " + which + " repository",
		}
	}
	_, oldURL = env.remoteSource("old", files("old"))
	newWork, newURL = env.remoteSource("new", files("new"))
	return oldURL, newURL, newWork
}

func readProjectFile(t *testing.T, env *e2eEnv, rel string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(env.projectDir, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// csaw source remove keeps the checkout. Adding the name again from
// another repository said "cloned" and took the old checkout for the new
// source's: csaw pull fetched from the old repository, csaw use mounted its
// files, and the lock gave the new URL beside a commit of the old one.
func TestE2ESourceAddedAgainFromAnotherRepositoryGetsItsOwnCheckout(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	oldURL, newURL, newWork := twoRepositories(env)
	checkout := filepath.Join(env.csawHome, "sources", "team")

	env.run("source", "add", "team", oldURL)
	env.run("use", "team/default", "--tools", "claude")
	env.run("source", "remove", "team")

	env.run("source", "add", "team", newURL)
	if origin := gitOutput(t, checkout, "config", "--get", "remote.origin.url"); origin != newURL {
		t.Fatalf("the checkout is a clone of %s, want %s", origin, newURL)
	}
	env.run("use", "team/default", "--tools", "claude")
	if got := readProjectFile(t, env, "AGENTS.md"); got != "instructions from the new repository" {
		t.Errorf("AGENTS.md = %q; the source was added from the new repository", got)
	}
	lockText := readProjectFile(t, env, ".csaw/lock.yml")
	want := gitOutput(t, newWork, "rev-parse", "HEAD")
	if !strings.Contains(lockText, newURL) || !strings.Contains(lockText, want) {
		t.Errorf("the lock should give the new repository and its commit %s:\n%s", want, lockText)
	}
}

// When the folder left behind holds work that is nowhere else it is not
// replaced, the source is not registered, and nothing is lost.
func TestE2ESourceAddOverACheckoutOfAnotherRepositoryThatHoldsWorkIsRefused(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	oldURL, newURL, _ := twoRepositories(env)
	checkout := filepath.Join(env.csawHome, "sources", "team")

	env.run("source", "add", "team", oldURL)
	writeIn(t, checkout, "rules/mine.md", "only here")
	runGit(t, checkout, "add", "-A")
	runGit(t, checkout, "commit", "-q", "-m", "only in the checkout")
	env.run("source", "remove", "team")

	_, err := env.runAllowError("source", "add", "team", newURL)
	if err == nil {
		t.Fatal("source add took a checkout of another repository for the new source's")
	}
	for _, want := range []string{"there is already a folder at", "It is a clone of " + oldURL + ", not of " + newURL, "1 commit(s) not pushed", "was not registered"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal should say %q:\n%v", want, err)
		}
	}
	if out := env.run("source", "list"); strings.Contains(out, "team") {
		t.Errorf("the source should not be registered:\n%s", out)
	}
	if got := gitOutput(t, checkout, "log", "-1", "--format=%s"); got != "only in the checkout" {
		t.Errorf("the checkout's commit should be untouched, newest is %q", got)
	}
}

// The same pair can come about by hand: the URL changed in csaw's
// configuration with the checkout left as it was. Nothing is mounted from
// such a checkout, and a pull replaces it only when it holds nothing.
func TestE2ENothingIsMountedFromACheckoutOfAnotherRepository(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	oldURL, newURL, _ := twoRepositories(env)
	checkout := filepath.Join(env.csawHome, "sources", "team")
	env.run("source", "add", "team", oldURL)
	writeIn(t, checkout, "rules/go.md", "edited in the checkout, not committed")

	changeRegisteredURL(t, env, oldURL, newURL)

	for _, args := range [][]string{{"use", "team/default", "--tools", "claude"}, {"pull", "team"}} {
		_, err := env.runAllowError(args...)
		if err == nil {
			t.Fatalf("csaw %s went ahead on a checkout of another repository", strings.Join(args, " "))
		}
		if !strings.Contains(err.Error(), "is a clone of "+oldURL) || !strings.Contains(err.Error(), "1 file(s) not committed") {
			t.Errorf("csaw %s should say whose clone the checkout is and what it holds:\n%v", strings.Join(args, " "), err)
		}
	}
	if _, err := os.Stat(filepath.Join(env.projectDir, "AGENTS.md")); !os.IsNotExist(err) {
		t.Errorf("a file was mounted from the other repository's checkout (stat error = %v)", err)
	}

	// With nothing of its own in it, a pull puts the right clone in place.
	runGit(t, checkout, "checkout", "-q", "--", "rules/go.md")
	env.run("pull", "team")
	if origin := gitOutput(t, checkout, "config", "--get", "remote.origin.url"); origin != newURL {
		t.Fatalf("after the pull the checkout is a clone of %s, want %s", origin, newURL)
	}
	env.run("use", "team/default", "--tools", "claude")
	if got := readProjectFile(t, env, "AGENTS.md"); got != "instructions from the new repository" {
		t.Errorf("AGENTS.md = %q", got)
	}
}

// changeRegisteredURL rewrites the URL in csaw's configuration by hand,
// leaving the checkout as it was.
func changeRegisteredURL(t *testing.T, env *e2eEnv, from string, to string) {
	t.Helper()
	configPath := filepath.Join(env.csawHome, "config.yml")
	config, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(config), from) {
		t.Fatalf("config does not hold the URL to change:\n%s", config)
	}
	if err := os.WriteFile(configPath, []byte(strings.ReplaceAll(string(config), from, to)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// csaw update copies from the checkout and writes the lock from where the
// checkout stands: with the URL changed under a mount, it gave the new URL
// beside the old repository's commit.
func TestE2EUpdateDoesNotWriteALockFromACheckoutOfAnotherRepository(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	oldURL, newURL, _ := twoRepositories(env)
	env.run("source", "add", "team", oldURL)
	env.run("use", "team/default", "--tools", "claude")
	lockBefore := readProjectFile(t, env, ".csaw/lock.yml")

	changeRegisteredURL(t, env, oldURL, newURL)
	_, err := env.runAllowError("update")
	if err == nil {
		t.Fatal("update went ahead on a checkout of another repository")
	}
	if !strings.Contains(err.Error(), "is a clone of "+oldURL) || !strings.Contains(err.Error(), "csaw pull team puts a clone of "+newURL) {
		t.Errorf("update should say whose clone the checkout is and what puts it right:\n%v", err)
	}
	if lockAfter := readProjectFile(t, env, ".csaw/lock.yml"); lockAfter != lockBefore {
		t.Errorf("the lock changed:\n%s", lockAfter)
	}
}

// A teammate's machine can hold a folder left by a source of the same name
// that was removed. csaw sync registers the source the lock names, and took
// that folder for its checkout: the locked commit was not in it, the sync
// failed, and the source stayed registered over the other repository.
func TestE2ESyncDoesNotTakeAFolderLeftByAnotherSourceOfTheName(t *testing.T) {
	leftover := func(t *testing.T) (env *e2eEnv, checkout string, lockText string) {
		env = newE2EEnv(t)
		env.seedProject()
		oldURL, newURL, _ := twoRepositories(env)
		checkout = filepath.Join(env.csawHome, "sources", "team")

		// The project's lock, as a teammate committed it.
		env.run("source", "add", "team", newURL)
		env.run("use", "team/default", "--tools", "claude")
		lockText = readProjectFile(t, env, ".csaw/lock.yml")
		env.run("unmount")
		env.run("source", "remove", "team")
		if err := os.RemoveAll(checkout); err != nil {
			t.Fatal(err)
		}

		// This machine: a source of the name, from elsewhere, removed.
		env.run("source", "add", "team", oldURL)
		env.run("source", "remove", "team")
		writeProjectFile(t, env, ".csaw/lock.yml", lockText)
		return env, checkout, lockText
	}

	t.Run("holding nothing, it is replaced", func(t *testing.T) {
		env, checkout, _ := leftover(t)
		env.run("sync", "--yes")
		if got := readProjectFile(t, env, "AGENTS.md"); got != "instructions from the new repository" {
			t.Errorf("AGENTS.md = %q", got)
		}
		if origin := gitOutput(t, checkout, "config", "--get", "remote.origin.url"); !strings.HasSuffix(origin, "/new.git") {
			t.Errorf("the checkout is a clone of %s", origin)
		}
	})

	t.Run("holding work, it is left and the source is not registered", func(t *testing.T) {
		env, checkout, _ := leftover(t)
		writeIn(t, checkout, "rules/mine.md", "only here")
		_, err := env.runAllowError("sync", "--yes")
		if err == nil {
			t.Fatal("sync went ahead over a folder that holds work")
		}
		if !strings.Contains(err.Error(), "is a clone of") || !strings.Contains(err.Error(), "1 file(s) not committed") {
			t.Errorf("sync should say what the folder is and what it holds:\n%v", err)
		}
		if out := env.run("source", "list"); strings.Contains(out, "team") {
			t.Errorf("the source should not be left registered:\n%s", out)
		}
		if _, err := os.Stat(filepath.Join(checkout, "rules", "mine.md")); err != nil {
			t.Errorf("the file in the folder should be untouched: %v", err)
		}
		if _, err := os.Stat(filepath.Join(env.projectDir, "AGENTS.md")); !os.IsNotExist(err) {
			t.Errorf("a file was mounted (stat error = %v)", err)
		}
	})
}

// A source that is registered, with a checkout that is some other
// repository's, is not synced from either.
func TestE2ESyncDoesNotReadACheckoutOfAnotherRepository(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	oldURL, newURL, _ := twoRepositories(env)
	checkout := filepath.Join(env.csawHome, "sources", "team")
	env.run("source", "add", "team", newURL)
	env.run("use", "team/default", "--tools", "claude")
	lockText := readProjectFile(t, env, ".csaw/lock.yml")
	env.run("unmount")
	writeProjectFile(t, env, ".csaw/lock.yml", lockText)

	runGit(t, checkout, "remote", "set-url", "origin", oldURL)
	_, err := env.runAllowError("sync", "--yes")
	if err == nil {
		t.Fatal("sync read a checkout whose origin is another repository")
	}
	if !strings.Contains(err.Error(), "is a clone of "+oldURL) {
		t.Errorf("sync should say whose clone the checkout is:\n%v", err)
	}
	if got := readProjectFile(t, env, ".csaw/lock.yml"); got != lockText {
		t.Errorf("the lock changed:\n%s", got)
	}
}

// csaw audit and csaw status read a checkout whose origin is another
// repository and reported the mount as healthy and matching its lock:
// the lock names the source's URL, and the files came from somewhere else.
func TestE2EAuditAndStatusSayWhenACheckoutIsOfAnotherRepository(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	oldURL, newURL, _ := twoRepositories(env)
	checkout := filepath.Join(env.csawHome, "sources", "team")
	env.run("source", "add", "team", newURL)
	env.run("use", "team/default", "--tools", "claude")

	if out := env.said("audit"); strings.Contains(out, "source.checkout.foreign") {
		t.Fatalf("audit calls the source's own checkout another repository's:\n%s", out)
	}
	if out := env.said("status"); strings.Contains(out, "checkout:") {
		t.Fatalf("status calls the source's own checkout another repository's:\n%s", out)
	}

	runGit(t, checkout, "remote", "set-url", "origin", oldURL)
	out := env.said("audit")
	for _, want := range []string{"source.checkout.foreign", "is a clone of " + oldURL, "csaw pull team"} {
		if !strings.Contains(out, want) {
			t.Errorf("audit should say %q:\n%s", want, out)
		}
	}
	if _, err := env.runAllowError("audit"); err == nil {
		t.Error("audit should fail when what is mounted cannot be traced to the registered repository")
	}
	if out := env.said("status"); !strings.Contains(out, "checkout:") || !strings.Contains(out, "is a clone of "+oldURL) {
		t.Errorf("status should say whose clone the checkout is:\n%s", out)
	}
}

// csaw check compares mounted files with the source's checkout. With a
// checkout that is a clone of another repository it answered "files
// healthy", beside an audit that fails for the same mount.
func TestE2ECheckDoesNotPassAMountOverACheckoutOfAnotherRepository(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	oldURL, newURL, _ := twoRepositories(env)
	checkout := filepath.Join(env.csawHome, "sources", "team")
	env.run("source", "add", "team", newURL)
	env.run("use", "team/default", "--tools", "claude")
	env.run("check")

	runGit(t, checkout, "remote", "set-url", "origin", oldURL)
	for _, args := range [][]string{{"check"}, {"check", "--json"}} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "csaw's checkout of team is a clone of another repository") {
			t.Errorf("csaw %s = %v, want it to fail on the checkout", strings.Join(args, " "), err)
		}
	}
	if out := env.said("check"); !strings.Contains(out, "is a clone of "+oldURL) || !strings.Contains(out, "csaw pull team") {
		t.Errorf("check should say whose clone the checkout is and what puts it right:\n%s", out)
	}
	if out := env.said("check", "--json"); !strings.Contains(out, `"foreign_origin"`) {
		t.Errorf("the JSON report should carry the checkout's origin:\n%s", out)
	}
	if out := env.said("status", "--json"); !strings.Contains(out, `"foreign_origin"`) {
		t.Errorf("status --json should carry it too:\n%s", out)
	}
}
