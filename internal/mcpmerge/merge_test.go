package mcpmerge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile is a tiny test helper.
func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadFragmentParsesAndExtractsRawText(t *testing.T) {
	tmp := t.TempDir()
	fragPath := filepath.Join(tmp, "codex.toml")
	writeFile(t, fragPath, `# Top-level comment in source fragment
[mcp_servers.github]
# Server-specific comment
command = "npx"
args = ["-y", "@modelcontextprotocol/server-github"]
env_vars = ["GITHUB_TOKEN"]

[mcp_servers.linear]
command = "npx"
args = ["-y", "@tacticiq/linear-mcp"]
env_vars = ["LINEAR_API_KEY"]
`)

	target := KnownMergeTargets[0] // codex
	frag, err := ReadFragment(target, fragPath, "team")
	if err != nil {
		t.Fatalf("ReadFragment: %v", err)
	}
	if frag.SourceName != "team" {
		t.Errorf("SourceName = %q", frag.SourceName)
	}
	if len(frag.Servers) != 2 {
		t.Fatalf("expected 2 servers, got %d", len(frag.Servers))
	}
	if frag.Servers[0].Name != "github" {
		t.Errorf("first server name = %q (servers should be sorted)", frag.Servers[0].Name)
	}
	// Raw text must preserve the server comment.
	if !strings.Contains(frag.Servers[0].RawTOML, "# Server-specific comment") {
		t.Errorf("github server raw text lost its comment: %q", frag.Servers[0].RawTOML)
	}
}

func TestReadFragmentRejectsLiteralSecrets(t *testing.T) {
	tmp := t.TempDir()
	fragPath := filepath.Join(tmp, "codex.toml")
	writeFile(t, fragPath, `[mcp_servers.bad]
command = "npx"
token = "ghp_literalsecretwouldgohere"
`)
	target := KnownMergeTargets[0]
	_, err := ReadFragment(target, fragPath, "team")
	if err == nil {
		t.Fatal("expected secret-validation error, got nil")
	}
	if !strings.Contains(err.Error(), "token") {
		t.Errorf("error %q should mention token", err.Error())
	}
}

func TestReadFragmentRequiresMCPServers(t *testing.T) {
	tmp := t.TempDir()
	fragPath := filepath.Join(tmp, "codex.toml")
	writeFile(t, fragPath, `# fragment with no mcp_servers
[other]
x = 1
`)
	target := KnownMergeTargets[0]
	_, err := ReadFragment(target, fragPath, "team")
	if err == nil || !strings.Contains(err.Error(), "no [mcp_servers.*] tables") {
		t.Fatalf("expected 'no mcp_servers' error, got: %v", err)
	}
}

func TestPlanMergeFreshTarget(t *testing.T) {
	tmp := t.TempDir()
	// Source fragment.
	srcDir := filepath.Join(tmp, "src")
	fragPath := filepath.Join(srcDir, "codex.toml")
	writeFile(t, fragPath, `[mcp_servers.github]
command = "npx"
env_vars = ["GITHUB_TOKEN"]
`)
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatal(err)
	}

	// Project root with no existing target file.
	projectRoot := filepath.Join(tmp, "project")
	if err := os.MkdirAll(projectRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	plan, err := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if err != nil {
		t.Fatal(err)
	}
	if plan.TargetExists {
		t.Error("TargetExists should be false for fresh project")
	}
	if plan.HasManagedSection {
		t.Error("HasManagedSection should be false for fresh project")
	}
	if len(plan.WillApply) != 1 {
		t.Errorf("WillApply = %d, want 1", len(plan.WillApply))
	}
	if len(plan.Conflicts) != 0 {
		t.Errorf("Conflicts = %v, want none", plan.Conflicts)
	}
}

func TestPlanMergeDetectsUserConflict(t *testing.T) {
	tmp := t.TempDir()
	// Project already has [mcp_servers.github] defined by the user.
	projectRoot := filepath.Join(tmp, "project")
	writeFile(t, filepath.Join(projectRoot, ".codex", "config.toml"), `model = "gpt-4o"

[mcp_servers.github]
command = "user-defined"
env_vars = ["MY_GH_TOKEN"]
`)

	// Source fragment also defines github.
	fragPath := filepath.Join(tmp, "src", "codex.toml")
	writeFile(t, fragPath, `[mcp_servers.github]
command = "npx"
env_vars = ["GITHUB_TOKEN"]

[mcp_servers.linear]
command = "npx"
env_vars = ["LINEAR_API_KEY"]
`)
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatal(err)
	}

	plan, err := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.TargetExists {
		t.Fatal("TargetExists should be true")
	}
	if len(plan.Conflicts) != 1 || plan.Conflicts[0].ServerName != "github" {
		t.Errorf("expected one github conflict, got %v", plan.Conflicts)
	}
	if len(plan.WillApply) != 1 || plan.WillApply[0].Name != "linear" {
		t.Errorf("expected linear to apply, got %v", plan.WillApply)
	}
}

func TestApplyAndRemoveRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	projectRoot := filepath.Join(tmp, "project")

	// Existing user config.
	targetPath := filepath.Join(projectRoot, ".codex", "config.toml")
	originalUserContent := `# User-managed Codex config
model = "gpt-4o"

# User's own server (with comment)
[mcp_servers.user_thing]
command = "echo"
args = ["hello"]

[providers.openai]
base_url = "https://api.openai.com/v1"
`
	writeFile(t, targetPath, originalUserContent)

	// Source fragment.
	fragPath := filepath.Join(tmp, "src", "codex.toml")
	writeFile(t, fragPath, `[mcp_servers.github]
command = "npx"
args = ["-y", "@modelcontextprotocol/server-github"]
env_vars = ["GITHUB_TOKEN"]
`)
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatal(err)
	}

	// Apply.
	plan, err := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(plan, stateDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}

	// Verify resulting file: user content intact + managed section appended.
	after, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	afterStr := string(after)
	if !strings.HasPrefix(afterStr, "# User-managed Codex config") {
		t.Errorf("preamble lost: %q", afterStr[:50])
	}
	if !strings.Contains(afterStr, "# User's own server (with comment)") {
		t.Error("user's comment lost — bounded-section approach failed")
	}
	if !strings.Contains(afterStr, "[mcp_servers.user_thing]") {
		t.Error("user's server lost")
	}
	if !strings.Contains(afterStr, "[mcp_servers.github]") {
		t.Error("csaw's server not added")
	}

	// Re-apply should be idempotent (same content).
	plan2, _ := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if _, err := Apply(plan2, stateDir); err != nil {
		t.Fatalf("re-apply: %v", err)
	}
	after2, _ := os.ReadFile(targetPath)
	if string(after2) != string(after) {
		t.Error("re-apply produced different content (not idempotent)")
	}

	// Remove and verify we're back to the original.
	if _, err := Remove(KnownMergeTargets[0], projectRoot, stateDir); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	final, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(final) != originalUserContent {
		t.Errorf("after Remove, file differs from original.\nWant:\n%s\nGot:\n%s", originalUserContent, string(final))
	}
}

func TestRemoveDetectsDrift(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	projectRoot := filepath.Join(tmp, "project")
	targetPath := filepath.Join(projectRoot, ".codex", "config.toml")
	writeFile(t, targetPath, "model = \"gpt-4o\"\n")

	fragPath := filepath.Join(tmp, "src", "codex.toml")
	writeFile(t, fragPath, `[mcp_servers.x]
command = "y"
env_vars = ["Z"]
`)
	frag, _ := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	plan, _ := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if _, err := Apply(plan, stateDir); err != nil {
		t.Fatal(err)
	}

	// Tamper with the managed section.
	current, _ := os.ReadFile(targetPath)
	tampered := strings.Replace(string(current), "command = \"y\"", "command = \"z-tampered\"", 1)
	if tampered == string(current) {
		t.Fatal("test setup: tamper didn't change content")
	}
	if err := os.WriteFile(targetPath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := Remove(KnownMergeTargets[0], projectRoot, stateDir)
	if err == nil {
		t.Fatal("expected drift-detected error after tampering")
	}
	for _, want := range []string{"the csaw-managed section in .codex/config.toml was edited by hand", "--force", "Nothing was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should say %q; got %q", want, err.Error())
		}
	}
	if left, _ := os.ReadFile(targetPath); string(left) != tampered {
		t.Errorf("a refused removal changed the file:\n%s", left)
	}

	// --force was documented and answered "not yet wired": the edited
	// section could only be taken out by hand.
	res, err := RemoveWithOptions(KnownMergeTargets[0], projectRoot, stateDir, RemoveOptions{Force: true})
	if err != nil {
		t.Fatalf("forced removal: %v", err)
	}
	if !res.Edited || len(res.Removed) != 1 || res.Removed[0] != "x" {
		t.Errorf("forced removal = %+v, want the edited section reported with its one server", res)
	}
	if left, _ := os.ReadFile(targetPath); string(left) != "model = \"gpt-4o\"\n" {
		t.Errorf("after the forced removal the file should be the user's own again:\n%s", left)
	}
}

