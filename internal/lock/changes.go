package lock

import (
	"fmt"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// Changes is what moving from one lock to another does to a project: which
// tools, sources and files come, go, or change. It is made to be read out
// in words, to someone reviewing a pull request that touches the lock.
type Changes struct {
	ToolsAdded   []string       `json:"tools_added,omitempty"`
	ToolsRemoved []string       `json:"tools_removed,omitempty"`
	Sources      []SourceChange `json:"sources,omitempty"`
	Files        []FileChange   `json:"files,omitempty"`
}

// What happened to a source or a file between two locks.
const (
	ChangeAdded   = "added"
	ChangeRemoved = "removed"
	ChangeChanged = "changed"
)

// SourceChange is one source that the two locks do not agree on.
type SourceChange struct {
	Name string `json:"name"`
	// Change is added, removed or changed.
	Change string `json:"change"`
	URL    string `json:"url,omitempty"`
	// URLBefore is set when the source now names another repository.
	URLBefore string `json:"url_before,omitempty"`
	// RefBefore and Ref are the branch or tag the project follows, when it
	// names one; CommitBefore and Commit are what it resolved to.
	RefBefore    string `json:"ref_before,omitempty"`
	Ref          string `json:"ref,omitempty"`
	CommitBefore string `json:"commit_before,omitempty"`
	Commit       string `json:"commit,omitempty"`
}

// FileChange is one mounted path that the two locks do not agree on.
type FileChange struct {
	Path string `json:"path"`
	// Change is added, removed or changed.
	Change string `json:"change"`
	Source string `json:"source"`
	// SourceBefore is set when the path is now filled from another source.
	SourceBefore string `json:"source_before,omitempty"`
	// Bytes is the file's size after the change, and BytesBefore before
	// it; zero where the lock does not record one.
	Bytes       int64 `json:"bytes,omitempty"`
	BytesBefore int64 `json:"bytes_before,omitempty"`
}

// Empty reports whether the two locks describe the same mount.
func (c Changes) Empty() bool {
	return len(c.ToolsAdded) == 0 && len(c.ToolsRemoved) == 0 && len(c.Sources) == 0 && len(c.Files) == 0
}

// Compare lists what moving a project from before to after changes.
func Compare(before File, after File) Changes {
	var changes Changes

	had := map[string]bool{}
	for _, tool := range before.Tools {
		had[tool] = true
	}
	has := map[string]bool{}
	for _, tool := range after.Tools {
		has[tool] = true
		if !had[tool] {
			changes.ToolsAdded = append(changes.ToolsAdded, tool)
		}
	}
	for _, tool := range before.Tools {
		if !has[tool] {
			changes.ToolsRemoved = append(changes.ToolsRemoved, tool)
		}
	}
	sort.Strings(changes.ToolsAdded)
	sort.Strings(changes.ToolsRemoved)

	beforeSources := indexSources(before.Sources)
	afterSources := indexSources(after.Sources)
	for _, name := range sortedSourceNames(beforeSources, afterSources) {
		old, wasThere := beforeSources[name]
		now, isThere := afterSources[name]
		switch {
		case !wasThere:
			changes.Sources = append(changes.Sources, SourceChange{Name: name, Change: ChangeAdded, URL: now.URL, Ref: now.RefRequested, Commit: now.RefResolved})
		case !isThere:
			changes.Sources = append(changes.Sources, SourceChange{Name: name, Change: ChangeRemoved, URL: old.URL, RefBefore: old.RefRequested, CommitBefore: old.RefResolved})
		default:
			change := SourceChange{Name: name, Change: ChangeChanged, URL: now.URL}
			differs := false
			if old.URL != now.URL && !(old.URL != "" && now.URL != "" && sources.SameRepo(old.URL, now.URL)) {
				change.URLBefore = old.URL
				differs = true
			}
			if old.RefRequested != now.RefRequested {
				change.RefBefore, change.Ref = old.RefRequested, now.RefRequested
				differs = true
			}
			if old.RefResolved != now.RefResolved {
				change.CommitBefore, change.Commit = old.RefResolved, now.RefResolved
				differs = true
			}
			if differs {
				changes.Sources = append(changes.Sources, change)
			}
		}
	}

	beforeEntries := indexEntries(before.Entries)
	afterEntries := indexEntries(after.Entries)
	for _, path := range sortedEntryPaths(beforeEntries, afterEntries) {
		old, wasThere := beforeEntries[path]
		now, isThere := afterEntries[path]
		switch {
		case !wasThere:
			changes.Files = append(changes.Files, FileChange{Path: path, Change: ChangeAdded, Source: now.Source, Bytes: now.Bytes})
		case !isThere:
			changes.Files = append(changes.Files, FileChange{Path: path, Change: ChangeRemoved, Source: old.Source, BytesBefore: old.Bytes})
		case old.Source != now.Source || old.ContentSHA256 != now.ContentSHA256 || old.Mode != now.Mode:
			change := FileChange{Path: path, Change: ChangeChanged, Source: now.Source, Bytes: now.Bytes, BytesBefore: old.Bytes}
			if old.Source != now.Source {
				change.SourceBefore = old.Source
			}
			changes.Files = append(changes.Files, change)
		}
	}
	return changes
}

// Words says each change as a line a reviewer can read without knowing
// the lock's format, sources first, then files, then tools.
func (c Changes) Words() []string {
	var lines []string
	for _, source := range c.Sources {
		switch source.Change {
		case ChangeAdded:
			line := "source " + source.Name + " is added"
			if what := joinNonEmpty(", ", source.URL, at(source.Ref, source.Commit)); what != "" {
				line += " (" + what + ")"
			}
			lines = append(lines, line)
		case ChangeRemoved:
			lines = append(lines, "source "+source.Name+" is removed")
		default:
			var parts []string
			if source.URLBefore != "" {
				parts = append(parts, "now names another repository, "+source.URL+" (was "+source.URLBefore+")")
			}
			if source.RefBefore != source.Ref {
				parts = append(parts, "follows "+orDefaultBranch(source.Ref)+" (was "+orDefaultBranch(source.RefBefore)+")")
			}
			if source.CommitBefore != source.Commit {
				parts = append(parts, "moves from commit "+short(source.CommitBefore)+" to "+short(source.Commit))
			}
			lines = append(lines, "source "+source.Name+" "+strings.Join(parts, ", and "))
		}
	}
	for _, file := range c.Files {
		switch file.Change {
		case ChangeAdded:
			lines = append(lines, file.Path+" is added, from "+file.Source+sized(file.Bytes, 0))
		case ChangeRemoved:
			lines = append(lines, file.Path+" is removed (it came from "+file.Source+")")
		default:
			line := file.Path + " changes"
			if file.SourceBefore != "" {
				line += ": it now comes from " + file.Source + ", and came from " + file.SourceBefore
			}
			lines = append(lines, line+sized(file.Bytes, file.BytesBefore))
		}
	}
	for _, tool := range c.ToolsAdded {
		lines = append(lines, "tool "+tool+" is added: its folders get the files too")
	}
	for _, tool := range c.ToolsRemoved {
		lines = append(lines, "tool "+tool+" is removed: its folders no longer get the files")
	}
	return lines
}

func at(ref string, commit string) string {
	switch {
	case ref != "" && commit != "":
		return ref + " at commit " + short(commit)
	case commit != "":
		return "commit " + short(commit)
	}
	return ref
}

func orDefaultBranch(ref string) string {
	if ref == "" {
		return "the default branch"
	}
	return ref
}

func joinNonEmpty(separator string, values ...string) string {
	var kept []string
	for _, value := range values {
		if value != "" {
			kept = append(kept, value)
		}
	}
	return strings.Join(kept, separator)
}

// sized says a file's size, and what it was, where the locks record them.
func sized(now int64, before int64) string {
	switch {
	case now > 0 && before > 0 && now != before:
		return fmt.Sprintf(" (%d bytes, was %d)", now, before)
	case now > 0 && before == 0:
		return fmt.Sprintf(" (%d bytes)", now)
	}
	return ""
}
