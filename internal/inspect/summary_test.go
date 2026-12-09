package inspect

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// A config written by an earlier csaw may hold a password in a source's
// URL. What csaw prints about the source leaves it out.
func TestRenderSourceDetailsLeavesCredentialsOut(t *testing.T) {
	paths := runtime.BuildPaths(filepath.Join(t.TempDir(), ".csaw"))
	source := sources.Source{Name: "team", Kind: sources.KindRemote, URL: "https://dev:s3cret@git.example.com/org/team.git"}

	details, err := RenderSourceDetails(source, paths)
	if err != nil {
		t.Fatalf("RenderSourceDetails() error = %v", err)
	}
	if strings.Contains(details, "s3cret") {
		t.Fatalf("the password is printed:\n%s", details)
	}
	if !strings.Contains(details, "https://git.example.com/org/team.git") {
		t.Fatalf("the repository should still be named:\n%s", details)
	}
}