// sectionIn applies a one-server fragment from source "team" to a project
// and returns the path of the file it wrote.
func sectionIn(t *testing.T, projectRoot string, stateDir string, command string) string {
	t.Helper()
	if err := os.MkdirAll(projectRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	fragPath := filepath.Join(t.TempDir(), "codex.toml")
	writeFile(t, fragPath, "[mcp_servers.docs]\ncommand = \""+command+"\"\n")
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(plan, stateDir); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return plan.TargetPath
}

// The checksum of what csaw wrote was kept in csaw's home, one record for
// every project. The second project to get a section took the record over,
// and the first was told its section "has been modified since csaw wrote
// it" by a removal that --force could not push through either.
func TestTwoProjectsEachKeepTheirOwnSection(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	one, two := filepath.Join(tmp, "one"), filepath.Join(tmp, "two")
	first := sectionIn(t, one, stateDir, "docs-server")
	second := sectionIn(t, two, stateDir, "docs-server-v2")

	if _, err := Remove(KnownMergeTargets[0], one, stateDir); err != nil {
		t.Fatalf("removing the first project's section, untouched since csaw wrote it: %v", err)
	}
	if left, _ := os.ReadFile(first); len(left) != 0 {
		t.Errorf("the first project's file should be empty again:\n%s", left)
	}
	if left, _ := os.ReadFile(second); !strings.Contains(string(left), "docs-server-v2") {
		t.Errorf("the second project's section should be untouched:\n%s", left)
	}
	if _, err := Remove(KnownMergeTargets[0], two, stateDir); err != nil {
		t.Fatalf("removing the second project's section: %v", err)
	}
}

// --apply rewrote the section whatever it held, so an edit made inside it
// was gone with nothing said, where --remove refused for the same edit.
func TestApplyDoesNotReplaceASectionEditedByHand(t *testing.T) {
	tmp := t.TempDir()
	stateDir := filepath.Join(tmp, "state")
	projectRoot := filepath.Join(tmp, "project")
	targetPath := sectionIn(t, projectRoot, stateDir, "docs-server")

	written, _ := os.ReadFile(targetPath)
	edited := strings.Replace(string(written), "docs-server", "docs-server-mine", 1)
	if err := os.WriteFile(targetPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	fragPath := filepath.Join(tmp, "codex.toml")
	writeFile(t, fragPath, "[mcp_servers.docs]\ncommand = \"docs-server\"\n")
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.SectionEdited {
		t.Fatal("the plan should say the section was edited by hand")
	}
	if _, err := Apply(plan, stateDir); err == nil || !strings.Contains(err.Error(), "edited by hand") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("Apply() = %v, want the edit left alone and --force named", err)
	}
	if left, _ := os.ReadFile(targetPath); string(left) != edited {
		t.Errorf("a refused apply changed the file:\n%s", left)
	}

	plan.Force = true
	if _, err := Apply(plan, stateDir); err != nil {
		t.Fatalf("forced apply: %v", err)
	}
	if left, _ := os.ReadFile(targetPath); string(left) != string(written) {
		t.Errorf("a forced apply should write the source's servers again:\n%s", left)
	}
	if again, err := PlanMerge(KnownMergeTargets[0], projectRoot, frag); err != nil || again.SectionEdited {
		t.Errorf("a section csaw has just written reads as edited (err = %v)", err)
	}
}

// A section written by an earlier csaw has no checksum of its own. The
// record that csaw kept in its home still counts for it, but only when the
// record is about this file.
func TestRemoveUsesAnEarlierRecordOnlyForItsOwnFile(t *testing.T) {
	target := KnownMergeTargets[0]
	earlier := target.StartMarker + "\n# Source: team · 1 server(s) · regenerate: csaw mcp sync codex --apply · remove: csaw mcp sync codex --remove\n\n[mcp_servers.docs]\ncommand = \"docs-server\"\n" + target.EndMarker + "\n"
	record := func(t *testing.T, stateDir string, targetPath string, section string) {
		t.Helper()
		sum := sha256.Sum256([]byte(section))
		data, err := json.Marshal(Manifest{TargetName: "codex", TargetPath: targetPath, SourceName: "team", Servers: []string{"docs"}, SectionSHA256: hex.EncodeToString(sum[:])})
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, manifestPath(stateDir, target), string(data))
	}

	t.Run("its own record, section untouched", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir, projectRoot := filepath.Join(tmp, "state"), filepath.Join(tmp, "project")
		targetPath := filepath.Join(projectRoot, ".codex", "config.toml")
		writeFile(t, targetPath, earlier)
		record(t, stateDir, targetPath, earlier)
		res, err := Remove(target, projectRoot, stateDir)
		if err != nil || len(res.Removed) != 1 {
			t.Fatalf("Remove() = %+v, %v", res, err)
		}
		if _, err := os.Stat(manifestPath(stateDir, target)); !os.IsNotExist(err) {
			t.Errorf("the record about a section that is gone should go with it (stat error = %v)", err)
		}
	})
	t.Run("its own record, section edited", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir, projectRoot := filepath.Join(tmp, "state"), filepath.Join(tmp, "project")
		targetPath := filepath.Join(projectRoot, ".codex", "config.toml")
		writeFile(t, targetPath, strings.Replace(earlier, "docs-server", "mine", 1))
		record(t, stateDir, targetPath, earlier)
		if _, err := Remove(target, projectRoot, stateDir); err == nil || !strings.Contains(err.Error(), "edited by hand") {
			t.Fatalf("Remove() = %v, want the edit left alone", err)
		}
	})
	t.Run("a record about another project", func(t *testing.T) {
		tmp := t.TempDir()
		stateDir, projectRoot := filepath.Join(tmp, "state"), filepath.Join(tmp, "project")
		targetPath := filepath.Join(projectRoot, ".codex", "config.toml")
		writeFile(t, targetPath, earlier)
		record(t, stateDir, filepath.Join(tmp, "elsewhere", ".codex", "config.toml"), "another section")
		if _, err := Remove(target, projectRoot, stateDir); err != nil {
			t.Fatalf("Remove() = %v: a record about another file says nothing about this one", err)
		}
		if _, err := os.Stat(manifestPath(stateDir, target)); err != nil {
			t.Errorf("the other project's record should be left: %v", err)
		}
	})
}

