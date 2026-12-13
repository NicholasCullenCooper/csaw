package vendor

import (
	"context"
	"os"
	"path/filepath"
	goruntime "runtime"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/scan"
)

// A vendored copy used to be written as a plain file whatever the upstream
// file was. Two things followed: a skill's scripts arrived unable to run,
// and the check that names an executable outside scripts/ could never
// name one, since it looks at the copy.
func TestSyncKeepsTheExecutableBitAndNamesAnExecutableOutsideScripts(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("Windows has no executable bit for a copy to keep")
	}
	root := t.TempDir()
	upstream := seedUpstream(t, filepath.Join(root, "upstream"), map[string]string{
		"skills/shell/SKILL.md":       "---\nname: shell\ndescription: Tidies the logs when asked\n---\n\nRun scripts/run.sh.\n",
		"skills/shell/scripts/run.sh": "#!/bin/sh\necho ok\n",
		"skills/shell/stray.sh":       "#!/bin/sh\necho stray\n",
	}, nil)
	for _, rel := range []string{"skills/shell/scripts/run.sh", "skills/shell/stray.sh"} {
		if err := os.Chmod(filepath.Join(upstream, filepath.FromSlash(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runGit(t, upstream, "add", "-A")
	runGit(t, upstream, "commit", "-q", "-m", "scripts that run")

	registry := filepath.Join(root, "registry")
	if err := os.MkdirAll(registry, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := AddDeclaration(registry, Declaration{Name: "community", URL: upstream}); err != nil {
		t.Fatal(err)
	}
	decls, err := LoadDeclarations(registry)
	if err != nil || len(decls) != 1 {
		t.Fatalf("LoadDeclarations() = %v, %v", decls, err)
	}
	result, err := Sync(context.Background(), git.ExecGit{}, decls[0], registry, filepath.Join(root, "cache"), false)
	if err != nil {
		t.Fatalf("Sync() error = %v", err)
	}

	vendored := filepath.Join(registry, "vendor", "community")
	executable := func(path string) bool {
		t.Helper()
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return info.Mode().Perm()&0o111 != 0
	}
	for rel, want := range map[string]bool{
		"skills/shell/scripts/run.sh": true,
		"skills/shell/stray.sh":       true,
		"skills/shell/SKILL.md":       false,
	} {
		if got := executable(filepath.Join(vendored, filepath.FromSlash(rel))); got != want {
			t.Errorf("vendored %s executable = %v, want %v", rel, got, want)
		}
	}

	named := map[string]bool{}
	for _, finding := range result.Findings {
		if finding.Check == scan.CheckExecutable {
			named[finding.Path] = true
		}
	}
	if !named["skills/shell/stray.sh"] {
		t.Errorf("the sync did not name the executable outside scripts/: %+v", result.Findings)
	}
	if named["skills/shell/scripts/run.sh"] {
		t.Errorf("the sync named an executable that is under scripts/: %+v", result.Findings)
	}

	// A promoted script has to run where the source's users mount it.
	if _, err := Promote(registry, "community", "skills/shell/scripts/run.sh", "skills/shell/scripts/run.sh", false); err != nil {
		t.Fatalf("Promote() error = %v", err)
	}
	if !executable(filepath.Join(registry, "skills", "shell", "scripts", "run.sh")) {
		t.Error("the promoted script is not executable")
	}
	if _, err := Promote(registry, "community", "skills/shell/SKILL.md", "skills/shell/SKILL.md", false); err != nil {
		t.Fatalf("Promote() error = %v", err)
	}
	if executable(filepath.Join(registry, "skills", "shell", "SKILL.md")) {
		t.Error("a promoted file that was not executable became so")
	}
}
