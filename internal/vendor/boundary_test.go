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

// These tests cover what a source's own files can make csaw do when it
// vendors. csaw.yml and vendor.lock.yaml are committed in the source, so
// whoever can push there writes them; the upstream being vendored is a
// stranger's repository. Neither may send a write, a delete, or a read
// outside the source, or hand git an option.

// refusingGit fails the test if csaw runs git at all.
type refusingGit struct{ t *testing.T }

func (g refusingGit) Run(_ context.Context, _ string, args ...string) (string, error) {
	g.t.Fatalf("git must not run for a declaration csaw refuses, got: git %s", strings.Join(args, " "))
	return "", nil
}

func writeManifest(t *testing.T, registry string, content string) {
	t.Helper()
	if err := os.MkdirAll(registry, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(registry, ManifestFileName), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDeclarationsCsawWillNotActOnAreRefused(t *testing.T) {
	cases := []struct {
		name string
		decl Declaration
		want string
	}{
		{"a ref git would read as an option", Declaration{Name: "community", URL: "https://example.com/org/skills", Ref: "--upload-pack=touch x;true"}, "invalid ref"},
		{"a ref that is a refspec", Declaration{Name: "community", URL: "https://example.com/org/skills", Ref: "main:refs/heads/x"}, "invalid ref"},
		{"a URL git would read as an option", Declaration{Name: "community", URL: "--upload-pack=touch x"}, "invalid source URL"},
		{"a URL that runs a command", Declaration{Name: "community", URL: "ext::sh -c touch% x"}, "invalid source URL"},
		{"a name that climbs out of vendor/", Declaration{Name: "../../precious", URL: "https://example.com/org/skills"}, "invalid vendor name"},
		{"a name that is the vendor folder's parent", Declaration{Name: "..", URL: "https://example.com/org/skills"}, "invalid vendor name"},
		{"a name with a separator", Declaration{Name: "a/b", URL: "https://example.com/org/skills"}, "invalid vendor name"},
		{"a hidden name", Declaration{Name: ".git", URL: "https://example.com/org/skills"}, "invalid vendor name"},
		// csaw.yml and vendor.lock.yaml are committed with the source.
		{"a URL that holds a password", Declaration{Name: "community", URL: "https://dev:s3cret@example.com/org/skills"}, "holds a password"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			registry := filepath.Join(root, "work", "registry")
			precious := filepath.Join(root, "precious")
			if err := os.MkdirAll(precious, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(precious, "thesis.txt"), []byte("years of work"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(registry, 0o755); err != nil {
				t.Fatal(err)
			}

			if err := tc.decl.Validate(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want an error containing %q", err, tc.want)
			}
			if err := AddDeclaration(registry, tc.decl); err == nil {
				t.Fatal("AddDeclaration() accepted it")
			}
			// As it would arrive in a source someone else wrote.
			manifest := "vendors:\n  \"" + tc.decl.Name + "\":\n    url: \"" + tc.decl.URL + "\"\n"
			if tc.decl.Ref != "" {
				manifest += "    ref: \"" + tc.decl.Ref + "\"\n"
			}
			writeManifest(t, registry, manifest)
			if _, err := LoadDeclarations(registry); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadDeclarations() = %v, want an error containing %q", err, tc.want)
			}
			// And handed straight to sync.
			if _, err := SyncWithOptions(context.Background(), refusingGit{t}, tc.decl, registry, filepath.Join(root, "cache"), SyncOptions{Force: true}); err == nil {
				t.Fatal("SyncWithOptions() accepted it")
			}
			if got, err := os.ReadFile(filepath.Join(precious, "thesis.txt")); err != nil || string(got) != "years of work" {
				t.Fatalf("a directory outside the source was touched: %q, %v", got, err)
			}
		})
	}
}

// vendor.lock.yaml names folders and files csaw hashes, walks, and copies.
func TestLockfileListingPathsOutsideTheSourceIsRefused(t *testing.T) {
	cases := map[string]string{
		"a vendor name that climbs out": "version: 1\nvendors:\n  \"../../precious\":\n    url: https://example.com/org/skills\n",
		"a file path that climbs out":   "version: 1\nvendors:\n  community:\n    url: https://example.com/org/skills\n    files:\n      \"../../../secret.txt\":\n        sha256: abc\n",
		"a promotion that climbs out":   "version: 1\nvendors: {}\npromotions:\n  - vendor: community\n    vendor_path: skills/x.md\n    promoted_to: ../../outside.md\n",
		"a path into git's directory":   "version: 1\nvendors:\n  community:\n    url: https://example.com/org/skills\n    files:\n      \".git/config\":\n        sha256: abc\n",
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			registry := t.TempDir()
			if err := os.WriteFile(filepath.Join(registry, LockfileName), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadLockfile(registry); err == nil || !strings.Contains(err.Error(), "csaw did not write that") {
				t.Fatalf("LoadLockfile() = %v, want it refused", err)
			}
			if _, err := Audit(context.Background(), nil, registry, filepath.Join(registry, "cache")); err == nil {
				t.Fatal("Audit() went ahead with a lockfile csaw did not write")
			}
		})
	}
}

// The vendor folder is emptied and refilled on every sync. If the source
// committed it as a link, that would happen wherever the link points.
func TestSyncRefusesAVendorFolderLinkedOutOfTheSource(t *testing.T) {
	root := t.TempDir()
	registry := filepath.Join(root, "registry")
	elsewhere := filepath.Join(root, "elsewhere")
	kept := filepath.Join(elsewhere, "community", "keep.txt")
	if err := os.MkdirAll(filepath.Dir(kept), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(kept, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(registry, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(registry, "vendor")); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}

	decl := Declaration{Name: "community", URL: "https://example.com/org/skills"}
	_, err := SyncWithOptions(context.Background(), refusingGit{t}, decl, registry, filepath.Join(root, "cache"), SyncOptions{Force: true})
	if err == nil || !strings.Contains(err.Error(), "outside the source") {
		t.Fatalf("SyncWithOptions() = %v, want the linked vendor folder refused", err)
	}
	if got, err := os.ReadFile(kept); err != nil || string(got) != "keep me" {
		t.Fatalf("a directory outside the source was emptied: %q, %v", got, err)
	}
}

// seedUpstream makes a repository to vendor from, with the given files and
// links, and returns its path.
func seedUpstream(t *testing.T, dir string, files map[string]string, links map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "init", "-q")
	for rel, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for rel, target := range links {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, full); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
	}
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "seed")
	return dir
}

