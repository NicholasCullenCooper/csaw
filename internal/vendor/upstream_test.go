package vendor

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
)

// upstreamRepo makes someone else's repository with one skill on its
// default branch, trunk, and returns its folder.
func upstreamRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	upstream := filepath.Join(t.TempDir(), "upstream")
	if err := os.MkdirAll(upstream, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, upstream, "init", "-q")
	runGit(t, upstream, "checkout", "-q", "-B", "trunk")
	commitUpstream(t, upstream, "one")
	return upstream
}

// commitUpstream gives the skill new content on the branch checked out.
func commitUpstream(t *testing.T, upstream string, content string) {
	t.Helper()
	path := filepath.Join(upstream, "skills", "pdf", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, upstream, "add", "-A")
	runGit(t, upstream, "commit", "-q", "-m", content)
}

func headOf(t *testing.T, dir string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

func vendored(t *testing.T, registry string, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(registry, "vendor", name, "skills", "pdf", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// A second sync resolved its ref in csaw's cache of the repository, whose
// own HEAD and branches stay where the first sync left them. A vendor with
// no ref, or one that names the default branch, stayed at the commit of
// the first sync on a machine for ever, with csaw vendor audit reporting
// that upstream had moved; a ref naming any other branch did not sync at
// all.
func TestSyncFollowsWhatUpstreamHasNow(t *testing.T) {
	upstream := upstreamRepo(t)
	first := headOf(t, upstream)
	runGit(t, upstream, "tag", "v1")
	runGit(t, upstream, "checkout", "-q", "-b", "dev")
	commitUpstream(t, upstream, "dev one")
	runGit(t, upstream, "checkout", "-q", "trunk")

	registry, cache := t.TempDir(), t.TempDir()
	ctx := context.Background()
	decls := []Declaration{
		{Name: "plain", URL: upstream},
		{Name: "bybranch", URL: upstream, Ref: "trunk"},
		{Name: "bydev", URL: upstream, Ref: "dev"},
		{Name: "bytag", URL: upstream, Ref: "v1"},
		{Name: "bycommit", URL: upstream, Ref: first},
	}
	for _, decl := range decls {
		if err := AddDeclaration(registry, decl); err != nil {
			t.Fatal(err)
		}
		res, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, false)
		if err != nil {
			t.Fatalf("first sync of %s: %v", decl.Name, err)
		}
		if res.Previous != "" {
			t.Errorf("%s: Previous = %q on a first sync", decl.Name, res.Previous)
		}
	}
	if got := vendored(t, registry, "bydev"); got != "dev one" {
		t.Errorf("bydev holds %q, want the dev branch's file", got)
	}

	// Upstream moves both branches.
	commitUpstream(t, upstream, "two")
	second := headOf(t, upstream)
	runGit(t, upstream, "checkout", "-q", "dev")
	commitUpstream(t, upstream, "dev two")
	runGit(t, upstream, "checkout", "-q", "trunk")

	want := map[string]string{"plain": "two", "bybranch": "two", "bydev": "dev two", "bytag": "one", "bycommit": "one"}
	for _, decl := range decls {
		res, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, false)
		if err != nil {
			t.Fatalf("second sync of %s: %v", decl.Name, err)
		}
		if got := vendored(t, registry, decl.Name); got != want[decl.Name] {
			t.Errorf("%s holds %q after upstream moved, want %q", decl.Name, got, want[decl.Name])
		}
		moved := want[decl.Name] != "one"
		if moved && (res.Previous == "" || res.Previous == res.RefResolved) {
			t.Errorf("%s: Previous = %q, RefResolved = %q; the sync moved it", decl.Name, res.Previous, res.RefResolved)
		}
		if !moved && res.Previous != res.RefResolved {
			t.Errorf("%s: moved from %q to %q, and its ref names one commit", decl.Name, res.Previous, res.RefResolved)
		}
	}
	lf, err := LoadLockfile(registry)
	if err != nil {
		t.Fatal(err)
	}
	if got := lf.Vendors["plain"].RefResolved; got != second {
		t.Errorf("plain is locked at %s, want upstream's head %s", got, second)
	}

	// With every vendor where upstream is, the audit has nothing to say:
	// about the branches, and about the commit, which cannot move.
	findings, err := Audit(ctx, git.ExecGit{}, registry, cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings.UpstreamDrift) != 0 {
		t.Errorf("upstream drift after a sync: %+v", findings.UpstreamDrift)
	}
}

// git refuses to move a tag it already has unless told to, and a fetch
// that refuses fails. One tag moved upstream made every later sync of that
// repository fail on this machine.
func TestSyncTakesATagUpstreamMoved(t *testing.T) {
	upstream := upstreamRepo(t)
	runGit(t, upstream, "tag", "v1")
	registry, cache := t.TempDir(), t.TempDir()
	ctx := context.Background()
	decl := Declaration{Name: "tagged", URL: upstream, Ref: "v1"}
	if _, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, false); err != nil {
		t.Fatal(err)
	}

	commitUpstream(t, upstream, "two")
	runGit(t, upstream, "tag", "-f", "v1")
	res, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, false)
	if err != nil {
		t.Fatalf("sync after the tag moved: %v", err)
	}
	if got := vendored(t, registry, "tagged"); got != "two" {
		t.Errorf("vendored file = %q, want what the tag names now", got)
	}
	if res.Previous == res.RefResolved {
		t.Errorf("the sync should say the vendor moved: %+v", res)
	}
}

