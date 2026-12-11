package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
)

// No test reads the organization policy of the machine it runs on.
func init() {
	audit.SystemPolicyPath = ""
	os.Unsetenv(audit.OrgPolicyEnv)
}

// errorCode is the stable code of a failed run.
func errorCode(err error) string {
	if err == nil {
		return ""
	}
	return classify(err).Code
}

func (e *e2eEnv) digest() string {
	e.t.Helper()
	return strings.TrimSpace(e.run("lock", "digest"))
}

var digestShape = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func TestE2ETheLockDigestChangesOnlyWhenTheMountDoes(t *testing.T) {
	env := newE2EEnv(t)
	work, _, _ := env.teamProject()

	first := env.digest()
	if !digestShape.MatchString(first) {
		t.Fatalf("csaw lock digest printed %q, want sha256: and 64 hex digits alone on a line", first)
	}
	if got := env.statusReport().Lock.Digest; got != first {
		t.Fatalf("status --json gives digest %s and csaw lock digest gives %s", got, first)
	}
	doc, err := env.jsonRun("lock", "digest")
	if err != nil {
		t.Fatalf("lock digest --json: %v", err)
	}
	if at(doc, "digest") != first || at(doc, "files").(float64) == 0 || at(doc, "written_by") != "dev" {
		t.Fatalf("lock digest --json = %v", doc)
	}

	// Mounting the same thing again rewrites the lock's time and nothing
	// a digest covers.
	env.run("use", "team/backend", "--tools", "claude,codex")
	if again := env.digest(); again != first {
		t.Fatalf("the digest changed from %s to %s though the same files are mounted", first, again)
	}

	env.pushSource(work, map[string]string{"rules/go.md": "rule v2"}, "newer rule")
	env.run("pull", "team")
	env.run("update")
	if moved := env.digest(); moved == first {
		t.Fatal("the digest did not change though a mounted file and the source's commit did")
	}
}

func TestE2ELockDiffSaysInWordsWhatAChangeDoes(t *testing.T) {
	env := newE2EEnv(t)
	work, _, lockedCommit := env.teamProject()

	if out := env.run("lock", "diff"); !strings.Contains(out, "nothing that is mounted changes") {
		t.Fatalf("lock diff with nothing changed said:\n%s", out)
	}

	newCommit := env.pushSource(work, map[string]string{
		"rules/go.md":  "rule v2, with a good deal more to say than the first one had",
		"rules/new.md": "added later",
	}, "newer rules")
	env.run("pull", "team")
	env.run("update")
	// The profile takes rules/**, so the new rule arrives with a remount.
	env.run("use", "team/backend", "--tools", "claude,codex")

	out := env.run("lock", "diff")
	for _, want := range []string{
		"From HEAD to the working tree",
		"source team moves from commit " + lockedCommit[:12] + " to " + newCommit[:12],
		".claude/rules/new.md is added, from team",
		".claude/rules/go.md changes",
		"The context grows by about",
		"Digest: sha256:",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("lock diff does not say %q:\n%s", want, out)
		}
	}

	doc, err := env.jsonRun("lock", "diff")
	if err != nil {
		t.Fatalf("lock diff --json: %v", err)
	}
	if at(doc, "same") != false || at(doc, "from") != "HEAD" || at(doc, "to") != "the working tree" {
		t.Fatalf("lock diff --json = %v", doc)
	}
	if at(doc, "digest_before") == at(doc, "digest_after") {
		t.Fatal("the two digests are the same though the locks differ")
	}
	before := at(doc, "budget_before", "tokens").(float64)
	after := at(doc, "budget_after", "tokens").(float64)
	if after <= before {
		t.Fatalf("budget went from %v to %v tokens, want it to grow", before, after)
	}
	if words := strs(at(doc, "words")); len(words) < 3 {
		t.Fatalf("words = %v", words)
	}

	// Committed, the working tree and HEAD agree again; the commit before
	// still differs, and a revision with no lock reads as empty.
	env.commitLock()
	if out := env.run("lock", "diff"); !strings.Contains(out, "nothing that is mounted changes") {
		t.Fatalf("lock diff after the commit said:\n%s", out)
	}
	if out := env.run("lock", "diff", "HEAD~1", "HEAD"); !strings.Contains(out, "From HEAD~1 to HEAD") || !strings.Contains(out, "rules/new.md is added") {
		t.Fatalf("lock diff between two revisions said:\n%s", out)
	}
	first := gitOutput(t, env.projectDir, "rev-list", "--max-parents=0", "HEAD")
	out = env.run("lock", "diff", first)
	if !strings.Contains(out, "it is read as an empty lock") || !strings.Contains(out, "source team is added") {
		t.Fatalf("lock diff against a revision with no lock said:\n%s", out)
	}

	if _, err := env.runAllowError("lock", "diff", "no-such-branch"); exitCode(err) != 2 {
		t.Fatalf("a revision git does not know: exit %d (%v), want 2", exitCode(err), err)
	}
	if _, err := env.runAllowError("lock", "diff", "--upload-pack=x"); exitCode(err) != 2 {
		t.Fatalf("an option in place of a revision: exit %d (%v), want 2", exitCode(err), err)
	}
}

