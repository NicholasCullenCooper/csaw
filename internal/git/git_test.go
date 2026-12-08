package git

import (
	"context"
	"strings"
	"testing"
)

func TestCloneArgsTurnOffLineEndingConversion(t *testing.T) {
	got := strings.Join(CloneArgs("git@example.com:acme/ai-team.git", "team"), " ")
	want := "clone -c core.autocrlf=false -c core.eol=lf -- git@example.com:acme/ai-team.git team"
	if got != want {
		t.Fatalf("CloneArgs() = %q, want %q", got, want)
	}
}

// Go's own words for a missing git are `exec: "git": executable file not
// found in $PATH`, which reads as a fault in csaw.
func TestRunSaysWhenGitIsNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := ExecGit{}.Run(context.Background(), t.TempDir(), "status")
	if err == nil {
		t.Fatal("Run() found a git on an empty PATH")
	}
	for _, want := range []string{"git was not found", "install git"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error should say %q: %v", want, err)
		}
	}
}