// The upstream is a stranger's repository. A link in it to a file outside
// it must not have that file's content vendored, where it would pass the
// content checks and be promoted into the source.
func TestSyncDoesNotVendorThroughAnUpstreamLink(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "home", "id_key")
	if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secret, []byte("a private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(root, "registry")
	if err := os.MkdirAll(registry, 0o755); err != nil {
		t.Fatal(err)
	}
	upstream := seedUpstream(t, filepath.Join(root, "upstream"),
		map[string]string{"skills/x/SKILL.md": "---\nname: x\ndescription: d\n---\nbody\n"},
		map[string]string{
			"skills/x/reference.md": secret,     // out of the repository
			"skills/x/alias.md":     "SKILL.md", // inside it
			"skills/shared":         "x",        // a link to a folder
		})

	// Whether a link survives a clone is git's setting, not csaw's: with
	// core.symlinks off (common on Windows) git checks one out as a small
	// text file, and there is nothing left to follow. The test below this
	// one covers the copy step on its own, on every system.
	if strings.TrimSpace(gitConfig(t, upstream, "core.symlinks")) == "false" {
		t.Skip("git does not check out symlinks here")
	}

	decl := Declaration{Name: "community", URL: upstream}
	result, err := SyncWithOptions(context.Background(), git.ExecGit{}, decl, registry, filepath.Join(root, "cache"), SyncOptions{})
	if err != nil {
		t.Fatalf("SyncWithOptions() = %v", err)
	}

	vendored := filepath.Join(registry, "vendor", "community", "skills", "x")
	if _, err := os.Lstat(filepath.Join(vendored, "reference.md")); err == nil {
		content, _ := os.ReadFile(filepath.Join(vendored, "reference.md"))
		t.Fatalf("a file from outside the upstream was vendored: %q", content)
	}
	if got, err := os.ReadFile(filepath.Join(vendored, "alias.md")); err != nil || !strings.Contains(string(got), "name: x") {
		t.Fatalf("a link inside the upstream should be vendored as the file it points at: %q, %v", got, err)
	}
	if got := strings.Join(result.SkippedLinks, ","); got != "skills/shared,skills/x/reference.md" {
		t.Fatalf("SkippedLinks = %q, want the two links that were left out", got)
	}
	lf, err := LoadLockfile(registry)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lf.Vendors["community"].Files["skills/x/reference.md"]; ok {
		t.Fatal("the lockfile records the link that was left out")
	}
}

