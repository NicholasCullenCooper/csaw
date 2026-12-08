package sources

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func TestNewSource(t *testing.T) {
	local, err := NewSource("personal", ".")
	if err != nil {
		t.Fatalf("NewSource local returned error: %v", err)
	}
	if local.Kind != KindLocal {
		t.Fatalf("local kind = %q, want %q", local.Kind, KindLocal)
	}

	remote, err := NewSource("acme", "git@github.com:acme/registry.git")
	if err != nil {
		t.Fatalf("NewSource remote returned error: %v", err)
	}
	if remote.Kind != KindRemote {
		t.Fatalf("remote kind = %q, want %q", remote.Kind, KindRemote)
	}
}

func TestCheckoutPath(t *testing.T) {
	paths := runtime.BuildPaths(filepath.Join(string(filepath.Separator), "tmp", "csaw"))
	source := Source{Name: "team", Kind: KindRemote}
	if got, want := source.CheckoutPath(paths), filepath.Join(paths.Sources, "team"); got != want {
		t.Fatalf("CheckoutPath() = %q, want %q", got, want)
	}
}

func TestExpandUserHome(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir() error = %v", err)
	}

	got, err := expandUserHome("~/registry")
	if err != nil {
		t.Fatalf("expandUserHome() error = %v", err)
	}

	want := filepath.Join(home, "registry")
	if got != want {
		t.Fatalf("expandUserHome() = %q, want %q", got, want)
	}
}

// A bare repository has no files where it is, so it cannot be a source
// that is read in place. Registered as one it held no profile, and a mount
// from it failed with "unknown profile" and no word of why.
func TestNewSourceRefusesABareRepositoryAsAFolder(t *testing.T) {
	root := t.TempDir()
	mk := func(parts ...string) string {
		t.Helper()
		dir := filepath.Join(append([]string{root}, parts...)...)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	bare := mk("team.git")
	mk("team.git", "objects")
	mk("team.git", "refs")
	if err := os.WriteFile(filepath.Join(bare, "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := NewSource("team", bare)
	if err == nil {
		t.Fatal("a bare repository was registered as a folder")
	}
	for _, want := range []string{"bare git repository", "csaw source add team file://" + filepath.ToSlash(bare)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should hold %q: %v", want, err)
		}
	}
	// The URL it names is taken as a repository to clone.
	source, err := NewSource("team", "file://"+filepath.ToSlash(bare))
	if err != nil || source.Kind != KindRemote {
		t.Fatalf("NewSource(file URL) = %#v, err %v", source, err)
	}

	// Folders that only look a little like one are still folders: an
	// ordinary checkout, a source that keeps a file called HEAD, and one
	// with folders called objects and refs.
	checkout := mk("checkout")
	mk("checkout", ".git", "objects")
	mk("checkout", "objects")
	mk("checkout", "refs")
	os.WriteFile(filepath.Join(checkout, "HEAD"), []byte("x"), 0o644)
	headOnly := mk("head-only")
	os.WriteFile(filepath.Join(headOnly, "HEAD"), []byte("x"), 0o644)
	folders := mk("folders")
	mk("folders", "objects")
	mk("folders", "refs")
	mk("folders", "HEAD")
	for _, dir := range []string{checkout, headOnly, folders, mk("empty"), filepath.Join(root, "not-there-yet")} {
		source, err := NewSource("team", dir)
		if err != nil || source.Kind != KindLocal || source.Path != dir {
			t.Errorf("NewSource(%s) = %#v, err %v; want a local source", filepath.Base(dir), source, err)
		}
	}
}

// The URL goes into a command the user is told to run, so it has to be one
// word to a shell and the same folder to git, which reads %xx in a URL as
// the character it stands for.
func TestFileURL(t *testing.T) {
	cases := []struct{ path, want string }{
		{"/srv/git/team.git", "file:///srv/git/team.git"},
		{"/srv/shared disk/team.git", "file:///srv/shared%20disk/team.git"},
		{"/srv/100%/team.git", "file:///srv/100%25/team.git"},
		{"/srv/a&b;c/$HOME/team's.git", "file:///srv/a%26b%3Bc/%24HOME/team%27s.git"},
		{"/srv/équipe/team.git", "file:///srv/%C3%A9quipe/team.git"},
		{"C:/srv/TEAM~1/team.git", "file://C:/srv/TEAM~1/team.git"},
	}
	for _, tc := range cases {
		if got := fileURL(tc.path); got != tc.want {
			t.Errorf("fileURL(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}