func TestE2EVerifyChecksTheFilesAgainstTheLockWithNoSource(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	digest := env.digest()

	// No source, no record of the mount, no csaw home at all: the lock and
	// the files are all verify has.
	if err := os.RemoveAll(env.csawHome); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(env.projectDir, ".csaw-stash")); err != nil {
		t.Fatal(err)
	}

	out := env.run("verify")
	if !strings.Contains(out, "hold what the lock says") || !strings.Contains(out, digest) {
		t.Fatalf("verify said:\n%s", out)
	}
	doc, err := env.jsonRun("verify", "--expect-digest", digest)
	if err != nil {
		t.Fatalf("verify --json: %v", err)
	}
	if at(doc, "ok") != true || at(doc, "digest_matches") != true || at(doc, "verified") != at(doc, "files") {
		t.Fatalf("verify --json = %v", doc)
	}

	t.Run("another digest was expected", func(t *testing.T) {
		_, err := env.runAllowError("verify", "--expect-digest", "sha256:"+strings.Repeat("0", 64))
		if exitCode(err) != 4 || errorCode(err) != "lock.digest_mismatch" {
			t.Fatalf("exit %d, code %s (%v); want 4, lock.digest_mismatch", exitCode(err), errorCode(err), err)
		}
	})
	t.Run("not a digest", func(t *testing.T) {
		if _, err := env.runAllowError("verify", "--expect-digest", "abc"); exitCode(err) != 2 {
			t.Fatalf("exit %d (%v), want 2", exitCode(err), err)
		}
	})

	t.Run("a changed, a missing and a replaced file", func(t *testing.T) {
		writeProjectFile(t, env, "AGENTS.md", "not what the team wrote")
		if err := os.Remove(filepath.Join(env.projectDir, ".claude", "rules", "go.md")); err != nil {
			t.Fatal(err)
		}
		skill := filepath.Join(env.projectDir, ".claude", "skills", "demo", "SKILL.md")
		elsewhere := filepath.Join(t.TempDir(), "SKILL.md")
		// The same bytes the lock describes, reached through a link: still
		// not the project's own file.
		content, err := os.ReadFile(skill)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(elsewhere, content, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(skill); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, skill); err != nil {
			t.Skipf("cannot make a link here: %v", err)
		}

		doc, err := env.jsonRun("verify")
		if exitCode(err) != 4 || errorCode(err) != "verify.failed" {
			t.Fatalf("exit %d, code %s (%v); want 4, verify.failed", exitCode(err), errorCode(err), err)
		}
		found := map[string]string{}
		for _, item := range at(doc, "problems").([]any) {
			found[at(item, "path").(string)] = at(item, "problem").(string)
		}
		want := map[string]string{"AGENTS.md": "changed", ".claude/rules/go.md": "missing", ".claude/skills/demo/SKILL.md": "replaced"}
		for path, problem := range want {
			if found[path] != problem {
				t.Errorf("%s reported as %q, want %q (all: %v)", path, found[path], problem, found)
			}
		}
		if at(doc, "ok") != false {
			t.Error("ok is true though files are not what the lock says")
		}
	})
}

func TestE2EVerifyWithoutALockSaysSo(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	_, err := env.runAllowError("verify")
	if errorCode(err) != "lock.missing" {
		t.Fatalf("code %s (%v), want lock.missing", errorCode(err), err)
	}
}

