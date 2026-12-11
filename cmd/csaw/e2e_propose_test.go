package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestE2EProposeSendsAnEditedCopyToItsSourceAsABranch(t *testing.T) {
	env := newE2EEnv(t)
	work, url, lockedCommit := env.teamProject()
	checkout := filepath.Join(env.csawHome, "sources", "team")
	headBefore := gitOutput(t, checkout, "rev-parse", "HEAD")

	// Nothing edited: nothing to send.
	_, err := env.jsonRun("propose")
	if errorCode(err) != "propose.nothing_edited" {
		t.Fatalf("propose with nothing edited: code %s (%v)", errorCode(err), err)
	}

	// An agent improves a rule in place, in the project's own copy.
	edited := "rule v1\nRun gofmt before committing.\n"
	writeProjectFile(t, env, ".claude/rules/go.md", edited)

	before := env.snapshot()
	plan, err := env.jsonRun("propose", "--dry-run")
	if err != nil {
		t.Fatalf("propose --dry-run: %v", err)
	}
	steps := at(plan, "result", "plan").([]any)
	if len(steps) != 3 || at(steps[0], "action") != "branch" || at(steps[1], "action") != "commit" || at(steps[1], "path") != "rules/go.md" || at(steps[2], "action") != "push" {
		t.Fatalf("the plan = %v", steps)
	}
	env.unchangedSince(before, "csaw propose --dry-run")
	if heads := gitOutput(t, work, "ls-remote", "--heads", url); strings.Contains(heads, "csaw/propose-") {
		t.Fatalf("a dry run pushed a branch:\n%s", heads)
	}

	doc, err := env.jsonRun("propose", "-m", "Say to run gofmt")
	if err != nil {
		t.Fatalf("propose: %v", err)
	}
	proposals := at(doc, "result", "proposals").([]any)
	if len(proposals) != 1 {
		t.Fatalf("proposals = %v", proposals)
	}
	proposal := proposals[0]
	branch, _ := at(proposal, "branch").(string)
	files := at(proposal, "files").([]any)
	if at(proposal, "source") != "team" || !strings.HasPrefix(branch, "csaw/propose-") || at(proposal, "pushed") != true ||
		at(proposal, "base") != lockedCommit || len(files) != 1 || at(files[0], "path") != ".claude/rules/go.md" || at(files[0], "source_path") != "rules/go.md" {
		t.Fatalf("proposal = %v", proposal)
	}

	// The source's remote has the branch: one commit on the locked one,
	// holding the edit and nothing else.
	runGit(t, work, "fetch", "-q", "origin")
	remote := "origin/" + branch
	if parent := gitOutput(t, work, "rev-parse", remote+"^"); parent != lockedCommit {
		t.Fatalf("the branch is on %s, want the locked commit %s", parent, lockedCommit)
	}
	if changed := gitOutput(t, work, "diff", "--name-only", lockedCommit, remote); changed != "rules/go.md" {
		t.Fatalf("the branch changes %q", changed)
	}
	if held := gitOutput(t, work, "show", remote+":rules/go.md"); held != strings.TrimSpace(edited) {
		t.Fatalf("the branch holds %q", held)
	}
	if subject := gitOutput(t, work, "log", "-1", "--format=%s", remote); subject != "Say to run gofmt" {
		t.Fatalf("commit subject = %q", subject)
	}
	// csaw's own checkout of the source is where it was, and the project
	// keeps its edited copy.
	if head := gitOutput(t, checkout, "rev-parse", "HEAD"); head != headBefore {
		t.Fatal("csaw propose moved the source's checkout")
	}
	if status := gitOutput(t, checkout, "status", "--porcelain"); status != "" {
		t.Fatalf("csaw propose left the source's checkout changed: %q", status)
	}
	if got := env.readFile(".claude/rules/go.md"); got != edited {
		t.Fatalf("the project's copy is %q", got)
	}

	// The same edit again: the same branch, found and not made twice.
	out := env.run("propose")
	if !strings.Contains(out, "found branch") || !strings.Contains(out, branch) {
		t.Fatalf("a second propose said:\n%s", out)
	}

	// The source's owners merge it. The project comes back in line.
	runGit(t, work, "merge", "-q", "--ff-only", remote)
	runGit(t, work, "push", "-q", "origin", "HEAD")
	env.run("pull", "team")
	env.run("update")
	if out, err := env.runAllowError("check"); err != nil {
		t.Fatalf("after the edit was merged, check still fails: %v\n%s", err, out)
	}
}

