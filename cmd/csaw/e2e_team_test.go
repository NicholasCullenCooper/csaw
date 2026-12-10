package main

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// These tests cover what a team needs from csaw: mounting in every kind of
// checkout, and reproducing a project's context on another machine.

// chdir moves the test into dir until the test ends or chdir is called again.
func (e *e2eEnv) chdir(dir string) {
	e.t.Helper()
	if err := os.Chdir(dir); err != nil {
		e.t.Fatalf("chdir %s: %v", dir, err)
	}
	e.projectDir = dir
}

// commitProject commits everything git can see in the project.
func (e *e2eEnv) commitProject(message string) {
	e.t.Helper()
	runGit(e.t, e.projectDir, "add", "-A")
	runGit(e.t, e.projectDir, "commit", "-q", "--allow-empty", "-m", message)
}

// seedProject gives the project a first commit, which git needs before it
// can add a worktree or be cloned.
func (e *e2eEnv) seedProject() {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.projectDir, "README.md"), []byte("# project\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	runGit(e.t, e.projectDir, "branch", "-M", "main")
	e.commitProject("first commit")
}

func TestE2EMountWorksInALinkedGitWorktree(t *testing.T) {
	env := newE2EEnv(t)
	mainDir := env.projectDir
	env.seedProject()

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	// In a linked worktree .git is a file, and git reads the exclude file
	// from the main checkout's git directory.
	linked := filepath.Join(filepath.Dir(mainDir), "linked")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "feature")
	env.chdir(linked)
	env.run("use", "reg/default", "--tools", "claude")

	for _, want := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md", ".csaw/lock.yml"} {
		if !env.fileExists(want) {
			t.Fatalf("%s should be mounted in the linked worktree", want)
		}
	}
	if status := gitOutput(t, linked, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status in the linked worktree should be clean, got:\n%s", status)
	}

	// The two checkouts share one exclude file. Unmounting one must not
	// expose the other's mounted files to git.
	env.run("unmount")
	if env.fileExists("AGENTS.md") {
		t.Fatal("unmount should remove the linked worktree's files")
	}
	if status := gitOutput(t, mainDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("unmounting the linked worktree exposed the main checkout's files:\n%s", status)
	}

	// When the last checkout unmounts, the shared exclude file is clean.
	env.chdir(mainDir)
	env.run("unmount")
	exclude, _ := os.ReadFile(filepath.Join(mainDir, ".git", "info", "exclude"))
	if strings.Contains(string(exclude), "csaw-managed") {
		t.Fatalf("exclude file should hold no csaw entries after every checkout unmounted:\n%s", exclude)
	}
}

// remoteSource creates a source repository with a bare remote beside it and
// returns the working copy (to push more commits from) and the remote's URL.
func (e *e2eEnv) remoteSource(name string, files map[string]string) (string, string) {
	e.t.Helper()
	work := e.createRegistry(name+"-work", files)
	runGit(e.t, work, "branch", "-M", "main")
	runGit(e.t, work, "add", "-A")
	runGit(e.t, work, "commit", "-q", "-m", "seed "+name)

	bare := filepath.Join(filepath.Dir(work), name+".git")
	runGit(e.t, filepath.Dir(work), "clone", "-q", "--bare", work, bare)
	runGit(e.t, work, "remote", "add", "origin", bare)
	runGit(e.t, work, "fetch", "-q", "origin")
	runGit(e.t, work, "branch", "-q", "--set-upstream-to=origin/main", "main")
	return work, "file://" + filepath.ToSlash(bare)
}

// pushSource writes files into a source working copy, commits, and pushes.
func (e *e2eEnv) pushSource(work string, files map[string]string, message string) string {
	e.t.Helper()
	for rel, content := range files {
		full := filepath.Join(work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			e.t.Fatal(err)
		}
	}
	runGit(e.t, work, "add", "-A")
	runGit(e.t, work, "commit", "-q", "-m", message)
	runGit(e.t, work, "push", "-q", "origin", "main")
	return gitOutput(e.t, work, "rev-parse", "HEAD")
}

func TestE2ELockRecordsToolsProfileAndSourceCommit(t *testing.T) {
	env := newE2EEnv(t)
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	seed := gitOutput(t, work, "rev-parse", "HEAD")

	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")

	lockText := env.readFile(".csaw/lock.yml")
	for _, want := range []string{
		"tools:\n    - claude\n    - codex\n",
		"profiles:\n    - team/backend\n",
		"url: " + url,
		"ref_resolved: " + seed,
		"source_path: rules/go.md",
	} {
		if !strings.Contains(lockText, want) {
			t.Fatalf("lock missing %q:\n%s", want, lockText)
		}
	}
}

func TestE2ELockKeepsDescribingTheMountAfterPull(t *testing.T) {
	env := newE2EEnv(t)
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	seed := gitOutput(t, work, "rev-parse", "HEAD")
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude")

	// The source moves on, but nothing mounted here changed: the commit
	// touches a file this project does not mount.
	env.pushSource(work, map[string]string{"skills/new/SKILL.md": "---\nname: new\n---\n"}, "add a skill")
	env.run("pull", "team")

	// The lock still names the commit the mounted bytes came from, and
	// audit agrees: pulling alone is not a change to this project.
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("audit should still report lock.match after a pull that changed nothing mounted:\n%s", out)
	}
	if lockText := env.readFile(".csaw/lock.yml"); !strings.Contains(lockText, "ref_resolved: "+seed) {
		t.Fatalf("lock should keep the mounted commit %s:\n%s", seed, lockText)
	}

	// A change to a mounted file is picked up by update, which moves the
	// lock to the new commit.
	head := env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "change the rule")
	env.run("pull", "team")
	env.run("update")
	lockText := env.readFile(".csaw/lock.yml")
	if !strings.Contains(lockText, "ref_resolved: "+head) {
		t.Fatalf("update should move the lock to %s:\n%s", head, lockText)
	}
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("audit should report lock.match after update:\n%s", out)
	}
}

func TestE2ERemountLeavesACommittedLockUnchanged(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":  "default:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	runGit(t, env.projectDir, "commit", "-q", "-m", "lock AI context")

	// Mounting the same thing again is not a change worth reviewing.
	env.run("use", "reg/default", "--tools", "claude")
	env.run("unmount")
	env.run("use", "reg/default", "--tools", "claude")
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); status != "" {
		t.Fatalf("remounting unchanged context should leave git clean, got:\n%s", status)
	}
}

func TestE2ECommittedLockFixesTheToolList(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")
	runGit(t, env.projectDir, "add", "-f", ".csaw/lock.yml")
	runGit(t, env.projectDir, "commit", "-q", "-m", "lock AI context")

	// A teammate with a different tool configured still gets the project's
	// tools, so the shared lock does not flip back and forth.
	env.run("config", "set", "tools", "codex")
	env.run("use", "reg/default")
	if !env.fileExists(".claude/rules/go.md") {
		t.Fatal("the committed lock's tools should win over the machine's configured tools")
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); status != "" {
		t.Fatalf("the committed lock should be unchanged, got:\n%s", status)
	}

	// --tools is an explicit decision to change the project's tools.
	env.run("use", "reg/default", "--tools", "codex")
	if env.fileExists(".claude/rules/go.md") {
		t.Fatal("--tools should override the committed lock")
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); !strings.Contains(status, ".csaw/lock.yml") {
		t.Fatalf("changing tools should show as a lock change, got %q", status)
	}
}

