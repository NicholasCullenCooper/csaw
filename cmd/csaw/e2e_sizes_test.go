package main

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
)

// recordedSizesAreTheFiles fails the test unless the lock records, for
// every copy, the size of the file at its path.
func recordedSizesAreTheFiles(t *testing.T, env *e2eEnv, when string) {
	t.Helper()
	locked, found, err := lock.Read(env.projectDir)
	if err != nil || !found {
		t.Fatalf("%s: reading the lock: found %v, %v", when, found, err)
	}
	checked := 0
	for _, entry := range locked.Entries {
		if entry.Mode != "copy" {
			continue
		}
		info, err := os.Stat(filepath.Join(env.projectDir, filepath.FromSlash(entry.Path)))
		if err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		if entry.Bytes != info.Size() {
			t.Fatalf("%s: the lock records %d bytes for %s, and the file is %d", when, entry.Bytes, entry.Path, info.Size())
		}
		checked++
	}
	if checked == 0 {
		t.Fatalf("%s: the lock has no copies to check", when)
	}
}

// A copy csaw writes again is recorded at the size of what it wrote. The
// hash moved and the size stayed, so the budget counted the old file.
func TestE2EACopyWrittenAgainIsRecordedAtItsNewSize(t *testing.T) {
	env := newE2EEnv(t)
	work, _, _ := env.teamProject()
	recordedSizesAreTheFiles(t, env, "after the mount")

	longer := strings.Repeat("a much longer rule. ", 300)
	env.pushSource(work, map[string]string{"rules/go.md": longer}, "a longer rule")
	env.run("pull", "team")
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != longer {
		t.Fatalf("csaw update left the rule at %d bytes", len(got))
	}
	recordedSizesAreTheFiles(t, env, "after csaw update")

	// The same change made on both sides: update has nothing to write,
	// and the record catches up with what the copy holds.
	both := strings.Repeat("changed on both sides. ", 50)
	writeProjectFile(t, env, ".claude/rules/go.md", both)
	env.pushSource(work, map[string]string{"rules/go.md": both}, "the same change")
	env.run("pull", "team")
	env.run("update")
	recordedSizesAreTheFiles(t, env, "after an update that found the copy already changed")
}

// A pin and its removal copy the files again, from another checkout.
func TestE2EUnpinRecordsTheSizeOfWhatItCopies(t *testing.T) {
	env := newE2EEnv(t)
	work, _, lockedCommit := env.teamProject()
	longer := strings.Repeat("a much longer rule. ", 300)
	env.pushSource(work, map[string]string{"rules/go.md": longer}, "a longer rule")
	env.run("pull", "team")

	env.run("pin", "team@"+lockedCommit)
	env.run("use", "team/backend", "--tools", "claude,codex")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("mounted from the pin, the rule is %q", got)
	}
	recordedSizesAreTheFiles(t, env, "after mounting the pin")

	env.run("unpin", "team")
	if got := env.readFile(".claude/rules/go.md"); got != longer {
		t.Fatalf("after unpin the rule is %d bytes", len(got))
	}
	recordedSizesAreTheFiles(t, env, "after csaw unpin")
}

// The lock is a file of the project, and a context limit is checked from
// the sizes it records. A lock edited to say its files are small is not
// mounted, is reported where the context is mounted, and is put right by
// csaw update.
func TestE2EALockCannotUnderstateWhatItMounts(t *testing.T) {
	env := newE2EEnv(t)
	author, authorHome := env.projectDir, env.csawHome
	_, url, _ := env.teamProject()
	honest := env.readFile(".csaw/lock.yml")
	sizes := regexp.MustCompile(`bytes: \d+`)
	understated := sizes.ReplaceAllString(honest, "bytes: 1")
	if understated == honest {
		t.Fatal("the lock records no sizes for the test to change")
	}
	writeProjectFile(t, env, ".csaw/lock.yml", understated)

	if _, err := env.jsonRun("verify"); exitCode(err) != 4 {
		t.Fatalf("csaw verify of a lock that understates its files: exit %d (%v)", exitCode(err), err)
	}
	env.commitLock()

	env.teammate("teammate", author)
	env.run("source", "add", "team", url)
	_, err := env.runAllowError("sync")
	if err == nil || !strings.Contains(err.Error(), "bytes") {
		t.Fatalf("csaw sync to a lock that understates its files: %v", err)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("csaw sync mounted a lock whose sizes are not its content's")
	}

	env.chdir(author)
	env.csawHome = authorHome
	os.Setenv("CSAW_HOME", authorHome)
	env.run("update")
	if got, want := sizes.FindAllString(env.readFile(".csaw/lock.yml"), -1), sizes.FindAllString(honest, -1); !reflect.DeepEqual(got, want) {
		t.Fatalf("csaw update left the lock's sizes at %v, want %v", got, want)
	}
	if out, err := env.runAllowError("verify"); err != nil {
		t.Fatalf("csaw verify after csaw update: %v\n%s", err, out)
	}
}
