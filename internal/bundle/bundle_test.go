package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/verify"
)

var teamFiles = map[string]string{
	"csaw.yml":                       "backend:\n  include: ['**']\n",
	"AGENTS.md":                      "# Team instructions\n",
	"skills/code-review/SKILL.md":    "---\nname: code-review\ndescription: Review a change\n---\n",
	"skills/code-review/scripts/run": "#!/bin/sh\necho review\n",
	"rules/go.md":                    "# Go\n",
}

// fixture builds a source folder, the lock a mount of all of it for Claude
// Code and Codex would write, and the files a bundle of that lock holds.
func fixture(t *testing.T) (lockBytes []byte, locked lock.File, files []File) {
	t.Helper()
	root := t.TempDir()
	for rel, content := range teamFiles {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		perm := os.FileMode(0o644)
		if strings.HasSuffix(rel, "/run") {
			perm = 0o755
		}
		if err := os.WriteFile(full, []byte(content), perm); err != nil {
			t.Fatal(err)
		}
	}
	all, err := mount.EnumerateSourceEntries(sources.CatalogSource{Name: "team", Root: root})
	if err != nil {
		t.Fatal(err)
	}
	tools := []string{"claude", "codex"}
	specs, err := mount.ToolsByName(tools)
	if err != nil {
		t.Fatal(err)
	}
	planned, err := mount.PlannedState(mount.ExpandToolTargets(all, specs), mount.ModeCopy)
	if err != nil {
		t.Fatal(err)
	}
	planned.Tools = tools
	locked, err = lock.FromState(planned, map[string]lock.SourceInfo{"team": {Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: strings.Repeat("a", 40)}})
	if err != nil {
		t.Fatal(err)
	}
	project := t.TempDir()
	if err := lock.Write(project, locked); err != nil {
		t.Fatal(err)
	}
	if lockBytes, err = os.ReadFile(lock.Path(project)); err != nil {
		t.Fatal(err)
	}
	if locked, err = lock.Parse(lockBytes); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{"csaw.yml": true}
	files = append(files, File{Source: "team", Path: "csaw.yml", Content: []byte(teamFiles["csaw.yml"])})
	for _, entry := range locked.Entries {
		if seen[entry.SourcePath] {
			continue
		}
		seen[entry.SourcePath] = true
		files = append(files, File{Source: "team", Path: entry.SourcePath, Content: []byte(teamFiles[entry.SourcePath]), Executable: strings.HasSuffix(entry.SourcePath, "/run")})
	}
	return lockBytes, locked, files
}

