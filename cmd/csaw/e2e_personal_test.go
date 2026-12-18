package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
)

// These tests cover a person's own layer over a team's context: a source
// marked personal, mounted beside or over what the lock describes, with
// the lock left exactly as the team committed it.

// personalSource registers a personal source with a rule of its own and a
// rule at the path of the team's, and returns its folder.
func (e *e2eEnv) personalSource() string {
	e.t.Helper()
	me := e.createRegistry("me", map[string]string{
		"csaw.yml":      "extras:\n  include:\n    - rules/**\nwork:\n  extends: team/backend\n  include:\n    - rules/**\n",
		"rules/go.md":   "my go rule",
		"rules/mine.md": "a rule of my own",
	})
	e.run("source", "add", "me", me, "--personal")
	return me
}

// lockUntouched fails unless the lock is, byte for byte, what it was and
// git sees no change in the project.
func (e *e2eEnv) lockUntouched(before string, after string) {
	e.t.Helper()
	if got := e.readFile(".csaw/lock.yml"); got != before {
		e.t.Fatalf("%s changed the committed lock:\n--- before\n%s\n--- after\n%s", after, before, got)
	}
	if status := gitOutput(e.t, e.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		e.t.Fatalf("%s left git with something to say:\n%s", after, status)
	}
}

// plannedActions reads a dry run's plan as the action for each path.
func plannedActions(doc map[string]any) map[string]string {
	actions := map[string]string{}
	steps, _ := at(doc, "result", "plan").([]any)
	for _, step := range steps {
		path, _ := at(step, "path").(string)
		action, _ := at(step, "action").(string)
		actions[path] = action
	}
	return actions
}

func TestE2EAPersonalSourceIsSaidToBeOne(t *testing.T) {
	env := newE2EEnv(t)
	out := printed(t, func() { env.personalSource() })
	if !strings.Contains(out, "personal") {
		t.Fatalf("adding a personal source should say what that means, got:\n%s", out)
	}
	if list := env.run("source", "list"); !strings.Contains(list, "personal") {
		t.Fatalf("source list should mark the personal source:\n%s", list)
	}
	doc, err := env.jsonRun("source", "list")
	if err != nil {
		t.Fatalf("source list --json: %v", err)
	}
	listed, _ := at(doc, "sources").([]any)
	if len(listed) != 1 || at(listed[0], "personal") != true {
		t.Fatalf("source list --json = %v, want the source marked personal", doc)
	}
}