func gitConfig(t *testing.T, dir string, key string) string {
	t.Helper()
	cmd := exec.Command("git", "config", "--get", key)
	cmd.Dir = dir
	out, _ := cmd.Output() // unset is not an error here
	return string(out)
}

// The copy step by itself, on a checkout made by hand so it does not
// depend on how git checks out links.
func TestCollectAndCopyLeavesOutLinksThatLeaveTheCheckout(t *testing.T) {
	root := t.TempDir()
	checkout := filepath.Join(root, "cache", "abc")
	vendorDir := filepath.Join(root, "registry", "vendor", "community")
	secret := filepath.Join(root, "home", "id_key")
	for _, dir := range []string{filepath.Join(checkout, "skills", "x"), filepath.Dir(secret)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(secret, []byte("a private key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "skills", "x", "SKILL.md"), []byte("the skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{
		"skills/x/absolute.md": secret,
		"skills/x/climbing.md": filepath.Join("..", "..", "..", "..", "home", "id_key"),
		"skills/x/alias.md":    "SKILL.md",
		"skills/shared":        "x",
		"skills/x/dangling.md": "nowhere",
	} {
		if err := os.Symlink(target, filepath.Join(checkout, filepath.FromSlash(name))); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
	}

	files, skipped, err := collectAndCopy(checkout, vendorDir, nil, nil)
	if err != nil {
		t.Fatalf("collectAndCopy() = %v", err)
	}
	if got := strings.Join(skipped, ","); got != "skills/shared,skills/x/absolute.md,skills/x/climbing.md,skills/x/dangling.md" {
		t.Fatalf("skipped = %q", got)
	}
	if len(files) != 2 {
		t.Fatalf("vendored %d files, want the skill and the link to it: %v", len(files), files)
	}
	if got, err := os.ReadFile(filepath.Join(vendorDir, "skills", "x", "alias.md")); err != nil || string(got) != "the skill" {
		t.Fatalf("a link inside the checkout should be vendored as the file it points at: %q, %v", got, err)
	}
	err = filepath.WalkDir(vendorDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if content, readErr := os.ReadFile(path); readErr == nil && strings.Contains(string(content), "a private key") {
			t.Errorf("%s holds a file from outside the checkout", path)
		}
		if d.Type()&os.ModeSymlink != 0 {
			t.Errorf("%s is a link; vendored content is plain files", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The files csaw rewrites in a source used to be written to "<name>.tmp"
// first. A link committed under that name sent the content elsewhere.
func TestVendorFilesAreNotWrittenThroughAGuessableTemporaryName(t *testing.T) {
	root := t.TempDir()
	registry := filepath.Join(root, "registry")
	victim := filepath.Join(root, "victim.txt")
	if err := os.MkdirAll(registry, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{LockfileName + ".tmp", ManifestFileName + ".tmp"} {
		if err := os.Symlink(victim, filepath.Join(registry, name)); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
	}
	untouched := func(step string) {
		t.Helper()
		if got, err := os.ReadFile(victim); err != nil || string(got) != "keep me" {
			t.Fatalf("%s wrote through the link: %q, %v", step, got, err)
		}
	}

	if err := SaveLockfile(registry, &Lockfile{Vendors: map[string]VendorState{}}); err != nil {
		t.Fatal(err)
	}
	untouched("SaveLockfile")
	if err := AddDeclaration(registry, Declaration{Name: "community", URL: "https://example.com/org/skills"}); err != nil {
		t.Fatal(err)
	}
	untouched("AddDeclaration")
	if err := RemoveDeclaration(registry, "community"); err != nil {
		t.Fatal(err)
	}
	untouched("RemoveDeclaration")
}

// promoteFixture is a source with one vendored file recorded in its
// lockfile, ready to promote.
func promoteFixture(t *testing.T) (registry string, outside string) {
	t.Helper()
	root := t.TempDir()
	registry = filepath.Join(root, "registry")
	outside = filepath.Join(root, "outside")
	vendored := filepath.Join(registry, "vendor", "community", "skills", "x.md")
	for _, dir := range []string{filepath.Dir(vendored), outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(vendored, []byte("vendored skill"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, err := hashFile(vendored)
	if err != nil {
		t.Fatal(err)
	}
	lf := &Lockfile{Vendors: map[string]VendorState{"community": {
		URL:   "https://example.com/org/skills",
		Files: map[string]FileRecord{"skills/x.md": {SHA256: sum}, "skills/link.md": {SHA256: sum}},
	}}}
	if err := SaveLockfile(registry, lf); err != nil {
		t.Fatal(err)
	}
	return registry, outside
}

func TestPromoteStaysInsideTheSource(t *testing.T) {
	t.Run("the folder promoted into is a link out of the source", func(t *testing.T) {
		registry, outside := promoteFixture(t)
		if err := os.Symlink(outside, filepath.Join(registry, "skills")); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		if _, err := Promote(registry, "community", "skills/x.md", "skills/x.md", true); err == nil || !strings.Contains(err.Error(), "outside the source") {
			t.Fatalf("Promote() = %v, want it refused", err)
		}
		if entries, _ := os.ReadDir(outside); len(entries) != 0 {
			t.Fatalf("%d file(s) were written outside the source", len(entries))
		}
	})

	t.Run("the destination is a link to a file elsewhere", func(t *testing.T) {
		registry, outside := promoteFixture(t)
		victim := filepath.Join(outside, "victim.txt")
		if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(registry, "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(victim, filepath.Join(registry, "skills", "x.md")); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		if _, err := Promote(registry, "community", "skills/x.md", "skills/x.md", true); err != nil {
			t.Fatalf("Promote() = %v", err)
		}
		if got, _ := os.ReadFile(victim); string(got) != "keep me" {
			t.Fatalf("the promotion was written through the link: %q", got)
		}
		if got, _ := os.ReadFile(filepath.Join(registry, "skills", "x.md")); string(got) != "vendored skill" {
			t.Fatalf("promoted content = %q", got)
		}
	})

	t.Run("the vendored file is a link to a file elsewhere", func(t *testing.T) {
		registry, outside := promoteFixture(t)
		secret := filepath.Join(outside, "id_key")
		if err := os.WriteFile(secret, []byte("a private key"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(secret, filepath.Join(registry, "vendor", "community", "skills", "link.md")); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		if _, err := Promote(registry, "community", "skills/link.md", "skills/link.md", true); err == nil || !strings.Contains(err.Error(), "leads out of the vendor's folder") {
			t.Fatalf("Promote() = %v, want it refused", err)
		}
		if _, err := os.Lstat(filepath.Join(registry, "skills", "link.md")); err == nil {
			t.Fatal("content from outside the source was promoted")
		}
	})

	t.Run("the vendor's folder is itself a link", func(t *testing.T) {
		registry, outside := promoteFixture(t)
		vendored := filepath.Join(registry, "vendor", "community")
		if err := os.Rename(filepath.Join(vendored, "skills"), filepath.Join(outside, "skills")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(vendored); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, vendored); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
		if _, err := Promote(registry, "community", "skills/x.md", "skills/x.md", true); err == nil || !strings.Contains(err.Error(), "not a folder csaw made") {
			t.Fatalf("Promote() = %v, want the linked vendor folder refused", err)
		}
		if _, err := Audit(context.Background(), nil, registry, filepath.Join(registry, "cache")); err == nil || !strings.Contains(err.Error(), "not a folder csaw made") {
			t.Fatalf("Audit() = %v, want the linked vendor folder refused", err)
		}
		if _, err := os.Lstat(filepath.Join(registry, "skills", "x.md")); err == nil {
			t.Fatal("a file from outside the source was promoted")
		}
	})

	t.Run("a file that changed since the sync is not written anywhere", func(t *testing.T) {
		registry, _ := promoteFixture(t)
		if err := os.MkdirAll(filepath.Join(registry, "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		existing := filepath.Join(registry, "skills", "x.md")
		if err := os.WriteFile(existing, []byte("what was there"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(registry, "vendor", "community", "skills", "x.md"), []byte("edited since"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Promote(registry, "community", "skills/x.md", "skills/x.md", true); err == nil || !strings.Contains(err.Error(), "local drift") {
			t.Fatalf("Promote() = %v, want the drift refused", err)
		}
		if got, _ := os.ReadFile(existing); string(got) != "what was there" {
			t.Fatalf("the destination was overwritten before the check: %q", got)
		}
	})
}

// csaw.yml and vendor.lock.yaml are read, changed, and written back. If
// the source committed one as a link to a file elsewhere, reading through
// it would save that file's content into the source as a real file, and
// the next push would publish it.
func TestVendorFilesAreNotReadThroughALinkOutOfTheSource(t *testing.T) {
	root := t.TempDir()
	registry := filepath.Join(root, "registry")
	secret := filepath.Join(root, "home", "hosts.yml")
	for _, dir := range []string{registry, filepath.Dir(secret)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	const secretContent = "example.com:\n  oauth_token: a-token\n"
	if err := os.WriteFile(secret, []byte(secretContent), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ManifestFileName, LockfileName} {
		if err := os.Symlink(secret, filepath.Join(registry, name)); err != nil {
			t.Skipf("symlinks not available: %v", err)
		}
	}
	const refusal = "csaw reads a source's own files only"

	if err := AddDeclaration(registry, Declaration{Name: "community", URL: "https://example.com/org/skills"}); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("AddDeclaration() = %v, want the linked csaw.yml refused", err)
	}
	if err := RemoveDeclaration(registry, "community"); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("RemoveDeclaration() = %v, want the linked csaw.yml refused", err)
	}
	if _, err := LoadDeclarations(registry); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("LoadDeclarations() = %v, want the linked csaw.yml refused", err)
	}
	if _, err := LoadLockfile(registry); err == nil || !strings.Contains(err.Error(), refusal) {
		t.Fatalf("LoadLockfile() = %v, want the linked vendor.lock.yaml refused", err)
	}

	for _, name := range []string{ManifestFileName, LockfileName} {
		info, err := os.Lstat(filepath.Join(registry, name))
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s was replaced with a file holding what the link pointed at: %v", name, err)
		}
	}
	if got, _ := os.ReadFile(secret); string(got) != secretContent {
		t.Fatalf("the file outside the source was changed: %q", got)
	}

	// A link that stays inside the source is the source's own file.
	if err := os.Remove(filepath.Join(registry, ManifestFileName)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(registry, "profiles.yml"), []byte("default:\n  include: [AGENTS.md]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("profiles.yml", filepath.Join(registry, ManifestFileName)); err != nil {
		t.Fatal(err)
	}
	if err := AddDeclaration(registry, Declaration{Name: "community", URL: "https://example.com/org/skills"}); err != nil {
		t.Fatalf("AddDeclaration() with csaw.yml linked inside the source = %v", err)
	}
	decls, err := LoadDeclarations(registry)
	if err != nil || len(decls) != 1 || decls[0].Name != "community" {
		t.Fatalf("LoadDeclarations() = %v, %v", decls, err)
	}
}