// teammate moves the test to a second machine: an empty csaw home and a
// fresh clone of the project as it is committed in from.
func (e *e2eEnv) teammate(name string, from string) {
	e.t.Helper()
	root := filepath.Join(filepath.Dir(from), name)
	if err := os.MkdirAll(root, 0o755); err != nil {
		e.t.Fatal(err)
	}
	clone := filepath.Join(root, "project")
	runGit(e.t, root, "clone", "-q", from, clone)
	e.csawHome = filepath.Join(root, ".csaw")
	os.Setenv("CSAW_HOME", e.csawHome)
	e.chdir(clone)
}

// commitLock commits the project's lock, and its policy if it has one.
func (e *e2eEnv) commitLock() {
	e.t.Helper()
	runGit(e.t, e.projectDir, "add", "-f", ".csaw/lock.yml")
	if e.fileExists(".csaw/policy.yml") {
		runGit(e.t, e.projectDir, "add", "-f", ".csaw/policy.yml")
	}
	runGit(e.t, e.projectDir, "commit", "-q", "-m", "lock AI context")
}

// teamProject sets up what a team lead does: a shared source on a remote,
// mounted into the project, with the lock committed. It returns the source
// working copy, its URL, and the locked commit.
func (e *e2eEnv) teamProject() (work string, url string, lockedCommit string) {
	e.t.Helper()
	e.seedProject()
	work, url = e.remoteSource("team", map[string]string{
		"csaw.yml":             "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/**\n",
		"AGENTS.md":            "team instructions",
		"rules/go.md":          "rule v1",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: a demo skill\n---\n",
	})
	e.run("source", "add", "team", url)
	e.run("use", "team/backend", "--tools", "claude,codex")
	if err := os.WriteFile(filepath.Join(e.projectDir, ".csaw", "policy.yml"), []byte("require_lock: true\nrequired_kinds:\n  - instructions\n"), 0o644); err != nil {
		e.t.Fatal(err)
	}
	e.commitLock()
	return work, url, gitOutput(e.t, work, "rev-parse", "HEAD")
}

func TestE2ESyncReproducesACommittedLockOnAnotherMachine(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	work, url, lockedCommit := env.teamProject()

	// The source moves on after the lock was committed.
	env.pushSource(work, map[string]string{"rules/go.md": "rule v2", "rules/new.md": "added later"}, "newer rules")

	env.teammate("teammate", authorProject)

	// Until they sync, audit says exactly what is wrong.
	if out, _ := env.runAllowError("audit", "--json"); !strings.Contains(out, `"id": "lock.unmounted"`) {
		t.Fatalf("audit before sync should report lock.unmounted:\n%s", out)
	}

	// Unattended, csaw will not clone a repository just because a file in
	// the project names it.
	_, err := env.runAllowError("sync")
	if err == nil || !strings.Contains(err.Error(), "csaw source add team "+url) || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("sync without --yes should name the source to add and the flag, got: %v", err)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("a refused sync must not mount anything")
	}
	if out := env.run("source", "list"); strings.Contains(out, "team") {
		t.Fatalf("a refused sync must not register the source:\n%s", out)
	}

	out := env.run("sync", "--yes")
	if !strings.Contains(out, "synced to .csaw/lock.yml") {
		t.Fatalf("sync output = %q", out)
	}
	// The locked files, for the locked tools, at the locked commit: not
	// the newer rule, and not the file added after the lock.
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf(".claude/rules/go.md = %q, want the locked content", got)
	}
	for _, want := range []string{"AGENTS.md", "CLAUDE.md", ".claude/skills/demo/SKILL.md", ".agents/skills/demo/SKILL.md"} {
		if !env.fileExists(want) {
			t.Fatalf("%s should be mounted by sync", want)
		}
	}
	if env.fileExists(".claude/rules/new.md") {
		t.Fatal("sync must not mount a file the lock does not list")
	}
	// Sync conforms to the lock; it never rewrites it.
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status after sync should be clean, got:\n%s", status)
	}

	// The mount matches the committed lock, so audit has nothing to say
	// even though this machine's checkout of the source is newer. The one
	// warning is about this test's fixture: its remote is a directory.
	audited := env.run("audit", "--json")
	if !strings.Contains(audited, `"id": "lock.match"`) {
		t.Fatalf("audit after sync should report lock.match:\n%s", audited)
	}
	if got := warningIDs(t, audited); !reflect.DeepEqual(got, []string{"lock.source.local_url"}) {
		t.Fatalf("audit warnings after sync = %v, want only the fixture's path URL:\n%s", got, audited)
	}

	if out := env.run("sync"); !strings.Contains(out, "already in sync") {
		t.Fatalf("a second sync should have nothing to do, got %q", out)
	}

	// Moving forward is a separate, visible step that rewrites the lock.
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("update should move to the newer rule, got %q", got)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); !strings.Contains(status, ".csaw/lock.yml") {
		t.Fatalf("update should show as a change to the committed lock, got %q", status)
	}
	if lockText := env.readFile(".csaw/lock.yml"); strings.Contains(lockText, "ref_resolved: "+lockedCommit) {
		t.Fatalf("the lock should have moved off %s:\n%s", lockedCommit, lockText)
	}

	// And sync takes it back to what is committed.
	runGit(t, env.projectDir, "checkout", "-q", "--", ".csaw/lock.yml")
	env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("sync should return to the committed lock, got %q", got)
	}
}

func TestE2ESyncLeavesASharedCheckoutWhereItIs(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	work, url, lockedCommit := env.teamProject()
	head := env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "newer rule")

	// This teammate already uses the source, at the newer commit, for
	// other projects.
	env.teammate("teammate", authorProject)
	env.run("source", "add", "team", url)
	checkout := filepath.Join(env.csawHome, "sources", "team")
	if got := gitOutput(t, checkout, "rev-parse", "HEAD"); got != head {
		t.Fatalf("checkout HEAD = %s, want the newer commit %s", got, head)
	}

	env.run("sync")

	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("sync should mount the locked rule, got %q", got)
	}
	if got := gitOutput(t, checkout, "rev-parse", "HEAD"); got != head {
		t.Fatalf("sync moved the shared checkout from %s to %s", head, got)
	}
	// The locked commit was read from a temporary checkout that is gone.
	if worktrees := gitOutput(t, checkout, "worktree", "list", "--porcelain"); strings.Count(worktrees, "worktree ") != 1 {
		t.Fatalf("sync left a temporary worktree behind:\n%s", worktrees)
	}
	if entries, _ := os.ReadDir(filepath.Join(env.csawHome, "state", "sync")); len(entries) != 0 {
		t.Fatalf("sync left %d temporary directories behind", len(entries))
	}
	// The mount records the lock's commit and names the lasting checkout,
	// so csaw can still tell that a newer version exists.
	lockText := env.readFile(".csaw/lock.yml")
	if !strings.Contains(lockText, "ref_resolved: "+lockedCommit) {
		t.Fatalf("the lock must be untouched:\n%s", lockText)
	}
	// The project is exactly what its committed lock asks for, so nothing
	// needs attention; the newer rule is reported as an update on offer.
	report := env.statusReport()
	if report.Lock.State != inspect.LockMatch || !report.Lock.Committed {
		t.Fatalf("lock = %+v, want committed and matching", report.Lock)
	}
	if report.Summary.Behind != 1 || report.NeedsAttention() != 0 {
		t.Fatalf("summary = %+v, want one file behind its source and nothing needing attention", report.Summary)
	}
	var team inspect.SourceReport
	for _, source := range report.Sources {
		if source.Name == "team" {
			team = source
		}
	}
	if team.MountedCommit != lockedCommit || team.Commit != head {
		t.Fatalf("team = %+v, want mounted from %s with the checkout at %s", team, lockedCommit, head)
	}
	env.run("check")
}

