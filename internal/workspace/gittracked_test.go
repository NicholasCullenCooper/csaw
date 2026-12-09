package workspace

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func trackedFixture(t *testing.T, tracked []string, untracked []string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	project := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = project
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=csaw test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=csaw test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	write := func(rel string) {
		t.Helper()
		path := filepath.Join(project, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(rel+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	for _, rel := range tracked {
		write(rel)
	}
	if len(tracked) > 0 {
		run("add", "-A")
		run("commit", "-q", "-m", "init")
	}
	for _, rel := range untracked {
		write(rel)
	}
	return project
}

func TestGitTrackedListsOnlyWhatGitTracks(t *testing.T) {
	project := trackedFixture(t,
		[]string{"AGENTS.md", ".claude/skills/review/SKILL.md"},
		[]string{"CLAUDE.md", ".claude/rules/go.md"})

	got := GitTracked(project, []string{"AGENTS.md", "CLAUDE.md", ".claude/rules/go.md", ".claude/skills/review/SKILL.md", "missing.md"})
	want := []string{".claude/skills/review/SKILL.md", "AGENTS.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GitTracked() = %v, want %v", got, want)
	}
	if got := GitTracked(project, nil); len(got) != 0 {
		t.Fatalf("GitTracked(nothing) = %v", got)
	}
}

// A mounted path is a name. Asking about "[b].md" must not report "b.md",
// which is what git would match if it read the name as a pattern.
func TestGitTrackedReadsPathsAsNamesNotPatterns(t *testing.T) {
	project := trackedFixture(t, []string{"b.md"}, []string{"[b].md"})
	if got := GitTracked(project, []string{"[b].md"}); len(got) != 0 {
		t.Fatalf("GitTracked() = %v, want nothing: [b].md is not tracked", got)
	}
	if got := GitTracked(project, []string{"b.md"}); !reflect.DeepEqual(got, []string{"b.md"}) {
		t.Fatalf("GitTracked() = %v, want b.md", got)
	}
}

// More paths than fit in one batch are all asked about.
func TestGitTrackedHandlesManyPaths(t *testing.T) {
	var tracked, all []string
	for i := 0; i < 230; i++ {
		rel := fmt.Sprintf(".claude/rules/r%03d.md", i)
		all = append(all, rel)
		if i%2 == 0 {
			tracked = append(tracked, rel)
		}
	}
	project := trackedFixture(t, tracked, nil)
	got := GitTracked(project, all)
	if !reflect.DeepEqual(got, tracked) {
		t.Fatalf("GitTracked() returned %d paths, want %d", len(got), len(tracked))
	}
}

func TestGitTrackedIsEmptyOutsideAGitCheckout(t *testing.T) {
	if got := GitTracked(t.TempDir(), []string{"AGENTS.md"}); len(got) != 0 {
		t.Fatalf("GitTracked() = %v, want nothing outside a git checkout", got)
	}
}