func TestE2EAuditAndSyncHoldTheLockToAnExpectedDigest(t *testing.T) {
	env := newE2EEnv(t)
	author := env.projectDir
	env.teamProject()
	approved := env.digest()
	other := "sha256:" + strings.Repeat("0", 64)

	if out := env.run("audit", "--lock", "--expect-digest", approved); !strings.Contains(out, "lock.digest.match") || !strings.Contains(out, approved) {
		t.Fatalf("audit with the approved digest said:\n%s", out)
	}
	// Without the prefix and in capitals, as someone might paste it.
	env.run("audit", "--lock", "--expect-digest", strings.ToUpper(strings.TrimPrefix(approved, "sha256:")))

	out, err := env.runAllowError("audit", "--lock", "--expect-digest", other)
	if exitCode(err) != 4 || !strings.Contains(out, "lock.digest.mismatch") {
		t.Fatalf("audit with another digest: exit %d\n%s", exitCode(err), out)
	}
	doc, err := env.jsonRun("audit", "--expect-digest", other)
	if exitCode(err) != 4 || at(doc, "lock_digest") != approved {
		t.Fatalf("audit --json with another digest: exit %d, %v", exitCode(err), doc)
	}

	// A teammate's sync is held to the same digest before anything is
	// fetched or mounted.
	env.teammate("teammate", author)
	before := env.snapshot()
	_, err = env.runAllowError("sync", "--yes", "--expect-digest", other)
	if exitCode(err) != 4 || errorCode(err) != "lock.digest_mismatch" {
		t.Fatalf("sync with another digest: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
	env.unchangedSince(before, "a sync refused for its digest")

	env.run("sync", "--yes", "--expect-digest", approved)
	if !env.fileExists("AGENTS.md") {
		t.Fatal("sync with the approved digest mounted nothing")
	}
	if got := env.digest(); got != approved {
		t.Fatalf("after sync the digest is %s, want the approved %s", got, approved)
	}
}

func TestE2EStatusShowsTheContextBudget(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	agents := strings.Repeat("a", 401) // 101 tokens: rounded up
	rule := strings.Repeat("r", 200)   // 50
	skill := "---\nname: demo\ndescription: a demo skill\n---\n" + strings.Repeat("s", 1000)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":             "all:\n  include:\n    - AGENTS.md\n    - rules/**\n    - skills/**\n",
		"AGENTS.md":            agents,
		"rules/go.md":          rule,
		"skills/demo/SKILL.md": skill,
	})
	env.run("source", "add", "team", reg)
	// Two tools: each file is still counted once.
	env.run("use", "team/all", "--tools", "claude,codex")

	skillTokens := (len(skill) + 3) / 4
	report := env.statusReport()
	if report.Budget == nil {
		t.Fatal("status --json has no budget")
	}
	if got, want := report.Budget.Tokens, int64(101+50+skillTokens); got != want {
		t.Fatalf("budget = %d tokens, want %d (%+v)", got, want, report.Budget)
	}
	if got := report.Budget.AlwaysTokens; got != 151 {
		t.Fatalf("always-read budget = %d tokens, want 151", got)
	}
	if report.Budget.Files != 3 || report.Budget.Unsized != 0 || report.Budget.Estimate != "bytes/4" {
		t.Fatalf("budget = %+v", report.Budget)
	}

	out := env.run("status")
	if !strings.Contains(out, "context:") || !strings.Contains(out, "151 read at the start of every session") || !strings.Contains(out, "digest:") {
		t.Fatalf("status does not show the budget and the digest:\n%s", out)
	}

	// The lock records each size, so the budget can be read from the lock
	// alone.
	locked := env.readFile(".csaw/lock.yml")
	if !strings.Contains(locked, "bytes: 401") || !strings.Contains(locked, "token_estimate: bytes/4") {
		t.Fatalf("the lock does not record sizes and the estimate:\n%s", locked)
	}
}

func TestE2EAPolicyLimitOnContextIsEnforcedByAuditAndSync(t *testing.T) {
	env := newE2EEnv(t)
	author := env.projectDir
	env.teamProject()

	// Within the limit.
	writeProjectFile(t, env, ".csaw/policy.yml", "max_context_tokens: 100000\nmax_always_tokens: 100000\n")
	if out := env.run("audit", "--lock"); !strings.Contains(out, "budget.within") || !strings.Contains(out, "budget.always.within") {
		t.Fatalf("audit within the limit said:\n%s", out)
	}

	writeProjectFile(t, env, ".csaw/policy.yml", "max_context_tokens: 3\n")
	for _, args := range [][]string{{"audit"}, {"audit", "--lock"}} {
		out, err := env.runAllowError(args...)
		if exitCode(err) != 4 || !strings.Contains(out, "budget.exceeded") {
			t.Fatalf("csaw %s over the limit: exit %d\n%s", strings.Join(args, " "), exitCode(err), out)
		}
	}

	// The lock and the limit travel together, and a sync that would mount
	// more than the limit is refused before it changes anything.
	env.commitLock()
	env.teammate("teammate", author)
	before := env.snapshot()
	_, err := env.runAllowError("sync", "--yes")
	if exitCode(err) != 4 || errorCode(err) != "sync.forbidden" || !strings.Contains(err.Error(), "over the limit of 3") {
		t.Fatalf("sync over the limit: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
	env.unchangedSince(before, "a sync refused for its budget")
}

func TestE2EAnOrganizationPolicyHoldsEveryProject(t *testing.T) {
	env := newE2EEnv(t)
	author := env.projectDir
	env.teamProject()

	orgPolicy := filepath.Join(t.TempDir(), "org", "policy.yml")
	if err := os.MkdirAll(filepath.Dir(orgPolicy), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orgPolicy, []byte("blocked_kinds:\n  - skills\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// The project's own policy says nothing about skills, and passes.
	env.run("audit", "--lock")

	for name, set := range map[string]func(t *testing.T){
		"the machine's policy file": func(t *testing.T) {
			audit.SystemPolicyPath = orgPolicy
			t.Cleanup(func() { audit.SystemPolicyPath = "" })
		},
		"the file CSAW_ORG_POLICY names": func(t *testing.T) {
			t.Setenv(audit.OrgPolicyEnv, orgPolicy)
		},
	} {
		t.Run(name, func(t *testing.T) {
			set(t)
			doc, err := env.jsonRun("audit", "--lock")
			if exitCode(err) != 4 {
				t.Fatalf("audit --lock under an organization policy that blocks skills: exit %d (%v)", exitCode(err), err)
			}
			if paths := strs(at(doc, "org_policies")); len(paths) != 1 || paths[0] != orgPolicy {
				t.Fatalf("org_policies = %v", paths)
			}
			blockedByOrg := false
			for _, finding := range at(doc, "findings").([]any) {
				if at(finding, "id") == "kind.blocked.active" && at(finding, "policy") == "org" {
					blockedByOrg = true
				}
			}
			if !blockedByOrg {
				t.Fatalf("no kind.blocked.active finding marked as the organization's: %v", at(doc, "findings"))
			}

			// A policy given with --policy stands in for the project's
			// own. It does not stand in for the organization's.
			loose := filepath.Join(t.TempDir(), "loose.yml")
			if err := os.WriteFile(loose, []byte("required_kinds:\n  - instructions\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := env.runAllowError("audit", "--lock", "--policy", loose); exitCode(err) != 4 {
				t.Fatalf("--policy loosened the organization policy: exit %d (%v)", exitCode(err), err)
			}
		})
	}

	// A sync on another machine under the same organization policy mounts
	// nothing.
	env.teammate("teammate", author)
	audit.SystemPolicyPath = orgPolicy
	t.Cleanup(func() { audit.SystemPolicyPath = "" })
	before := env.snapshot()
	_, err := env.runAllowError("sync", "--yes")
	if exitCode(err) != 4 || errorCode(err) != "sync.forbidden" || !strings.Contains(err.Error(), "your organization's policy") {
		t.Fatalf("sync under the organization policy: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
	env.unchangedSince(before, "a sync the organization policy forbids")
}

// asAnEarlierCsawWroteIt takes out of a lock what a csaw before this one
// did not write: who wrote it, and the size of each file.
func asAnEarlierCsawWroteIt(t *testing.T, current string) string {
	t.Helper()
	var old []string
	skip := false
	for _, line := range strings.Split(current, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "written_by:"):
			skip = true
			continue
		case skip && strings.HasPrefix(line, "    "):
			continue
		}
		skip = false
		if strings.HasPrefix(trimmed, "bytes:") {
			continue
		}
		old = append(old, line)
	}
	oldLock := strings.Join(old, "\n")
	if strings.Contains(oldLock, "written_by") || strings.Contains(oldLock, "bytes:") {
		t.Fatalf("the test did not make an old lock:\n%s", oldLock)
	}
	return oldLock
}

// A limit on the context cannot be checked against a lock that has no
// sizes, and the audit said csaw update writes them. It did not: with
// nothing stale it left the lock as it was, and there was no way to get the
// sizes in short of deleting the lock.
func TestE2EUpdateGivesAnOldLockItsSizes(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()
	withSizes := env.readFile(".csaw/lock.yml")
	digest := env.digest()
	writeProjectFile(t, env, ".csaw/lock.yml", asAnEarlierCsawWroteIt(t, withSizes))
	writeProjectFile(t, env, ".csaw/policy.yml", "max_context_tokens: 100000\n")

	doc, err := env.jsonRun("audit", "--lock")
	if exitCode(err) != 4 || !strings.Contains(fmt.Sprint(at(doc, "findings")), "budget.unknown") {
		t.Fatalf("audit --lock of a lock with no sizes under a limit: exit %d, %v", exitCode(err), at(doc, "findings"))
	}

	if out := env.said("update"); !strings.Contains(out, "wrote the size of each") {
		t.Fatalf("csaw update said:\n%s", out)
	}
	after := env.readFile(".csaw/lock.yml")
	if !strings.Contains(after, "bytes:") || !strings.Contains(after, "written_by:") {
		t.Fatalf("csaw update left the lock without sizes:\n%s", after)
	}
	if got := env.digest(); got != digest {
		t.Fatalf("giving the lock its sizes moved its digest from %s to %s", digest, got)
	}
	if out, err := env.runAllowError("audit", "--lock"); err != nil {
		t.Fatalf("audit --lock after csaw update: %v\n%s", err, out)
	}
	// Once is enough: a second update has nothing to write.
	env.run("update")
	if again := env.readFile(".csaw/lock.yml"); again != after {
		t.Fatal("a second csaw update rewrote the lock")
	}

	// A lock that describes another mount is not this command's to
	// rewrite, sizes or no sizes.
	other := strings.Replace(asAnEarlierCsawWroteIt(t, withSizes), "- claude\n", "", 1)
	if other == asAnEarlierCsawWroteIt(t, withSizes) {
		t.Fatal("the test did not change the lock")
	}
	writeProjectFile(t, env, ".csaw/lock.yml", other)
	env.run("update")
	if got := env.readFile(".csaw/lock.yml"); got != other {
		t.Fatalf("csaw update rewrote a lock that describes another mount:\n%s", got)
	}
}

func TestE2EALockFromBeforeSizesStillSyncsAndIsNotRewritten(t *testing.T) {
	env := newE2EEnv(t)
	author := env.projectDir
	env.teamProject()

	oldLock := asAnEarlierCsawWroteIt(t, env.readFile(".csaw/lock.yml"))
	digest := env.digest()
	writeProjectFile(t, env, ".csaw/lock.yml", oldLock)
	if got := env.digest(); got != digest {
		t.Fatalf("the digest of the same lock without sizes and writer is %s, want %s", got, digest)
	}
	env.commitLock()

	env.teammate("teammate", author)
	env.run("sync", "--yes")
	if got := env.readFile(".csaw/lock.yml"); got != oldLock {
		t.Fatalf("csaw sync rewrote the lock:\n%s", got)
	}
	report := env.statusReport()
	if report.Lock.State != "match" {
		t.Fatalf("lock state = %q after syncing to an old lock, want match (%v)", report.Lock.State, report.Lock.Differences)
	}
	// The budget is still known: the mount recorded the sizes even though
	// the lock does not.
	if report.Budget == nil || report.Budget.Unsized != 0 || report.Budget.Tokens == 0 {
		t.Fatalf("budget after syncing to an old lock = %+v", report.Budget)
	}
	env.run("verify")
}
