package mount

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type Selection struct {
	IncludePatterns []string
	ExcludePatterns []string
	Profile         string
	IncludeIgnored  bool
	// IncludeExperimental, when true, mounts files under any path segment
	// named "experimental" (e.g., skills/experimental/foo/, rules/experimental/draft.md).
	// csaw treats this as a built-in convention — the segment hides files by
	// default without needing a `.csawignore` entry. IncludeIgnored is a
	// separate concept (matches `.csawignore` patterns) and the two flags can
	// be combined.
	IncludeExperimental bool
	// Kinds restricts the selection to entries matching one of the given kinds.
	// When empty, all kinds are included.
	Kinds []Kind
}

type Planner interface {
	Filter(entries []string, selection Selection) ([]string, error)
}

type GlobPlanner struct{}

type SourceEntry struct {
	SourceName    string
	RelativePath  string
	QualifiedPath string
	FullPath      string
	// SourceRel is the file's path inside its source. RelativePath starts
	// out equal to it and changes when the entry is projected into a tool
	// directory; SourceRel does not.
	SourceRel string
	Priority  int
	Protected bool
	// Generated marks an entry csaw synthesizes rather than links, such as
	// the CLAUDE.md bridge that imports AGENTS.md. Content holds its bytes.
	Generated bool
	Content   string
	// Personal marks a file from a source this machine's configuration
	// calls personal. It is mounted over another source's file for the
	// same path unless that file is protected, and is left out of the lock.
	Personal bool
	// MergeHooks marks an entry whose Content is an owned hooks fragment
	// (hooks.Encode) to merge into the tool's hooks file at RelativePath
	// instead of placing a file there.
	MergeHooks bool
	// Notes carry projection warnings for the user (e.g. hook events a tool
	// does not support).
	Notes []string
}

func NewPlanner() Planner {
	return GlobPlanner{}
}

func (selection Selection) IsEmpty() bool {
	return len(selection.IncludePatterns) == 0 && len(selection.ExcludePatterns) == 0 && selection.Profile == "" && !selection.IncludeIgnored && !selection.IncludeExperimental && len(selection.Kinds) == 0
}

