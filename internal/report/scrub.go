package report

import (
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"unicode"
)

// A page is made to be sent to someone: attached to a CI run, pasted into a
// ticket. So nothing in it may say where things are on the machine that
// wrote it. The reports a page is built from do say that (the project's
// root, csaw's home, a policy's full path, a local source's folder), and a
// scrubber takes it back out of every piece of text on its way in.
type scrubber struct {
	// swaps are the texts to take out and what stands in for each, longest
	// first, so a folder inside another is taken before the one around it.
	swaps []swap
}

type swap struct {
	old string
	new string
}

// Stand-ins for the places a page must not name.
const (
	csawHomeName    = "<csaw home>"
	localFolderName = "<a local folder>"
	orgPolicyName   = "<organization policy>"
)

// newScrubber takes the project's root, csaw's home, the user's home folder,
// the organization policies, and every other local path or URL the command
// knows of: the folders of local sources, a source URL that is a path.
func newScrubber(projectRoot string, csawHome string, homeDir string, orgPolicies []string, localPaths []string) scrubber {
	var s scrubber
	project := filepath.Base(filepath.Clean(projectRoot))
	for _, root := range spellings(projectRoot) {
		// A path below the root is shown from the root; the root alone by
		// the project folder's name.
		s.add(root+"/", "")
		s.add(root+`\`, "")
		s.add(root, project)
	}
	for _, home := range spellings(csawHome) {
		s.add(home, csawHomeName)
	}
	for _, policy := range orgPolicies {
		for _, spelled := range spellings(policy) {
			s.add(spelled, orgPolicyName)
		}
	}
	for _, local := range localPaths {
		for _, spelled := range spellings(local) {
			s.add(spelled, localFolderName)
		}
	}
	for _, home := range spellings(homeDir) {
		s.add(home, "~")
	}
	sort.SliceStable(s.swaps, func(i, j int) bool { return len(s.swaps[i].old) > len(s.swaps[j].old) })
	return s
}

// spellings lists the ways one path is written: as given, cleaned, with
// links resolved (a temporary folder on macOS is reached through one), and
// each of those with forward slashes, as a file URL writes it.
func spellings(path string) []string {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(spelled string) {
		// A path this short would be taken out of ordinary words: "/" is
		// in every URL.
		if len(spelled) < 4 || seen[spelled] {
			return
		}
		seen[spelled] = true
		out = append(out, spelled)
	}
	candidates := []string{path}
	if rest, ok := strings.CutPrefix(path, "file://"); ok {
		candidates = append(candidates, rest)
	} else if filepath.IsAbs(path) {
		candidates = append(candidates, filepath.Clean(path))
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			candidates = append(candidates, resolved)
		}
	}
	for _, candidate := range candidates {
		add(candidate)
		add(filepath.ToSlash(candidate))
	}
	return out
}

func (s *scrubber) add(old string, new string) {
	if len(old) < 4 {
		return
	}
	s.swaps = append(s.swaps, swap{old: old, new: new})
}

// clean returns text with every local path taken out.
func (s scrubber) clean(text string) string {
	for _, swap := range s.swaps {
		text = replaceWhole(text, swap.old, swap.new)
	}
	return text
}

// cleanAll is clean for a list.
func (s scrubber) cleanAll(texts []string) []string {
	out := make([]string, 0, len(texts))
	for _, text := range texts {
		out = append(out, s.clean(text))
	}
	return out
}

// cleanEvery cleans every piece of text in a value, in place: each string
// in a struct, a list or a struct inside those. Build ends with it, so a
// field added to the page later is cleaned without anyone remembering to.
func (s scrubber) cleanEvery(value reflect.Value) {
	switch value.Kind() {
	case reflect.Pointer:
		if !value.IsNil() {
			s.cleanEvery(value.Elem())
		}
	case reflect.Struct:
		for index := 0; index < value.NumField(); index++ {
			if field := value.Field(index); field.CanSet() {
				s.cleanEvery(field)
			}
		}
	case reflect.Slice:
		for index := 0; index < value.Len(); index++ {
			s.cleanEvery(value.Index(index))
		}
	case reflect.String:
		if value.CanSet() {
			value.SetString(s.clean(value.String()))
		}
	}
}

// local lists what the scrubber takes out, for a test to look for.
func (s scrubber) local() []string {
	out := make([]string, 0, len(s.swaps))
	for _, swap := range s.swaps {
		out = append(out, swap.old)
	}
	return out
}

// replaceWhole replaces old where it stands as a whole path: not where the
// name goes on, as /home/sam does in /home/samantha.
func replaceWhole(text string, old string, new string) string {
	if !strings.Contains(text, old) {
		return text
	}
	var out strings.Builder
	for {
		at := strings.Index(text, old)
		if at < 0 {
			out.WriteString(text)
			return out.String()
		}
		rest := text[at+len(old):]
		out.WriteString(text[:at])
		if endsAName(old) || !continuesAName(rest) {
			out.WriteString(new)
		} else {
			out.WriteString(old)
		}
		text = rest
	}
}

// endsAName reports whether a path ends at a separator, so whatever
// follows is another name.
func endsAName(path string) bool {
	return strings.HasSuffix(path, "/") || strings.HasSuffix(path, `\`)
}

func continuesAName(rest string) bool {
	for _, char := range rest {
		return unicode.IsLetter(char) || unicode.IsDigit(char) || char == '_' || char == '-'
	}
	return false
}
