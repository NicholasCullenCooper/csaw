package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/bundle"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// A bundle is handed to other people. A source whose csaw.yml, or whose
// file, is a link to something outside the source must not have that
// something packed into it.
func TestBundleFilesDoesNotFollowALinkOutOfASource(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("not the source's to give"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "rules"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "rules", "go.md"), []byte("rule"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "csaw.yml")); err != nil {
		t.Skipf("no links here: %v", err)
	}
	roots := []sources.CatalogSource{{Name: "team", Root: root}}
	locked := lock.File{Entries: []lock.EntryLock{{Path: ".claude/rules/go.md", Source: "team", SourcePath: "rules/go.md", Mode: "copy"}}}

	packed := func(files []bundle.File) bool {
		for _, file := range files {
			if bytes.Contains(file.Content, []byte("not the source's to give")) {
				return true
			}
		}
		return false
	}
	files, err := bundleFiles(locked, roots)
	if packed(files) {
		t.Fatal("the file csaw.yml links to, outside the source, was packed")
	}
	if err == nil {
		t.Fatal("a csaw.yml that links out of its source was passed over without a word")
	}

	// The same for a file the lock names.
	if err := os.Remove(filepath.Join(root, "csaw.yml")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "rules", "leak.md")); err != nil {
		t.Fatal(err)
	}
	locked.Entries = append(locked.Entries, lock.EntryLock{Path: ".claude/rules/leak.md", Source: "team", SourcePath: "rules/leak.md", Mode: "copy"})
	files, err = bundleFiles(locked, roots)
	if packed(files) || err == nil {
		t.Fatalf("a locked file that links out of its source: packed %v, error %v", packed(files), err)
	}

	// A link that stays inside the source is the author's own arrangement.
	if err := os.Remove(filepath.Join(root, "rules", "leak.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("go.md", filepath.Join(root, "rules", "leak.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := bundleFiles(locked, roots); err != nil {
		t.Fatalf("a link that stays inside its source: %v", err)
	}
}
