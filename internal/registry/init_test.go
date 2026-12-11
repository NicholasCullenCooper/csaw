package registry

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
)

type recordingGit struct {
	calls [][]string
}

func (g *recordingGit) Run(ctx context.Context, cwd string, args ...string) (string, error) {
	_ = ctx
	call := append([]string{cwd}, args...)
	g.calls = append(g.calls, call)
	return "", nil
}

func TestInit(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-config")
	g := &recordingGit{}

	result, err := Init(context.Background(), g, dir, "", "")
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	if result.Name != "my-config" {
		t.Fatalf("Name = %q, want %q", result.Name, "my-config")
	}

	for _, sub := range []string{"skills/code-review", "skills/commit-message"} {
		info, err := os.Stat(filepath.Join(dir, sub))
		if err != nil {
			t.Fatalf("Stat(%s) error = %v", sub, err)
		}
		if !info.IsDir() {
			t.Fatalf("%s is not a directory", sub)
		}
	}

	for _, file := range []string{"csaw.yml", ".csawignore", "AGENTS.md", "skills/code-review/SKILL.md", "skills/commit-message/SKILL.md", "skills/find-skills/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(dir, file)); err != nil {
			t.Fatalf("Stat(%s) error = %v", file, err)
		}
	}

	// Verify csaw.yml has a real default profile
	content, err := os.ReadFile(filepath.Join(dir, "csaw.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "default:") {
		t.Fatal("csaw.yml should contain a default profile")
	}

	// It stages the files it wrote, by name, and never everything in the
	// folder, then looks at what that left out.
	want := [][]string{
		{"init"},
		{"add", "--", ".csawignore", "AGENTS.md", "csaw.yml", "skills/code-review/SKILL.md", "skills/commit-message/SKILL.md", "skills/find-skills/SKILL.md"},
		{"commit", "-q", "-m", initialCommitMessage},
		{"status", "--porcelain"},
	}
	if len(g.calls) != len(want) {
		t.Fatalf("git calls = %v, want %v", g.calls, want)
	}
	for i, args := range want {
		if strings.Join(g.calls[i][1:], " ") != strings.Join(args, " ") {
			t.Fatalf("git call %d = %v, want %v", i, g.calls[i][1:], args)
		}
	}
	if !result.Committed || result.CommitErr != nil {
		t.Fatalf("Committed = %v, CommitErr = %v; want committed", result.Committed, result.CommitErr)
	}
}

