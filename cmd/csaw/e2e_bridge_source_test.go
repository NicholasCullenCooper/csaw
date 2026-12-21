package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
)

// threeLevels registers a company's, a division's and a team's source, each
// with an AGENTS.md and each building on the one above, so that the team's
// has the highest priority and is not the last by name.
func threeLevels(env *e2eEnv) {
	env.t.Helper()
	_, company := env.remoteSource("ai-company", map[string]string{
		"csaw.yml":          "base:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":         "company instructions",
		"rules/security.md": "company rule",
	})
	_, payments := env.remoteSource("ai-payments", map[string]string{
		"csaw.yml":     "base:\n  extends: ai-company/base\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":    "payments instructions",
		"rules/pci.md": "payments rule",
	})
	_, checkout := env.remoteSource("ai-checkout", map[string]string{
		"csaw.yml":  "default:\n  extends: ai-payments/base\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "checkout instructions",
	})
	env.run("source", "add", "ai-company", company, "--priority", "10")
	env.run("source", "add", "ai-payments", payments, "--priority", "50")
	env.run("source", "add", "ai-checkout", checkout, "--priority", "100")
}

// lockedSources reads the project's lock and returns the source it records
// for each path.
func (e *e2eEnv) lockedSources() map[string]string {
	e.t.Helper()
	locked, found, err := lock.Read(e.projectDir)
	if err != nil || !found {
		e.t.Fatalf("lock.Read() = found %v, err %v", found, err)
	}
	sources := make(map[string]string, len(locked.Entries))
	for _, entry := range locked.Entries {
		sources[entry.Path] = entry.Source
	}
	return sources
}

// Three sources had an AGENTS.md each. csaw mounted the team's, which has
// the highest priority, and the lock recorded the generated CLAUDE.md that
// loads it as coming from the division's source: the last of the three by
// name. Every report that names a file's source then named the wrong level
// for CLAUDE.md.
func TestE2ETheLockNamesTheSourceOfTheMountedInstructionsForTheGeneratedFile(t *testing.T) {
	env := newE2EEnv(t)
	author := env.projectDir
	env.seedProject()
	threeLevels(env)

	doc, err := env.jsonRun("use", "ai-checkout/default", "--tools", "claude,codex")
	if err != nil {
		t.Fatalf("use failed: %v", err)
	}
	if got := env.readFile("AGENTS.md"); got != "checkout instructions" {
		t.Fatalf("AGENTS.md = %q, want the team's", got)
	}

	sources := env.lockedSources()
	if sources["AGENTS.md"] != "ai-checkout" {
		t.Fatalf("the lock takes AGENTS.md from %q, want ai-checkout", sources["AGENTS.md"])
	}
	if sources["CLAUDE.md"] != "ai-checkout" {
		t.Errorf("the lock records the generated CLAUDE.md from %q, want ai-checkout, whose AGENTS.md it loads", sources["CLAUDE.md"])
	}

	// The three sources clash over AGENTS.md and over nothing else: none of
	// them has a CLAUDE.md.
	shadowed, _ := at(doc, "result", "shadowed").([]any)
	if len(shadowed) != 1 || at(shadowed[0], "path") != "AGENTS.md" || at(shadowed[0], "from") != "ai-checkout" {
		t.Errorf("shadowed = %v, want AGENTS.md alone, from ai-checkout", shadowed)
	}
	env.run("unmount")
	if text := env.said("use", "ai-checkout/default", "--tools", "claude,codex"); strings.Contains(text, "CLAUDE.md: mounted from") || strings.Count(text, "AGENTS.md: mounted from ai-checkout") != 1 {
		t.Errorf("the mount should name the clash over AGENTS.md once and none over CLAUDE.md:\n%s", text)
	}

	// A teammate gets the same files from the same sources.
	env.commitLock()
	digest := env.digest()
	env.teammate("teammate", author)
	env.run("sync", "--yes")
	if got := env.readFile("AGENTS.md"); got != "checkout instructions" {
		t.Errorf("after sync AGENTS.md = %q, want the team's", got)
	}
	if got := env.readFile("CLAUDE.md"); !strings.Contains(got, "@AGENTS.md") {
		t.Errorf("after sync CLAUDE.md does not load AGENTS.md: %q", got)
	}
	env.run("verify")
	env.run("check")
	if got := env.digest(); got != digest {
		t.Errorf("the teammate's lock digest is %s, the author's %s", got, digest)
	}
}

// A project that committed its lock before this was fixed has the other
// source's name in it. That lock still syncs, on the author's machine and
// on a teammate's, and stays as it was committed. Mounting the profile
// again is what writes the right name.
func TestE2EALockThatNamesAnotherSourceForTheGeneratedFileStillSyncs(t *testing.T) {
	env := newE2EEnv(t)
	author, authorHome := env.projectDir, env.csawHome
	env.seedProject()
	threeLevels(env)
	env.run("use", "ai-checkout/default", "--tools", "claude,codex")

	// The lock as csaw wrote it then.
	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	written, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	now := "    - path: CLAUDE.md\n      source: ai-checkout\n"
	then := "    - path: CLAUDE.md\n      source: ai-payments\n"
	if strings.Count(string(written), now) != 1 {
		t.Fatalf("the lock does not record CLAUDE.md from ai-checkout as expected:\n%s", written)
	}
	earlier := strings.Replace(string(written), now, then, 1)
	if err := os.WriteFile(lockPath, []byte(earlier), 0o644); err != nil {
		t.Fatal(err)
	}
	env.commitLock()
	digest := env.digest()

	for _, machine := range []string{"the author's", "a teammate's"} {
		if machine == "a teammate's" {
			env.teammate("teammate", author)
		}
		env.run("sync", "--yes")
		if got := env.readFile("AGENTS.md"); got != "checkout instructions" {
			t.Errorf("on %s machine AGENTS.md = %q, want the team's", machine, got)
		}
		if got := env.readFile("CLAUDE.md"); !strings.Contains(got, "@AGENTS.md") {
			t.Errorf("on %s machine CLAUDE.md does not load AGENTS.md: %q", machine, got)
		}
		env.run("verify")
		env.run("check")
		if out := env.run("status"); !strings.Contains(out, "committed · matches the mount") {
			t.Errorf("on %s machine the mount should match the committed lock:\n%s", machine, out)
		}
		if got := env.digest(); got != digest {
			t.Errorf("on %s machine the lock digest moved from %s to %s", machine, digest, got)
		}
		if got := gitOutput(t, env.projectDir, "status", "--porcelain"); got != "" {
			t.Errorf("on %s machine sync left git with changes:\n%s", machine, got)
		}
	}

	// Mounting the profile afresh settles the sources again, and the lock
	// it writes names the team's source. That is for the author's machine,
	// where the sources have their priorities.
	env.onMachine(authorHome, author)
	env.run("use", "ai-checkout/default")
	if got := env.lockedSources()["CLAUDE.md"]; got != "ai-checkout" {
		t.Errorf("after mounting the profile again the lock records CLAUDE.md from %q, want ai-checkout", got)
	}
	if got := env.digest(); got == digest {
		t.Error("the lock names another source for CLAUDE.md now, and its digest did not change")
	}
}
