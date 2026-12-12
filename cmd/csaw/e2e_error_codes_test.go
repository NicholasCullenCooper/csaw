package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A program that runs csaw reads error.code to tell what kind of failure
// it met. csaw sync had three failures that all came back as "failed": a
// lock the sources cannot reproduce (whose code, sync.mismatch, was in the
// reference and was never given), a lock csaw cannot act on, and a source
// that cannot be fetched.
func TestE2ESyncFailuresCarryTheirOwnCodes(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	lead := env.projectDir

	env.teammate("teammate", lead)
	env.run("sync", "--yes")
	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	good := env.readFile(".csaw/lock.yml")
	withLock := func(content string) {
		t.Helper()
		writeFile(t, lockPath, content)
	}
	refused := func(what string, wantCode string, args ...string) {
		t.Helper()
		doc, err := env.jsonRun(args...)
		if exitCode(err) != 1 || errorCode(err) != wantCode || at(doc, "error", "code") != wantCode || at(doc, "error", "class") != "failed" {
			t.Errorf("csaw %s with %s: exit %d, code %s, document %v; want exit 1 and %s", strings.Join(args, " "), what, exitCode(err), errorCode(err), at(doc, "error"), wantCode)
		}
	}

	// A size in the lock that its content does not have: the lock was
	// changed after csaw wrote it. The digest does not cover sizes, so
	// this is where such a lock is caught.
	sizes := regexp.MustCompile(`bytes: (\d+)`)
	if !sizes.MatchString(good) {
		t.Fatalf("the lock records no sizes:\n%s", good)
	}
	digest := env.digest()
	withLock(sizes.ReplaceAllString(good, "bytes: ${1}0"))
	if got := env.digest(); got != digest {
		t.Fatalf("the digest moved with the sizes: %s, was %s", got, digest)
	}
	refused("a lock whose sizes were changed", "sync.mismatch", "sync")
	refused("a lock whose sizes were changed", "sync.mismatch", "sync", "--expect-digest", digest)

	// Text that is not a lock, and a lock with a value csaw will not hand
	// to git.
	withLock("version: 1\nsources: [\n")
	refused("a lock that does not parse", "lock.invalid", "sync")
	refused("a lock that does not parse", "lock.invalid", "status")
	commits := regexp.MustCompile(`ref_resolved: [0-9a-f]{40}`)
	withLock(commits.ReplaceAllString(good, `ref_resolved: "--upload-pack=touch-a-file"`))
	refused("a lock with a commit that is a git option", "lock.invalid", "sync")

	withLock(good)
	env.run("sync")

	// On a machine that has not got the source, a lock whose address
	// leads nowhere.
	env.teammate("newcomer", lead)
	lockPath = filepath.Join(env.projectDir, ".csaw", "lock.yml")
	urls := regexp.MustCompile(`(?m)^(\s*url: \S+?)(\.git)?$`)
	moved := urls.ReplaceAllString(env.readFile(".csaw/lock.yml"), "${1}-moved-away.git")
	if moved == env.readFile(".csaw/lock.yml") {
		t.Fatalf("the lock has no URL to change:\n%s", moved)
	}
	withLock(moved)
	refused("a lock whose source is not at its address", "source.unreachable", "sync", "--yes")
	if out := env.run("source", "list"); strings.Contains(out, "team") {
		t.Errorf("the source that could not be cloned was left registered:\n%s", out)
	}
	if entries, err := os.ReadDir(filepath.Join(env.projectDir, ".claude")); err == nil && len(entries) > 0 {
		t.Errorf("a sync that failed left files in the project: %v", entries)
	}
}

// csaw pull names the same failure the same way.
func TestE2EPullOfASourceThatIsNotThereIsUnreachable(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	nowhere := "file://" + filepath.ToSlash(filepath.Join(t.TempDir(), "nothing-here.git"))
	env.runAllowError("source", "add", "team", nowhere)
	_, err := env.jsonRun("pull", "team")
	if exitCode(err) != 1 || errorCode(err) != "source.unreachable" {
		t.Fatalf("csaw pull of a source that is not there: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
}
