package export

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func writeUnder(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// marketplaceWithLeftovers is a marketplace as it stands some exports in:
// one plugin the source still has, one it has dropped, and things nobody
// exported.
func marketplaceWithLeftovers(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	writeUnder(t, out, map[string]string{
		".claude-plugin/marketplace.json":         "{}",
		".claude-plugin/plugin.json":              "{}",
		"plugins/kept/.claude-plugin/plugin.json": "{}",
		"plugins/kept/skills/a/SKILL.md":          "kept",
		"plugins/kept/notes.txt":                  "inside an exported plugin: Compare's to judge",
		"plugins/gone/.claude-plugin/plugin.json": "{}",
		"plugins/gone/skills/b/SKILL.md":          "gone",
		"plugins/stray/note.txt":                  "nobody exported this",
		"plugins/loose.txt":                       "nor this",
		"README.md":                               "the repository's",
		"LICENSE":                                 "the repository's",
		".git/config":                             "the repository's",
		".github/workflows/publish.yml":           "the repository's",
	})
	return out
}

func TestMarketplaceExtrasListsWhatAnExportWouldNotHaveWritten(t *testing.T) {
	out := marketplaceWithLeftovers(t)

	got, err := MarketplaceExtras(out, []string{"kept"})
	if err != nil {
		t.Fatalf("MarketplaceExtras() error = %v", err)
	}
	want := []string{
		".claude-plugin/plugin.json",
		"plugins/gone/.claude-plugin/plugin.json",
		"plugins/gone/skills/b/SKILL.md",
		"plugins/loose.txt",
		"plugins/stray/note.txt",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("MarketplaceExtras() =\n  %v\nwant\n  %v", got, want)
	}
}

func TestMarketplaceExtrasOfAFolderThatIsNotThereIsNothing(t *testing.T) {
	got, err := MarketplaceExtras(filepath.Join(t.TempDir(), "not-yet"), []string{"kept"})
	if err != nil || len(got) != 0 {
		t.Fatalf("MarketplaceExtras() = %v, %v; want nothing", got, err)
	}
}

func TestMarketplaceExtrasNamesALinkWhereAFolderBelongs(t *testing.T) {
	out := t.TempDir()
	elsewhere := t.TempDir()
	writeUnder(t, elsewhere, map[string]string{"x/.claude-plugin/plugin.json": "{}"})
	if err := os.Symlink(elsewhere, filepath.Join(out, "plugins")); err != nil {
		t.Skipf("symbolic links are not allowed here: %v", err)
	}

	got, err := MarketplaceExtras(out, nil)
	if err != nil || !reflect.DeepEqual(got, []string{"plugins"}) {
		t.Fatalf("MarketplaceExtras() = %v, %v; want the link named and not followed", got, err)
	}
	if stale, err := StalePlugins(out, nil); err != nil || len(stale) != 0 {
		t.Fatalf("StalePlugins() looked through the link: %v, %v", stale, err)
	}
}

func TestRemoveStalePluginsTakesOutOnlyAnEarlierExport(t *testing.T) {
	out := marketplaceWithLeftovers(t)

	stale, err := StalePlugins(out, []string{"kept"})
	if err != nil || !reflect.DeepEqual(stale, []string{"gone"}) {
		t.Fatalf("StalePlugins() = %v, %v; want only the folder that holds an export", stale, err)
	}
	removed, err := RemoveStalePlugins(out, []string{"kept"})
	if err != nil || !reflect.DeepEqual(removed, []string{"gone"}) {
		t.Fatalf("RemoveStalePlugins() = %v, %v", removed, err)
	}
	if _, err := os.Stat(filepath.Join(out, "plugins", "gone")); !os.IsNotExist(err) {
		t.Errorf("the stale plugin is still there: %v", err)
	}
	for _, rel := range []string{"plugins/kept/skills/a/SKILL.md", "plugins/stray/note.txt", "plugins/loose.txt", "README.md", ".git/config", ".claude-plugin/marketplace.json"} {
		if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s was removed with the stale plugin: %v", rel, err)
		}
	}
}

// A folder under plugins/ that is a link is never emptied, even when what
// it points at looks like an export.
func TestRemoveStalePluginsLeavesALinkedFolderAndWhatItPointsAt(t *testing.T) {
	out := t.TempDir()
	elsewhere := t.TempDir()
	writeUnder(t, elsewhere, map[string]string{".claude-plugin/plugin.json": "{}", "skills/a/SKILL.md": "someone else's"})
	if err := os.MkdirAll(filepath.Join(out, "plugins"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(out, "plugins", "linked")); err != nil {
		t.Skipf("symbolic links are not allowed here: %v", err)
	}

	removed, err := RemoveStalePlugins(out, nil)
	if err != nil || len(removed) != 0 {
		t.Fatalf("RemoveStalePlugins() = %v, %v; want the link left alone", removed, err)
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "skills", "a", "SKILL.md")); err != nil {
		t.Fatalf("what the link points at was removed: %v", err)
	}
	extras, err := MarketplaceExtras(out, nil)
	if err != nil || !reflect.DeepEqual(extras, []string{"plugins/linked"}) {
		t.Fatalf("MarketplaceExtras() = %v, %v; want the link named", extras, err)
	}
}