// The case the layer exists for: a team's lock is committed, and one
// person adds context of their own, some of it in place of the team's.
func TestE2EAPersonalLayerLeavesACommittedLockAlone(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	lockBefore := env.readFile(".csaw/lock.yml")
	env.personalSource()

	out := env.said("use", "me/extras", "--keep")

	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("the project holds %q, want the personal rule", got)
	}
	if got := env.readFile(".claude/rules/mine.md"); got != "a rule of my own" {
		t.Fatalf("the personal rule of its own holds %q", got)
	}
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("the team's instructions hold %q", got)
	}
	env.lockUntouched(lockBefore, "csaw use me/extras --keep")
	if strings.Contains(out, "teammates cannot fetch") {
		t.Fatalf("the personal source was taken for one the lock uses:\n%s", out)
	}
	if !strings.Contains(out, "is your personal source") || !strings.Contains(out, ".claude/rules/go.md") {
		t.Fatalf("the mount should say which file went over the team's, got:\n%s", out)
	}

	// Status says which files are whose.
	report := env.statusReport()
	if report.Summary.Personal != 2 || report.Summary.Covering != 1 {
		t.Fatalf("summary = %+v, want 2 personal files, 1 of them over a locked one", report.Summary)
	}
	for _, file := range report.Files {
		switch file.Path {
		case ".claude/rules/go.md":
			if !file.Personal || file.Covers != "team" || file.Source != "me" {
				t.Fatalf("status of the override = %+v", file)
			}
		case ".claude/rules/mine.md":
			if !file.Personal || file.Covers != "" {
				t.Fatalf("status of the added rule = %+v", file)
			}
		default:
			if file.Personal || file.Covers != "" {
				t.Fatalf("a team file is marked personal: %+v", file)
			}
		}
	}
	if report.Lock.State != inspect.LockMatch {
		t.Fatalf("lock = %+v, want it to match: nothing the lock describes changed", report.Lock)
	}
	if text := env.run("status"); !strings.Contains(text, "personal:") {
		t.Fatalf("status should have a line about the personal files:\n%s", text)
	}
	env.run("check")

	// The audit on this machine tells the two layers apart; the audit of
	// the lock, which is what CI runs, has nothing personal to see.
	audit := env.run("audit", "--json")
	for _, want := range []string{`"id": "lock.match"`, `"id": "personal.mounted"`, `"id": "personal.covers"`} {
		if !strings.Contains(audit, want) {
			t.Fatalf("audit should report %s:\n%s", want, audit)
		}
	}
	if lockAudit := env.run("audit", "--lock", "--json"); strings.Contains(lockAudit, `"id": "personal.`) || strings.Contains(lockAudit, `"source": "me"`) {
		t.Fatalf("the audit of the lock mentions the personal layer:\n%s", lockAudit)
	}

	// csaw which answers for the file an agent here reads.
	if which := env.run("which", ".claude/rules/go.md"); !strings.Contains(which, "me") {
		t.Fatalf("csaw which should name the personal source:\n%s", which)
	}

	// Taking the layer off gives the path back to the team's file.
	gone := env.said("unmount", "me/**")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("after unmounting the personal files the project holds %q, want the team's rule", got)
	}
	if env.fileExists(".claude/rules/mine.md") {
		t.Fatal("the personal rule is still mounted")
	}
	if !strings.Contains(gone, "back") {
		t.Fatalf("unmount should say the team's file came back, got:\n%s", gone)
	}
	env.lockUntouched(lockBefore, "csaw unmount me/**")
	if report := env.statusReport(); report.Summary.Personal != 0 || report.Lock.State != inspect.LockMatch {
		t.Fatalf("after the unmount: summary %+v, lock %+v", report.Summary, report.Lock)
	}
}

// What a command would do is said before it does it, and saying it
// changes nothing.
func TestE2EPersonalLayerDryRuns(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	env.personalSource()

	// Before the fix the plan asked about the team's rule, which the mount
	// itself replaces without a question: it is csaw's own copy.
	plan := env.dryRun("use", "me/extras", "--keep")
	planned := plannedActions(plan)
	if len(planned) != 2 || planned[".claude/rules/go.md"] != "replace" || planned[".claude/rules/mine.md"] != "add" {
		t.Fatalf("use --dry-run plans %v, want the rule over the team's replaced and the other added", planned)
	}
	env.run("use", "me/extras", "--keep")

	plan = env.dryRun("unmount", "me/**")
	saidBack := false
	for _, step := range at(plan, "result", "plan").([]any) {
		if at(step, "path") == ".claude/rules/go.md" && strings.Contains(at(step, "detail").(string), "comes back") {
			saidBack = true
		}
	}
	if !saidBack {
		t.Fatalf("unmount --dry-run should say the team's file comes back: %v", plan)
	}

	plan = env.dryRun("sync")
	for _, step := range at(plan, "result", "plan").([]any) {
		path, action := at(step, "path"), at(step, "action")
		if (path == ".claude/rules/go.md" || path == ".claude/rules/mine.md") && action != "keep" {
			t.Fatalf("sync --dry-run would %v the personal file %v", action, path)
		}
	}
}