func packed(t *testing.T) ([]byte, lock.File) {
	t.Helper()
	lockBytes, locked, files := fixture(t)
	var out bytes.Buffer
	if _, err := Write(&out, lockBytes, files, "v-test"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	return out.Bytes(), locked
}

type rawEntry struct {
	name    string
	content []byte
	link    string
}

// raw writes an archive of exactly the entries given: what someone other
// than csaw could hand over as a bundle.
func raw(t *testing.T, entries []rawEntry) []byte {
	t.Helper()
	var out bytes.Buffer
	compressed := gzip.NewWriter(&out)
	archive := tar.NewWriter(compressed)
	for _, entry := range entries {
		header := &tar.Header{Typeflag: tar.TypeReg, Name: entry.name, Mode: 0o644, Size: int64(len(entry.content))}
		if entry.link != "" {
			header = &tar.Header{Typeflag: tar.TypeSymlink, Name: entry.name, Linkname: entry.link, Mode: 0o777}
		}
		if err := archive.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if entry.link == "" {
			if _, err := archive.Write(entry.content); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := compressed.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// repacked reads a good bundle, lets change alter it, and writes the
// result as it is, manifest included.
func repacked(t *testing.T, change func(manifest *Manifest, lockBytes *[]byte, files *[]File)) []byte {
	t.Helper()
	good, _ := packed(t)
	read, err := Read(bytes.NewReader(good))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	manifest, lockBytes, files := read.Manifest, read.LockBytes, read.Files
	change(&manifest, &lockBytes, &files)
	manifestBytes, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	entries := []rawEntry{{name: ManifestName, content: manifestBytes}, {name: LockName, content: lockBytes}}
	for _, file := range files {
		entries = append(entries, rawEntry{name: SourcesDir + "/" + file.Source + "/" + file.Path, content: file.Content})
	}
	return raw(t, entries)
}

func sha(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func TestABundleReadsBackAndReproducesItsLock(t *testing.T) {
	data, locked := packed(t)
	read, err := Read(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if read.Manifest.Bundle != Format || read.Manifest.Csaw != "v-test" || read.Manifest.LockDigest != lock.Digest(locked) {
		t.Fatalf("manifest = %+v", read.Manifest)
	}
	if len(read.Manifest.Sources) != 1 || read.Manifest.Sources[0].Name != "team" || read.Manifest.Sources[0].Commit != strings.Repeat("a", 40) {
		t.Fatalf("manifest sources = %+v", read.Manifest.Sources)
	}
	if len(read.Files) != len(teamFiles) || len(read.Manifest.Files) != len(teamFiles) {
		t.Fatalf("the bundle holds %d files and lists %d, want %d", len(read.Files), len(read.Manifest.Files), len(teamFiles))
	}
	if problems := read.Check(); len(problems) != 0 {
		t.Fatalf("Check on a bundle csaw wrote: %+v", problems)
	}
	report, err := read.Verify(t.TempDir())
	if err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if !report.OK(true) || report.Files != len(locked.Entries) || report.Verified != report.Files {
		t.Fatalf("Verify = %+v", report)
	}

	dir := t.TempDir()
	roots, err := read.Extract(dir)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	if len(roots) != 1 || roots[0].Name != "team" || roots[0].Root != filepath.Join(dir, "team") {
		t.Fatalf("roots = %+v", roots)
	}
	for rel, want := range teamFiles {
		got, err := os.ReadFile(filepath.Join(dir, "team", filepath.FromSlash(rel)))
		if err != nil || string(got) != want {
			t.Errorf("%s unpacked as %q (%v), want %q", rel, got, err, want)
		}
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "team", "skills", "code-review", "scripts", "run"))
		if err != nil || info.Mode()&0o111 == 0 {
			t.Errorf("a script lost its executable bit in the bundle: %v", err)
		}
	}
	if _, err := read.Extract(dir); err == nil {
		t.Error("Extract wrote into a folder that already held files")
	}
}

func TestTheSameLockGivesTheSameBytes(t *testing.T) {
	lockBytes, _, files := fixture(t)
	var first, second bytes.Buffer
	if _, err := Write(&first, lockBytes, files, "v-test"); err != nil {
		t.Fatal(err)
	}
	reversed := make([]File, 0, len(files))
	for index := len(files) - 1; index >= 0; index-- {
		reversed = append(reversed, files[index])
	}
	if _, err := Write(&second, lockBytes, reversed, "v-test"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first.Bytes(), second.Bytes()) {
		t.Fatal("the same lock and files gave two different bundles")
	}
}

func TestAChangedBundleIsCaught(t *testing.T) {
	tests := []struct {
		name   string
		change func(manifest *Manifest, lockBytes *[]byte, files *[]File)
		// where the problem is reported, and as what
		path    string
		problem string
	}{
		{"a file changed", func(_ *Manifest, _ *[]byte, files *[]File) {
			for index := range *files {
				if (*files)[index].Path == "AGENTS.md" {
					(*files)[index].Content = []byte("# Do something else\n")
				}
			}
		}, "sources/team/AGENTS.md", verify.Changed},
		// Whoever changes a file can rewrite the manifest to match. The
		// lock's own hash of the file still catches it.
		{"a file and the manifest changed together", func(manifest *Manifest, _ *[]byte, files *[]File) {
			evil := []byte("# Do something else\n")
			for index := range *files {
				if (*files)[index].Path == "AGENTS.md" {
					(*files)[index].Content = evil
				}
			}
			for index := range manifest.Files {
				if manifest.Files[index].Path == "AGENTS.md" {
					manifest.Files[index].SHA256, manifest.Files[index].Bytes = sha(evil), int64(len(evil))
				}
			}
		}, "AGENTS.md", verify.Changed},
		{"a file taken out", func(_ *Manifest, _ *[]byte, files *[]File) {
			var kept []File
			for _, file := range *files {
				if file.Path != "rules/go.md" {
					kept = append(kept, file)
				}
			}
			*files = kept
		}, "sources/team/rules/go.md", verify.Missing},
		{"a file added", func(_ *Manifest, _ *[]byte, files *[]File) {
			*files = append(*files, File{Source: "team", Path: "skills/extra/SKILL.md", Content: []byte("---\nname: extra\n---\n")})
		}, "sources/team/skills/extra/SKILL.md", verify.Replaced},
		{"another lock put in", func(_ *Manifest, lockBytes *[]byte, _ *[]File) {
			*lockBytes = bytes.Replace(*lockBytes, []byte(strings.Repeat("a", 40)), []byte(strings.Repeat("b", 40)), 1)
		}, LockName, verify.Changed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			read, err := Read(bytes.NewReader(repacked(t, test.change)))
			if err != nil {
				t.Fatalf("Read: %v", err)
			}
			report, err := read.Verify(t.TempDir())
			if err != nil {
				t.Fatalf("Verify: %v", err)
			}
			if report.OK(false) {
				t.Fatal("the changed bundle verified")
			}
			found := false
			for _, problem := range report.Problems {
				if problem.Path == test.path && problem.Problem == test.problem {
					found = true
				}
			}
			if !found {
				t.Fatalf("want %s reported as %s, got %+v", test.path, test.problem, report.Problems)
			}
		})
	}
}

func TestReadRefusesWhatABundleNeverHolds(t *testing.T) {
	good, _ := packed(t)
	read, err := Read(bytes.NewReader(good))
	if err != nil {
		t.Fatal(err)
	}
	manifest, _ := json.Marshal(read.Manifest)
	head := []rawEntry{{name: ManifestName, content: manifest}, {name: LockName, content: read.LockBytes}}
	with := func(extra ...rawEntry) []byte { return raw(t, append(append([]rawEntry{}, head...), extra...)) }
	newer := read.Manifest
	newer.Bundle = Format + 1
	newerManifest, _ := json.Marshal(newer)

	tests := []struct {
		name string
		data []byte
		says string
		// notABundle is false for a bundle that is one, and cannot be used.
		notABundle bool
	}{
		{"not an archive", []byte("just some text"), "not gzip", true},
		{"a link", with(rawEntry{name: "sources/team/AGENTS.md", link: "/etc/passwd"}), "not a plain file", true},
		{"a path that climbs out", with(rawEntry{name: "sources/team/../../outside.md", content: []byte("x")}), "does not stay inside", true},
		{"a path from the root", with(rawEntry{name: "sources/team//etc/outside.md", content: []byte("x")}), "does not stay inside", true},
		{"a backslash path", with(rawEntry{name: `sources/team/..\outside.md`, content: []byte("x")}), "does not stay inside", true},
		{"a file in git's folder", with(rawEntry{name: "sources/team/.git/hooks/pre-commit", content: []byte("x")}), "git's own directory", true},
		{"a source name that is a path", with(rawEntry{name: "sources/../x.md", content: []byte("x")}), "invalid source name", true},
		{"a file outside sources", with(rawEntry{name: "run.sh", content: []byte("x")}), "not a file a bundle holds", true},
		{"a name twice", with(rawEntry{name: "sources/team/a.md", content: []byte("x")}, rawEntry{name: "sources/team/A.md", content: []byte("y")}), "twice", true},
		{"no manifest", raw(t, []rawEntry{{name: LockName, content: read.LockBytes}}), "no " + ManifestName, true},
		{"no lock", raw(t, []rawEntry{{name: ManifestName, content: manifest}}), "no " + LockName, true},
		{"a file past the size limit", with(rawEntry{name: "sources/team/big.md", content: make([]byte, MaxFileBytes+1)}), "the limit for one file", true},
		{"a newer format", raw(t, []rawEntry{{name: ManifestName, content: newerManifest}, {name: LockName, content: read.LockBytes}}), "newer csaw", false},
		{"a lock that is not one", raw(t, []rawEntry{{name: ManifestName, content: manifest}, {name: LockName, content: []byte("version: 1\n")}}), "lock in the bundle", false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := Read(bytes.NewReader(test.data))
			if err == nil {
				t.Fatal("Read accepted it")
			}
			if !strings.Contains(err.Error(), test.says) {
				t.Fatalf("Read said %q, want it to mention %q", err, test.says)
			}
			var not *NotABundle
			if errors.As(err, &not) != test.notABundle {
				t.Fatalf("NotABundle = %v, want %v (%v)", !test.notABundle, test.notABundle, err)
			}
		})
	}
}

func TestExtractRefusesAFileFromASourceTheLockDoesNotName(t *testing.T) {
	data := repacked(t, func(manifest *Manifest, _ *[]byte, files *[]File) {
		extra := File{Source: "other", Path: "AGENTS.md", Content: []byte("# Other\n")}
		*files = append(*files, extra)
		manifest.Files = append(manifest.Files, ManifestFile{Source: "other", Path: "AGENTS.md", SHA256: sha(extra.Content), Bytes: int64(len(extra.Content))})
	})
	read, err := Read(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	if _, err := read.Extract(t.TempDir()); err == nil || !strings.Contains(err.Error(), "names no source other") {
		t.Fatalf("Extract = %v, want it to refuse a source the lock does not name", err)
	}
}

func TestWriteRefusesAPathThatLeavesTheSource(t *testing.T) {
	lockBytes, _, files := fixture(t)
	files = append(files, File{Source: "team", Path: "../outside.md", Content: []byte("x")})
	if _, err := Write(&bytes.Buffer{}, lockBytes, files, "v-test"); err == nil {
		t.Fatal("Write packed a path outside its source")
	}
}
