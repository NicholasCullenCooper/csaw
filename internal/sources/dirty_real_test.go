package sources

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	gitexec "github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

// With git itself, not a stand-in that hands back text git never trimmed:
// the first changed file in a source used to be listed without its first
// letter, AGENTS.md as GENTS.md.
func TestDirtyFilesNamesTheFirstChangedFileWhole(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	dir := filepath.Join(root, "team")
	if err := os.MkdirAll(filepath.Join(dir, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(rel string, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(rel)), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("AGENTS.md", "instructions\n")
	write("rules/one.md", "rule\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-q", "-m", "seed")
	write("AGENTS.md", "instructions, edited\n")
	write("rules/one.md", "rule, edited\n")

	manager := Manager{Paths: paths, Git: gitexec.ExecGit{}}
	if err := manager.Add(Source{Name: "team", Kind: KindLocal, Path: dir}); err != nil {
		t.Fatal(err)
	}
	files, err := manager.DirtyFiles(context.Background(), "team")
	if err != nil {
		t.Fatal(err)
	}
	want := []DirtyFile{{Path: "AGENTS.md", Status: "M"}, {Path: "rules/one.md", Status: "M"}}
	if len(files) != len(want) {
		t.Fatalf("DirtyFiles() = %v, want %v", files, want)
	}
	for i := range want {
		if files[i] != want[i] {
			t.Errorf("DirtyFiles()[%d] = %+v, want %+v", i, files[i], want[i])
		}
	}
}