// csaw sync makes the project what the lock says. The personal files are
// not the lock's to say anything about, so they stay: when nothing has
// changed, when the lock has moved, and at the start of a session.
func TestE2ESyncKeepsThePersonalLayer(t *testing.T) {
	env := newE2EEnv(t)
	authorHome, authorProject := env.csawHome, env.projectDir
	work, _, _ := env.teamProject()

	env.teammate("teammate", authorProject)
	teammateHome, teammateProject := env.csawHome, env.projectDir
	env.run("sync", "--yes")
	env.personalSource()
	env.run("use", "me/extras", "--keep")
	writeFile(t, filepath.Join(teammateProject, ".claude", "rules", "mine.md"), "a rule of my own, edited here")
	lockBefore := env.readFile(".csaw/lock.yml")

	out := env.said("sync")
	if !strings.Contains(out, "already in sync") {
		t.Fatalf("a sync with only personal files beside the lock's should have nothing to do, got:\n%s", out)
	}
	env.lockUntouched(lockBefore, "csaw sync")

	// The team moves on: a changed rule, a new one, and a new lock.
	env.onMachine(authorHome, authorProject)
	env.pushSource(work, map[string]string{"rules/go.md": "rule v2", "rules/new.md": "added later"}, "newer rules")
	env.run("pull", "team")
	env.run("use", "team/backend", "--tools", "claude,codex")
	env.commitLock()

	env.onMachine(teammateHome, teammateProject)
	runGit(t, teammateProject, "pull", "-q")
	lockBefore = env.readFile(".csaw/lock.yml")

	out = env.said("sync")

	if got := env.readFile(".claude/rules/new.md"); got != "added later" {
		t.Fatalf("the team's new rule holds %q", got)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("the project holds %q where the personal rule was", got)
	}
	if got := env.readFile(".claude/rules/mine.md"); got != "a rule of my own, edited here" {
		t.Fatalf("the personal rule, edited in the project, holds %q", got)
	}
	if !strings.Contains(out, "2 personal files from me left as they were") {
		t.Fatalf("sync should say it left the personal files, got:\n%s", out)
	}
	if strings.Count(out, "is your personal source") != 1 {
		t.Fatalf("sync should say once which file stayed over the team's, got:\n%s", out)
	}
	env.lockUntouched(lockBefore, "csaw sync after the lock moved")
	if report := env.statusReport(); report.Lock.State != inspect.LockMatch || report.Summary.Personal != 2 || report.Summary.Covering != 1 {
		t.Fatalf("after the sync: lock %+v, summary %+v", report.Lock, report.Summary)
	}
	// The audit fails on the personal rule edited in the project, as it
	// does on any mounted file edited in place. The lock still matches.
	audit, err := env.runAllowError("audit", "--json")
	if err == nil || !strings.Contains(audit, `"id": "lock.match"`) || !strings.Contains(audit, `"detail": "modified-locally"`) {
		t.Fatalf("audit should report lock.match and the edited personal file (err %v):\n%s", err, audit)
	}

	// The session-start hook is a sync nobody is watching.
	env.run("hook", "session-start")
	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("the session-start hook left %q where the personal rule was", got)
	}

	// Under the personal rule the record moved with the lock: unmounting
	// it brings back the rule the lock describes now.
	env.run("unmount", "me/**")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("after unmounting the personal files the project holds %q, want the team's newer rule", got)
	}
	env.lockUntouched(lockBefore, "csaw unmount me/**")
}

// csaw update rewrites the lock from where the sources stand. A file the
// lock describes moves with its source even while a personal file is
// mounted over it, so the lock that results is one a teammate can sync.
func TestE2EUpdateKeepsALockWithAPersonalLayerReproducible(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	work, _, _ := env.teamProject()
	env.personalSource()
	env.run("use", "me/extras", "--keep")

	head := env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "change the rule")
	env.run("pull", "team")
	out := env.said("update")

	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("the project holds %q, want the personal rule left in place", got)
	}
	lockText := env.readFile(".csaw/lock.yml")
	if !strings.Contains(lockText, "ref_resolved: "+head) {
		t.Fatalf("update should move the lock to %s:\n%s", head, lockText)
	}
	if strings.Contains(lockText, "source: me") || strings.Contains(lockText, "name: me") || strings.Contains(lockText, "mine.md") {
		t.Fatalf("the lock names the personal source:\n%s", lockText)
	}
	if !strings.Contains(out, "a personal file of yours is mounted over") {
		t.Fatalf("update should say it moved the lock on for the file under the personal one, got:\n%s", out)
	}
	if audit := env.run("audit", "--json"); !strings.Contains(audit, `"id": "lock.match"`) {
		t.Fatalf("audit should report lock.match after the update:\n%s", audit)
	}
	env.commitLock()

	// A teammate, with no personal source, gets the team's newer rule.
	env.teammate("teammate", authorProject)
	env.run("sync", "--yes")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v2" {
		t.Fatalf("the teammate's project holds %q, want the team's newer rule", got)
	}
	if env.fileExists(".claude/rules/mine.md") {
		t.Fatal("the teammate has a file from someone else's personal source")
	}
	if audit := env.run("audit", "--json"); !strings.Contains(audit, `"id": "lock.match"`) {
		t.Fatalf("the teammate's audit should report lock.match:\n%s", audit)
	}
}

