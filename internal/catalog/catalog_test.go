package catalog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

func source(t *testing.T, name string, priority int, files map[string]string) sources.CatalogSource {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return sources.CatalogSource{Name: name, Kind: sources.KindLocal, Root: root, Priority: priority}
}

func names(matches []Match) []string {
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		out = append(out, match.Source+":"+match.Kind+":"+match.Name)
	}
	return out
}

func same(a []string, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestListAndSearch(t *testing.T) {
	team := source(t, "team", 50, map[string]string{
		"csaw.yml":                           "default:\n  include: ['**']\n",
		"AGENTS.md":                          "# Team instructions\n\nWrite tests first.\n",
		"rules/go.md":                        "# Go rules\n\nWrap errors.\n",
		"skills/code-review/SKILL.md":        "---\nname: code-review\ndescription: Review a change before it is merged\n---\n\nRead the diff.\n",
		"skills/code-review/checklist.md":    "- tests\n- docs\n",
		"skills/deploy/SKILL.md":             "---\nname: deploy\ndescription: >\n  Ship a build to staging,\n  and check it.\n---\n\nRun the review checklist first.\n",
		"skills/experimental/draft/SKILL.md": "---\nname: draft\ndescription: A review helper not ready yet\n---\n",
		"agents/reviewer.md":                 "---\nname: pr-reviewer\ndescription: Reviews pull requests\n---\n",
		"vendor/upstream/skills/x/SKILL.md":  "---\nname: x\ndescription: staged for review, never offered\n---\n",
	})
	personal := source(t, "personal", 10, map[string]string{
		"skills/notes/SKILL.md": "---\nname: notes\ndescription: Keep notes on a review\n---\n",
	})

	items, err := List([]sources.CatalogSource{personal, team})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var review Item
	for _, item := range items {
		if item.Source == "team" && item.Name == "code-review" {
			review = item
		}
		if item.Name == "x" {
			t.Fatal("a file under vendor/ is offered")
		}
	}
	if review.Kind != "skill" || review.Files != 2 || review.Path != "skills/code-review/SKILL.md" ||
		review.Qualified != "team/skills/code-review/SKILL.md" || review.Mount != "team/skills/code-review/**" ||
		review.Description != "Review a change before it is merged" || review.Tokens == 0 ||
		review.File != filepath.Join(team.Root, "skills", "code-review", "SKILL.md") {
		t.Fatalf("the code-review skill is listed as %+v", review)
	}

	tests := []struct {
		name  string
		query Query
		want  []string
	}{
		// A word in the name outranks one in the description, which
		// outranks one only in the text.
		{"by relevance", Query{Terms: []string{"review"}}, []string{"team:skill:code-review", "team:agent:pr-reviewer", "personal:skill:notes", "team:skill:deploy"}},
		{"every word has to match", Query{Terms: []string{"review", "staging"}}, []string{"team:skill:deploy"}},
		{"words in one argument", Query{Terms: []string{"review staging"}}, []string{"team:skill:deploy"}},
		{"case does not matter", Query{Terms: []string{"REVIEW", "Merged"}}, []string{"team:skill:code-review"}},
		{"a folded description is read", Query{Terms: []string{"ship"}}, []string{"team:skill:deploy"}},
		{"one kind", Query{Terms: []string{"review"}, Kind: "agent"}, []string{"team:agent:pr-reviewer"}},
		{"one source", Query{Terms: []string{"review"}, Source: "personal"}, []string{"personal:skill:notes"}},
		{"experimental only when asked", Query{Terms: []string{"draft"}}, nil},
		{"experimental when asked", Query{Terms: []string{"draft"}, Experimental: true}, []string{"team:skill:draft"}},
		{"a limit", Query{Terms: []string{"review"}, Limit: 2}, []string{"team:skill:code-review", "team:agent:pr-reviewer"}},
		{"nothing", Query{Terms: []string{"kubernetes"}}, nil},
		// With no words: everything, the higher-priority source first.
		{"everything of a kind", Query{Kind: "skill"}, []string{"team:skill:code-review", "team:skill:deploy", "personal:skill:notes"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := names(Search(items, test.query)); !same(got, test.want) {
				t.Fatalf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestFrontmatter(t *testing.T) {
	tests := []struct {
		name        string
		content     string
		description string
		body        string
	}{
		{"plain", "---\nname: a\ndescription: Does a thing\n---\nbody\n", "Does a thing", "body\n"},
		{"quoted", "---\ndescription: \"Does: a thing\"\n---\nbody\n", "Does: a thing", "body\n"},
		{"windows line ends", "---\r\ndescription: Does a thing\r\n---\r\nbody\r\n", "Does a thing", "body\n"},
		{"a byte-order mark", "\xef\xbb\xbf---\ndescription: Does a thing\n---\nbody\n", "Does a thing", "body\n"},
		{"none", "# Title\n\nbody\n", "", "# Title\n\nbody\n"},
		{"never closed", "---\ndescription: Does a thing\nbody\n", "", "---\ndescription: Does a thing\nbody\n"},
		// Not good YAML (an unquoted colon), still read as the tools read it.
		{"not good yaml", "---\nname: a\ndescription: Use when: asked\n---\nbody\n", "Use when: asked", "body\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fields, body := Frontmatter([]byte(test.content))
			if fields["description"] != test.description || body != test.body {
				t.Fatalf("description %q, body %q; want %q, %q", fields["description"], body, test.description, test.body)
			}
		})
	}
}