func TestSyncSaysWhenUpstreamHasNoSuchRef(t *testing.T) {
	upstream := upstreamRepo(t)
	registry, cache := t.TempDir(), t.TempDir()
	_, err := Sync(context.Background(), git.ExecGit{}, Declaration{Name: "gone", URL: upstream, Ref: "no-such-branch"}, registry, cache, false)
	if err == nil || !strings.Contains(err.Error(), `has no branch, tag, or commit "no-such-branch"`) {
		t.Fatalf("Sync() error = %v", err)
	}
}

// A sync empties vendor/<name>/ before it copies. It stopped for an edit
// to a vendored file and not for a file added beside them, nor for a
// folder of that name the source had before the vendor was declared.
func TestSyncLeavesFilesItDidNotPutThere(t *testing.T) {
	upstream := upstreamRepo(t)
	ctx := context.Background()

	t.Run("a folder that was there before the vendor", func(t *testing.T) {
		registry, cache := t.TempDir(), t.TempDir()
		kept := filepath.Join(registry, "vendor", "acme", "keep.txt")
		if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(kept, []byte("not csaw's"), 0o644); err != nil {
			t.Fatal(err)
		}
		decl := Declaration{Name: "acme", URL: upstream}
		_, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, false)
		if err == nil || !strings.Contains(err.Error(), "did not put there") || !strings.Contains(err.Error(), "keep.txt") {
			t.Fatalf("Sync() error = %v, want the folder left and the file named", err)
		}
		if content, _ := os.ReadFile(kept); string(content) != "not csaw's" {
			t.Fatalf("the file was lost: %q", content)
		}
		if _, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, true); err != nil {
			t.Fatalf("Sync with force: %v", err)
		}
		if _, err := os.Stat(kept); !os.IsNotExist(err) {
			t.Errorf("with force the folder is emptied (stat error = %v)", err)
		}
	})

	t.Run("a file added beside the vendored ones", func(t *testing.T) {
		registry, cache := t.TempDir(), t.TempDir()
		decl := Declaration{Name: "community", URL: upstream}
		if _, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, false); err != nil {
			t.Fatal(err)
		}
		mine := filepath.Join(registry, "vendor", "community", "notes", "mine.md")
		if err := os.MkdirAll(filepath.Dir(mine), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mine, []byte("my notes"), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Sync(ctx, git.ExecGit{}, decl, registry, cache, false)
		if err == nil || !strings.Contains(err.Error(), "notes/mine.md") {
			t.Fatalf("Sync() error = %v, want the added file named", err)
		}
		if content, _ := os.ReadFile(mine); string(content) != "my notes" {
			t.Fatalf("the file was lost: %q", content)
		}
		strays, err := StrayFiles(registry, "community")
		if err != nil || len(strays) != 1 || strays[0] != "notes/mine.md" {
			t.Errorf("StrayFiles() = %v, %v", strays, err)
		}
	})
}

// The promotion log is append-only. A path promoted to twice was reported
// by the first promotion as edited, when it holds exactly what the second
// one put there.
func TestAuditReadsTheLastPromotionToAPath(t *testing.T) {
	upstream := upstreamRepo(t)
	other := filepath.Join(upstream, "skills", "web", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("web"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, upstream, "add", "-A")
	runGit(t, upstream, "commit", "-q", "-m", "web")

	registry, cache := t.TempDir(), t.TempDir()
	if _, err := Sync(context.Background(), git.ExecGit{}, Declaration{Name: "community", URL: upstream}, registry, cache, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Promote(registry, "community", "skills/pdf/SKILL.md", "skills/tool/SKILL.md", false); err != nil {
		t.Fatal(err)
	}
	if _, err := Promote(registry, "community", "skills/web/SKILL.md", "skills/tool/SKILL.md", true); err != nil {
		t.Fatal(err)
	}
	findings, err := Audit(context.Background(), nil, registry, cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(findings.PromotionDrift) != 0 {
		t.Errorf("promotion drift for a file that is as it was last promoted: %+v", findings.PromotionDrift)
	}
}

func TestDeclarationsComeInNameOrder(t *testing.T) {
	registry := t.TempDir()
	manifest := "vendors:\n"
	for _, name := range []string{"m", "z", "c", "x", "a", "q", "k", "b"} {
		manifest += "  " + name + ":\n    url: https://example.com/org/" + name + "\n"
	}
	if err := os.WriteFile(filepath.Join(registry, ManifestFileName), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	for attempt := 0; attempt < 5; attempt++ {
		decls, err := LoadDeclarations(registry)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, decl := range decls {
			names = append(names, decl.Name)
		}
		if got := strings.Join(names, ""); got != "abckmqxz" {
			t.Fatalf("declarations came as %q, want name order", got)
		}
	}
}