// What the layers above allow: a file the team protects is not replaced,
// and the mount says so.
func TestE2EAProtectedFileIsNotOverridden(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	team := env.createRegistry("team", map[string]string{
		"csaw.yml":    "csaw:\n  protected:\n    - rules/go.md\nbackend:\n  include:\n    - rules/**\n",
		"rules/go.md": "the team's rule, protected",
		"rules/py.md": "the team's other rule",
	})
	env.run("source", "add", "team", team)
	env.run("use", "team/backend", "--tools", "claude")
	lockBefore := env.readFile(".csaw/lock.yml")
	me := env.personalSource()
	writeFile(t, filepath.Join(me, "rules", "py.md"), "my other rule")

	planned := plannedActions(env.dryRun("use", "me/extras", "--keep"))
	if planned[".claude/rules/go.md"] != "skip" || planned[".claude/rules/py.md"] != "replace" || planned[".claude/rules/mine.md"] != "add" {
		t.Fatalf("use --dry-run plans %v, want the protected rule skipped", planned)
	}
	out := env.said("use", "me/extras", "--keep")

	if got := env.readFile(".claude/rules/go.md"); got != "the team's rule, protected" {
		t.Fatalf("the project holds %q, want the protected rule", got)
	}
	if got := env.readFile(".claude/rules/py.md"); got != "my other rule" {
		t.Fatalf("the rule the team does not protect holds %q, want the personal one", got)
	}
	if !strings.Contains(out, "team protects") {
		t.Fatalf("the mount should say the team protects the path, got:\n%s", out)
	}
	if got := env.readFile(".csaw/lock.yml"); got != lockBefore {
		t.Fatalf("the lock changed:\n--- before\n%s\n--- after\n%s", lockBefore, got)
	}

	// Mounted together, through a personal profile that extends the
	// team's, the answer is the same.
	env.run("unmount")
	env.run("use", "me/work", "--tools", "claude")
	if got := env.readFile(".claude/rules/go.md"); got != "the team's rule, protected" {
		t.Fatalf("mounted together the project holds %q, want the protected rule", got)
	}
	if got := env.readFile(".claude/rules/py.md"); got != "my other rule" {
		t.Fatalf("mounted together the unprotected rule holds %q, want the personal one", got)
	}
	// The lock was not committed, so the unmount took it and this one is
	// written anew. It describes the same files; it names no profile,
	// since the only one mounted is a personal one.
	_, filesBefore, _ := strings.Cut(lockBefore, "sources:")
	_, filesAfter, _ := strings.Cut(env.readFile(".csaw/lock.yml"), "sources:")
	if filesAfter != filesBefore {
		t.Fatalf("the lock from the two mounted together describes other files:\n--- before\n%s\n--- after\n%s", filesBefore, filesAfter)
	}
	if strings.Contains(env.readFile(".csaw/lock.yml"), "me/work") {
		t.Fatalf("the lock names a personal profile:\n%s", env.readFile(".csaw/lock.yml"))
	}
}

