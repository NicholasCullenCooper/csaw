package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
)

// sameGitEverywhere gives git the same settings on every machine: no
// configuration of the machine's or the user's (signing, line-ending
// conversion, a credential helper), and fixed dates, so the same files
// committed by the same author are the same commit.
func sameGitEverywhere(t *testing.T) {
	t.Helper()
	config := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(config, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_DATE", "2026-01-01T00:00:00+0000")
	t.Setenv("GIT_COMMITTER_DATE", "2026-01-01T00:00:00+0000")
}

var (
	lockURLLine       = regexp.MustCompile(`(?m)^(\s+url: ).*$`)
	lockGeneratedLine = regexp.MustCompile(`(?m)^generated_at: .*$`)
)

// The lock is what one machine hands another, so the same source mounted
// for the same tools has to give the same lock on every system csaw runs
// on: the same commit, the same paths, the same hashes. This test builds a
// source that is the same repository everywhere, mounts it, and compares
// the lock with the one kept in testdata. CI runs it on Linux, macOS, and
// Windows, so a lock written on any of them is the lock the other two
// write. It then syncs a second project to the kept lock itself, as a
// teammate on another system would.
//
// A change to what csaw writes (the CLAUDE.md bridge, a merged hook's
// command, where a kind of file lands) changes the lock and fails this
// test. That is on purpose: such a change stops every lock already
// committed from reproducing. To accept one, run
//
//	CSAW_UPDATE_GOLDEN=1 go test ./cmd/csaw -run TestE2ETheSameSourceGivesTheSameLockOnEverySystem
//
// and say in the release notes that committed locks need `csaw use` again.
func TestE2ETheSameSourceGivesTheSameLockOnEverySystem(t *testing.T) {
	env := newE2EEnv(t)
	sameGitEverywhere(t)
	env.seedProject()
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":                   "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/**\n    - agents/**\n    - hooks/**\n",
		"AGENTS.md":                  "# Team instructions\n\nWrite tests first.\n",
		"rules/go.md":                "Wrap errors with %w.\n",
		"skills/review/SKILL.md":     "---\nname: review\ndescription: Review a change before it is pushed\n---\n\nRead the diff, then the tests.\n",
		"skills/review/checklist.md": "- tests\n- docs\n",
		"agents/reviewer.md":         "---\nname: reviewer\ndescription: Reviews a change\n---\n\nYou review changes.\n",
		"hooks/hooks.json":           `{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "scripts/check.sh"}]}]}}` + "\n",
		"hooks/scripts/check.sh":     "#!/bin/sh\nexit 0\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")

	written := env.readFile(".csaw/lock.yml")
	if strings.Contains(written, "\r") {
		t.Fatalf("the lock is written with carriage returns:\n%q", written)
	}
	// The URL is this machine's temporary folder and the time is now;
	// everything else is compared.
	got := lockURLLine.ReplaceAllString(written, "${1}SOURCE_URL")
	got = lockGeneratedLine.ReplaceAllString(got, `generated_at: "2026-01-01T00:00:00Z"`)

	goldenPath := filepath.Join(env.oldDir, "testdata", "lock-golden.yml")
	if os.Getenv("CSAW_UPDATE_GOLDEN") != "" {
		writeFile(t, goldenPath, got)
	}
	keptBytes, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read the kept lock: %v", err)
	}
	// However git checked the kept file out, it is compared by its lines.
	kept := strings.ReplaceAll(string(keptBytes), "\r\n", "\n")
	if got != kept {
		t.Fatalf("the lock for the same source is not the one kept in testdata.\n--- this system wrote\n%s\n--- kept\n%s", got, kept)
	}

	// A second project takes the kept lock, not the one this machine
	// wrote, and syncs to it.
	env.commitLock()
	author := env.projectDir
	env.teammate("elsewhere", author)
	writeFile(t, filepath.Join(env.projectDir, ".csaw", "lock.yml"), strings.ReplaceAll(kept, "SOURCE_URL", url))
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	runGit(t, env.projectDir, "commit", "-q", "-m", "the lock as another system wrote it")

	env.run("sync", "--yes")
	report := env.statusReport()
	if report.Lock.State != inspect.LockMatch || !report.Lock.Committed {
		t.Fatalf("lock = %+v, want committed and matching the mount", report.Lock)
	}
	if report.NeedsAttention() != 0 {
		t.Fatalf("summary = %+v, want nothing needing attention", report.Summary)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "Wrap errors with %w.\n" {
		t.Fatalf(".claude/rules/go.md = %q", got)
	}
}
