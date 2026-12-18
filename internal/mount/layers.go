package mount

import (
	"fmt"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// Why a path went to the source it went to, where more than one had a file
// for it.
const (
	// WonByPriority: the source has the higher priority.
	WonByPriority = "priority"
	// WonByProtected: the source protects the path.
	WonByProtected = "protected"
	// WonByPersonal: the source is personal, and the other's file is not
	// protected.
	WonByPersonal = "personal"
	// WonByHooks: both have hooks for one of a tool's files, which holds
	// one source's hooks at a time, and a personal source's give way.
	WonByHooks = "hooks"
)

// A personal source is one person's own, on one machine. Its files go over
// the other sources' files, whatever the priorities, with two exceptions
// that are the other sources' to make: a file one of them protects stays,
// and so do its hooks. Hooks are how a team enforces something, and a
// tool's hooks file holds one source's at a time, so letting a personal
// source's hooks in would take the team's out.
//
// The file a personal one is mounted over is not forgotten. Its record is
// kept as covered: the lock goes on describing it, because the lock is what
// everyone else mounts, and it comes back when the personal file goes.

// resolveLayers settles which file goes to each path. Among the personal
// sources, and among the others, priority and protection decide as they
// always have. Where the two meet, the personal file wins unless the other
// is protected or the two are hooks. covered lists the files that lost to
// a personal one.
func resolveLayers(entries []SourceEntry) (resolved []SourceEntry, covered []SourceEntry, err error) {
	var shared, personal []SourceEntry
	for _, entry := range entries {
		if entry.Personal {
			personal = append(personal, entry)
		} else {
			shared = append(shared, entry)
		}
	}
	if len(personal) == 0 {
		resolved, err = resolveConflictsByPriority(entries)
		return resolved, nil, err
	}

	sharedWinners, err := resolveConflictsByPriority(shared)
	if err != nil {
		return nil, nil, err
	}
	personalWinners, err := resolveConflictsByPriority(personal)
	if err != nil {
		return nil, nil, err
	}
	mine := make(map[string]SourceEntry, len(personalWinners))
	for _, entry := range personalWinners {
		mine[entry.RelativePath] = entry
	}

	var bothProtect []string
	gaveWay := map[string]bool{}
	for _, entry := range sharedWinners {
		over, met := mine[entry.RelativePath]
		switch {
		case !met:
			resolved = append(resolved, entry)
		case entry.Protected && over.Protected:
			bothProtect = append(bothProtect, fmt.Sprintf("%s (protected by both %s and %s)", entry.RelativePath, entry.SourceName, over.SourceName))
		case entry.Protected || entry.MergeHooks || over.MergeHooks:
			resolved = append(resolved, entry)
			gaveWay[entry.RelativePath] = true
		default:
			covered = append(covered, entry)
		}
	}
	if len(bothProtect) > 0 {
		sort.Strings(bothProtect)
		return nil, nil, fmt.Errorf("protection conflict; multiple sources protect the same path: %s", strings.Join(bothProtect, "; "))
	}
	for _, entry := range personalWinners {
		if !gaveWay[entry.RelativePath] {
			resolved = append(resolved, entry)
		}
	}
	return resolved, covered, nil
}

// whyWon says why winner has the path that losers had a file for as well.
func whyWon(winner SourceEntry, losers []SourceEntry) string {
	if winner.Protected {
		return WonByProtected
	}
	for _, loser := range losers {
		if winner.Personal && !loser.Personal {
			return WonByPersonal
		}
		if !winner.Personal && loser.Personal {
			return WonByHooks
		}
	}
	return WonByPriority
}

// settleLayers applies the rule of resolveLayers to what is already
// mounted, for a mount that adds to it. entries are the files about to be
// placed and covered the ones the resolve set aside for a personal file.
//
// A personal file arriving at a path another source's file holds takes the
// path, and that file's record is kept as covered; a protected file, or
// hooks, stay and the personal one is left out. A file of another source
// arriving where a personal file is leaves it there and is recorded as
// covered, which is what csaw sync does at every path the person has
// overridden; a protected one, or hooks, take the path.
//
// over names the paths settled here, where placing the file is not a
// question to ask anyone: what is there is csaw's own, and nothing of the
// user's is lost.
func settleLayers(entries []SourceEntry, covered []SourceEntry, state *workspace.MountState, mode MountMode) (kept []SourceEntry, over map[string]bool, met []Shadow, sources []string, err error) {
	over = map[string]bool{}
	seen := map[string]bool{}
	for _, entry := range entries {
		prior, recorded := mountedEntryAt(*state, entry.RelativePath)
		// A file of the same source is a newer version of the one that is
		// there, whichever layer the record put it in: a source marked
		// personal after it was mounted does not cover its own file.
		if entry.RelativePath == "" || !recorded || prior.Pending || prior.Personal == entry.Personal || prior.SourceName == entry.SourceName {
			kept = append(kept, entry)
			continue
		}
		hooks := prior.IsMerge() || entry.MergeHooks
		switch {
		case entry.Personal && (prior.Protected || hooks):
			why := WonByHooks
			if prior.Protected {
				why = WonByProtected
			}
			met = append(met, Shadow{RelativePath: entry.RelativePath, Winner: prior.SourceName, Losers: []string{entry.SourceName}, Protected: prior.Protected, Why: why})
		case entry.Personal:
			*state = workspace.SetCovered(*state, prior)
			seen[prior.SourceName] = true
			over[entry.RelativePath] = true
			why := WonByPersonal
			if entry.Protected {
				why = WonByProtected
			}
			met = append(met, Shadow{RelativePath: entry.RelativePath, Winner: entry.SourceName, Losers: []string{prior.SourceName}, Protected: entry.Protected, Why: why})
			kept = append(kept, entry)
		case entry.Protected || hooks:
			*state = workspace.DropCovered(*state, []string{entry.RelativePath})
			over[entry.RelativePath] = true
			if !hooks {
				// Hooks that replace another source's are said by the
				// mount itself.
				met = append(met, Shadow{RelativePath: entry.RelativePath, Winner: entry.SourceName, Losers: []string{prior.SourceName}, Protected: true, Why: WonByProtected})
			}
			kept = append(kept, entry)
		default:
			record, recordErr := toMountedStateEntry(entry, mode)
			if recordErr != nil {
				return nil, nil, nil, nil, recordErr
			}
			*state = workspace.SetCovered(*state, record)
			seen[entry.SourceName] = true
			met = append(met, Shadow{RelativePath: entry.RelativePath, Winner: prior.SourceName, Losers: []string{entry.SourceName}, Why: WonByPersonal})
		}
	}
	// What this mount itself set aside is newer than any record of the
	// path from before it.
	for _, entry := range covered {
		record, recordErr := toMountedStateEntry(entry, mode)
		if recordErr != nil {
			return nil, nil, nil, nil, recordErr
		}
		*state = workspace.SetCovered(*state, record)
		seen[entry.SourceName] = true
	}
	return kept, over, met, sortedKeys(seen), nil
}

// coveredRecords are the records PlannedState and a restore start from:
// the covered files that a personal file in state is over.
func coveredRecords(state workspace.MountState) []workspace.MountedStateEntry {
	personal := map[string]bool{}
	for _, entry := range state.Entries {
		if entry.Personal {
			personal[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
		}
	}
	var records []workspace.MountedStateEntry
	for _, entry := range state.Covered {
		if personal[runtime.NormalizeRegistryPath(entry.RelativePath)] {
			records = append(records, entry)
		}
	}
	return records
}

// BringBack puts in place the files an unmount uncovered: the ones a
// personal file had been mounted over. Each is written only when that
// gives exactly what its record says, which is what the lock describes: a
// generated file from its recorded content, a link to its source, a copy
// when the source still holds the recorded bytes. A copy whose source has
// moved on is left for csaw sync, which reads the locked commit, or csaw
// update, which moves the lock: taking the newer file here would change
// what the project holds on a command that only takes things out.
//
// sourceRoots are the directories the sources registered on this machine
// are in, as for Repair. back lists the paths that hold their file again
// and left the ones that do not.
func BringBack(projectRoot string, relativePaths []string, sourceRoots []string) (back []string, left []string, err error) {
	if len(relativePaths) == 0 {
		return nil, nil, nil
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return nil, nil, err
	}
	allowed := recordedIn(sourceRoots)
	exact := map[string]bool{}
	for _, relativePath := range relativePaths {
		entry, recorded := mountedEntryAt(state, relativePath)
		if !recorded || entry.Personal || entry.IsMerge() {
			continue
		}
		if !entry.Generated {
			if CheckSourceFile(entry.SourceName+"/"+entry.SourceRel, entry.SourcePath, entry.SourceRel) != nil || allowed(entry) != nil {
				continue
			}
			if entry.IsCopy() {
				if hash, hashErr := workspace.FileSHA256(entry.SourcePath); hashErr != nil || hash != entry.ContentSHA256 {
					continue
				}
			}
		}
		exact[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
	}

	var statuses []drift.Status
	if len(exact) > 0 {
		_, statuses, err = repair(projectRoot, func(entry workspace.MountedStateEntry) bool {
			return exact[runtime.NormalizeRegistryPath(entry.RelativePath)]
		}, allowed)
	} else {
		statuses = drift.InspectMountState(projectRoot, state, linkmode.Detect())
	}
	healthy := map[string]bool{}
	for _, status := range statuses {
		if status.Healthy {
			healthy[runtime.NormalizeRegistryPath(status.RelativePath)] = true
		}
	}
	for _, relativePath := range relativePaths {
		if healthy[runtime.NormalizeRegistryPath(relativePath)] {
			back = append(back, relativePath)
		} else {
			left = append(left, relativePath)
		}
	}
	return back, left, err
}

// Uncovers lists the paths where unmounting selection would take a
// personal file off another source's file and leave that file its path
// back, each with the name of that source. It changes nothing.
func Uncovers(projectRoot string, selection Selection) (map[string]string, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return nil, err
	}
	selected, err := filterMountedStateEntries(state.Entries, selection)
	if err != nil {
		return nil, err
	}
	reached, err := filterMountedStateEntries(state.Covered, selection)
	if err != nil {
		return nil, err
	}
	gone := map[string]bool{}
	for _, entry := range reached {
		gone[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
	}
	uncovers := map[string]string{}
	for _, entry := range selected {
		if !entry.Personal || gone[runtime.NormalizeRegistryPath(entry.RelativePath)] {
			continue
		}
		if under, covered := state.CoveredAt(entry.RelativePath); covered {
			uncovers[entry.RelativePath] = under.SourceName
		}
	}
	return uncovers, nil
}