func TestE2EProposeSaysWhyAPathCannotBeProposed(t *testing.T) {
	env := newE2EEnv(t)
	env.teamProject()

	tests := []struct {
		name string
		args []string
		code string
		says string
	}{
		{"a copy nobody edited", []string{"propose", "AGENTS.md"}, "propose.nothing_edited", "csaw check"},
		{"a file csaw did not mount", []string{"propose", "README.md"}, "propose.not_mounted", "csaw inspect"},
		{"a file csaw wrote from another", []string{"propose", "CLAUDE.md"}, "propose.nothing_edited", "written by csaw"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := env.jsonRun(test.args...)
			if errorCode(err) != test.code || !strings.Contains(err.Error(), test.says) {
				t.Fatalf("code %s (%v); want %s, mentioning %q", errorCode(err), err, test.code, test.says)
			}
		})
	}
	if _, err := env.runAllowError("propose", filepath.Join(filepath.Dir(env.projectDir), "elsewhere.md")); exitCode(err) != 2 {
		t.Fatalf("a path outside the project: exit %d (%v), want 2", exitCode(err), err)
	}

	// One skill, mounted for two tools, edited two ways.
	writeProjectFile(t, env, ".claude/skills/demo/SKILL.md", "---\nname: demo\ndescription: a demo skill\n---\n\n1. One way.\n")
	writeProjectFile(t, env, ".agents/skills/demo/SKILL.md", "---\nname: demo\ndescription: a demo skill\n---\n\n1. Another way.\n")
	_, err := env.jsonRun("propose")
	if errorCode(err) != "propose.two_edits" {
		t.Fatalf("two copies edited differently: code %s (%v)", errorCode(err), err)
	}
	// Naming one settles it, and --no-push keeps the branch here.
	doc, err := env.jsonRun("propose", ".claude/skills/demo", "--no-push", "--branch", "fix-demo")
	if err != nil {
		t.Fatalf("propose one copy: %v", err)
	}
	proposal := at(doc, "result", "proposals").([]any)[0]
	if at(proposal, "branch") != "fix-demo" || at(proposal, "pushed") != false {
		t.Fatalf("proposal = %v", proposal)
	}
	checkout := filepath.Join(env.csawHome, "sources", "team")
	if held := gitOutput(t, checkout, "show", "fix-demo:skills/demo/SKILL.md"); !strings.Contains(held, "One way.") {
		t.Fatalf("the branch holds %q", held)
	}
	if heads := gitOutput(t, checkout, "ls-remote", "--heads", "origin"); strings.Contains(heads, "fix-demo") {
		t.Fatal("--no-push pushed the branch")
	}
	// The name is taken now, for any other edit.
	writeProjectFile(t, env, ".claude/skills/demo/SKILL.md", "---\nname: demo\ndescription: a demo skill\n---\n\n1. A third way.\n")
	_, err = env.jsonRun("propose", ".claude/skills/demo", "--no-push", "--branch", "fix-demo")
	if errorCode(err) != "propose.branch_taken" {
		t.Fatalf("a branch name already used: code %s (%v)", errorCode(err), err)
	}
}

func TestE2EProposeNeedsTheSourceOnThisMachine(t *testing.T) {
	env := newE2EEnv(t)
	authorProject := env.projectDir
	env.teamProject()
	file := bundlePath(env, "context.csawbundle")
	env.run("bundle", "-o", file)

	// Mounted from a bundle: there is no source here to branch.
	env.teammate("offline", authorProject)
	env.run("sync", "--from", file)
	if err := os.WriteFile(filepath.Join(env.projectDir, "AGENTS.md"), []byte("team instructions, improved"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := env.jsonRun("propose")
	if errorCode(err) != "propose.source_unknown" || !strings.Contains(err.Error(), "csaw source add team") {
		t.Fatalf("propose with no source registered: code %s (%v)", errorCode(err), err)
	}
}

// The record of a mount is a file in the project folder, and a folder can
// arrive from anywhere. One that says a file of the project's own was
// mounted from a source would have had csaw propose push that file to the
// source's remote.
func TestE2EProposeDoesNotSendAFileTheRecordOnlyClaimsWasMounted(t *testing.T) {
	env := newE2EEnv(t)
	work, url, _ := env.teamProject()
	writeProjectFile(t, env, "notes/private.md", "not for the team\n")

	statePath := filepath.Join(env.projectDir, ".csaw-stash", "mount-state.json")
	state, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	// The record of the mounted rule, pointed at the project's own file.
	forged := strings.Replace(string(state), `"relative_path": ".claude/rules/go.md"`, `"relative_path": "notes/private.md"`, 1)
	if forged == string(state) {
		t.Fatalf("the test did not change the record:\n%s", state)
	}
	if err := os.WriteFile(statePath, []byte(forged), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{{"propose"}, {"propose", "--dry-run"}, {"propose", "notes/private.md"}} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "which this csaw does not mount there") {
			t.Fatalf("csaw %s with a record that claims a project file: %v", strings.Join(args, " "), err)
		}
	}
	if heads := gitOutput(t, work, "ls-remote", "--heads", url); strings.Contains(heads, "csaw/propose-") {
		t.Fatalf("a branch was pushed:\n%s", heads)
	}
	checkout := filepath.Join(env.csawHome, "sources", "team")
	if branches := gitOutput(t, checkout, "branch", "--list", "csaw/*"); branches != "" {
		t.Fatalf("a branch was made: %s", branches)
	}
}

func TestPlacedFromGoesByThePathsAlone(t *testing.T) {
	tests := []struct {
		project string
		source  string
		want    bool
	}{
		{"AGENTS.md", "AGENTS.md", true},
		{".claude/rules/go.md", "rules/go.md", true},
		{".claude/rules/backend/go.md", "rules/backend/go.md", true},
		{".claude/skills/review/SKILL.md", "skills/review/SKILL.md", true},
		{".agents/skills/review/scripts/run.sh", "skills/review/scripts/run.sh", true},
		{".claude/skills/debug/SKILL.md", "skills/experimental/debug/SKILL.md", true},
		{".claude/agents/reviewer.md", "agents/reviewer.md", true},
		{".cursorignore", "ignore/cursor", true},
		{".mcp.json", "mcp/claude-code.json", true},
		{"notes/private.md", "rules/go.md", false},
		{"README.md", "AGENTS.md", false},
		{".claude/rules/go.md", "skills/review/SKILL.md", false},
		{".claude/skills/review/SKILL.md", "skills/other/SKILL.md", false},
		{".env", "ignore/cursor", false},
	}
	for _, test := range tests {
		if got := placedFrom(test.project, test.source); got != test.want {
			t.Errorf("placedFrom(%q, %q) = %v, want %v", test.project, test.source, got, test.want)
		}
	}
}