// statusReport runs csaw status --json and decodes it.
func (e *e2eEnv) statusReport() inspect.Report {
	e.t.Helper()
	var report inspect.Report
	if err := json.Unmarshal([]byte(e.run("status", "--json")), &report); err != nil {
		e.t.Fatalf("status --json is not valid JSON: %v", err)
	}
	return report
}

func TestE2EStatusAndCheckReportForScripts(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()

	// Nothing set up yet: still valid JSON, with empty lists rather than nulls.
	raw := env.run("status", "--json")
	for _, want := range []string{`"sources": []`, `"files": []`, `"tools": []`, `"state": "none"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("status --json should contain %s:\n%s", want, raw)
		}
	}

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule v1",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	report := env.statusReport()
	if report.Summary.Mounted != 3 || report.Summary.OK != 3 || report.NeedsAttention() != 0 {
		t.Fatalf("summary = %+v, want 3 files, all ok", report.Summary)
	}
	if len(report.Tools) != 1 || report.Tools[0] != "claude" || len(report.Profiles) != 1 || report.Profiles[0] != "reg/default" {
		t.Fatalf("tools = %v, profiles = %v", report.Tools, report.Profiles)
	}
	if !report.Lock.Present || report.Lock.Committed || report.Lock.State != inspect.LockMatch {
		t.Fatalf("lock = %+v, want present, private, matching", report.Lock)
	}
	if len(report.Sources) != 1 || !report.Sources[0].Registered || report.Sources[0].Mounted != 3 {
		t.Fatalf("sources = %+v", report.Sources)
	}

	// One file falls behind its source, one is edited, one is deleted.
	if err := os.WriteFile(filepath.Join(reg, "rules", "go.md"), []byte("rule v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(env.projectDir, "AGENTS.md"), []byte("my edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(env.projectDir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}

	out, err := env.runAllowError("check", "--json")
	if err == nil {
		t.Fatal("check --json should exit non-zero when files need attention")
	}
	var checked inspect.Report
	if jsonErr := json.Unmarshal([]byte(out), &checked); jsonErr != nil {
		t.Fatalf("check --json is not valid JSON even when it fails: %v\n%s", jsonErr, out)
	}
	needs := map[string]string{}
	for _, file := range checked.Files {
		needs[file.Path] = file.Needs + "/" + file.Detail
	}
	want := map[string]string{
		".claude/rules/go.md": "behind/stale",
		"AGENTS.md":           "edited/modified-locally",
		"CLAUDE.md":           "repairable/missing-file",
	}
	for path, state := range want {
		if needs[path] != state {
			t.Fatalf("%s = %q, want %q (all: %v)", path, needs[path], state, needs)
		}
	}
	// With no committed lock, a stale file is something to look at.
	if checked.NeedsAttention() != 3 {
		t.Fatalf("NeedsAttention() = %d, want 3", checked.NeedsAttention())
	}
}

func TestE2EStatusTellsATeammateToSync(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.teamProject()
	env.teammate("teammate", authorProject)

	report := env.statusReport()
	if report.Lock.State != inspect.LockUnmounted || !report.Lock.Committed {
		t.Fatalf("lock = %+v, want committed and unmounted", report.Lock)
	}
	if out := env.run("status"); !strings.Contains(out, "not mounted") || !strings.Contains(out, "csaw sync") {
		t.Fatalf("status should say the lock is not mounted and name csaw sync:\n%s", out)
	}
}

func TestE2ESyncBringsACheckoutThatIsBehindUpToTheLock(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "rule v1",
	})

	// The teammate registered the source a while ago.
	env.teammate("teammate", authorProject)
	teammateHome, teammateProject := env.csawHome, env.projectDir
	env.run("source", "add", "team", url)

	// Since then the source moved on, and the author locked the new commit.
	os.Setenv("CSAW_HOME", filepath.Join(filepath.Dir(authorProject), ".csaw"))
	env.csawHome = filepath.Join(filepath.Dir(authorProject), ".csaw")
	env.chdir(authorProject)
	lockedCommit := env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "newer rule")
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude")
	env.commitLock()

	os.Setenv("CSAW_HOME", teammateHome)
	env.csawHome = teammateHome
	env.chdir(teammateProject)
	runGit(t, teammateProject, "pull", "-q")
	env.run("sync")

	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("sync should fetch and mount the locked rule, got %q", got)
	}
	// Left behind, the checkout would make the mounted files look newer
	// than their source and `csaw update` would take them backwards.
	checkout := filepath.Join(teammateHome, "sources", "team")
	if got := gitOutput(t, checkout, "rev-parse", "HEAD"); got != lockedCommit {
		t.Fatalf("checkout HEAD = %s, want it brought up to the locked commit %s", got, lockedCommit)
	}
	env.run("check")
}

func TestE2ESyncRefusesALockTheProjectPolicyForbids(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.teamProject()

	// The project's policy only allows sources from its own organisation,
	// and the lock names a repository somewhere else.
	os.WriteFile(filepath.Join(authorProject, ".csaw", "policy.yml"), []byte("allowed_sources:\n  - example.com/acme/*\n"), 0o644)
	env.commitLock()

	env.teammate("teammate", authorProject)
	_, err := env.runAllowError("sync", "--yes")
	if err == nil || !strings.Contains(err.Error(), "forbids") || !strings.Contains(err.Error(), "not on the allowlist") {
		t.Fatalf("sync should refuse a lock the policy forbids, got: %v", err)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("a refused sync must not mount anything")
	}
	if out := env.run("source", "list"); strings.Contains(out, "team") {
		t.Fatalf("a refused sync must not register the source:\n%s", out)
	}

	// The same check runs in CI with nothing mounted and no sources.
	out, err := env.runAllowError("audit", "--lock", "--json")
	if err == nil || !strings.Contains(out, `"id": "source.allowed.unlisted"`) || !strings.Contains(out, `"subject": "lock"`) {
		t.Fatalf("audit --lock should fail on the unlisted source: err %v\n%s", err, out)
	}
}

func TestE2ESyncRefusesASourceNameUsedForAnotherRepository(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.teamProject()

	env.teammate("teammate", authorProject)
	_, otherURL := env.remoteSource("other", map[string]string{"AGENTS.md": "someone else's instructions"})
	env.run("source", "add", "team", otherURL)

	_, err := env.runAllowError("sync", "--yes")
	if err == nil || !strings.Contains(err.Error(), `source "team" is registered on this machine as`) {
		t.Fatalf("sync should refuse to read a lock's source from a different repository, got: %v", err)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("a refused sync must not mount anything")
	}
}

func TestE2ESyncSaysWhenALockWasWrittenFromUncommittedFiles(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()

	// The author mounts from their own working copy of the team source,
	// with an edit they have not committed.
	work, _ := env.remoteSource("team", map[string]string{
		"csaw.yml":  "backend:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "team instructions",
	})
	env.run("source", "add", "team", work)
	env.run("use", "team/backend", "--tools", "codex")
	env.commitLock()
	warnings := sharedLockWarningsFor(t, env)
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("instructions I have not committed"), 0o644); err != nil {
		t.Fatal(err)
	}
	// csaw says so when it rewrites the committed lock.
	env.run("update")
	if after := sharedLockWarningsFor(t, env); len(warnings) != 0 || len(after) != 1 || !strings.Contains(after[0], "uncommitted changes") {
		t.Fatalf("warnings before = %v, after = %v; want one about uncommitted changes after the update", warnings, after)
	}
	env.commitProject("lock written from a dirty source")

	// The lock names the working copy's origin, so a teammate can fetch
	// the source, but the commit it records does not hold those bytes.
	env.teammate("teammate", authorProject)
	_, err := env.runAllowError("sync", "--yes")
	if err == nil || !strings.Contains(err.Error(), "written from files that were not committed") || !strings.Contains(err.Error(), "Nothing was changed") {
		t.Fatalf("sync should explain that the lock is off, got: %v", err)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("a failed sync must not mount anything")
	}
}

// sharedLockWarningsFor returns what csaw would warn about the project's
// committed lock as it stands.
func sharedLockWarningsFor(t *testing.T, env *e2eEnv) []string {
	t.Helper()
	manager, err := newSourcesManager()
	if err != nil {
		t.Fatal(err)
	}
	locked, found, err := lock.Read(env.projectDir)
	if err != nil || !found {
		t.Fatalf("lock.Read() = found %v, err %v", found, err)
	}
	return sharedLockWarnings(manager, env.projectDir, locked)
}

func TestE2ESyncReproducesAProjectPin(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":  "backend:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "instructions at v1",
	})
	runGit(t, work, "tag", "v1")
	runGit(t, work, "push", "-q", "origin", "v1")
	env.pushSource(work, map[string]string{"AGENTS.md": "instructions after v1"}, "move on")

	// The project stays on the release tag.
	env.run("source", "add", "team", url)
	env.run("pin", "team@v1")
	env.run("use", "team/backend", "--tools", "codex")
	if got := env.readFile("AGENTS.md"); got != "instructions at v1" {
		t.Fatalf("author's AGENTS.md = %q, want the pinned content", got)
	}
	if lockText := env.readFile(".csaw/lock.yml"); !strings.Contains(lockText, "ref_requested: v1") {
		t.Fatalf("lock should record the pin:\n%s", lockText)
	}
	env.commitLock()

	env.teammate("teammate", authorProject)
	env.run("sync", "--yes")
	if got := env.readFile("AGENTS.md"); got != "instructions at v1" {
		t.Fatalf("teammate's AGENTS.md = %q, want the pinned content", got)
	}
	// The pin holds for this project on this machine too, so the next
	// `csaw use` stays on the tag.
	if pins := env.readFile(".csaw-stash/pins.json"); !strings.Contains(pins, `"ref": "v1"`) {
		t.Fatalf("sync should pin the project as the lock does:\n%s", pins)
	}
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("audit should report lock.match after syncing a pinned lock:\n%s", out)
	}
	env.run("use", "team/backend", "--tools", "codex")
	if got := env.readFile("AGENTS.md"); got != "instructions at v1" {
		t.Fatalf("remounting should stay on the pin, got %q", got)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain"); status != "" {
		t.Fatalf("remounting on the pin should not change the committed lock:\n%s", status)
	}
}

func TestE2ESyncPutsBackEditedFilesAndKeepsTheEdits(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.teamProject()
	env.teammate("teammate", authorProject)
	env.run("sync", "--yes")

	if err := os.WriteFile(filepath.Join(env.projectDir, ".claude", "rules", "go.md"), []byte("my local experiment"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _ := env.runAllowError("audit", "--json"); !strings.Contains(out, `"detail": "modified-locally"`) {
		t.Fatalf("audit should flag the edited file:\n%s", out)
	}

	env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("sync should put the locked rule back, got %q", got)
	}
	if got := env.readFile(".csaw-stash/modified/.claude/rules/go.md"); got != "my local experiment" {
		t.Fatalf("the edit should be kept in the stash, got %q", got)
	}
}

func TestE2ESyncStopsAtFilesItDidNotPlace(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.teamProject()
	env.teammate("teammate", authorProject)

	rule := filepath.Join(env.projectDir, ".claude", "rules", "go.md")
	os.MkdirAll(filepath.Dir(rule), 0o755)
	if err := os.WriteFile(rule, []byte("a rule of my own"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := env.runAllowError("sync", "--yes")
	if err == nil || !strings.Contains(err.Error(), ".claude/rules/go.md") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("sync should stop at the file and name --force, got: %v", err)
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("a sync that stops must not leave a partial mount")
	}

	env.run("sync", "--yes", "--force")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("--force should mount the locked rule, got %q", got)
	}
	env.run("unmount")
	if got := env.readFile(".claude/rules/go.md"); got != "a rule of my own" {
		t.Fatalf("unmount should bring the original back, got %q", got)
	}
}

func TestE2ESyncInAGitWorktreeMountsWhatTheMainCheckoutHas(t *testing.T) {
	env := newE2EEnv(t)
	mainDir := env.projectDir
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	// A personal mount: the lock is not committed, so a new worktree
	// starts with nothing.
	env.run("use", "reg/default", "--tools", "claude")

	linked := filepath.Join(filepath.Dir(mainDir), "linked")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "feature")
	env.chdir(linked)

	out := env.run("sync")
	if !strings.Contains(out, "mounted the main checkout's context") {
		t.Fatalf("sync output = %q", out)
	}
	for _, want := range []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md", ".csaw/lock.yml"} {
		if !env.fileExists(want) {
			t.Fatalf("%s should be mounted in the worktree", want)
		}
	}
	if status := gitOutput(t, linked, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status in the worktree should be clean, got:\n%s", status)
	}
	if lockText := env.readFile(".csaw/lock.yml"); !strings.Contains(lockText, "- reg/default") || !strings.Contains(lockText, "- claude") {
		t.Fatalf("the worktree's lock should carry the profile and tools:\n%s", lockText)
	}
}

func TestE2ESyncWithNothingToSyncToSaysWhatToDo(t *testing.T) {
	env := newE2EEnv(t)
	_, err := env.runAllowError("sync")
	if err == nil || !strings.Contains(err.Error(), "csaw use <profile>") {
		t.Fatalf("sync with no lock should say how to get one, got: %v", err)
	}

	// A worktree whose main checkout has nothing mounted says so.
	mainDir := env.projectDir
	env.seedProject()
	linked := filepath.Join(filepath.Dir(mainDir), "linked")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "feature")
	env.chdir(linked)
	_, err = env.runAllowError("sync")
	if err == nil || !strings.Contains(err.Error(), "main checkout") {
		t.Fatalf("sync in an empty worktree should mention the main checkout, got: %v", err)
	}
}

// warningIDs lists the IDs of the warn and error findings in an audit JSON
// report, in order and without repeats.
func warningIDs(t *testing.T, raw string) []string {
	t.Helper()
	var report struct {
		Findings []struct {
			ID       string `json:"id"`
			Severity string `json:"severity"`
		} `json:"findings"`
	}
	if err := json.Unmarshal([]byte(raw), &report); err != nil {
		t.Fatalf("audit output is not JSON: %v\n%s", err, raw)
	}
	var ids []string
	seen := map[string]bool{}
	for _, finding := range report.Findings {
		if finding.Severity != "warn" && finding.Severity != "error" {
			continue
		}
		if !seen[finding.ID] {
			seen[finding.ID] = true
			ids = append(ids, finding.ID)
		}
	}
	return ids
}

// serveGitOverHTTP serves the bare repositories under root the way a git
// host does, over smart HTTP, and returns the base URL. A source added from
// it has a real host in its URL and is cloned and fetched over the network
// protocol, unlike the directory remotes the other tests use. The test is
// skipped where this git cannot serve HTTP.
func serveGitOverHTTP(t *testing.T, root string, probe string) string {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skipf("git --exec-path: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if goruntime.GOOS == "windows" {
		backend += ".exe"
	}
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("this git has no http-backend: %v", err)
	}
	server := httptest.NewServer(&cgi.Handler{
		Path: backend,
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	})
	t.Cleanup(server.Close)
	if out, err := exec.Command("git", "ls-remote", server.URL+"/"+probe).CombinedOutput(); err != nil {
		t.Skipf("this git cannot serve %s over HTTP: %v\n%s", probe, err, out)
	}
	return server.URL
}

// The whole team flow against a source on a git host: the URL in the lock
// has a host, the policy allows that host, and a strict audit has nothing
// to warn about on either machine.
func TestE2ETeamFlowWithASourceOnAGitHost(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, _ := env.remoteSource("team", map[string]string{
		"csaw.yml":             "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/**\n",
		"AGENTS.md":            "team instructions",
		"rules/go.md":          "rule v1",
		"skills/demo/SKILL.md": "---\nname: demo\ndescription: a demo skill\n---\n",
	})
	url := serveGitOverHTTP(t, filepath.Dir(work), "team.git") + "/team.git"

	// The team lead: mount from the host, allow only that host, commit.
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	policy := "require_lock: true\nrequired_kinds:\n  - instructions\nallowed_sources:\n  - 127.0.0.1/*\n"
	if err := os.WriteFile(filepath.Join(env.projectDir, ".csaw", "policy.yml"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	env.commitLock()
	authorProject := env.projectDir
	if locked := env.readFile(".csaw/lock.yml"); !strings.Contains(locked, "url: "+url) {
		t.Fatalf("the lock should record the host URL %s:\n%s", url, locked)
	}
	if out := env.run("audit", "--strict", "--json"); len(warningIDs(t, out)) != 0 {
		t.Fatalf("a strict audit on the author's machine should have nothing to report:\n%s", out)
	}

	// The source moves on after the lock was committed.
	env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "tighten the rule")

	// A second machine. First what CI does: check the committed lock
	// against the policy with no source on the machine at all.
	env.teammate("teammate", authorProject)
	if out := env.run("audit", "--lock", "--strict", "--json"); len(warningIDs(t, out)) != 0 {
		t.Fatalf("the committed lock should pass a strict lock audit:\n%s", out)
	}

	// Then sync: the source is cloned over HTTP and the locked commit is
	// mounted, though the fresh clone is already one commit ahead of it.
	if out := env.run("sync", "--yes"); !strings.Contains(out, "registered and cloned source team") || !strings.Contains(out, "synced to .csaw/lock.yml") {
		t.Fatalf("sync output = %q", out)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf(".claude/rules/go.md = %q, want the locked content", got)
	}
	if out := env.run("audit", "--strict", "--json"); len(warningIDs(t, out)) != 0 || !strings.Contains(out, `"id": "lock.match"`) {
		t.Fatalf("a strict audit after sync should pass on lock.match with nothing to report:\n%s", out)
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status after sync should be clean, got:\n%s", status)
	}

	// Moving forward is still one explicit step.
	env.run("update")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("update should move to the newer rule, got %q", got)
	}
}

// A lock can name a commit its author never pushed. The author is warned
// when the lock is written; a teammate must be told plainly why sync
// cannot work and that nothing was mounted.
func TestE2ESyncExplainsACommitThatWasNeverPushed(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.teamProject()

	// The author commits in csaw's checkout of the source and mounts from
	// it without pushing.
	checkout := filepath.Join(env.csawHome, "sources", "team")
	if err := os.WriteFile(filepath.Join(checkout, "rules", "go.md"), []byte("rule only on my machine"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, checkout, "commit", "-q", "-am", "local only")
	unpushed := gitOutput(t, checkout, "rev-parse", "HEAD")
	env.run("update")
	warnings := sharedLockWarningsFor(t, env)
	if !strings.Contains(strings.Join(warnings, "\n"), "is not on its remote") {
		t.Fatalf("writing a committed lock from an unpushed commit should warn, got %v", warnings)
	}
	runGit(t, env.projectDir, "commit", "-q", "-am", "lock an unpushed commit")

	env.teammate("teammate", authorProject)
	_, err := env.runAllowError("sync", "--yes")
	if err == nil {
		t.Fatal("sync should fail when the locked commit is not on the remote")
	}
	message := err.Error()
	for _, want := range []string{"team", unpushed[:12], "push"} {
		if !strings.Contains(message, want) {
			t.Fatalf("the error should name the source, the commit, and the fix (%q missing):\n%s", want, message)
		}
	}
	if env.fileExists("AGENTS.md") {
		t.Fatal("a sync that cannot reach the locked commit must not mount anything")
	}
}

// A teammate may keep a source on a tag or on another branch for their
// other projects. The lock follows the default branch at a later commit.
// Sync must mount that commit without moving the checkout off its ref:
// every other project on the machine reads that checkout.
func TestE2ESyncLeavesACheckoutOnAnotherRefWhereItIs(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.seedProject()
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "rule v1",
	})
	runGit(t, work, "tag", "v1.0")
	runGit(t, work, "push", "-q", "origin", "v1.0")
	runGit(t, work, "branch", "stable")
	runGit(t, work, "push", "-q", "origin", "stable")
	tagged := gitOutput(t, work, "rev-parse", "HEAD")

	env.teammate("teammate", authorProject)
	teammateHome, teammateProject := env.csawHome, env.projectDir
	env.run("source", "add", "team", url)
	checkout := filepath.Join(teammateHome, "sources", "team")

	// The author locks a later commit on main.
	authorHome := filepath.Join(filepath.Dir(authorProject), ".csaw")
	os.Setenv("CSAW_HOME", authorHome)
	env.csawHome = authorHome
	env.chdir(authorProject)
	lockedCommit := env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "newer rule")
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude")
	env.commitLock()

	os.Setenv("CSAW_HOME", teammateHome)
	env.csawHome = teammateHome
	env.chdir(teammateProject)
	runGit(t, teammateProject, "pull", "-q")

	// On the tag.
	runGit(t, checkout, "checkout", "-q", "v1.0")
	env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("sync should mount the locked rule, got %q", got)
	}
	if got := gitOutput(t, checkout, "rev-parse", "HEAD"); got != tagged {
		t.Fatalf("sync moved a checkout that sits on tag v1.0 from %s to %s", tagged, got)
	}
	env.run("unmount")

	// On branch stable, which the source is set to follow.
	runGit(t, checkout, "checkout", "-q", "stable")
	manager := sources.Manager{Paths: runtime.BuildPaths(teammateHome), Git: git.ExecGit{}}
	cfg, err := manager.Load()
	if err != nil {
		t.Fatal(err)
	}
	for index := range cfg.Sources {
		if cfg.Sources[index].Name == "team" {
			cfg.Sources[index].Ref = "stable"
		}
	}
	if err := manager.Save(cfg); err != nil {
		t.Fatal(err)
	}
	env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("sync should mount the locked rule, got %q", got)
	}
	if got := gitOutput(t, checkout, "rev-parse", "stable"); got != tagged {
		t.Fatalf("sync moved branch stable from %s to %s, a commit that is only on main", tagged, got)
	}
	if got := gitOutput(t, checkout, "rev-list", "--count", "origin/stable..stable"); got != "0" {
		t.Fatalf("stable is %s commit(s) ahead of origin/stable after sync, want 0", got)
	}
	if !strings.Contains(env.readFile(".csaw/lock.yml"), "ref_resolved: "+lockedCommit) {
		t.Fatal("the lock must be untouched")
	}
	if entries, _ := os.ReadDir(filepath.Join(teammateHome, "state", "sync")); len(entries) != 0 {
		t.Fatalf("sync left %d temporary directories behind", len(entries))
	}
}

// The right commit is checked out, but the teammate has edits on top of it.
// Those edits are theirs, not the lock's: sync mounts the locked content
// and leaves the edits where they are.
func TestE2ESyncMountsTheLockedCommitWhenTheCheckoutHasEdits(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	_, url, lockedCommit := env.teamProject()

	env.teammate("teammate", authorProject)
	env.run("source", "add", "team", url)
	checkout := filepath.Join(env.csawHome, "sources", "team")
	if got := gitOutput(t, checkout, "rev-parse", "HEAD"); got != lockedCommit {
		t.Fatalf("fixture: checkout HEAD = %s, want the locked commit %s", got, lockedCommit)
	}
	edited := filepath.Join(checkout, "rules", "go.md")
	if err := os.WriteFile(edited, []byte("my half-finished edit"), 0o644); err != nil {
		t.Fatal(err)
	}

	out := env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("sync should mount the locked rule, got %q", got)
	}
	if !strings.Contains(out, "uncommitted changes") {
		t.Fatalf("sync should say the checkout has uncommitted changes:\n%s", out)
	}
	if content, _ := os.ReadFile(edited); string(content) != "my half-finished edit" {
		t.Fatalf("sync touched the teammate's edit: %q", content)
	}
	if worktrees := gitOutput(t, checkout, "worktree", "list", "--porcelain"); strings.Count(worktrees, "worktree ") != 1 {
		t.Fatalf("sync left a temporary worktree behind:\n%s", worktrees)
	}
	env.run("audit")
}

// A lock arrives with the project, possibly on a branch someone else
// wrote. Its source names decide where csaw clones to, and its commits and
// URLs are handed to git, so a lock edited to abuse that must be refused
// before anything is fetched, and flagged by the audit that reviews lock
// changes.
func TestE2ESyncRefusesALockEditedToMisdirectIt(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	_, _, lockedCommit := env.teamProject()

	env.teammate("teammate", authorProject)
	original := env.readFile(".csaw/lock.yml")
	lockPath := filepath.Join(env.projectDir, ".csaw", "lock.yml")
	outside := filepath.Join(filepath.Dir(env.csawHome), "outside-clone")
	marker := filepath.Join(env.projectDir, "pwned")

	cases := map[string]string{
		"a commit that is an option to git": strings.Replace(original, "ref_resolved: "+lockedCommit, `ref_resolved: "--upload-pack=touch `+filepath.ToSlash(marker)+`;"`, 1),
		"a source name that leaves the sources folder": strings.NewReplacer(
			"name: team", `name: "../../outside-clone"`,
			"source: team", `source: "../../outside-clone"`,
		).Replace(original),
		"a source no file comes from": strings.Replace(original, "entries:", "    - name: extra\n      kind: remote\n      url: "+strings.TrimSpace(urlFromLock(t, original))+"\n      ref_resolved: "+lockedCommit+"\nentries:", 1),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if text == original {
				t.Fatal("fixture: the lock was not changed")
			}
			if err := os.WriteFile(lockPath, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			_, err := env.runAllowError("sync", "--yes")
			if err == nil || !strings.Contains(err.Error(), "will not act on") {
				t.Fatalf("sync should refuse the lock, got %v", err)
			}
			if entries, _ := os.ReadDir(filepath.Join(env.csawHome, "sources")); len(entries) != 0 {
				t.Fatalf("sync cloned %d source(s) for a lock it refused", len(entries))
			}
			for _, path := range []string{outside, marker} {
				if _, statErr := os.Stat(path); statErr == nil {
					t.Fatalf("%s exists: the lock made csaw write outside its sources folder or run a command", path)
				}
			}
			if env.fileExists("AGENTS.md") {
				t.Fatal("nothing should be mounted from a refused lock")
			}
			stdout, auditErr := env.runAllowError("audit", "--lock", "--json")
			if auditErr == nil || !strings.Contains(stdout, `"id": "lock.invalid"`) {
				t.Fatalf("the lock-only audit should fail with lock.invalid: err %v\n%s", auditErr, stdout)
			}
		})
	}

	// The lock as written still syncs.
	if err := os.WriteFile(lockPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	env.run("sync", "--yes")
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("AGENTS.md = %q after syncing the original lock", got)
	}
}

// urlFromLock returns the first source URL written in a lock.
func urlFromLock(t *testing.T, text string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "url:"); ok {
			return rest
		}
	}
	t.Fatal("the lock records no URL")
	return ""
}

// A source registered as the author's own working copy is read as it is on
// disk. If git checked it out with converted line endings, the lock records
// bytes no other machine gets from that commit, and the author has to be
// told before teammates find out by failing to sync.
func TestE2ECommittedLockWarnsAboutConvertedLineEndings(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, _ := env.remoteSource("team", map[string]string{
		"csaw.yml":  "backend:\n  include:\n    - AGENTS.md\n",
		"AGENTS.md": "one\ntwo\n",
	})
	env.run("source", "add", "team", work)
	env.run("use", "team/backend", "--tools", "claude")
	env.commitLock()
	if warnings := sharedLockWarningsFor(t, env); len(warnings) != 0 {
		t.Fatalf("a working copy with the repository's own line endings should not warn, got %v", warnings)
	}

	// Check the file out again the way Git for Windows would by default.
	runGit(t, work, "config", "core.autocrlf", "true")
	if err := os.Remove(filepath.Join(work, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	runGit(t, work, "checkout", "-q", "--", "AGENTS.md")
	if content, _ := os.ReadFile(filepath.Join(work, "AGENTS.md")); string(content) != "one\r\ntwo\r\n" {
		t.Fatalf("fixture: AGENTS.md = %q, want CRLF line endings", content)
	}
	env.run("update")

	warnings := strings.Join(sharedLockWarningsFor(t, env), "\n")
	for _, want := range []string{"team", "Windows line endings", "AGENTS.md", "core.autocrlf"} {
		if !strings.Contains(warnings, want) {
			t.Fatalf("the warning should name the source, the problem, the file, and the setting (%q missing):\n%s", want, warnings)
		}
	}
}

// gitSignsInWith points git at a global config whose only credential helper
// answers with user and password, or that has no helper at all when user is
// empty. The machine's own configuration is left out, so no helper of the
// machine's is asked and none stores what the test uses; nothing prompts.
func gitSignsInWith(t *testing.T, user string, password string) {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "gitconfig")
	// An empty value clears the helpers named before it.
	runGit(t, dir, "config", "--file", config, "credential.helper", "")
	if user != "" {
		runGit(t, dir, "config", "--file", config, "--add", "credential.helper",
			"!f() { echo username="+user+"; echo password="+password+"; }; f")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("GIT_ASKPASS", "")
	t.Setenv("SSH_ASKPASS", "")
}

// serveGitOverHTTPWithSignIn is serveGitOverHTTP for a host that lets in
// only user and password, the way a host with private repositories does.
// requests counts everything it is asked, let in or not.
func serveGitOverHTTPWithSignIn(t *testing.T, root string, probe string, user string, password string) (string, *atomic.Int64) {
	t.Helper()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Skipf("git --exec-path: %v", err)
	}
	backend := filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend")
	if goruntime.GOOS == "windows" {
		backend += ".exe"
	}
	if _, err := os.Stat(backend); err != nil {
		t.Skipf("this git has no http-backend: %v", err)
	}
	served := &cgi.Handler{
		Path: backend,
		Env:  []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"},
	}
	requests := &atomic.Int64{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		gotUser, gotPassword, ok := r.BasicAuth()
		if !ok || subtle.ConstantTimeCompare([]byte(gotUser), []byte(user)) != 1 || subtle.ConstantTimeCompare([]byte(gotPassword), []byte(password)) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		served.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	signedIn := strings.Replace(server.URL, "http://", "http://"+user+":"+password+"@", 1)
	if out, err := exec.Command("git", "ls-remote", signedIn+"/"+probe).CombinedOutput(); err != nil {
		t.Skipf("this git cannot serve %s over HTTP: %v\n%s", probe, err, out)
	}
	return server.URL, requests
}

// The team flow against a host that wants a sign-in, as a host with private
// repositories does. csaw has no credentials of its own: git signs in, and
// the password reaches nothing csaw writes or prints.
func TestE2ETeamFlowWithASourceThatNeedsASignIn(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, _ := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "rule v1",
	})
	// Made up for this test, and good only for the server it starts.
	const user, password = "dev", "made-up-for-this-test"
	gitSignsInWith(t, user, password)
	base, requests := serveGitOverHTTPWithSignIn(t, filepath.Dir(work), "team.git", user, password)
	url := base + "/team.git"

	// A URL that carries the password is refused. It would have gone into
	// config.yml in plain text.
	_, err := env.runAllowError("source", "add", "team", strings.Replace(url, "http://", "http://"+user+":"+password+"@", 1))
	if err == nil || !strings.Contains(err.Error(), "holds a password") {
		t.Fatalf("source add with a password in the URL: %v", err)
	}
	if strings.Contains(err.Error(), password) {
		t.Fatalf("the refusal repeats the password: %v", err)
	}
	// registered is what this machine's config says about sources.
	registered := func() string {
		content, err := os.ReadFile(filepath.Join(env.csawHome, "config.yml"))
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("read config.yml: %v", err)
		}
		return string(content)
	}
	if config := registered(); strings.Contains(config, "team") || strings.Contains(config, password) {
		t.Fatalf("the refused source reached config.yml:\n%s", config)
	}

	// The team lead: git signs in through its credential helper.
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude,codex")
	policy := "require_lock: true\nallowed_sources:\n  - 127.0.0.1/*\n"
	if err := os.WriteFile(filepath.Join(env.projectDir, ".csaw", "policy.yml"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	env.commitLock()
	authorProject := env.projectDir
	if locked := env.readFile(".csaw/lock.yml"); !strings.Contains(locked, "url: "+url) {
		t.Fatalf("the lock should record the host URL %s:\n%s", url, locked)
	}
	for _, file := range []string{
		filepath.Join(env.projectDir, ".csaw", "lock.yml"),
		filepath.Join(env.projectDir, runtime.StashDirName, "mount-state.json"),
		filepath.Join(env.csawHome, "config.yml"),
	} {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		if strings.Contains(string(content), password) {
			t.Fatalf("the password is in %s:\n%s", file, content)
		}
	}
	if out := env.run("audit", "--strict", "--json"); len(warningIDs(t, out)) != 0 {
		t.Fatalf("a strict audit on the author's machine should have nothing to report:\n%s", out)
	}

	// A machine that cannot sign in, as a CI job with no credentials. The
	// committed lock is still checked against the policy, and the host is
	// not asked anything.
	gitSignsInWith(t, "", "")
	env.teammate("newcomer", authorProject)
	before := requests.Load()
	if out := env.run("audit", "--lock", "--strict", "--json"); len(warningIDs(t, out)) != 0 {
		t.Fatalf("the committed lock should pass a strict lock audit:\n%s", out)
	}
	if asked := requests.Load() - before; asked != 0 {
		t.Fatalf("the lock-only audit made %d requests to the host", asked)
	}

	// Sync cannot clone. It says what git said and what to check, and
	// leaves no source half registered and nothing mounted.
	_, err = env.runAllowError("sync", "--yes")
	if err == nil {
		t.Fatal("sync succeeded without a way to sign in")
	}
	for _, want := range []string{"could not clone source team", "git was not let in", "git ls-remote " + url} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the sync error should contain %q:\n%v", want, err)
		}
	}
	if config := registered(); strings.Contains(config, "team") {
		t.Fatalf("a source was left registered after the failed clone:\n%s", config)
	}
	if env.fileExists(".claude/rules/go.md") {
		t.Fatal("something was mounted by a sync that failed")
	}

	// Once git can sign in, the same command works.
	gitSignsInWith(t, user, password)
	if out := env.run("sync", "--yes"); !strings.Contains(out, "registered and cloned source team") || !strings.Contains(out, "synced to .csaw/lock.yml") {
		t.Fatalf("sync output = %q", out)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf(".claude/rules/go.md = %q, want the locked content", got)
	}
	if out := env.run("audit", "--strict", "--json"); len(warningIDs(t, out)) != 0 {
		t.Fatalf("a strict audit after sync should have nothing to report:\n%s", out)
	}

	// The saved password stops working. Pull says so the same way.
	gitSignsInWith(t, user, "no-longer-good")
	_, err = env.runAllowError("pull", "team")
	if err == nil || !strings.Contains(err.Error(), "git was not let in") {
		t.Fatalf("pull with a password the host refuses: %v", err)
	}
	if strings.Contains(err.Error(), "no-longer-good") {
		t.Fatalf("the error repeats the password: %v", err)
	}
}

// A source whose clone fails stays registered: the URL may be right and the
// host out of reach. The error says so and names the two ways on.
func TestE2ESourceAddThatCannotCloneSaysWhatIsLeft(t *testing.T) {
	env := newE2EEnv(t)
	missing := "file://" + filepath.ToSlash(filepath.Join(t.TempDir(), "nothing-here.git"))

	_, err := env.runAllowError("source", "add", "team", missing)
	if err == nil {
		t.Fatal("source add succeeded for a repository that is not there")
	}
	for _, want := range []string{"registered but not cloned", "csaw pull team", "csaw source remove team"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error should contain %q:\n%v", want, err)
		}
	}
	env.run("source", "remove", "team")
	if content, _ := os.ReadFile(filepath.Join(env.csawHome, "config.yml")); strings.Contains(string(content), "name: team") {
		t.Fatalf("source remove left the registration:\n%s", content)
	}
}

// The lock records the address its author typed. A teammate or a CI job
// whose git reaches that address another way, through git's own
// url.<base>.insteadOf, syncs the same lock and leaves it as it is: an SSH
// address in the lock does not shut out someone who signs in over HTTP.
func TestE2EALockedSSHAddressSyncsThroughGitsOwnRewrite(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	work, _ := env.remoteSource("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "team instructions",
		"rules/go.md": "rule v1",
	})
	// Made up for this test, and good only for the server it starts.
	const user, password = "dev", "made-up-for-this-test"
	gitSignsInWith(t, user, password)
	base, _ := serveGitOverHTTPWithSignIn(t, filepath.Dir(work), "team.git", user, password)

	// Nothing answers at this address. Git is told to reach it over HTTP,
	// and has no ssh to fall back on: if csaw or git went there some other
	// way, the test would fail and not wait on the network.
	const address = "git@git.example.com:acme/team.git"
	runGit(t, env.projectDir, "config", "--file", os.Getenv("GIT_CONFIG_GLOBAL"),
		"url."+base+"/.insteadOf", "git@git.example.com:acme/")
	t.Setenv("GIT_SSH_COMMAND", "csaw-test-has-no-ssh")

	// The team lead registers the SSH address.
	env.run("source", "add", "team", address)
	env.run("use", "team/backend", "--tools", "claude,codex")
	policy := "require_lock: true\nallowed_sources:\n  - git.example.com/acme/*\n"
	if err := os.WriteFile(filepath.Join(env.projectDir, ".csaw", "policy.yml"), []byte(policy), 0o644); err != nil {
		t.Fatal(err)
	}
	env.commitLock()
	authorProject := env.projectDir
	locked := env.readFile(".csaw/lock.yml")
	if !strings.Contains(locked, "url: "+address) {
		t.Fatalf("the lock should record the address the lead typed, %s:\n%s", address, locked)
	}
	if strings.Contains(locked, "127.0.0.1") {
		t.Fatalf("the lock records where git was sent, not the address the lead typed:\n%s", locked)
	}
	if out := env.run("audit", "--strict", "--json"); len(warningIDs(t, out)) != 0 {
		t.Fatalf("a strict audit on the author's machine should have nothing to report:\n%s", out)
	}

	// A teammate with the same rewrite and no ssh.
	env.teammate("newcomer", authorProject)
	if out := env.run("sync", "--yes"); !strings.Contains(out, "registered and cloned source team") || !strings.Contains(out, "synced to .csaw/lock.yml") {
		t.Fatalf("sync output = %q", out)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf(".claude/rules/go.md = %q, want the locked content", got)
	}
	if after := env.readFile(".csaw/lock.yml"); after != locked {
		t.Fatalf("sync changed the lock:\n%s\nwas:\n%s", after, locked)
	}
	if out := env.run("audit", "--strict", "--json"); len(warningIDs(t, out)) != 0 {
		t.Fatalf("a strict audit after sync should have nothing to report:\n%s", out)
	}

	// Without the rewrite the address cannot be reached, and sync says so
	// and mounts nothing.
	gitSignsInWith(t, user, password)
	env.teammate("no-rewrite", authorProject)
	if _, err := env.runAllowError("sync", "--yes"); err == nil || !strings.Contains(err.Error(), "could not clone source team") {
		t.Fatalf("sync with no way to reach the address: %v", err)
	}
	if env.fileExists(".claude/rules/go.md") {
		t.Fatal("something was mounted by a sync that failed")
	}
}

// In a worktree with no lock of its own, a dry run of sync plans what the
// sync does (mount what the main checkout has), and the sync says what it
// mounted to a program that asked.
func TestE2ESyncInAGitWorktreeSaysWhatItWouldDoAndWhatItDid(t *testing.T) {
	env := newE2EEnv(t)
	mainDir := env.projectDir
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "reg", reg)
	env.run("use", "reg/default", "--tools", "claude")

	linked := filepath.Join(filepath.Dir(mainDir), "linked")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "feature")
	env.chdir(linked)

	doc, err := env.jsonRun("sync", "--dry-run")
	if err != nil || at(doc, "dry_run") != true {
		t.Fatalf("sync --dry-run in a worktree: %v (%v)", doc, err)
	}
	if actions := planActions(doc); actions["AGENTS.md"] != "add" || actions[".claude/rules/go.md"] != "add" {
		t.Fatalf("the plan = %v, want the main checkout's files added", actions)
	}
	if env.fileExists("AGENTS.md") || env.fileExists(".csaw/lock.yml") || env.fileExists(".csaw-stash") {
		t.Fatal("a dry run wrote to the worktree")
	}

	doc, err = env.jsonRun("sync")
	if err != nil {
		t.Fatalf("sync in a worktree: %v", err)
	}
	if files := strs(at(doc, "result", "files")); !contains(files, "AGENTS.md") || !contains(files, ".claude/rules/go.md") {
		t.Fatalf("result = %v, want the mounted files listed", at(doc, "result"))
	}
}
