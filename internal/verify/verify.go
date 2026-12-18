// Package verify checks a project's mounted files against its lock by
// content hash alone. It needs no source and no network: the lock says what
// each file must hold, and the files are there to be read. It answers one
// question, whether what is in the project is what the lock describes.
package verify

import (
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/NicholasCullenCooper/csaw/internal/hooks"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// What is wrong with a file, or why it could not be checked.
const (
	// Missing: the lock lists the file and nothing is there.
	Missing = "missing"
	// Changed: a file is there and it is not the one the lock describes.
	Changed = "changed"
	// Replaced: something other than a file of the project's own is
	// there: a folder, or a link where the lock says a copy.
	Replaced = "replaced"
	// Unchecked: the lock alone does not say enough to check the file.
	Unchecked = "unchecked"
)

// Problem is one file that is not what the lock describes, or that could
// not be checked.
type Problem struct {
	Path    string `json:"path"`
	Source  string `json:"source,omitempty"`
	Problem string `json:"problem"`
	Detail  string `json:"detail,omitempty"`
	// Personal names the personal source whose file this machine has
	// mounted at the path, over the one the lock describes. A sync leaves
	// such a file where it is, so the way back to the locked file is to
	// unmount it.
	Personal string `json:"personal,omitempty"`
}

// Report is the result of checking a project against its lock.
type Report struct {
	// Files counts the lock's entries, and Verified the ones whose content
	// is what the lock says.
	Files    int `json:"files"`
	Verified int `json:"verified"`
	// Problems lists the files that are missing, changed or replaced.
	Problems []Problem `json:"problems"`
	// Unchecked lists the entries the lock alone cannot settle: hooks
	// merged into a tool's own file on another machine.
	Unchecked []Problem `json:"unchecked"`
}

// OK reports whether every file is what the lock describes. With strict,
// an entry that could not be checked is not OK either.
func (r Report) OK(strict bool) bool {
	return len(r.Problems) == 0 && (!strict || len(r.Unchecked) == 0)
}

// Project checks every entry of the lock against the file at its path in
// the project. state is the machine's own record of the mount and may be
// empty; it is used for hooks merged into a tool's file, which the lock
// describes by a hash of what was merged and not of the file, and to say
// of a file that is not the locked one that a personal file is mounted
// there. That changes what is said and never what passes: the project
// holds what the lock says or it does not.
func Project(projectRoot string, locked lock.File, state workspace.MountState) Report {
	report := Report{Files: len(locked.Entries), Problems: []Problem{}, Unchecked: []Problem{}}
	merged := map[string]workspace.MountedStateEntry{}
	personal := map[string]string{}
	for _, entry := range state.Entries {
		if entry.IsMerge() {
			merged[entry.RelativePath] = entry
		}
		if entry.Personal {
			personal[runtime.NormalizeRegistryPath(entry.RelativePath)] = entry.SourceName
		}
	}

	for _, entry := range locked.Entries {
		problem, detail := check(projectRoot, entry, merged)
		switch problem {
		case "":
			report.Verified++
		case Unchecked:
			report.Unchecked = append(report.Unchecked, Problem{Path: entry.Path, Source: entry.Source, Problem: problem, Detail: detail})
		default:
			found := Problem{Path: entry.Path, Source: entry.Source, Problem: problem, Detail: detail}
			if source, mounted := personal[runtime.NormalizeRegistryPath(entry.Path)]; mounted {
				found.Personal = source
				if found.Detail == "" {
					found.Detail = "a personal file from " + source + " is mounted over the locked one"
				}
			}
			report.Problems = append(report.Problems, found)
		}
	}
	sort.Slice(report.Problems, func(i, j int) bool { return report.Problems[i].Path < report.Problems[j].Path })
	sort.Slice(report.Unchecked, func(i, j int) bool { return report.Unchecked[i].Path < report.Unchecked[j].Path })
	return report
}

func check(projectRoot string, entry lock.EntryLock, merged map[string]workspace.MountedStateEntry) (string, string) {
	// The lock is a file of the project, so a path in it is not trusted to
	// stay inside the project.
	full, err := workspace.ProjectPath(projectRoot, entry.Path)
	if err != nil {
		return Replaced, err.Error()
	}
	if entry.ContentSHA256 == "" {
		return Unchecked, "the lock records no content hash for it"
	}

	switch entry.Mode {
	case workspace.ModeMergeHooks:
		recorded, ok := merged[entry.Path]
		if !ok {
			return Unchecked, "hooks merged into a tool's own file; the lock holds a hash of the hooks, not of the file, so only the machine that merged them can check (csaw check)"
		}
		if recorded.ContentSHA256 != entry.ContentSHA256 {
			return Changed, "the hooks merged here are not the ones the lock describes"
		}
		owned, err := hooks.Decode(recorded.Content)
		if err != nil {
			return Unchecked, "the record of the merged hooks cannot be read"
		}
		if _, err := os.Stat(full); err != nil {
			return Missing, ""
		}
		_, missing, err := hooks.Inspect(full, owned)
		if err != nil {
			return Changed, "the file the hooks were merged into cannot be read as hooks"
		}
		if missing > 0 {
			return Changed, "some of the merged hooks are no longer in the file"
		}
		return "", ""

	case "symlink":
		// A linked file's content lives in the source's checkout, and is
		// read through the link.
		content, err := os.ReadFile(full)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return Missing, ""
		case err != nil:
			return Replaced, err.Error()
		}
		if workspace.ContentSHA256(content) != entry.ContentSHA256 {
			return Changed, ""
		}
		return sizeIsTheContents(entry, content)

	default:
		// A copy, or a file csaw wrote itself: a plain file of the
		// project's own. A link in its place is not the file, wherever it
		// leads.
		content, err := runtime.ReadFileNoLink(full)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return Missing, ""
		case errors.Is(err, runtime.ErrNotPlainFile):
			return Replaced, "a link or a folder is there in place of the file"
		case err != nil:
			return Replaced, err.Error()
		}
		if workspace.ContentSHA256(content) != entry.ContentSHA256 {
			return Changed, ""
		}
		return sizeIsTheContents(entry, content)
	}
}

// sizeIsTheContents holds the size a lock records for a file to the file,
// once the file is known to be the locked one. csaw writes the hash and
// the size together, so a size that is not the content's was written by
// something else, and a context limit is checked from that size.
func sizeIsTheContents(entry lock.EntryLock, content []byte) (string, string) {
	if entry.Bytes > 0 && entry.Bytes != int64(len(content)) {
		return Changed, fmt.Sprintf("the lock records %d bytes for it, and it is %d bytes: the lock's sizes were changed after csaw wrote them (csaw update writes them again)", entry.Bytes, len(content))
	}
	return "", ""
}