// isolateGit points git at an empty global config and a fixed identity so
// tests that run real git behave the same on every machine and in CI.
func isolateGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	empty := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func gitOutput(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.ExecGit{}.Run(context.Background(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func TestInitCommitsScaffoldInNewRepo(t *testing.T) {
	isolateGit(t)
	dir := filepath.Join(t.TempDir(), "my-config")

	result, err := Init(context.Background(), git.ExecGit{}, dir, "", "")
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if !result.Committed {
		t.Fatalf("Committed = false, CommitErr = %v", result.CommitErr)
	}
	if status := gitOutput(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("working tree not clean after init:\n%s", status)
	}
	tracked := gitOutput(t, dir, "ls-files")
	for _, file := range []string{"csaw.yml", ".csawignore", "AGENTS.md", "skills/code-review/SKILL.md"} {
		if !strings.Contains(tracked, file) {
			t.Fatalf("%s not committed; tracked files:\n%s", file, tracked)
		}
	}
	if subject := gitOutput(t, dir, "log", "-1", "--format=%s"); subject != initialCommitMessage {
		t.Fatalf("commit subject = %q, want %q", subject, initialCommitMessage)
	}
}

func TestInitWithAdoptCommitsAdoptedFiles(t *testing.T) {
	isolateGit(t)
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("project agents"), 0o644); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "adopted")

	result, err := InitWithAdopt(context.Background(), git.ExecGit{}, dir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	if !result.Committed {
		t.Fatalf("Committed = false, CommitErr = %v", result.CommitErr)
	}
	if status := gitOutput(t, dir, "status", "--porcelain"); status != "" {
		t.Fatalf("working tree not clean after adopt:\n%s", status)
	}
	if got := gitOutput(t, dir, "show", "HEAD:AGENTS.md"); got != "project agents" {
		t.Fatalf("committed AGENTS.md = %q, want adopted content", got)
	}
}

// failingCommitGit succeeds for every git command except commit.
type failingCommitGit struct{ recordingGit }

func (g *failingCommitGit) Run(ctx context.Context, cwd string, args ...string) (string, error) {
	_, _ = g.recordingGit.Run(ctx, cwd, args...)
	if len(args) > 0 && args[0] == "commit" {
		return "", errors.New("Author identity unknown")
	}
	return "", nil
}

func TestInitReportsCommitFailureWithoutFailing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-config")
	g := &failingCommitGit{}

	result, err := Init(context.Background(), g, dir, "", "")
	if err != nil {
		t.Fatalf("Init() error = %v, want scaffold to succeed", err)
	}
	if result.Committed {
		t.Fatal("Committed = true, want false")
	}
	if result.CommitErr == nil || !strings.Contains(result.CommitErr.Error(), "identity") {
		t.Fatalf("CommitErr = %v, want the git error", result.CommitErr)
	}
	if _, err := os.Stat(filepath.Join(dir, "csaw.yml")); err != nil {
		t.Fatalf("scaffold missing after failed commit: %v", err)
	}
}

func TestInitWithAdopt(t *testing.T) {
	// Set up a fake project with AI config files
	project := t.TempDir()
	os.MkdirAll(filepath.Join(project, ".claude", "skills", "testing"), 0o755)
	os.MkdirAll(filepath.Join(project, ".claude", "rules"), 0o755)
	os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("team rules"), 0o644)
	os.WriteFile(filepath.Join(project, ".claude", "skills", "testing", "SKILL.md"), []byte("test skill"), 0o644)
	os.WriteFile(filepath.Join(project, ".claude", "rules", "go.md"), []byte("go rules"), 0o644)

	registryDir := filepath.Join(t.TempDir(), "my-registry")
	g := &recordingGit{}

	result, err := InitWithAdopt(context.Background(), g, registryDir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}

	if len(result.AdoptedFiles) != 3 {
		t.Fatalf("AdoptedFiles = %v, want 3 files", result.AdoptedFiles)
	}

	content, err := os.ReadFile(filepath.Join(registryDir, "AGENTS.md"))
	if err != nil {
		t.Fatalf("adopted AGENTS.md not found: %v", err)
	}
	if string(content) != "team rules" {
		t.Fatalf("AGENTS.md content = %q, want %q", string(content), "team rules")
	}

	// Verify skill was copied
	content, err = os.ReadFile(filepath.Join(registryDir, "skills", "testing", "SKILL.md"))
	if err != nil {
		t.Fatalf("adopted skill not found: %v", err)
	}
	if string(content) != "test skill" {
		t.Fatalf("skill content = %q, want %q", string(content), "test skill")
	}

	// Verify rule was copied (now goes to rules/, not agents/)
	content, err = os.ReadFile(filepath.Join(registryDir, "rules", "go.md"))
	if err != nil {
		t.Fatalf("adopted rule not found: %v", err)
	}
	if string(content) != "go rules" {
		t.Fatalf("rule content = %q, want %q", string(content), "go rules")
	}

	// Verify csaw.yml was updated with adopted patterns
	profileContent, err := os.ReadFile(filepath.Join(registryDir, "csaw.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(profileContent), "skills/**") {
		t.Fatalf("csaw.yml should include skills/**, got:\n%s", string(profileContent))
	}
	if !strings.Contains(string(profileContent), "AGENTS.md") {
		t.Fatalf("csaw.yml should include AGENTS.md, got:\n%s", string(profileContent))
	}
}

func TestInitWithAdoptPreservesPreExistingRegistryFiles(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("project agents"), 0o644); err != nil {
		t.Fatal(err)
	}

	registryDir := filepath.Join(t.TempDir(), "my-registry")
	if err := os.MkdirAll(registryDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(registryDir, "AGENTS.md"), []byte("existing registry agents"), 0o644); err != nil {
		t.Fatal(err)
	}

	g := &recordingGit{}
	result, err := InitWithAdopt(context.Background(), g, registryDir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	if len(result.AdoptedFiles) != 0 {
		t.Fatalf("AdoptedFiles = %v, want none", result.AdoptedFiles)
	}

	content, err := os.ReadFile(filepath.Join(registryDir, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "existing registry agents" {
		t.Fatalf("AGENTS.md content = %q, want existing registry agents", string(content))
	}
}

func TestInitExistingDir(t *testing.T) {
	dir := t.TempDir()
	// Pre-create csaw.yml to verify it's not overwritten
	existing := "existing content"
	if err := os.WriteFile(filepath.Join(dir, "csaw.yml"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	// Pre-create .git to verify git init is skipped
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}

	g := &recordingGit{}
	_, err := Init(context.Background(), g, dir, "custom-name", "")
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}

	// csaw.yml should not be overwritten
	content, err := os.ReadFile(filepath.Join(dir, "csaw.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != existing {
		t.Fatalf("csaw.yml was overwritten: %q", string(content))
	}

	// git init should not be called (already a git repo)
	if len(g.calls) != 0 {
		t.Fatalf("git calls = %v, want none", g.calls)
	}
}

// --adopt copies a project's context into a new source that will be
// committed and pushed. A project file that is a link to something outside
// the project is not the project's own, and is left out.
func TestInitWithAdoptLeavesOutLinksThatLeaveTheProject(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "project")
	secret := filepath.Join(root, "home", "id_key")
	for _, dir := range []string{filepath.Join(project, ".claude", "rules"), filepath.Dir(secret)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(secret, []byte("a private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("team rules"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(project, ".claude", "rules", "keys.md")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	// A link that stays inside the project is the project's own file.
	if err := os.Symlink(filepath.Join("..", "..", "AGENTS.md"), filepath.Join(project, ".claude", "rules", "alias.md")); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(root, "adopted")
	result, err := InitWithAdopt(context.Background(), &recordingGit{}, dir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}

	if _, err := os.Lstat(filepath.Join(dir, "rules", "keys.md")); err == nil {
		content, _ := os.ReadFile(filepath.Join(dir, "rules", "keys.md"))
		t.Fatalf("a file from outside the project was adopted: %q", content)
	}
	if len(result.SkippedLinks) != 1 || !strings.Contains(result.SkippedLinks[0], "keys.md") {
		t.Fatalf("SkippedLinks = %v, want the link that was left out", result.SkippedLinks)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "rules", "alias.md")); err != nil || string(got) != "team rules" {
		t.Fatalf("a link inside the project should be adopted as the file it points at: %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "AGENTS.md")); err != nil || string(got) != "team rules" {
		t.Fatalf("AGENTS.md = %q, %v", got, err)
	}
}

// csaw init can be run in a folder someone else filled. A folder there
// that is a link out of it must not carry the starter files with it.
func TestInitDoesNotWriteStarterFilesThroughALinkedFolder(t *testing.T) {
	for _, linked := range []string{"skills", "rules", "agents"} {
		t.Run(linked, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "repo")
			outside := filepath.Join(root, "home", linked)
			for _, d := range []string{dir, outside} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(outside, filepath.Join(dir, linked)); err != nil {
				t.Skipf("symlinks not available: %v", err)
			}

			_, err := Init(context.Background(), &recordingGit{}, dir, "", "team-go")
			if err == nil || !strings.Contains(err.Error(), "outside the source") {
				t.Fatalf("Init() = %v, want the linked folder refused", err)
			}
			if _, err := InitWithAdopt(context.Background(), &recordingGit{}, dir, "", t.TempDir()); err == nil || !strings.Contains(err.Error(), "outside the source") {
				t.Fatalf("InitWithAdopt() = %v, want the linked folder refused", err)
			}

			if entries, _ := os.ReadDir(outside); len(entries) != 0 {
				t.Fatalf("%d starter file(s) were written outside the folder being set up", len(entries))
			}
			// Refused before anything was written, not halfway through.
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 || entries[0].Name() != linked {
				t.Fatalf("the folder was changed before the refusal: %v", entries)
			}
		})
	}
}

// git init follows a .git that is a link. In a folder someone else filled,
// one pointing at nothing would have git create a repository there.
func TestInitDoesNotRunGitInitThroughALinkToNothing(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "repo")
	outside := filepath.Join(root, "outside")
	for _, d := range []string{dir, outside} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(outside, "planted-gitdir"), filepath.Join(dir, ".git")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	g := &recordingGit{}

	_, err := Init(context.Background(), g, dir, "", "")
	if err == nil || !strings.Contains(err.Error(), ".git there is a link") {
		t.Fatalf("Init() = %v, want the dangling .git link refused", err)
	}
	if len(g.calls) != 0 {
		t.Fatalf("git ran in a folder whose .git is a link to nothing: %v", g.calls)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("the folder was changed before the refusal: %v", entries)
	}

	// A .git that links to a repository that exists is left to git, as
	// before: nothing is initialised and the starter files are written.
	// The link is made again once its target exists, because Windows
	// settles when a link is created whether it leads to a file or a
	// folder, and one made before the folder existed never resolves.
	gitLink := filepath.Join(dir, ".git")
	if err := os.Remove(gitLink); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(outside, "planted-gitdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "planted-gitdir"), gitLink); err != nil {
		t.Fatal(err)
	}
	if _, err := Init(context.Background(), g, dir, "", ""); err != nil {
		t.Fatalf("Init() with .git linked to an existing folder = %v", err)
	}
	for _, call := range g.calls {
		if len(call) > 1 && call[1] == "init" {
			t.Fatalf("git init ran although .git exists: %v", call)
		}
	}
}

// A source started from a project's own files holds those files, not
// csaw's samples next to them.
func TestInitWithAdoptDoesNotSeedSampleFiles(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("project rules"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	registryDir := filepath.Join(t.TempDir(), "adopted")

	result, err := InitWithAdopt(context.Background(), &recordingGit{}, registryDir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	if len(result.AdoptedFiles) != 1 || result.AdoptedFiles[0] != "AGENTS.md" {
		t.Fatalf("AdoptedFiles = %v", result.AdoptedFiles)
	}
	for _, sample := range []string{"skills/code-review/SKILL.md", "skills/commit-message/SKILL.md", "skills/find-skills/SKILL.md"} {
		if _, err := os.Lstat(filepath.Join(registryDir, filepath.FromSlash(sample))); !os.IsNotExist(err) {
			t.Errorf("%s is a csaw sample and should not be in a source made from a project's files (err %v)", sample, err)
		}
	}
	if content, _ := os.ReadFile(filepath.Join(registryDir, "AGENTS.md")); string(content) != "project rules" {
		t.Fatalf("AGENTS.md = %q, want the project's", content)
	}
	for _, every := range []string{"csaw.yml", ".csawignore"} {
		if _, err := os.Stat(filepath.Join(registryDir, every)); err != nil {
			t.Errorf("every source has %s: %v", every, err)
		}
	}
}

// With nothing to adopt, the user still gets a source they can mount.
func TestInitWithAdoptWritesTheStarterWhenTheProjectHasNothing(t *testing.T) {
	project := t.TempDir()
	registryDir := filepath.Join(t.TempDir(), "adopted")

	result, err := InitWithAdopt(context.Background(), &recordingGit{}, registryDir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	if len(result.AdoptedFiles) != 0 {
		t.Fatalf("AdoptedFiles = %v, want none", result.AdoptedFiles)
	}
	for _, starter := range []string{"AGENTS.md", "skills/code-review/SKILL.md", "csaw.yml"} {
		if _, err := os.Stat(filepath.Join(registryDir, filepath.FromSlash(starter))); err != nil {
			t.Errorf("starter file %s missing: %v", starter, err)
		}
	}
}

// Init never overwrites a file. A csaw.yml that was in the directory is
// the user's profiles; before the fix adopting into such a directory
// replaced it with a generated one.
func TestInitWithAdoptLeavesAnExistingProfileFileAlone(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("project rules"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	registryDir := t.TempDir()
	mine := "backend:\n  include:\n    - rules/**\n"
	if err := os.WriteFile(filepath.Join(registryDir, "csaw.yml"), []byte(mine), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	result, err := InitWithAdopt(context.Background(), &recordingGit{}, registryDir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(registryDir, "csaw.yml")); string(content) != mine {
		t.Fatalf("csaw.yml was overwritten:\n%s", content)
	}
	if !result.ProfileKept {
		t.Fatal("the result should say the profile file was kept, so the user is told to add the adopted paths")
	}
	if len(result.AdoptedFiles) != 1 {
		t.Fatalf("AdoptedFiles = %v, want AGENTS.md", result.AdoptedFiles)
	}
}

// The directory was checked with Stat, which sees nothing where a link
// points at a file that does not exist, so the link was replaced by the
// adopted file. Init never overwrites what is already there.
func TestInitWithAdoptLeavesALinkToNothingAlone(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("project rules"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	registryDir := t.TempDir()
	link := filepath.Join(registryDir, "AGENTS.md")
	if err := os.Symlink(filepath.Join("..", "not-there-yet", "AGENTS.md"), link); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	result, err := InitWithAdopt(context.Background(), &recordingGit{}, registryDir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link in the directory was replaced (err %v)", err)
	}
	if len(result.AdoptedFiles) != 0 {
		t.Fatalf("AdoptedFiles = %v, want none", result.AdoptedFiles)
	}
	if len(result.AlreadyThere) != 1 || result.AlreadyThere[0] != "AGENTS.md" {
		t.Fatalf("AlreadyThere = %v, want the project's AGENTS.md", result.AlreadyThere)
	}
}

// A project whose files are all in the directory already has nothing to
// adopt, but it is not a project with nothing to give: the sample skills
// are for those, and were being added to a source that had no use for them.
func TestInitWithAdoptAddsNoSamplesWhenTheDirectoryAlreadyHoldsTheFiles(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "AGENTS.md"), []byte("project rules"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	registryDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(registryDir, "AGENTS.md"), []byte("the source's own"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	result, err := InitWithAdopt(context.Background(), &recordingGit{}, registryDir, "", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	if content, _ := os.ReadFile(filepath.Join(registryDir, "AGENTS.md")); string(content) != "the source's own" {
		t.Fatalf("AGENTS.md in the directory was overwritten: %q", content)
	}
	if len(result.AlreadyThere) != 1 {
		t.Fatalf("AlreadyThere = %v", result.AlreadyThere)
	}
	if samples, _ := filepath.Glob(filepath.Join(registryDir, "skills", "*", "SKILL.md")); len(samples) != 0 {
		t.Fatalf("sample skills were added to a directory that already held the project's files: %v", samples)
	}
}

// Adopting copied every file as 0644, so a skill's script was no longer
// runnable in the source or in any project that mounted it.
func TestInitWithAdoptKeepsAScriptExecutable(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows has no executable bit")
	}
	project := t.TempDir()
	skill := filepath.Join(project, ".claude", "skills", "deploy")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: deploy\ndescription: d\n---\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	script := filepath.Join(skill, "run.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.Chmod(script, 0o755); err != nil {
		t.Fatalf("Chmod() error = %v", err)
	}
	registryDir := filepath.Join(t.TempDir(), "source")

	if _, err := InitWithAdopt(context.Background(), &recordingGit{}, registryDir, "", project); err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	info, err := os.Stat(filepath.Join(registryDir, "skills", "deploy", "run.sh"))
	if err != nil {
		t.Fatalf("the script was not adopted: %v", err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("the adopted script is not executable: %o", info.Mode().Perm())
	}
	plain, err := os.Stat(filepath.Join(registryDir, "skills", "deploy", "SKILL.md"))
	if err != nil || plain.Mode().Perm()&0o111 != 0 {
		t.Fatalf("a plain file should stay plain: %v, %v", plain, err)
	}
}

// A project that keeps the same skill under two tools' folders, edited in
// one, has two files for one place in the source. One was adopted and the
// other dropped without a word.
func TestInitWithAdoptSaysWhichCopyItLeftOutWhenTwoDiffer(t *testing.T) {
	project := t.TempDir()
	files := map[string]string{
		".claude/skills/review/SKILL.md": "---\nname: review\ndescription: the newer text\n---\n",
		".agents/skills/review/SKILL.md": "---\nname: review\ndescription: the older text\n---\n",
		".claude/skills/same/SKILL.md":   "---\nname: same\ndescription: one text\n---\n",
		".agents/skills/same/SKILL.md":   "---\nname: same\ndescription: one text\n---\n",
	}
	for rel, content := range files {
		path := filepath.Join(project, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	dir := filepath.Join(t.TempDir(), "source")
	result, err := InitWithAdopt(context.Background(), &recordingGit{}, dir, "team", project)
	if err != nil {
		t.Fatalf("InitWithAdopt() error = %v", err)
	}
	if len(result.PassedOver) != 1 {
		t.Fatalf("PassedOver = %v, want the one skill whose copies differ", result.PassedOver)
	}
	adopted, err := os.ReadFile(filepath.Join(dir, "skills", "review", "SKILL.md"))
	if err != nil {
		t.Fatalf("the skill was not adopted: %v", err)
	}
	// Whichever copy was taken, the note names the other one and says
	// which was adopted.
	taken, left := ".claude/skills/review/SKILL.md", ".agents/skills/review/SKILL.md"
	if string(adopted) == files[left] {
		taken, left = left, taken
	}
	if want := left + " (adopted: " + taken + ")"; result.PassedOver[0] != want {
		t.Fatalf("PassedOver = %q, want %q", result.PassedOver[0], want)
	}
}

// A folder that had files before init ran keeps them out of the first
// commit. init staged everything with git add -A, so a folder of notes, or
// a home folder, went into the source's history whole.
func TestInitCommitsOnlyWhatItWroteInAFolderThatHadFiles(t *testing.T) {
	isolateGit(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"letter.txt": "a draft", "notes/todo.md": "mine", ".secret-token": "not for a repository"} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	result, err := Init(context.Background(), git.ExecGit{}, dir, "", "")
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if !result.Committed {
		t.Fatalf("Committed = false, CommitErr = %v", result.CommitErr)
	}
	tracked := gitOutput(t, dir, "ls-files")
	for _, mine := range []string{"letter.txt", "notes/todo.md", ".secret-token"} {
		if strings.Contains(tracked, mine) {
			t.Errorf("%s was in the folder before init and is in its commit; tracked files:\n%s", mine, tracked)
		}
	}
	for _, file := range []string{"csaw.yml", ".csawignore", "AGENTS.md", "skills/code-review/SKILL.md"} {
		if !strings.Contains(tracked, file) {
			t.Errorf("%s not committed; tracked files:\n%s", file, tracked)
		}
	}
	if result.NotCommitted != 3 {
		t.Errorf("NotCommitted = %d, want 3: the letter, the notes folder, and the token", result.NotCommitted)
	}
	if got, want := strings.Join(result.Written, " "), ".csawignore AGENTS.md csaw.yml skills/code-review/SKILL.md skills/commit-message/SKILL.md skills/find-skills/SKILL.md"; got != want {
		t.Errorf("Written = %q, want %q", got, want)
	}
}

// A file that was already there is not among the files init wrote, so it
// is not staged either: it is the user's.
func TestInitDoesNotCommitAFileThatWasAlreadyThere(t *testing.T) {
	isolateGit(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("mine, not finished"), 0o644); err != nil {
		t.Fatal(err)
	}

	result, err := Init(context.Background(), git.ExecGit{}, dir, "", "")
	if err != nil {
		t.Fatalf("Init() error = %v", err)
	}
	if tracked := gitOutput(t, dir, "ls-files"); strings.Contains(tracked, "AGENTS.md") {
		t.Errorf("AGENTS.md was there before init and is in its commit; tracked files:\n%s", tracked)
	}
	for _, path := range result.Written {
		if path == "AGENTS.md" {
			t.Errorf("Written lists AGENTS.md, which init did not write: %v", result.Written)
		}
	}
	content, err := os.ReadFile(filepath.Join(dir, "AGENTS.md"))
	if err != nil || string(content) != "mine, not finished" {
		t.Errorf("AGENTS.md = %q, %v; init never overwrites a file", content, err)
	}
}
