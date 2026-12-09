package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What a run of the built csaw against a real home and a real repository
// turned up. Each test is the case as it was met there.

// With --skip-conflicts and an AGENTS.md of the project's own, csaw still
// wrote CLAUDE.md. All that file does is load AGENTS.md, so Claude Code got
// the project's instructions, the lock named them as the source's, and a
// policy that requires instructions passed.
func TestE2ESkippingTheProjectsInstructionsDoesNotBridgeToThem(t *testing.T) {
	env := newE2EEnv(t)
	writeProjectFile(t, env, "AGENTS.md", "the project's own instructions\n")
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include: [AGENTS.md, rules/**]\n",
		"AGENTS.md":   "the team's instructions\n",
		"rules/go.md": "rule",
	})
	env.run("source", "add", "team", reg)

	out := env.said("use", "team/default", "--tools", "claude", "--skip-conflicts")
	if env.fileExists("CLAUDE.md") {
		t.Fatalf("CLAUDE.md was written, and it loads the project's own AGENTS.md:\n%s", out)
	}
	if !strings.Contains(out, "CLAUDE.md was not written: all it does is load AGENTS.md, and the AGENTS.md here is not the one from team") {
		t.Errorf("use should say why CLAUDE.md is not there:\n%s", out)
	}
	if !env.fileExists(".claude/rules/go.md") {
		t.Fatalf("the rest of the profile should be mounted:\n%s", out)
	}
	if got := env.readFile("AGENTS.md"); got != "the project's own instructions\n" {
		t.Fatalf("the project's AGENTS.md was changed: %q", got)
	}
	if lock := env.readFile(".csaw/lock.yml"); strings.Contains(lock, "CLAUDE.md") || strings.Contains(lock, "AGENTS.md") {
		t.Errorf("the lock names instructions that are not mounted:\n%s", lock)
	}

	policy := filepath.Join(filepath.Dir(env.projectDir), "policy.yml")
	if err := os.WriteFile(policy, []byte("required_kinds: [instructions]\nrequired_sources: [team]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	audit, err := env.runAllowError("audit", "--policy", policy)
	if err == nil || !strings.Contains(audit, `required kind "instructions" is not active`) {
		t.Errorf("the audit should fail on the instructions the team requires (error = %v):\n%s", err, audit)
	}
	if !strings.Contains(audit, `required source "team" is active`) {
		t.Errorf("the rule is mounted, so the source is active:\n%s", audit)
	}

	// Nothing is left behind, and nothing of the project's is touched.
	env.run("unmount")
	if env.fileExists("CLAUDE.md") || env.fileExists(".claude/rules/go.md") {
		t.Error("unmount left a mounted file")
	}
	if got := env.readFile("AGENTS.md"); got != "the project's own instructions\n" {
		t.Fatalf("unmount changed the project's AGENTS.md: %q", got)
	}

	// Mounted over the project's file, the bridge goes in and the audit passes.
	env.run("use", "team/default", "--tools", "claude", "--force")
	if !strings.Contains(env.readFile("CLAUDE.md"), "@AGENTS.md") {
		t.Fatal("with the team's AGENTS.md mounted, CLAUDE.md should load it")
	}
	if audit, err := env.runAllowError("audit", "--policy", policy); err != nil {
		t.Errorf("the audit should pass with the team's instructions mounted: %v\n%s", err, audit)
	}
}

// A home kept from an earlier csaw had two sources registered that could no
// longer be read: a local folder since deleted, and a remote never cloned.
// source list and status showed them as any other source, profile list
// said to add a source, and pull said it had pulled the missing folder.
func TestE2EASourceThatCannotBeReadIsSaidSo(t *testing.T) {
	env := newE2EEnv(t)
	gone := env.createRegistry("gone", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "mine", gone)
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	nowhere := "file://" + filepath.ToSlash(filepath.Join(filepath.Dir(env.projectDir), "nowhere.git"))
	if _, err := env.runAllowError("source", "add", "team", nowhere); err == nil {
		t.Fatal("cloning a repository that is not there should fail")
	}

	folderGone := "source mine cannot be read: its folder " + gone + " is not there"
	notCloned := "source team cannot be read: it is not cloned on this machine"

	list := env.said("source", "list")
	for _, want := range []string{"mine (local) → " + gone + "  ✖ folder not there", "✖ not cloned"} {
		if !strings.Contains(list, want) {
			t.Errorf("source list should mark it with %q:\n%s", want, list)
		}
	}

	profileList := env.said("profile", "list")
	if strings.Contains(profileList, "add a source") {
		t.Errorf("profile list says to add a source, and two are registered:\n%s", profileList)
	}
	for _, want := range []string{"no profiles found", "2 of your 2 sources cannot be read", folderGone, "csaw source remove mine", notCloned, "csaw pull team"} {
		if !strings.Contains(profileList, want) {
			t.Errorf("profile list should say %q:\n%s", want, profileList)
		}
	}

	_, err := env.runAllowError("use", "mine/default", "--tools", "claude")
	if err == nil || !strings.Contains(err.Error(), "unknown profile mine/default: "+folderGone) || !strings.Contains(err.Error(), "csaw source remove mine") {
		t.Errorf("use should say the source cannot be read and what to do, got: %v", err)
	}
	if strings.Contains(err.Error(), "csaw source add") {
		t.Errorf("use says to register a source, and the one named is registered: %v", err)
	}

	if _, err := env.runAllowError("pull", "mine"); err == nil || !strings.Contains(err.Error(), folderGone) {
		t.Errorf("pull of a folder that is gone should fail and say so, got: %v", err)
	}
	if all := env.said("pull"); strings.Contains(all, "pulled mine") || !strings.Contains(all, folderGone) {
		t.Errorf("pull should not say it pulled a folder that is gone:\n%s", all)
	}

	status := env.said("status")
	if !strings.Contains(status, strings.TrimPrefix(folderGone, "source ")) || !strings.Contains(status, strings.TrimPrefix(notCloned, "source ")) || strings.Contains(status, "source mine cannot") {
		t.Errorf("status should say which sources cannot be read:\n%s", status)
	}
	if strings.Contains(status, "csaw profile list") {
		t.Errorf("status points at profile list, which has nothing to show:\n%s", status)
	}
	report := env.statusReport()
	why := map[string]string{}
	for _, source := range report.Sources {
		why[source.Name] = source.Unreadable
	}
	if !strings.Contains(why["mine"], "is not there") || !strings.Contains(why["team"], "not cloned") {
		t.Errorf("status --json should carry why each cannot be read, got %v", why)
	}

	// Back in place, nothing more is said about it.
	env.createRegistry("gone", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "instructions",
	})
	if list := env.said("source", "list"); strings.Contains(list, "folder not there") {
		t.Errorf("the folder is back, and source list still marks it:\n%s", list)
	}
	if out := env.said("profile", "list"); !strings.Contains(out, "mine/default") || strings.Contains(out, "source mine cannot be read") {
		t.Errorf("profile list should show the profile of the folder that is back:\n%s", out)
	}
	if out := env.said("pull", "mine"); !strings.Contains(out, "pulled mine") {
		t.Errorf("pull of a local folder that is there should still succeed:\n%s", out)
	}
}

// An edit to a mounted file is kept in .csaw-stash/modified when the file is
// replaced. After unmount it was the one thing csaw left in the project,
// and neither unmount nor status said it was there.
func TestE2EKeptEditsLeftBehindAreSaidSo(t *testing.T) {
	env := newE2EEnv(t)
	work, url := env.remoteSource("team", map[string]string{
		"csaw.yml":    "default:\n  include: [rules/**]\n",
		"rules/go.md": "go v1",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/default", "--tools", "claude")

	if report := env.statusReport(); report.Summary.KeptEdits != 0 {
		t.Fatalf("kept_edits = %d before any edit", report.Summary.KeptEdits)
	}
	if out := env.said("status"); strings.Contains(out, "kept edits") {
		t.Fatalf("status mentions kept edits, and there are none:\n%s", out)
	}

	// Edit the mounted rule, move the source ahead, and mount again: the
	// edit is set aside and the new version takes its place.
	writeProjectFile(t, env, ".claude/rules/go.md", "go v1, with my note")
	env.pushSource(work, map[string]string{"rules/go.md": "go v2"}, "v2")
	env.run("pull", "team")
	if out := env.said("use", "team/default", "--tools", "claude"); !strings.Contains(out, "kept your edits at") {
		t.Fatalf("mounting again should keep the edit:\n%s", out)
	}
	kept := filepath.Join(env.projectDir, ".csaw-stash", "modified", ".claude", "rules", "go.md")
	if content, err := os.ReadFile(kept); err != nil || string(content) != "go v1, with my note" {
		t.Fatalf("the edit should be kept at %s (%v): %q", kept, err, content)
	}

	// While mounted, status says it is there.
	status := env.said("status")
	if !strings.Contains(status, "kept edits:") || !strings.Contains(status, "1 in .csaw-stash/modified") || !strings.Contains(status, ".claude/rules/go.md") {
		t.Errorf("status should say one edit is kept and where:\n%s", status)
	}
	if report := env.statusReport(); report.Summary.KeptEdits != 1 {
		t.Errorf("kept_edits = %d, want 1", report.Summary.KeptEdits)
	}

	// Unmount takes everything of csaw's out but that file, and says so.
	out := env.said("unmount")
	want := ".csaw-stash/modified still holds 1 edited file csaw kept for you (.claude/rules/go.md). It stays until you move or delete it"
	if !strings.Contains(out, want) {
		t.Errorf("unmount should say %q:\n%s", want, out)
	}
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("unmount must not delete the kept edit: %v", err)
	}
	status = env.said("status")
	if !strings.Contains(status, "kept edits:") || !strings.Contains(status, ".claude/rules/go.md") {
		t.Errorf("with nothing mounted, status should still say the edit is there:\n%s", status)
	}

	// Unmounting again, with nothing mounted, says it again; once the
	// file is gone, nothing more is said.
	if out := env.said("unmount"); !strings.Contains(out, want) {
		t.Errorf("a second unmount should still say the edit is there:\n%s", out)
	}
	if err := os.RemoveAll(filepath.Join(env.projectDir, ".csaw-stash", "modified")); err != nil {
		t.Fatal(err)
	}
	if out := env.said("unmount"); strings.Contains(out, "edited file") {
		t.Errorf("the kept edit is gone, and unmount still mentions it:\n%s", out)
	}
	if out := env.said("status"); strings.Contains(out, "kept edits") {
		t.Errorf("the kept edit is gone, and status still mentions it:\n%s", out)
	}
}

// An unmount that itself keeps an edit names where it went. It does not
// then say the same file is there a second time.
func TestE2EUnmountNamesAnEditItKeepsOnce(t *testing.T) {
	env := newE2EEnv(t)
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":    "default:\n  include: [rules/**]\n",
		"rules/go.md": "go v1",
	})
	env.run("source", "add", "team", reg)
	env.run("use", "team/default", "--tools", "claude")
	writeProjectFile(t, env, ".claude/rules/go.md", "go v1, with my note")

	out := env.said("unmount")
	if !strings.Contains(out, "kept your edits at") {
		t.Fatalf("unmount should keep the edit and say where:\n%s", out)
	}
	if strings.Contains(out, "still holds") {
		t.Errorf("unmount says the edit it just kept is there a second time:\n%s", out)
	}
}
