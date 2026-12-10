package catalog

import (
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// Frontmatter marks a value that is not a line of text (a list, a table).
// The mark is for telling such a value from none; it is never shown.
func TestListShowsNothingForFrontmatterThatIsNotText(t *testing.T) {
	root := source(t, "team", 0, map[string]string{
		"skills/review/SKILL.md": "---\nname: review\ndescription: [review, code]\n---\nbody\n",
		"agents/helper.md":       "---\nname: [a, b]\ndescription:\n  nested: true\n---\nHelps with things.\n",
	})
	items, err := List([]sources.CatalogSource{root})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]Item{}
	for _, item := range items {
		if strings.ContainsRune(item.Name+item.Description, 0) {
			t.Errorf("%s %s is listed with a NUL: name %q, description %q", item.Kind, item.Path, item.Name, item.Description)
		}
		seen[item.Path] = item
	}
	if got := seen["skills/review/SKILL.md"]; got.Description != "" {
		t.Errorf("the skill's description = %q, want none", got.Description)
	}
	if got := seen["agents/helper.md"]; got.Name != "helper" || got.Description != "Helps with things." {
		t.Errorf("the agent = name %q, description %q; want the file's name and its first line", got.Name, got.Description)
	}
}