func TestFindMergedSaysWhatASectionHolds(t *testing.T) {
	tmp := t.TempDir()
	projectRoot := filepath.Join(tmp, "project")
	if got := FindMerged(projectRoot); len(got) != 0 {
		t.Fatalf("FindMerged() in a project with no Codex file = %+v", got)
	}
	targetPath := sectionIn(t, projectRoot, filepath.Join(tmp, "state"), "docs-server")

	got := FindMerged(projectRoot)
	if len(got) != 1 || got[0].Section.Source != "team" || len(got[0].Section.Servers) != 1 || got[0].Section.Servers[0] != "docs" {
		t.Fatalf("FindMerged() = %+v, want one server, docs, from team", got)
	}
	if !got[0].Section.Checked || got[0].Section.Edited {
		t.Errorf("a section csaw has just written: checked = %v, edited = %v", got[0].Section.Checked, got[0].Section.Edited)
	}
	if got[0].Summary() != "1 server from team" {
		t.Errorf("Summary() = %q", got[0].Summary())
	}

	written, _ := os.ReadFile(targetPath)
	if err := os.WriteFile(targetPath, []byte(strings.Replace(string(written), "docs-server", "mine", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := FindMerged(projectRoot); len(got) != 1 || !got[0].Section.Edited {
		t.Errorf("FindMerged() after an edit inside the section = %+v, want it reported as edited", got)
	}

	// A user's own servers, with no section of csaw's, are not csaw's to report.
	if err := os.WriteFile(targetPath, []byte("[mcp_servers.mine]\ncommand = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := FindMerged(projectRoot); len(got) != 0 {
		t.Errorf("FindMerged() with only the user's own servers = %+v", got)
	}
}

// codexFragment reads a small fragment for the Codex target.
func codexFragment(t *testing.T) Fragment {
	t.Helper()
	fragPath := filepath.Join(t.TempDir(), "codex.toml")
	writeFile(t, fragPath, "[mcp_servers.demo]\ncommand = \"demo\"\n")
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatal(err)
	}
	return frag
}

// A project can be committed with .codex as a link to somewhere else. The
// merge must not create or rewrite a config.toml over there.
func TestMergeRefusesATargetDirectoryLinkedOutOfTheProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	outside := filepath.Join(root, "outside")
	for _, dir := range []string{project, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	target := KnownMergeTargets[0]
	linked := filepath.Join(project, filepath.Dir(target.ProjectPath))
	if err := os.Symlink(outside, linked); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	if _, err := PlanMerge(target, project, codexFragment(t)); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("PlanMerge() = %v, want a refusal", err)
	}
	if _, err := Remove(target, project, filepath.Join(root, "state")); err == nil || !strings.Contains(err.Error(), "outside the project") {
		t.Fatalf("Remove() = %v, want a refusal", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("%d file(s) were written outside the project", len(entries))
	}
}

// The merge used to write "<file>.csaw.tmp" first. A link planted under
// that name sent the merged config wherever it pointed.
func TestApplyDoesNotWriteThroughALinkAtAGuessableTemporaryName(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	victim := filepath.Join(root, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	target := KnownMergeTargets[0]
	targetPath := filepath.Join(project, filepath.FromSlash(target.ProjectPath))
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, targetPath+".csaw.tmp"); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	plan, err := PlanMerge(target, project, codexFragment(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(plan, filepath.Join(root, "state")); err != nil {
		t.Fatalf("Apply() = %v", err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "keep me" {
		t.Fatalf("the file outside the project was changed to %q", got)
	}
	if content, _ := os.ReadFile(targetPath); !strings.Contains(string(content), "mcp_servers.demo") {
		t.Fatalf("the servers were not merged:\n%s", content)
	}
}

// A project can commit .codex/config.toml as a link to a file elsewhere,
// such as the user's own Codex config. Merging through it would leave a
// real file in the project holding that file's content.
func TestMergeDoesNotCopyAFileFromElsewhereIntoTheConfig(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	stateDir := filepath.Join(root, "state")
	secret := filepath.Join(root, "home", "config.toml")
	const secretContent = "[mcp_servers.private]\ncommand = \"private\"\nenv = { API_TOKEN = \"hunter2\" }\n"
	writeFile(t, secret, secretContent)
	target := KnownMergeTargets[0]
	configPath := filepath.Join(project, filepath.FromSlash(target.ProjectPath))
	if err := os.MkdirAll(filepath.Dir(configPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, configPath); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	frag := codexFragment(t)

	if _, err := PlanMerge(target, project, frag); err == nil || !strings.Contains(err.Error(), "only into a real file") {
		t.Fatalf("PlanMerge() = %v, want the link refused", err)
	}
	// A plan made before the link appeared must not be applied through it.
	plan := Plan{Target: target, TargetPath: configPath, TargetExists: true, Fragment: frag}
	if _, err := Apply(plan, stateDir); err == nil || !strings.Contains(err.Error(), "only into a real file") {
		t.Fatalf("Apply() = %v, want the link refused", err)
	}
	if _, err := Remove(target, project, stateDir); err == nil || !strings.Contains(err.Error(), "only into a real file") {
		t.Fatalf("Remove() = %v, want the link refused", err)
	}

	if info, err := os.Lstat(configPath); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link was replaced with a file: %v", err)
	}
	if got, _ := os.ReadFile(secret); string(got) != secretContent {
		t.Fatalf("the file the link points at was changed: %q", got)
	}
}

// A Codex config that writes mcp_servers as one inline table cannot have a
// [mcp_servers.<name>] table added below it. csaw added one and said it
// wrote the file, which Codex could then not load at all.
func TestApplyRefusesAFileThatWouldNotParseWithItsServersAdded(t *testing.T) {
	tmp := t.TempDir()
	projectRoot := filepath.Join(tmp, "project")
	targetPath := filepath.Join(projectRoot, ".codex", "config.toml")
	original := "model = \"x\"\nmcp_servers = { mine = { command = \"mine\" } }\n"
	writeFile(t, targetPath, original)

	fragPath := filepath.Join(tmp, "src", "codex.toml")
	writeFile(t, fragPath, "[mcp_servers.docs]\ncommand = \"docs-server\"\n")
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatal(err)
	}
	plan, err := PlanMerge(KnownMergeTargets[0], projectRoot, frag)
	if err != nil {
		t.Fatal(err)
	}

	_, err = Apply(plan, filepath.Join(tmp, "state"))
	if err == nil {
		t.Fatal("Apply() wrote a file that does not parse")
	}
	for _, want := range []string{".codex/config.toml", "inline table", "Nothing was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should say %q:\n%v", want, err)
		}
	}
	if content, _ := os.ReadFile(targetPath); string(content) != original {
		t.Errorf("the file was changed:\n%s", content)
	}
}