// A policy bounds the personal layer like any other: a project that lists
// the sources it allows does not allow one it does not list.
func TestE2EAPolicyCanForbidPersonalSources(t *testing.T) {
	env := newE2EEnv(t)
	_, url, _ := env.teamProject()
	env.personalSource()
	env.run("use", "me/extras", "--keep")

	policy := filepath.Join(env.projectDir, ".csaw", "policy.yml")
	writeFile(t, policy, "require_lock: true\nallowed_sources:\n  - "+url+"\n")

	out, err := env.runAllowError("audit", "--json")
	if err == nil || !strings.Contains(out, `"id": "source.allowed.unlisted"`) || !strings.Contains(out, "local:me") {
		t.Fatalf("audit should fail on the personal source, got err %v:\n%s", err, out)
	}
	// The lock itself is as allowed as it ever was.
	if lockAudit := env.run("audit", "--lock", "--json"); strings.Contains(lockAudit, "source.allowed.unlisted") {
		t.Fatalf("the audit of the lock fails on the personal source:\n%s", lockAudit)
	}

	writeFile(t, policy, "require_lock: true\nallowed_sources:\n  - "+url+"\n  - local:me\n")
	if out := env.run("audit", "--json"); !strings.Contains(out, `"id": "source.allowed.clear"`) {
		t.Fatalf("audit should pass once the policy allows the personal source:\n%s", out)
	}
}

// With nothing but personal files there is nothing for a lock to hold.
func TestE2EPersonalFilesAloneWriteNoLock(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	env.personalSource()

	env.run("use", "me/extras", "--tools", "claude")

	if got := env.readFile(".claude/rules/mine.md"); got != "a rule of my own" {
		t.Fatalf("the personal rule holds %q", got)
	}
	if env.fileExists(".csaw/lock.yml") {
		t.Fatalf("a lock was written for personal files alone:\n%s", env.readFile(".csaw/lock.yml"))
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status should be clean, got:\n%s", status)
	}
	if report := env.statusReport(); report.Summary.Personal != 2 || report.Lock.Present {
		t.Fatalf("summary %+v, lock %+v", report.Summary, report.Lock)
	}
	env.run("unmount")
	if env.fileExists(".claude/rules/mine.md") {
		t.Fatal("unmount left the personal rule")
	}
}

// csaw use without --keep replaces the mount, whatever was in it. The
// personal layer is mounted again with --keep, or once with both profiles.
func TestE2EUseWithoutKeepReplacesThePersonalLayerToo(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	lockBefore := env.readFile(".csaw/lock.yml")
	env.personalSource()
	env.run("use", "me/extras", "--keep")

	env.run("use", "team/backend", "--tools", "claude,codex")

	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("the project holds %q, want the team's rule", got)
	}
	if env.fileExists(".claude/rules/mine.md") {
		t.Fatal("the personal rule outlived a mount that replaces everything")
	}
	env.lockUntouched(lockBefore, "csaw use team/backend")

	// One profile of the person's own that extends the team's mounts both
	// layers in one go, and the lock still names the team's profile.
	env.run("use", "me/work", "--tools", "claude,codex")
	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("mounted together the project holds %q, want the personal rule", got)
	}
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("mounted together the team's instructions hold %q", got)
	}
	env.lockUntouched(lockBefore, "csaw use me/work")
}

// csaw mount --restore mounts what was there before the last unmount,
// both layers.
func TestE2ERestoreBringsBothLayersBack(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	lockBefore := env.readFile(".csaw/lock.yml")
	env.personalSource()
	env.run("use", "me/extras", "--keep")

	env.run("unmount")
	if env.fileExists(".claude/rules/go.md") || env.fileExists("AGENTS.md") {
		t.Fatal("unmount left files behind")
	}
	if _, err := os.Stat(filepath.Join(env.projectDir, ".csaw", "lock.yml")); err != nil {
		t.Fatalf("unmount removed the committed lock: %v", err)
	}
	env.run("mount", "--restore")

	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("after the restore the project holds %q, want the personal rule", got)
	}
	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("after the restore the team's instructions hold %q", got)
	}
	env.lockUntouched(lockBefore, "csaw mount --restore")
	if report := env.statusReport(); report.Summary.Personal != 2 || report.Summary.Covering != 1 || report.Lock.State != inspect.LockMatch {
		t.Fatalf("after the restore: summary %+v, lock %+v", report.Summary, report.Lock)
	}
}

