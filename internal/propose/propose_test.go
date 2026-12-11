package propose

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

const skillV1 = "---\nname: review\ndescription: Review a change\n---\n\n1. Read the diff.\n"

// sourceRepo makes a source repository with one skill and one rule, and
// returns it with the commit it is at.
func sourceRepo(t *testing.T) (dir string, commit string) {
	t.Helper()
	for _, name := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(name, "csaw test")
	}
	for _, name := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(name, "test@example.com")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	dir = t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	for rel, content := range map[string]string{"skills/review/SKILL.md": skillV1, "rules/go.md": "# Go\n"} {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "first")
	return dir, gitIn(t, dir, "rev-parse", "HEAD")
}

func edit(content string) []File {
	return []File{{
		ProjectPath: ".claude/skills/review/SKILL.md", SourcePath: "skills/review/SKILL.md",
		Content: []byte(content), MountedSHA256: workspace.ContentSHA256([]byte(skillV1)),
	}}
}

func request(dir string, base string, files []File) Request {
	return Request{Git: git.ExecGit{}, Checkout: dir, Base: base, Files: files, Scratch: filepath.Join(filepath.Dir(dir), "scratch")}
}

func TestBranchHoldsTheEditAndNothingElse(t *testing.T) {
	dir, base := sourceRepo(t)
	// The source moves on after the copy was mounted, and has work in
	// progress. Neither is the proposal's business.
	if err := os.WriteFile(filepath.Join(dir, "rules", "go.md"), []byte("# Go, later\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "commit", "-q", "-am", "later")
	head := gitIn(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "notes.md"), []byte("in progress\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	edited := skillV1 + "2. Run the tests.\n"
	result, err := Branch(context.Background(), request(dir, base, edit(edited)))
	if err != nil {
		t.Fatalf("Branch: %v", err)
	}
	if !strings.HasPrefix(result.Branch, BranchPrefix) || result.Base != base || result.Existed {
		t.Fatalf("result = %+v", result)
	}
	// One commit on top of the base, touching the one file.
	if parent := gitIn(t, dir, "rev-parse", result.Branch+"^"); parent != base {
		t.Fatalf("the branch is on %s, want the commit the copy was mounted from, %s", parent, base)
	}
	if changed := gitIn(t, dir, "diff", "--name-only", base, result.Branch); changed != "skills/review/SKILL.md" {
		t.Fatalf("the branch changes %q", changed)
	}
	if held := gitIn(t, dir, "show", result.Branch+":skills/review/SKILL.md"); held != strings.TrimSpace(edited) {
		t.Fatalf("the branch holds %q", held)
	}
	if subject := gitIn(t, dir, "log", "-1", "--format=%s", result.Branch); subject != "Propose an edit to skills/review/SKILL.md" {
		t.Fatalf("commit subject = %q", subject)
	}
	// The checkout itself is where it was, work in progress and all.
	if now := gitIn(t, dir, "rev-parse", "HEAD"); now != head {
		t.Fatalf("the checkout moved from %s to %s", head, now)
	}
	if branch := gitIn(t, dir, "rev-parse", "--abbrev-ref", "HEAD"); branch != "main" {
		t.Fatalf("the checkout is on %s", branch)
	}
	if status := gitIn(t, dir, "status", "--porcelain"); status != "?? notes.md" {
		t.Fatalf("the checkout's own work changed: %q", status)
	}
	if trees := gitIn(t, dir, "worktree", "list"); strings.Count(trees, "\n") != 0 {
		t.Fatalf("a worktree was left behind:\n%s", trees)
	}

	// The same edit again finds the branch.
	again, err := Branch(context.Background(), request(dir, base, edit(edited)))
	if err != nil || !again.Existed || again.Branch != result.Branch || again.Commit != result.Commit {
		t.Fatalf("proposing the same edit again = %+v (%v)", again, err)
	}
	// Another edit gets another branch.
	other, err := Branch(context.Background(), request(dir, base, edit(skillV1+"2. Ask for a second reviewer.\n")))
	if err != nil || other.Branch == result.Branch {
		t.Fatalf("another edit = %+v (%v)", other, err)
	}
}

func TestBranchRefusesWhatItCannotProposeCleanly(t *testing.T) {
	edited := skillV1 + "2. Run the tests.\n"
	tests := []struct {
		name   string
		change func(request *Request)
		check  func(t *testing.T, err error)
	}{
		{"a copy mounted from something else", func(request *Request) {
			request.Files[0].MountedSHA256 = workspace.ContentSHA256([]byte("another version"))
		}, func(t *testing.T, err error) {
			var moved *BaseMoved
			if !errors.As(err, &moved) || !strings.Contains(err.Error(), ".claude/skills/review/SKILL.md") {
				t.Fatalf("want BaseMoved naming the copy, got %v", err)
			}
		}},
		{"a copy that was not edited", func(request *Request) {
			request.Files[0].Content = []byte(skillV1)
		}, func(t *testing.T, err error) {
			if err == nil || !strings.Contains(err.Error(), "no edit to propose") {
				t.Fatalf("got %v", err)
			}
		}},
		{"a branch name git would read as an option", func(request *Request) {
			request.Branch = "--force"
		}, func(t *testing.T, err error) {
			if err == nil || !strings.Contains(err.Error(), "not a name a branch can have") {
				t.Fatalf("got %v", err)
			}
		}},
		{"a path outside the source", func(request *Request) {
			request.Files[0].SourcePath = "../outside.md"
		}, func(t *testing.T, err error) {
			if err == nil || !strings.Contains(err.Error(), "inside the source") {
				t.Fatalf("got %v", err)
			}
		}},
		{"a path in git's own folder", func(request *Request) {
			request.Files[0].SourcePath = ".git/hooks/pre-commit"
		}, func(t *testing.T, err error) {
			if err == nil || !strings.Contains(err.Error(), "inside the source") {
				t.Fatalf("got %v", err)
			}
		}},
		{"nothing", func(request *Request) {
			request.Files = nil
		}, func(t *testing.T, err error) {
			if err == nil {
				t.Fatal("an empty proposal made a branch")
			}
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir, base := sourceRepo(t)
			req := request(dir, base, edit(edited))
			test.change(&req)
			_, err := Branch(context.Background(), req)
			test.check(t, err)
			if branches := gitIn(t, dir, "branch", "--format=%(refname:short)"); branches != "main" {
				t.Fatalf("a refused proposal left a branch: %q", branches)
			}
			if trees := gitIn(t, dir, "worktree", "list"); strings.Count(trees, "\n") != 0 {
				t.Fatalf("a refused proposal left a worktree:\n%s", trees)
			}
		})
	}
}

func TestANamedBranchThatHoldsSomethingElseIsNotReused(t *testing.T) {
	dir, base := sourceRepo(t)
	gitIn(t, dir, "branch", "fix-review", base)
	req := request(dir, base, edit(skillV1+"2. Run the tests.\n"))
	req.Branch = "fix-review"
	_, err := Branch(context.Background(), req)
	var taken *BranchTaken
	if !errors.As(err, &taken) {
		t.Fatalf("want BranchTaken, got %v", err)
	}
	if at := gitIn(t, dir, "rev-parse", "fix-review"); at != base {
		t.Fatal("the branch that was in the way was moved")
	}
}

func TestALinkInTheSourceIsReplacedNotWrittenThrough(t *testing.T) {
	dir, _ := sourceRepo(t)
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("outside\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "rules", "linked.md")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "a link")
	base := gitIn(t, dir, "rev-parse", "HEAD")

	req := request(dir, base, []File{{ProjectPath: ".claude/rules/linked.md", SourcePath: "rules/linked.md", Content: []byte("edited\n")}})
	if _, err := Branch(context.Background(), req); err != nil {
		t.Fatalf("Branch: %v", err)
	}
	if content, _ := os.ReadFile(outside); string(content) != "outside\n" {
		t.Fatalf("the edit was written through the link, to a file outside the source: %q", content)
	}
}

func TestDefaultBranchIsTheSameForTheSameEdit(t *testing.T) {
	first := DefaultBranch("abc", edit("one"))
	if first != DefaultBranch("abc", edit("one")) {
		t.Fatal("the same edit got two names")
	}
	if first == DefaultBranch("abc", edit("two")) || first == DefaultBranch("abd", edit("one")) {
		t.Fatal("two different edits got one name")
	}
}
