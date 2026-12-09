package fork

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

func TestFork(t *testing.T) {
	root := t.TempDir()
	teamDir := filepath.Join(root, "team")
	personalDir := filepath.Join(root, "personal")

	if err := os.MkdirAll(filepath.Join(teamDir, "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(personalDir, 0o755); err != nil {
		t.Fatal(err)
	}

	sourceFile := filepath.Join(teamDir, "agents", "base.md")
	if err := os.WriteFile(sourceFile, []byte("team rules"), 0o644); err != nil {
		t.Fatal(err)
	}

	catalog := []sources.CatalogSource{
		{Name: "team", Root: teamDir},
		{Name: "personal", Root: personalDir},
	}

	result, err := Fork("team/agents/base.md", "personal", catalog, nil)
	if err != nil {
		t.Fatalf("Fork() error = %v", err)
	}

	if result.FromSource != "team" || result.IntoSource != "personal" {
		t.Fatalf("unexpected result: %+v", result)
	}

	content, err := os.ReadFile(filepath.Join(personalDir, "agents", "base.md"))
	if err != nil {
		t.Fatalf("forked file not found: %v", err)
	}
	if string(content) != "team rules" {
		t.Fatalf("content = %q, want %q", string(content), "team rules")
	}
}

func TestForkMissingSource(t *testing.T) {
	catalog := []sources.CatalogSource{
		{Name: "personal", Root: t.TempDir()},
	}

	_, err := Fork("nonexistent/agents/base.md", "personal", catalog, nil)
	if err == nil {
		t.Fatal("expected error for missing source")
	}
}

func TestForkMissingFile(t *testing.T) {
	catalog := []sources.CatalogSource{
		{Name: "team", Root: t.TempDir()},
		{Name: "personal", Root: t.TempDir()},
	}

	_, err := Fork("team/agents/missing.md", "personal", catalog, nil)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestForkSameSource(t *testing.T) {
	catalog := []sources.CatalogSource{
		{Name: "team", Root: t.TempDir()},
	}

	_, err := Fork("team/agents/base.md", "team", catalog, nil)
	if err == nil {
		t.Fatal("expected error when source == target")
	}
}

func TestForkProtectedRefused(t *testing.T) {
	root := t.TempDir()
	teamDir := filepath.Join(root, "team")
	personalDir := filepath.Join(root, "personal")

	os.MkdirAll(filepath.Join(teamDir, "agents"), 0o755)
	os.MkdirAll(personalDir, 0o755)
	os.WriteFile(filepath.Join(teamDir, "agents", "base.md"), []byte("x"), 0o644)

	catalog := []sources.CatalogSource{
		{Name: "team", Root: teamDir},
		{Name: "personal", Root: personalDir},
	}
	protected := map[string]bool{"team/agents/base.md": true}

	_, err := Fork("team/agents/base.md", "personal", catalog, protected)
	if err == nil {
		t.Fatal("expected fork to be refused for protected file")
	}
}

// Both ends of a fork are repositories other people can push to. The file
// must be the source's own, and the copy must land inside the target.
func TestForkStaysInsideBothSources(t *testing.T) {
	root := t.TempDir()
	team := filepath.Join(root, "team")
	personal := filepath.Join(root, "personal")
	outside := filepath.Join(root, "outside")
	secret := filepath.Join(outside, "id_key")
	for _, dir := range []string{filepath.Join(team, "rules"), personal, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(secret, []byte("a private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(team, "rules", "go.md"), []byte("rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog := []sources.CatalogSource{{Name: "team", Root: team}, {Name: "personal", Root: personal}}

	// A path that climbs out of the source, or into its git directory.
	for _, path := range []string{"team/../outside/id_key", "team/.git/config"} {
		if _, err := Fork(path, "personal", catalog, nil); err == nil || !strings.Contains(err.Error(), "not a path inside a source") {
			t.Fatalf("Fork(%q) = %v, want it refused", path, err)
		}
	}

	// A file that is a link to something outside its source.
	if err := os.Symlink(secret, filepath.Join(team, "rules", "notes.md")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	if _, err := Fork("team/rules/notes.md", "personal", catalog, nil); err == nil || !strings.Contains(err.Error(), "outside source") {
		t.Fatalf("Fork() = %v, want the link refused", err)
	}
	if _, err := os.Lstat(filepath.Join(personal, "rules", "notes.md")); err == nil {
		t.Fatal("content from outside the source was copied into the target")
	}

	// A target folder that is a link out of the target source.
	if err := os.Symlink(outside, filepath.Join(personal, "rules")); err != nil {
		t.Fatal(err)
	}
	if _, err := Fork("team/rules/go.md", "personal", catalog, nil); err == nil || !strings.Contains(err.Error(), "outside the source") {
		t.Fatalf("Fork() = %v, want the linked target folder refused", err)
	}
	if _, err := os.Lstat(filepath.Join(outside, "go.md")); err == nil {
		t.Fatal("the fork was written outside the target source")
	}

	// A target file that is a link: not written through, and not replaced
	// either, since whatever is in the target source is left as it is.
	if err := os.Remove(filepath.Join(personal, "rules")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(personal, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(personal, "rules", "go.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := Fork("team/rules/go.md", "personal", catalog, nil); err == nil || !strings.Contains(err.Error(), "will not write over") {
		t.Fatalf("Fork() = %v, want the link at the target left alone", err)
	}
	if got, _ := os.ReadFile(secret); string(got) != "a private key" {
		t.Fatalf("the fork was written through the link: %q", got)
	}
	if info, err := os.Lstat(filepath.Join(personal, "rules", "go.md")); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link at the target was replaced (%v)", err)
	}
}

// A fork lands in a source of the reader's own. A file that is already
// there is theirs: an earlier fork with their edits in it, or a file of the
// same name they wrote, committed or not. It used to be written over
// without a word.
func TestForkDoesNotWriteOverAFileTheTargetAlreadyHas(t *testing.T) {
	root := t.TempDir()
	team := filepath.Join(root, "team")
	personal := filepath.Join(root, "personal")
	for dir, content := range map[string]string{team: "the team's rule", personal: "my own rule, not committed"} {
		if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "rules", "go.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	catalog := []sources.CatalogSource{{Name: "team", Root: team}, {Name: "personal", Root: personal}}
	mine := filepath.Join(personal, "rules", "go.md")

	_, err := Fork("team/rules/go.md", "personal", catalog, nil)
	if err == nil {
		t.Fatal("Fork() wrote over a file the target source already had")
	}
	for _, want := range []string{`source "personal" already has rules/go.md`, "does not write over a file of yours", "remove " + mine} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal should say %q: %v", want, err)
		}
	}
	if got, _ := os.ReadFile(mine); string(got) != "my own rule, not committed" {
		t.Fatalf("the target's file is now %q", got)
	}

	// The same bytes already there: nothing to do, and no error.
	if err := os.WriteFile(mine, []byte("the team's rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	result, err := Fork("team/rules/go.md", "personal", catalog, nil)
	if err != nil || !result.Unchanged {
		t.Fatalf("Fork() = %+v, %v, want it to find the same file already there", result, err)
	}

	// Removed, as the refusal says to: the fork goes in.
	if err := os.Remove(mine); err != nil {
		t.Fatal(err)
	}
	result, err = Fork("team/rules/go.md", "personal", catalog, nil)
	if err != nil || result.Unchanged {
		t.Fatalf("Fork() = %+v, %v, want the file written", result, err)
	}
	if got, _ := os.ReadFile(mine); string(got) != "the team's rule" {
		t.Fatalf("forked content = %q", got)
	}
}

// ForkContent takes the bytes it is given, the mounted copy with its edits,
// and needs nothing of the source the file came from.
func TestForkContentTakesTheGivenBytes(t *testing.T) {
	root := t.TempDir()
	personal := filepath.Join(root, "personal")
	if err := os.MkdirAll(personal, 0o755); err != nil {
		t.Fatal(err)
	}
	catalog := []sources.CatalogSource{{Name: "personal", Root: personal}}

	result, err := ForkContent("team/rules/go.md", "personal", catalog, nil, []byte("the rule as edited in a project"))
	if err != nil {
		t.Fatalf("ForkContent() = %v", err)
	}
	if result.RelativePath != "rules/go.md" || result.IntoSource != "personal" {
		t.Fatalf("result = %+v", result)
	}
	if got, _ := os.ReadFile(filepath.Join(personal, "rules", "go.md")); string(got) != "the rule as edited in a project" {
		t.Fatalf("forked content = %q", got)
	}
	if _, err := ForkContent("team/rules/go.md", "personal", catalog, map[string]bool{"team/rules/go.md": true}, []byte("x")); err == nil || !strings.Contains(err.Error(), "protected") {
		t.Fatalf("ForkContent() of a protected file = %v, want it refused", err)
	}
	if _, err := ForkContent("team/../outside", "personal", catalog, nil, []byte("x")); err == nil {
		t.Fatal("ForkContent() took a path that leaves the source")
	}
}
