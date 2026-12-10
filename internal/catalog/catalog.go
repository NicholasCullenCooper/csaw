// Package catalog lists what the sources on this machine offer, and
// searches it. It reads the sources' checkouts as they stand: nothing is
// fetched, so it works offline and answers in the time it takes to walk a
// few folders.
package catalog

import (
	"bytes"
	"os"
	"path"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// Item is one thing a source offers: a skill, an agent, a rule, an
// instruction file, a hooks file or an MCP config.
type Item struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	// Name is the skill's or agent's name; for other kinds, the file's
	// name without its extension.
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Path is the item's main file in the source (a skill's SKILL.md), and
	// Qualified the same with the source's name in front: what csaw mount
	// paths and csaw fork take.
	Path      string `json:"path"`
	Qualified string `json:"qualified"`
	// File is where that file is on this machine, to be read as it is.
	File string `json:"file"`
	// Mount is the pattern that mounts the whole item: a skill's folder,
	// or the one file.
	Mount string `json:"mount"`
	// Files counts the files the item is made of; more than one for a
	// skill with scripts or references.
	Files int `json:"files"`
	// Tokens is the item's size by csaw's fixed estimate.
	Tokens int64 `json:"tokens"`
	// Experimental is true for an item under an experimental/ folder,
	// which a mount leaves out unless asked.
	Experimental bool `json:"experimental,omitempty"`
	// Priority is the source's; a higher one wins a path two sources hold.
	Priority int `json:"priority"`

	body string
}

// List walks every source in the catalog and returns what each offers,
// ordered by source priority (highest first), then kind, then name.
func List(roots []sources.CatalogSource) ([]Item, error) {
	var items []Item
	for _, root := range roots {
		entries, err := mount.EnumerateSourceEntries(root)
		if err != nil {
			return nil, err
		}
		skills := map[string]*Item{}
		var order []string
		for _, entry := range entries {
			rel := entry.SourceRel
			if rel == "" {
				rel = entry.RelativePath
			}
			kind := mount.KindOf(entry)
			size := fileSize(entry.FullPath)

			if name, rest, ok := mount.SkillParts(rel); ok {
				dir := strings.TrimSuffix(rel, "/"+rest)
				item := skills[dir]
				if item == nil {
					item = &Item{
						Source: root.Name, Kind: string(mount.KindSkill), Name: name,
						Path: dir + "/SKILL.md", Mount: root.Name + "/" + dir + "/**",
						Experimental: isExperimental(rel), Priority: root.Priority,
					}
					item.Qualified = root.Name + "/" + item.Path
					skills[dir] = item
					order = append(order, dir)
				}
				item.Files++
				item.Tokens += budget.Tokens(size)
				if rest == "SKILL.md" {
					item.File = entry.FullPath
					fields, body := readFrontmatter(entry.FullPath)
					item.Description = Text(fields, "description")
					item.body = body
				}
				continue
			}

			switch kind {
			case mount.KindAgent, mount.KindRule, mount.KindInstruction, mount.KindHook, mount.KindMCP:
			default:
				continue
			}
			item := Item{
				Source: root.Name, Kind: string(kind),
				Name: strings.TrimSuffix(path.Base(rel), path.Ext(rel)),
				Path: rel, Qualified: root.Name + "/" + rel, File: entry.FullPath,
				Mount: root.Name + "/" + rel, Files: 1, Tokens: budget.Tokens(size),
				Experimental: isExperimental(rel), Priority: root.Priority,
			}
			if strings.HasSuffix(rel, ".md") {
				fields, body := readFrontmatter(entry.FullPath)
				if name := Text(fields, "name"); name != "" && kind == mount.KindAgent {
					item.Name = name
				}
				item.Description = Text(fields, "description")
				if item.Description == "" {
					item.Description = firstLine(body)
				}
				item.body = body
			}
			items = append(items, item)
		}
		for _, dir := range order {
			items = append(items, *skills[dir])
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.Priority != b.Priority {
			return a.Priority > b.Priority
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return a.Path < b.Path
	})
	return items, nil
}

// Match is an item a search found, with how well it matched.
type Match struct {
	Item
	Score int `json:"score"`
}

// Query narrows a search.
type Query struct {
	// Terms are the words to look for. Every one has to be found
	// somewhere in the item: its name, description, path or text.
	Terms []string
	// Kind and Source, when set, keep only items of that kind or source.
	Kind   string
	Source string
	// Experimental includes items under an experimental/ folder.
	Experimental bool
	// Limit caps the result; zero means all.
	Limit int
}

// Search returns the items that match, best first. A word found in the
// name counts most, then the description, then the path, then the text.
// With no terms every item of the kind and source is returned, in the
// catalog's own order.
func Search(items []Item, query Query) []Match {
	var terms []string
	for _, term := range query.Terms {
		for _, word := range strings.Fields(strings.ToLower(term)) {
			terms = append(terms, word)
		}
	}
	var matches []Match
	for _, item := range items {
		if query.Kind != "" && item.Kind != query.Kind {
			continue
		}
		if query.Source != "" && item.Source != query.Source {
			continue
		}
		if item.Experimental && !query.Experimental {
			continue
		}
		score, ok := scoreOf(item, terms)
		if !ok {
			continue
		}
		matches = append(matches, Match{Item: item, Score: score})
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].Score > matches[j].Score })
	if query.Limit > 0 && len(matches) > query.Limit {
		matches = matches[:query.Limit]
	}
	return matches
}

