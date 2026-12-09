package lock

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

const someCommit = "0123456789abcdef0123456789abcdef01234567"

func validLock() File {
	return File{
		Version: Version,
		Tools:   []string{"claude"},
		Sources: []SourceLock{
			{Name: "team", Kind: "remote", URL: "git@example.com:org/ai-team.git", RefRequested: "v2", RefResolved: someCommit},
			{Name: "notes", Kind: "local"},
		},
		Entries: []EntryLock{
			{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h1"},
			{Path: ".claude/rules/go.md", Source: "notes", SourcePath: "rules/go.md", Mode: "copy", ContentSHA256: "h2"},
		},
	}
}

func TestValidateAcceptsWhatCsawWrites(t *testing.T) {
	if err := Validate(validLock()); err != nil {
		t.Fatalf("Validate() = %v, want nil", err)
	}
}

// A lock is read from the project, which may be a branch someone else
// wrote. Each case here is a value that would otherwise reach git or the
// filesystem and do something the lock's reader did not ask for.
func TestValidateRefusesValuesCsawMustNotActOn(t *testing.T) {
	cases := []struct {
		name   string
		change func(*File)
		want   string
	}{
		{"a commit git would read as an option", func(f *File) { f.Sources[0].RefResolved = "--upload-pack=touch x;" }, "not a full commit id"},
		{"a branch name where a commit belongs", func(f *File) { f.Sources[0].RefResolved = "main" }, "not a full commit id"},
		{"a source name that climbs out of the sources folder", func(f *File) { f.Sources[0].Name = "../../outside"; f.Entries[0].Source = "../../outside" }, "invalid source name"},
		{"a source named ..", func(f *File) { f.Sources[0].Name = ".."; f.Entries[0].Source = ".." }, "invalid source name"},
		{"a URL git would read as an option", func(f *File) { f.Sources[0].URL = "--upload-pack=touch x" }, "invalid source URL"},
		{"a ref git would read as an option", func(f *File) { f.Sources[0].RefRequested = "--detach" }, "invalid ref"},
		{"a password in a URL", func(f *File) { f.Sources[0].URL = "https://alice:s3cret@example.com/org/ai-team.git" }, "holds a password"},
		{"a source described twice", func(f *File) { f.Sources = append(f.Sources, f.Sources[0]) }, "described twice"},
		{"a source no file comes from", func(f *File) {
			f.Sources = append(f.Sources, SourceLock{Name: "extra", Kind: "remote", URL: "git@example.com:other/repo.git", RefResolved: someCommit})
		}, "no file comes from it"},
		{"a project path that leaves the project", func(f *File) { f.Entries[0].Path = "../outside/AGENTS.md" }, "leaves the directory"},
		{"an absolute project path", func(f *File) { f.Entries[0].Path = "/etc/AGENTS.md" }, "leaves the directory"},
		{"a drive-letter path", func(f *File) { f.Entries[0].Path = `C:\Users\AGENTS.md` }, "leaves the directory"},
		{"a source path that leaves the source", func(f *File) { f.Entries[0].SourcePath = `rules\..\..\secrets.md` }, "leaves the directory"},
		{"a project path inside git's directory", func(f *File) { f.Entries[0].Path = ".git/hooks/pre-commit" }, "git's own directory"},
		{"git's directory under another spelling", func(f *File) { f.Entries[0].Path = ".GIT/hooks/pre-commit" }, "git's own directory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := validLock()
			file.Sources = append([]SourceLock(nil), file.Sources...)
			file.Entries = append([]EntryLock(nil), file.Entries...)
			tc.change(&file)
			err := Validate(file)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want an error containing %q", err, tc.want)
			}
		})
	}
}

// The lock is meant to be committed, so a token someone put in a clone URL
// must not travel into it.
func TestSourceInfosRecordsURLsWithoutCredentials(t *testing.T) {
	project := newGitProject(t)
	root := t.TempDir()
	local := filepath.Join(root, "ai-team")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, local, "init", "-q")
	mustGit(t, local, "remote", "add", "origin", "https://alice:s3cret@example.com/org/ai-team.git")

	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	manager := sources.Manager{Paths: paths, Git: git.ExecGit{}}
	if err := manager.Add(sources.Source{Name: "mine", Kind: sources.KindLocal, Path: local}); err != nil {
		t.Fatal(err)
	}
	// csaw no longer takes a URL that holds a password. A config written
	// by an earlier csaw, or by hand, may still hold one.
	cfg, err := manager.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sources = append(cfg.Sources, sources.Source{Name: "team", Kind: sources.KindRemote, URL: "https://x-access-token:tok123@example.com/org/shared.git"})
	if err := manager.Save(cfg); err != nil {
		t.Fatal(err)
	}

	infos, err := SourceInfos(context.Background(), git.ExecGit{}, paths, project)
	if err != nil {
		t.Fatalf("SourceInfos() error = %v", err)
	}
	if got, want := infos["mine"].URL, "https://example.com/org/ai-team.git"; got != want {
		t.Errorf("local clone URL = %q, want %q", got, want)
	}
	if got, want := infos["team"].URL, "https://example.com/org/shared.git"; got != want {
		t.Errorf("remote source URL = %q, want %q", got, want)
	}
}

// A source that is a folder inside a larger repository has no remote or
// commit of its own. Recording the larger repository's would send a
// teammate to clone the wrong thing and look for files at the wrong paths.
func TestSourceInfosDoesNotTakeAnEnclosingRepositoryForTheSource(t *testing.T) {
	project := newGitProject(t)
	root := t.TempDir()
	dotfiles := filepath.Join(root, "dotfiles")
	nested := filepath.Join(dotfiles, "ai")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dotfiles, "init", "-q")
	mustGit(t, dotfiles, "remote", "add", "origin", "git@example.com:me/dotfiles.git")
	if err := os.WriteFile(filepath.Join(nested, "AGENTS.md"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dotfiles, "add", "-A")
	mustGit(t, dotfiles, "-c", "user.name=csaw test", "-c", "user.email=test@example.com", "commit", "-q", "-m", "seed")

	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	manager := sources.Manager{Paths: paths, Git: git.ExecGit{}}
	if err := manager.Add(sources.Source{Name: "ai", Kind: sources.KindLocal, Path: nested}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Add(sources.Source{Name: "dotfiles", Kind: sources.KindLocal, Path: dotfiles}); err != nil {
		t.Fatal(err)
	}

	infos, err := SourceInfos(context.Background(), git.ExecGit{}, paths, project)
	if err != nil {
		t.Fatalf("SourceInfos() error = %v", err)
	}
	if got := infos["ai"]; got.URL != "" || got.RefResolved != "" {
		t.Errorf("nested folder recorded URL %q and commit %q, want neither", got.URL, got.RefResolved)
	}
	// The repository itself, registered at its top, is still recorded.
	if got := infos["dotfiles"]; got.URL != "git@example.com:me/dotfiles.git" || !sources.IsCommitID(got.RefResolved) {
		t.Errorf("repository top recorded URL %q and commit %q, want its origin and HEAD", got.URL, got.RefResolved)
	}
}