// FilterByKind returns only entries whose kind matches one of the given kinds.
// If kinds is empty, the input is returned unchanged.
func FilterByKind(entries []SourceEntry, kinds []Kind) []SourceEntry {
	if len(kinds) == 0 {
		return entries
	}
	allowed := make(map[Kind]bool, len(kinds))
	for _, k := range kinds {
		allowed[k] = true
	}
	filtered := make([]SourceEntry, 0, len(entries))
	for _, entry := range entries {
		if allowed[KindOf(entry)] {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

func (selection Selection) String() string {
	parts := make([]string, 0, 3)
	if selection.Profile != "" {
		parts = append(parts, "profile="+selection.Profile)
	}
	if len(selection.IncludePatterns) > 0 {
		parts = append(parts, "include="+strings.Join(selection.IncludePatterns, ","))
	}
	if len(selection.ExcludePatterns) > 0 {
		parts = append(parts, "exclude="+strings.Join(selection.ExcludePatterns, ","))
	}
	if selection.IncludeIgnored {
		parts = append(parts, "includeIgnored=true")
	}
	if selection.IncludeExperimental {
		parts = append(parts, "includeExperimental=true")
	}
	if len(parts) == 0 {
		return "default"
	}
	return strings.Join(parts, " ")
}

func (GlobPlanner) Filter(entries []string, selection Selection) ([]string, error) {
	filtered := make([]string, 0, len(entries))

	for _, entry := range entries {
		normalized := runtime.NormalizeRegistryPath(entry)
		include, err := matchesAny(normalized, selection.IncludePatterns, true)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}

		exclude, err := matchesAny(normalized, selection.ExcludePatterns, false)
		if err != nil {
			return nil, err
		}
		if exclude {
			continue
		}

		filtered = append(filtered, normalized)
	}

	sort.Strings(filtered)
	return filtered, nil
}

func matchesAny(entry string, patterns []string, defaultValue bool) (bool, error) {
	if len(patterns) == 0 {
		return defaultValue, nil
	}

	for _, pattern := range patterns {
		match, err := matchPattern(entry, pattern)
		if err != nil {
			return false, err
		}
		if match {
			return true, nil
		}
	}

	return false, nil
}

func matchPattern(entry string, pattern string) (bool, error) {
	normalized := runtime.NormalizeRegistryPath(pattern)
	if normalized == "" {
		return false, fmt.Errorf("invalid empty pattern")
	}

	if !hasGlob(normalized) {
		return entry == normalized || strings.HasPrefix(entry, normalized+"/"), nil
	}

	return doublestar.PathMatch(normalized, entry)
}

func hasGlob(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[")
}

func EnumerateSourceEntries(source sources.CatalogSource) ([]SourceEntry, error) {
	var entries []SourceEntry

	if _, err := os.Stat(source.Root); err != nil {
		if os.IsNotExist(err) {
			return entries, nil
		}
		return nil, err
	}

	// The walk does not go through a link, and the folder a local source
	// was registered as can be one: a "current" link, or a folder kept on
	// another disk. Started at the link it found nothing, and the mount
	// said no file matched. It starts at what the link leads to, and each
	// file is still named under the folder as registered.
	walkRoot := filepath.Clean(source.Root)
	if resolved, err := filepath.EvalSymlinks(source.Root); err == nil {
		walkRoot = resolved
	}

	err := filepath.WalkDir(walkRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		name := d.Name()
		// .git is a directory in a clone and a file in a git worktree, which
		// is what a pinned source is read from. Neither is content.
		if name == ".git" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		// A managed checkout keeps its per-project pin worktrees in
		// .worktrees/. They are other checkouts of the same source, not
		// files in this one.
		if d.IsDir() && name == sources.WorktreesDirName && filepath.Dir(path) == walkRoot {
			return filepath.SkipDir
		}
		// The vendor/ tree under a source registry holds upstream content
		// staged for review by `csaw vendor sync`. It MUST NEVER project
		// to a mounted project — vendored files become active only when
		// explicitly copied into a real kind directory via
		// `csaw vendor promote`. See docs/planning/vendors-design.md.
		if d.IsDir() && name == "vendor" {
			rel, err := filepath.Rel(walkRoot, path)
			if err == nil && rel == "vendor" {
				return filepath.SkipDir
			}
		}
		if d.IsDir() {
			return nil
		}

		if runtime.IsNoiseFile(name) {
			return nil
		}

		relativePath, err := filepath.Rel(walkRoot, path)
		if err != nil {
			return err
		}
		fullPath := filepath.Join(source.Root, relativePath)
		relativePath = runtime.NormalizeRegistryPath(relativePath)
		// vendor.lock.yaml lives at the registry root; never mount it.
		if relativePath == runtime.ProfilesFile || relativePath == runtime.IgnoreFile || relativePath == "vendor.lock.yaml" {
			return nil
		}

		entries = append(entries, SourceEntry{
			SourceName:    source.Name,
			RelativePath:  relativePath,
			QualifiedPath: source.Name + "/" + relativePath,
			FullPath:      fullPath,
			SourceRel:     relativePath,
			Priority:      source.Priority,
			Personal:      source.Personal,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].QualifiedPath == entries[j].QualifiedPath {
			return entries[i].FullPath < entries[j].FullPath
		}
		return entries[i].QualifiedPath < entries[j].QualifiedPath
	})
	return entries, nil
}

func ReadIgnorePatterns(root string) ([]string, error) {
	ignorePath := filepath.Join(root, runtime.IgnoreFile)
	content, err := workspace.ReadFileInside(root, ignorePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}

	var patterns []string
	for _, line := range strings.Split(runtime.StripBOM(string(content)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		patterns = append(patterns, line)
	}
	return patterns, nil
}

func ApplyIgnore(entries []SourceEntry, patterns []string) ([]SourceEntry, error) {
	if len(patterns) == 0 {
		return entries, nil
	}

	filtered := make([]SourceEntry, 0, len(entries))
	for _, entry := range entries {
		excluded, err := matchesAny(entry.RelativePath, patterns, false)
		if err != nil {
			return nil, err
		}
		if excluded {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered, nil
}

// IsExperimentalPath reports whether any segment of the registry-relative
// path is exactly "experimental". This is csaw's built-in convention for
// in-progress work that should be hidden by default — it applies at any
// depth and across all kinds (skills/experimental/, rules/experimental/,
// hooks/experimental/, etc.). The match is strict: "experimental-features"
// does NOT trigger the convention.
func IsExperimentalPath(rel string) bool {
	rel = runtime.NormalizeRegistryPath(rel)
	for _, segment := range strings.Split(rel, "/") {
		if segment == "experimental" {
			return true
		}
	}
	return false
}

// FilterExperimental removes entries that match csaw's built-in experimental
// convention (any path segment equal to "experimental"). Use the second
// return value to report how many were hidden — callers can surface this in
// mount output so users see "N experimental files hidden, use --include-experimental".
func FilterExperimental(entries []SourceEntry) (kept []SourceEntry, hiddenCount int) {
	kept = make([]SourceEntry, 0, len(entries))
	for _, entry := range entries {
		if IsExperimentalPath(entry.RelativePath) {
			hiddenCount++
			continue
		}
		kept = append(kept, entry)
	}
	return kept, hiddenCount
}

func FilterSourceEntries(entries []SourceEntry, selection Selection) ([]SourceEntry, error) {
	var allowedKinds map[Kind]bool
	if len(selection.Kinds) > 0 {
		allowedKinds = make(map[Kind]bool, len(selection.Kinds))
		for _, k := range selection.Kinds {
			allowedKinds[k] = true
		}
	}

	filtered := make([]SourceEntry, 0, len(entries))

	for _, entry := range entries {
		include, err := matchesQualified(entry, selection.IncludePatterns, true)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}

		exclude, err := matchesQualified(entry, selection.ExcludePatterns, false)
		if err != nil {
			return nil, err
		}
		if exclude {
			continue
		}

		if allowedKinds != nil && !allowedKinds[KindOf(entry)] {
			continue
		}

		filtered = append(filtered, entry)
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].RelativePath == filtered[j].RelativePath {
			return filtered[i].QualifiedPath < filtered[j].QualifiedPath
		}
		return filtered[i].RelativePath < filtered[j].RelativePath
	})
	return filtered, nil
}

func matchesQualified(entry SourceEntry, patterns []string, defaultValue bool) (bool, error) {
	if len(patterns) == 0 {
		return defaultValue, nil
	}

	for _, pattern := range patterns {
		matched, err := matchesPattern(entry, pattern)
		if err != nil {
			return false, err
		}
		if matched {
			return true, nil
		}
	}

	return false, nil
}

func matchesPattern(entry SourceEntry, pattern string) (bool, error) {
	normalized := runtime.NormalizeRegistryPath(pattern)
	if normalized == "" {
		return false, fmt.Errorf("invalid empty pattern")
	}

	for _, candidate := range []string{entry.QualifiedPath, entry.RelativePath} {
		match, err := matchPattern(candidate, normalized)
		if err != nil {
			return false, err
		}
		if match {
			return true, nil
		}
	}

	return false, nil
}