func scoreOf(item Item, terms []string) (int, bool) {
	name := strings.ToLower(item.Name)
	description := strings.ToLower(item.Description)
	where := strings.ToLower(item.Path)
	body := strings.ToLower(item.body)
	score := 0
	for _, term := range terms {
		found := false
		if strings.Contains(name, term) {
			score += 8
			// The whole name, or one whole word of it, is a better match
			// than a word that only holds the term.
			if name == term {
				score += 4
			}
			for _, word := range strings.FieldsFunc(name, func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ' ' }) {
				if word == term {
					score += 2
					break
				}
			}
			found = true
		}
		if strings.Contains(description, term) {
			score += 4
			found = true
		}
		if strings.Contains(where, term) {
			score += 2
			found = true
		}
		if strings.Contains(body, term) {
			score++
			found = true
		}
		if !found {
			return 0, false
		}
	}
	return score, true
}

func isExperimental(rel string) bool {
	for _, segment := range strings.Split(rel, "/") {
		if segment == "experimental" {
			return true
		}
	}
	return false
}

func fileSize(full string) int64 {
	info, err := os.Stat(full)
	if err != nil {
		return 0
	}
	return info.Size()
}

// maxRead is the most of a file that is read to describe and search it.
const maxRead = 512 * 1024

// readFrontmatter returns the YAML frontmatter of a markdown file as
// strings, and the text after it. A file with none gives no fields and
// the whole text.
func readFrontmatter(full string) (map[string]string, string) {
	content, err := os.ReadFile(full)
	if err != nil {
		return map[string]string{}, ""
	}
	if len(content) > maxRead {
		content = content[:maxRead]
	}
	return Frontmatter(content)
}

// NotText is what Frontmatter gives for a field that is there and is not
// a line of text (a list, a table, a number). It tells such a field from
// one that is missing, and is never shown: Text reads a field for showing.
const NotText = "\x00"

// Text is a frontmatter field as a line of text, and nothing for a field
// that is missing or is not text.
func Text(fields map[string]string, key string) string {
	if value := fields[key]; value != NotText {
		return value
	}
	return ""
}

// Frontmatter splits markdown into its frontmatter fields and its body.
// A field that is not a line of text has the value NotText.
func Frontmatter(content []byte) (map[string]string, string) {
	fields := map[string]string{}
	text := strings.TrimPrefix(string(bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))), "\xef\xbb\xbf")
	if !strings.HasPrefix(text, "---\n") {
		return fields, text
	}
	rest := text[len("---\n"):]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return fields, text
	}
	block := rest[:end]
	body := rest[end+len("\n---"):]
	if newline := strings.Index(body, "\n"); newline >= 0 {
		body = body[newline+1:]
	} else {
		body = ""
	}

	var parsed map[string]any
	if err := yaml.Unmarshal([]byte(block), &parsed); err == nil {
		for key, value := range parsed {
			switch typed := value.(type) {
			case string:
				fields[key] = strings.TrimSpace(typed)
			case nil:
				fields[key] = ""
			default:
				// Present, and not a line of text: a list or a table.
				fields[key] = NotText
			}
		}
		return fields, body
	}
	// Frontmatter that is not good YAML is still read line by line, as
	// the tools read it.
	for _, line := range strings.Split(block, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
			continue
		}
		fields[strings.TrimSpace(key)] = strings.Trim(strings.TrimSpace(value), `"'`)
	}
	return fields, body
}

func firstLine(body string) string {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if line != "" {
			// Cut between characters, not through one.
			if runes := []rune(line); len(runes) > 160 {
				line = string(runes[:160])
			}
			return line
		}
	}
	return ""
}
