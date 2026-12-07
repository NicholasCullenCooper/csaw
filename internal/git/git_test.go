package git

import (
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