// A linked worktree with no lock of its own takes the main checkout's
// mount. The person's own layer is theirs in every checkout, so it comes
// too, and the worktree's lock describes the other sources' files.
func TestE2EALinkedWorktreeCopiesBothLayers(t *testing.T) {
	env := newE2EEnv(t)
	mainDir := env.projectDir
	env.seedProject()
	team := env.createRegistry("team", map[string]string{
		"csaw.yml":    "backend:\n  include:\n    - rules/**\n",
		"rules/go.md": "the team's rule",
	})
	env.run("source", "add", "team", team)
	env.run("use", "team/backend", "--tools", "claude")
	env.personalSource()
	env.run("use", "me/extras", "--keep")

	linked := filepath.Join(filepath.Dir(mainDir), "linked")
	runGit(t, mainDir, "worktree", "add", "-q", linked, "-b", "feature")
	env.chdir(linked)
	env.run("sync")

	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("the worktree holds %q, want the personal rule", got)
	}
	if got := env.readFile(".claude/rules/mine.md"); got != "a rule of my own" {
		t.Fatalf("the worktree's personal rule holds %q", got)
	}
	lockText := env.readFile(".csaw/lock.yml")
	if strings.Contains(lockText, "source: me") || strings.Contains(lockText, "mine.md") || !strings.Contains(lockText, "source: team") {
		t.Fatalf("the worktree's lock should describe the team's file alone:\n%s", lockText)
	}
	if lockText != readFileAt(t, filepath.Join(mainDir, ".csaw", "lock.yml")) && !sameLockedFiles(lockText, readFileAt(t, filepath.Join(mainDir, ".csaw", "lock.yml"))) {
		t.Fatalf("the worktree's lock describes other files than the main checkout's:\n%s", lockText)
	}
	if report := env.statusReport(); report.Summary.Personal != 2 || report.Summary.Covering != 1 || report.Lock.State != inspect.LockMatch {
		t.Fatalf("in the worktree: summary %+v, lock %+v", report.Summary, report.Lock)
	}

	env.run("unmount", "me/**")
	if got := env.readFile(".claude/rules/go.md"); got != "the team's rule" {
		t.Fatalf("after unmounting the personal files the worktree holds %q, want the team's rule", got)
	}
}

func readFileAt(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", path, err)
	}
	return string(content)
}

// sameLockedFiles compares two locks from their sources on: the files
// they describe and where those come from, not when each was written.
func sameLockedFiles(a string, b string) bool {
	_, filesA, okA := strings.Cut(a, "sources:")
	_, filesB, okB := strings.Cut(b, "sources:")
	return okA && okB && filesA == filesB
}

// --frozen refuses a mount that would differ from the lock. A personal
// layer never does: added to a mount, or mounted with the team's files
// through one profile, it leaves what the lock describes as it is.
func TestE2EAFrozenMountAllowsThePersonalLayer(t *testing.T) {
	env := newE2EEnv(t)
	work, _, _ := env.teamProject()
	lockBefore := env.readFile(".csaw/lock.yml")
	env.personalSource()

	env.run("use", "me/extras", "--keep", "--frozen")
	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("the project holds %q, want the personal rule", got)
	}
	env.lockUntouched(lockBefore, "csaw use me/extras --keep --frozen")

	env.run("use", "me/work", "--tools", "claude,codex", "--frozen")
	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("mounted together the project holds %q, want the personal rule", got)
	}
	env.lockUntouched(lockBefore, "csaw use me/work --frozen")

	// The team's side is still held to the lock.
	env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "change the rule")
	env.run("pull", "team")
	_, err := env.runAllowError("use", "me/work", "--tools", "claude,codex", "--frozen")
	if err == nil || !strings.Contains(err.Error(), ".claude/rules/go.md") {
		t.Fatalf("a frozen mount should refuse the team's changed rule under the personal one, got %v", err)
	}
	env.lockUntouched(lockBefore, "a refused frozen mount")
}

// csaw verify asks one thing: does the project hold what the lock says. A
// personal file over a locked one means it does not, on this machine. It
// says whose file is there and how to get the locked one back, which is
// not csaw sync.
func TestE2EVerifyNamesAPersonalFileOverALockedOne(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	env.personalSource()
	env.run("verify")

	env.run("use", "me/extras", "--keep")
	out, err := env.runAllowError("verify")
	if err == nil || !strings.Contains(err.Error(), ".claude/rules/go.md") || !strings.Contains(err.Error(), "csaw unmount 'me/**'") {
		t.Fatalf("verify should fail on the overridden rule and say how to get the locked one back, got %v", err)
	}
	if !strings.Contains(out, "a personal file from me is mounted over the locked one") {
		t.Fatalf("verify should say whose file is there:\n%s", out)
	}
	doc, _ := env.jsonRun("verify")
	problems, _ := at(doc, "problems").([]any)
	if len(problems) != 1 || at(problems[0], "personal") != "me" || at(problems[0], "problem") != "changed" {
		t.Fatalf("verify --json = %v, want the one problem, with the personal source named", doc)
	}

	env.run("unmount", "me/**")
	env.run("verify")
}

// The lock describes the team's rule as it was mounted. When csaw's
// checkout of the team's source has moved on since, unmounting the
// personal rule over it does not take the newer one, which would change
// what the project holds on a command that only takes things out. It says
// so, and csaw sync mounts the locked rule.
func TestE2EUnmountDoesNotTakeANewerFileThanTheLockDescribes(t *testing.T) {
	env := newE2EEnv(t)
	work, _, _ := env.teamProject()
	lockBefore := env.readFile(".csaw/lock.yml")
	env.personalSource()
	// The short name of a profile only the personal source has.
	env.run("use", "extras", "--keep")
	env.lockUntouched(lockBefore, "csaw use extras --keep")
	if out := env.run("inspect"); !strings.Contains(out, "personal") {
		t.Fatalf("inspect should mark the personal source:\n%s", out)
	}

	env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "change the rule")
	env.run("pull", "team")

	out := env.said("unmount", "me/**")
	if env.fileExists(".claude/rules/go.md") {
		t.Fatalf("unmount put %q at the path; the lock describes rule v1 and the source no longer holds it", env.readFile(".claude/rules/go.md"))
	}
	if !strings.Contains(out, "could not be put back as recorded") || !strings.Contains(out, "csaw sync") {
		t.Fatalf("unmount should say the team's rule was left out and what mounts it, got:\n%s", out)
	}
	env.lockUntouched(lockBefore, "csaw unmount me/**")

	env.run("sync")
	if got := env.readFile(".claude/rules/go.md"); got != "rule v1" {
		t.Fatalf("after the sync the project holds %q, want the locked rule", got)
	}
	env.lockUntouched(lockBefore, "csaw sync")
}

// A bundle holds what the lock describes, so a sync from one is a sync:
// it puts the locked files back and leaves the personal ones.
func TestE2ESyncFromABundleKeepsThePersonalLayer(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	lockBefore := env.readFile(".csaw/lock.yml")
	bundle := filepath.Join(filepath.Dir(env.projectDir), "context.csawbundle")
	env.run("bundle", "-o", bundle)
	env.personalSource()
	env.run("use", "me/extras", "--keep")
	if err := os.Remove(filepath.Join(env.projectDir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}

	out := env.said("sync", "--from", bundle)

	if got := env.readFile("AGENTS.md"); got != "team instructions" {
		t.Fatalf("the team's instructions hold %q after the sync", got)
	}
	if got := env.readFile(".claude/rules/go.md"); got != "my go rule" {
		t.Fatalf("the project holds %q where the personal rule was", got)
	}
	if got := env.readFile(".claude/rules/mine.md"); got != "a rule of my own" {
		t.Fatalf("the personal rule holds %q", got)
	}
	if !strings.Contains(out, "2 personal files from me left as they were") {
		t.Fatalf("the sync should say it left the personal files, got:\n%s", out)
	}
	env.lockUntouched(lockBefore, "csaw sync --from a bundle")
	if report := env.statusReport(); report.Summary.Personal != 2 || report.Summary.Covering != 1 || report.Lock.State != inspect.LockMatch {
		t.Fatalf("after the sync: summary %+v, lock %+v", report.Summary, report.Lock)
	}
}
