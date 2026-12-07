package mount

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/hooks"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type ConflictAction string

const (
	ConflictOverwrite ConflictAction = "overwrite"
	ConflictSkip      ConflictAction = "skip"
)

type Conflict struct {
	RelativePath string
	SourceName   string
	SourcePath   string
	TargetPath   string
}

type ConflictResolver interface {
	Resolve(Conflict) (ConflictAction, error)
}

type Result struct {
	// Linked counts files placed (copied, written, or linked).
	Linked        int
	Stashed       int
	Skipped       int
	AlreadyLinked int
	Removed       int
	Restored      int
	// KeptModified lists files a user edited after csaw placed them; unmount
	// preserves them under .csaw-stash/modified/ instead of deleting the edits.
	KeptModified []string
	// Sources names every source whose files this run wrote or confirmed
	// identical to the source, sorted. Their provenance is current.
	Sources []string
}

// Apply places entries using the default mount mode (copy).
func Apply(projectRoot string, paths runtime.Paths, entries []SourceEntry, resolver ConflictResolver) (Result, error) {
	return ApplyWithOptions(projectRoot, paths, entries, resolver, ApplyOptions{Mode: DefaultMountMode})
}

// ApplyWithOptions places entries in the project as copies or links,
// stashing displaced originals, recording mount state, and hiding paths
// from git.
func ApplyWithOptions(projectRoot string, paths runtime.Paths, entries []SourceEntry, resolver ConflictResolver, options ApplyOptions) (Result, error) {
	var err error
	entries, err = resolveConflictsByPriority(withoutNotesOnly(entries))
	if err != nil {
		return Result{}, err
	}

	mode := options.Mode
	if mode == "" {
		mode = DefaultMountMode
	}

	// Catch what can be known up front before anything is written, so the
	// common failures leave the project untouched.
	if err := ValidateTargets(projectRoot, entries); err != nil {
		return Result{}, err
	}

	currentState, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Result{}, err
	}
	currentState.Tools = workspace.AddUnique(currentState.Tools, options.Tools...)
	sort.Strings(currentState.Tools)
	currentState.Profiles = workspace.AddUnique(currentState.Profiles, options.Profiles...)

	result, applyErr := placeEntries(projectRoot, entries, mode, resolver, &currentState)

	// Record what was placed even when a later entry failed: a file csaw
	// wrote but did not record would be invisible to unmount and would
	// look like a conflict to the next mount.
	persistErr := persistMountState(projectRoot, paths, currentState, applyErr == nil)
	if applyErr != nil {
		if result.Linked > 0 {
			return result, fmt.Errorf("%w\n%d file(s) were placed before the failure and are recorded; csaw unmount removes them", applyErr, result.Linked)
		}
		return result, applyErr
	}
	return result, persistErr
}

// ValidateTargets checks, without writing anything, that entries can be
// placed: csaw may write git's exclude file for this checkout, every target
// is inside the project, every source file is a file inside its source, and
// every hooks file csaw would merge into is well-formed JSON.
func ValidateTargets(projectRoot string, entries []SourceEntry) error {
	// csaw hides what it mounts through git's exclude file. Whether it may
	// write that file is settled now, not after files are in place.
	if _, err := workspace.ExcludePath(projectRoot); err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.RelativePath == "" {
			continue
		}
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return err
		}
		if entry.MergeHooks {
			if entry.Content == "" {
				continue
			}
			owned, err := hooks.Decode(entry.Content)
			if err != nil {
				return err
			}
			if _, _, err := hooks.Inspect(targetPath, owned); err != nil {
				return fmt.Errorf("cannot merge hooks into %s: %w", entry.RelativePath, err)
			}
			continue
		}
		if entry.Generated {
			continue
		}
		if err := CheckSourceFile(entry.QualifiedPath, entry.FullPath, entry.SourceRel); err != nil {
			return err
		}
	}
	return nil
}

// persistMountState writes the mount state after an apply. The restore
// snapshot, which `csaw mount --restore` replays, is only replaced when the
// whole apply succeeded.
func persistMountState(projectRoot string, paths runtime.Paths, state workspace.MountState, complete bool) error {
	if len(state.Entries) == 0 {
		return nil
	}
	sort.Slice(state.Entries, func(i, j int) bool {
		return state.Entries[i].RelativePath < state.Entries[j].RelativePath
	})
	if err := workspace.WriteMountState(projectRoot, state); err != nil {
		return err
	}
	if complete {
		if err := workspace.WriteRestoreState(paths, projectRoot, state); err != nil {
			return err
		}
	}
	_, err := workspace.AddExclusion(projectRoot, runtime.StashDirName)
	return err
}

// placeEntries writes each entry into the project and records it in state.
// On error it returns what it placed so far; state already reflects it.
func placeEntries(projectRoot string, entries []SourceEntry, mode MountMode, resolver ConflictResolver, state *workspace.MountState) (Result, error) {
	lm := linkmode.Detect()
	store := workspace.FileStateStore{}
	currentState := *state
	touched := make(map[string]bool)
	result := Result{}
	defer func() {
		*state = currentState
		result.Sources = sortedKeys(touched)
	}()

	// Read once: which paths already have an original set aside.
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return result, err
	}

	for _, entry := range entries {
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return result, err
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return result, err
		}

		if entry.MergeHooks {
			if entry.Content == "" {
				continue // nothing this tool can run; notes explain why
			}
			stateEntry, merged, err := mergeHooksEntry(projectRoot, targetPath, entry)
			if err != nil {
				return result, err
			}
			currentState = workspace.UpsertMountedEntry(currentState, stateEntry)
			touched[entry.SourceName] = true
			if merged {
				result.Linked++
			} else {
				result.AlreadyLinked++
			}
			continue
		}

		stashed := false
		if _, err := os.Lstat(targetPath); err == nil {
			// Whose is the thing at this path? csaw's own only when csaw
			// has a record of putting it there: an entry in the mount
			// state, or an original it set aside to make room. Without a
			// record it is a file the project had before this mount, and
			// unmount must bring it back whatever it holds.
			placedEntry, placed := mountedEntryAt(currentState, entry.RelativePath)
			aside := originalAside(manifest, entry.RelativePath)
			same := alreadyMounted(lm, mode, targetPath, entry)
			// mine: csaw's file, as csaw left it. edited: csaw's copy with
			// the user's changes in it. sameSource: the file being mounted
			// is a newer version of the one that is there.
			mine := placed && untouchedPlacement(lm, targetPath, placedEntry)
			edited := placed && !mine && editedPlacement(targetPath, placedEntry)
			sameSource := placed && placedEntry.SourceName == entry.SourceName

			switch {
			case same && (placed || aside):
				stateEntry, err := toMountedStateEntry(entry, mode)
				if err != nil {
					return result, err
				}
				currentState = workspace.UpsertMountedEntry(currentState, stateEntry)
				touched[entry.SourceName] = true
				if !workspace.IsGitIgnored(projectRoot, entry.RelativePath) {
					if _, err := workspace.AddExclusion(projectRoot, entry.RelativePath); err != nil {
						return result, err
					}
				}
				result.AlreadyLinked++
				continue

			case sameSource && mine:
				// csaw's own file, behind its source. It is replaced.
				// Whatever it displaced is already aside and stays the
				// original.
				if err := os.Remove(targetPath); err != nil {
					return result, err
				}

			case sameSource && edited:
				// The same file with the user's edits in it. The edits
				// are kept, as unmount keeps them.
				kept, err := workspace.StashModified(projectRoot, entry.RelativePath)
				if err != nil {
					return result, err
				}
				result.KeptModified = append(result.KeptModified, kept)

			default:
				// The project's own file, or one mounted from another
				// source. When it already holds what csaw would write
				// there is nothing to ask.
				action := ConflictOverwrite
				if !same && !SameAsEntry(targetPath, entry) {
					action, err = resolver.Resolve(Conflict{
						RelativePath: entry.RelativePath,
						SourceName:   entry.SourceName,
						SourcePath:   entry.FullPath,
						TargetPath:   targetPath,
					})
					if err != nil {
						return result, err
					}
				}
				if action == ConflictSkip {
					result.Skipped++
					continue
				}

				stat, err := os.Stat(targetPath)
				if err == nil && stat.IsDir() {
					return result, fmt.Errorf("cannot overwrite directory target for %s", entry.RelativePath)
				}

				switch {
				case mine:
					// A file csaw mounted from another source. Nothing
					// of the user's is in it.
					if err := os.Remove(targetPath); err != nil {
						return result, err
					}
				case edited || aside:
					// The original for this path is already kept, or
					// never existed, and it is what unmount must bring
					// back. What is here came later, so it goes with the
					// edited files instead of taking the original's place.
					info, err := os.Lstat(targetPath)
					if err != nil {
						return result, err
					}
					if !info.Mode().IsRegular() {
						return result, fmt.Errorf("%s holds something that is not a plain file, and csaw already keeps a record for that path in %s. Move what is there out of the way and mount again", entry.RelativePath, runtime.StashDirName)
					}
					kept, err := workspace.StashModified(projectRoot, entry.RelativePath)
					if err != nil {
						return result, err
					}
					result.KeptModified = append(result.KeptModified, kept)
				default:
					// The project's own file: set aside as the original
					// and brought back on unmount.
					if err := workspace.StashFile(store, projectRoot, entry.RelativePath, entry.FullPath); err != nil {
						return result, err
					}
					result.Stashed++
					stashed = true

					if err := os.Remove(targetPath); err != nil {
						return result, err
					}
				}
			}
		} else if !os.IsNotExist(err) {
			return result, err
		}

		// Describe the entry before writing it, then record it the moment
		// it is written, so no later failure can leave it unrecorded.
		stateEntry, err := toMountedStateEntry(entry, mode)
		if err == nil {
			err = placeEntry(lm, mode, entry, targetPath)
		}
		if err != nil {
			// The entry never made it into state, so unmount would not
			// know to bring the displaced original back. Do it now.
			if stashed {
				if _, restoreErr := workspace.RestoreFile(store, projectRoot, entry.RelativePath); restoreErr == nil {
					result.Stashed--
				}
			}
			return result, err
		}
		currentState = workspace.UpsertMountedEntry(currentState, stateEntry)
		touched[entry.SourceName] = true
		result.Linked++

		// Only add git exclude if the path isn't already covered by .gitignore
		if !workspace.IsGitIgnored(projectRoot, entry.RelativePath) {
			if _, err := workspace.AddExclusion(projectRoot, entry.RelativePath); err != nil {
				return result, err
			}
		}
	}

	return result, nil
}

// mergeHooksEntry merges an owned hooks fragment into the tool's hooks file.
// The target existing is normal, not a conflict: user groups stay, csaw's
// are appended. Git exclusion is added only for a file csaw created.
func mergeHooksEntry(projectRoot string, targetPath string, entry SourceEntry) (workspace.MountedStateEntry, bool, error) {
	owned, err := hooks.Decode(entry.Content)
	if err != nil {
		return workspace.MountedStateEntry{}, false, err
	}
	stateEntry := workspace.MountedStateEntry{
		RelativePath:  entry.RelativePath,
		SourceName:    entry.SourceName,
		SourcePath:    entry.FullPath,
		SourceRel:     entry.SourceRel,
		Protected:     entry.Protected,
		Mode:          workspace.ModeMergeHooks,
		Content:       entry.Content,
		ContentSHA256: workspace.ContentSHA256([]byte(entry.Content)),
	}
	if _, missing, err := hooks.Inspect(targetPath, owned); err == nil && missing == 0 {
		return stateEntry, false, nil
	}
	created, err := hooks.Merge(targetPath, owned)
	if err != nil {
		return workspace.MountedStateEntry{}, false, err
	}
	if created {
		stateEntry.CreatedFile = true
		if !workspace.IsGitIgnored(projectRoot, entry.RelativePath) {
			if _, err := workspace.AddExclusion(projectRoot, entry.RelativePath); err != nil {
				return workspace.MountedStateEntry{}, false, err
			}
		}
	}
	return stateEntry, true, nil
}

// placeEntry writes a generated file, copies the source, or creates a link,
// depending on the entry and mode.
func placeEntry(lm linkmode.Mode, mode MountMode, entry SourceEntry, targetPath string) error {
	if entry.Generated {
		// Through a temporary file and a rename, so a link sitting at
		// the path is replaced rather than written through.
		return runtime.WriteFileAtomic(targetPath, []byte(entry.Content), 0o644)
	}
	if _, err := os.Stat(entry.FullPath); err != nil {
		return err
	}
	if mode == ModeCopy {
		_, err := workspace.CopyFile(entry.FullPath, targetPath)
		return err
	}
	return linkmode.Create(lm, entry.FullPath, targetPath)
}

// alreadyMounted reports whether targetPath already holds what entry would
// produce: the same bytes for generated and copied entries, or the expected
// link for linked ones.
func alreadyMounted(lm linkmode.Mode, mode MountMode, targetPath string, entry SourceEntry) bool {
	if entry.Generated || mode == ModeCopy {
		info, err := os.Lstat(targetPath)
		if err != nil || !info.Mode().IsRegular() {
			return false
		}
		actualHash, err := workspace.FileSHA256(targetPath)
		if err != nil {
			return false
		}
		if entry.Generated {
			return actualHash == workspace.ContentSHA256([]byte(entry.Content))
		}
		sourceHash, err := workspace.FileSHA256(entry.FullPath)
		return err == nil && actualHash == sourceHash
	}
	if !linkmode.IsLink(lm, targetPath, entry.FullPath) {
		return false
	}
	healthy, _ := linkmode.Verify(lm, targetPath, entry.FullPath, runtime.PathsEqual)
	return healthy
}

// mountedEntryAt returns the mount state's entry for relativePath: csaw's
// record that it placed a file there.
func mountedEntryAt(state workspace.MountState, relativePath string) (workspace.MountedStateEntry, bool) {
	want := runtime.NormalizeRegistryPath(relativePath)
	for _, entry := range state.Entries {
		if runtime.NormalizeRegistryPath(entry.RelativePath) == want {
			return entry, true
		}
	}
	return workspace.MountedStateEntry{}, false
}

// originalAside reports whether csaw is already keeping an original it
// moved out of relativePath to make room.
func originalAside(manifest workspace.Manifest, relativePath string) bool {
	if _, ok := manifest[relativePath]; ok {
		return true
	}
	_, ok := manifest[runtime.NormalizeRegistryPath(relativePath)]
	return ok
}

// untouchedPlacement reports whether targetPath still holds exactly what
// csaw recorded placing there: the same bytes for a copy, the link for a
// linked file.
func untouchedPlacement(lm linkmode.Mode, targetPath string, placed workspace.MountedStateEntry) bool {
	if placed.IsMerge() {
		return false
	}
	if !placed.IsCopy() {
		return linkmode.IsLink(lm, targetPath, placed.SourcePath)
	}
	info, err := os.Lstat(targetPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	actualHash, err := workspace.FileSHA256(targetPath)
	return err == nil && actualHash == placed.ContentSHA256
}

// editedPlacement reports whether targetPath holds a copy csaw placed that
// has been changed since. Call it after untouchedPlacement said no.
func editedPlacement(targetPath string, placed workspace.MountedStateEntry) bool {
	if placed.IsMerge() || !placed.IsCopy() {
		return false
	}
	info, err := os.Lstat(targetPath)
	return err == nil && info.Mode().IsRegular()
}

// SameAsEntry reports whether targetPath is a plain file that already holds
// exactly what mounting entry would put there. Such a file is never a
// question for the user, in either mount mode.
func SameAsEntry(targetPath string, entry SourceEntry) bool {
	info, err := os.Lstat(targetPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	actualHash, err := workspace.FileSHA256(targetPath)
	if err != nil {
		return false
	}
	if entry.Generated {
		return actualHash == workspace.ContentSHA256([]byte(entry.Content))
	}
	sourceHash, err := workspace.FileSHA256(entry.FullPath)
	return err == nil && actualHash == sourceHash
}

func Unmount(projectRoot string, selection Selection) (Result, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Result{}, err
	}

	selected, err := filterMountedStateEntries(state.Entries, selection)
	if err != nil {
		return Result{}, err
	}

	lm := linkmode.Detect()

	store := workspace.FileStateStore{}
	result := Result{}
	var removedPaths []string

	for _, entry := range selected {
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return result, err
		}
		if entry.IsMerge() {
			owned, err := hooks.Decode(entry.Content)
			if err != nil {
				return result, err
			}
			deleted, err := hooks.Remove(targetPath, owned)
			if err != nil {
				return result, err
			}
			result.Removed++
			if deleted || entry.CreatedFile {
				if _, err := workspace.ReleaseExclusion(projectRoot, entry.RelativePath); err != nil {
					return result, err
				}
			}
			removedPaths = append(removedPaths, entry.RelativePath)
			continue
		}
		if info, err := os.Lstat(targetPath); err == nil {
			switch {
			case entry.IsCopy() && info.Mode().IsRegular():
				actualHash, err := workspace.FileSHA256(targetPath)
				if err != nil {
					return result, err
				}
				if actualHash == entry.ContentSHA256 {
					if err := os.Remove(targetPath); err != nil {
						return result, err
					}
				} else {
					kept, err := workspace.StashModified(projectRoot, entry.RelativePath)
					if err != nil {
						return result, err
					}
					result.KeptModified = append(result.KeptModified, kept)
				}
				result.Removed++
			case !entry.IsCopy() && linkmode.IsLink(lm, targetPath, entry.SourcePath):
				if err := os.Remove(targetPath); err != nil {
					return result, err
				}
				result.Removed++
			}
		} else if !os.IsNotExist(err) {
			return result, err
		}

		restored, err := workspace.RestoreFile(store, projectRoot, entry.RelativePath)
		if err != nil {
			return result, err
		}
		if restored {
			result.Restored++
		}

		if _, err := workspace.ReleaseExclusion(projectRoot, entry.RelativePath); err != nil {
			return result, err
		}
		removedPaths = append(removedPaths, entry.RelativePath)
	}

	state = workspace.RemoveMountedEntries(state, removedPaths)
	if err := workspace.WriteMountState(projectRoot, state); err != nil {
		return result, err
	}
	if err := workspace.CleanupStash(store, projectRoot); err != nil {
		return result, err
	}
	if _, err := os.Stat(workspace.StashDir(projectRoot)); os.IsNotExist(err) {
		if _, err := workspace.ReleaseExclusion(projectRoot, runtime.StashDirName); err != nil {
			return result, err
		}
	}

	cleanupEmptyDirs(projectRoot, removedPaths)

	return result, nil
}

// cleanupEmptyDirs removes empty directories left behind after file removal.
// It collects all ancestor directories, sorts deepest-first, and removes each
// one that is empty. It never removes projectRoot itself.
func cleanupEmptyDirs(projectRoot string, removedPaths []string) {
	// Collect all ancestor directories of removed files
	candidates := make(map[string]bool)
	for _, relPath := range removedPaths {
		dir := filepath.Dir(filepath.FromSlash(relPath))
		for dir != "." && dir != "" {
			candidates[dir] = true
			dir = filepath.Dir(dir)
		}
	}

	// Sort deepest first so children are removed before parents
	sorted := make([]string, 0, len(candidates))
	for dir := range candidates {
		sorted = append(sorted, dir)
	}
	sort.Slice(sorted, func(i, j int) bool {
		return len(sorted[i]) > len(sorted[j])
	})

	for _, dir := range sorted {
		absDir := filepath.Join(projectRoot, dir)
		// A directory that is a link is the user's, and removing it
		// would remove the link whatever it points at.
		if info, err := os.Lstat(absDir); err != nil || !info.IsDir() {
			continue
		}
		entries, err := os.ReadDir(absDir)
		if err != nil || len(entries) > 0 {
			continue
		}
		os.Remove(absDir)
	}
}

func EntriesFromMountedState(state workspace.MountState) []SourceEntry {
	entries := make([]SourceEntry, 0, len(state.Entries))
	for _, entry := range state.Entries {
		entries = append(entries, SourceEntry{
			SourceName:    entry.SourceName,
			RelativePath:  entry.RelativePath,
			QualifiedPath: entry.SourceName + "/" + entry.RelativePath,
			FullPath:      entry.SourcePath,
			SourceRel:     entry.SourceRel,
			Protected:     entry.Protected,
			Generated:     entry.Generated,
			Content:       entry.Content,
			MergeHooks:    entry.IsMerge(),
		})
	}
	return entries
}

// Repair brings unhealthy entries back without discarding anything:
// missing or stale copies are rewritten from the source, missing or drifted
// links are recreated, missing generated files are rewritten. Locally
// modified files are left alone and reported in the returned statuses.
func Repair(projectRoot string) (Result, []drift.Status, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Result{}, nil, err
	}

	lm := linkmode.Detect()

	statuses := drift.InspectMountState(projectRoot, state, lm)
	result := Result{}

	entryIndex := make(map[string]int, len(state.Entries))
	for i, entry := range state.Entries {
		entryIndex[entry.RelativePath] = i
	}
	stateChanged := false
	refreshed := make(map[string]bool)

	for _, status := range statuses {
		if status.Healthy || !status.NeedsUpdate() {
			continue
		}
		index, ok := entryIndex[status.RelativePath]
		if !ok {
			continue
		}
		entry := &state.Entries[index]
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return result, statuses, err
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return result, statuses, err
		}

		switch {
		case entry.IsMerge():
			owned, err := hooks.Decode(entry.Content)
			if err != nil {
				return result, statuses, err
			}
			created, err := hooks.Merge(targetPath, owned)
			if err != nil {
				return result, statuses, err
			}
			if created {
				entry.CreatedFile = true
				stateChanged = true
			}
			refreshed[entry.SourceName] = true
			result.Linked++
			continue
		case entry.Generated:
			if err := runtime.WriteFileAtomic(targetPath, []byte(entry.Content), 0o644); err != nil {
				return result, statuses, err
			}
		case entry.Mode == "copy":
			// The source may have changed since the mount: what was a
			// file can now be a link to somewhere else.
			if err := CheckSourceFile(entry.SourceName+"/"+entry.SourceRel, entry.SourcePath, entry.SourceRel); err != nil {
				return result, statuses, err
			}
			// Remove a stale copy first so the rename cannot race a reader.
			if _, err := os.Lstat(targetPath); err == nil {
				if err := os.Remove(targetPath); err != nil {
					return result, statuses, err
				}
			}
			hash, err := workspace.CopyFile(entry.SourcePath, targetPath)
			if err != nil {
				return result, statuses, err
			}
			entry.ContentSHA256 = hash
			entry.SourceSHA256 = hash
			stateChanged = true
		default:
			if err := CheckSourceFile(entry.SourceName+"/"+entry.SourceRel, entry.SourcePath, entry.SourceRel); err != nil {
				return result, statuses, err
			}
			if _, err := os.Lstat(targetPath); err == nil {
				if err := os.Remove(targetPath); err != nil {
					return result, statuses, err
				}
			} else if !os.IsNotExist(err) {
				return result, statuses, err
			}
			if err := linkmode.Create(lm, entry.SourcePath, targetPath); err != nil {
				return result, statuses, err
			}
		}
		if _, err := workspace.AddExclusion(projectRoot, status.RelativePath); err != nil {
			return result, statuses, err
		}
		refreshed[entry.SourceName] = true
		result.Linked++
	}
	result.Sources = sortedKeys(refreshed)

	if stateChanged {
		if err := workspace.WriteMountState(projectRoot, state); err != nil {
			return result, statuses, err
		}
	}

	return result, drift.InspectMountState(projectRoot, state, lm), nil
}

func resolveConflictsByPriority(entries []SourceEntry) ([]SourceEntry, error) {
	groups := make(map[string][]SourceEntry)
	for _, entry := range entries {
		groups[entry.RelativePath] = append(groups[entry.RelativePath], entry)
	}

	resolved := make([]SourceEntry, 0, len(entries))
	var problems []string
	var protectionViolations []string

	for _, entry := range entries {
		group := groups[entry.RelativePath]
		if len(group) < 2 {
			resolved = append(resolved, entry)
			continue
		}

		// If any entry in the group is protected, the protected one always wins
		// (regardless of priority). Protection overrides priority.
		var protected *SourceEntry
		for i := range group {
			if group[i].Protected {
				if protected != nil && protected.SourceName != group[i].SourceName {
					// Two different sources both protect the same path — hard error
					protectionViolations = append(protectionViolations,
						fmt.Sprintf("%s (protected by both %s and %s)",
							entry.RelativePath, protected.SourceName, group[i].SourceName))
				}
				protected = &group[i]
			}
		}
		if protected != nil {
			if entry.SourceName == protected.SourceName {
				resolved = append(resolved, *protected)
			}
			continue
		}

		// Find the winner (highest priority)
		best := group[0]
		tied := false
		for _, candidate := range group[1:] {
			if candidate.Priority > best.Priority {
				best = candidate
				tied = false
			} else if candidate.Priority == best.Priority {
				tied = true
			}
		}

		if tied {
			names := make([]string, len(group))
			for i, g := range group {
				names[i] = g.SourceName
			}
			sort.Strings(names)
			problems = append(problems, fmt.Sprintf("%s (%s)", entry.RelativePath, strings.Join(names, ", ")))
			continue
		}

		// Only add the winner once
		if entry.SourceName == best.SourceName {
			resolved = append(resolved, best)
		}
	}

	if len(protectionViolations) > 0 {
		sort.Strings(protectionViolations)
		deduped := dedupeStrings(protectionViolations)
		return nil, fmt.Errorf("protection conflict; multiple sources protect the same path: %s", strings.Join(deduped, "; "))
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		deduped := dedupeStrings(problems)
		return nil, fmt.Errorf("ambiguous mount selection; multiple sources with equal priority provide the same target path: %s\nUse source priority to resolve: csaw source add <name> <url> --priority <n>", strings.Join(deduped, "; "))
	}

	return resolved, nil
}

// withoutNotesOnly drops entries that exist only to carry Notes (no
// project path), which the CLI prints and the engine must not place.
func withoutNotesOnly(entries []SourceEntry) []SourceEntry {
	kept := make([]SourceEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.RelativePath == "" {
			continue
		}
		kept = append(kept, entry)
	}
	return kept
}

func dedupeStrings(values []string) []string {
	seen := make(map[string]bool)
	out := values[:0]
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func filterMountedStateEntries(entries []workspace.MountedStateEntry, selection Selection) ([]workspace.MountedStateEntry, error) {
	if selection.IsEmpty() {
		return append([]workspace.MountedStateEntry(nil), entries...), nil
	}

	filtered := make([]workspace.MountedStateEntry, 0, len(entries))
	for _, entry := range entries {
		sourceEntry := SourceEntry{
			SourceName:    entry.SourceName,
			RelativePath:  entry.RelativePath,
			QualifiedPath: entry.SourceName + "/" + entry.RelativePath,
			FullPath:      entry.SourcePath,
			Protected:     entry.Protected,
		}
		include, err := matchesQualified(sourceEntry, selection.IncludePatterns, true)
		if err != nil {
			return nil, err
		}
		if !include {
			continue
		}
		exclude, err := matchesQualified(sourceEntry, selection.ExcludePatterns, false)
		if err != nil {
			return nil, err
		}
		if exclude {
			continue
		}
		filtered = append(filtered, entry)
	}
	return filtered, nil
}

// toMountedStateEntry records how an entry was placed. Copy entries carry the
// hash of the bytes written (equal to the source hash at mount time);
// symlink entries carry a source hash only when protected.
func toMountedStateEntry(entry SourceEntry, mode MountMode) (workspace.MountedStateEntry, error) {
	stateEntry := workspace.MountedStateEntry{
		RelativePath: entry.RelativePath,
		SourceName:   entry.SourceName,
		SourcePath:   entry.FullPath,
		SourceRel:    entry.SourceRel,
		Protected:    entry.Protected,
	}
	if entry.MergeHooks {
		stateEntry.Mode = workspace.ModeMergeHooks
		stateEntry.Content = entry.Content
		stateEntry.ContentSHA256 = workspace.ContentSHA256([]byte(entry.Content))
		return stateEntry, nil
	}
	if entry.Generated {
		stateEntry.Generated = true
		stateEntry.Content = entry.Content
		stateEntry.ContentSHA256 = workspace.ContentSHA256([]byte(entry.Content))
		return stateEntry, nil
	}
	if mode == ModeCopy {
		hash, err := workspace.FileSHA256(entry.FullPath)
		if err != nil {
			return workspace.MountedStateEntry{}, err
		}
		stateEntry.Mode = string(ModeCopy)
		stateEntry.ContentSHA256 = hash
		stateEntry.SourceSHA256 = hash
		return stateEntry, nil
	}
	stateEntry.Mode = string(ModeSymlink)
	if !entry.Protected {
		return stateEntry, nil
	}

	hash, err := workspace.FileSHA256(entry.FullPath)
	if err != nil {
		return workspace.MountedStateEntry{}, err
	}
	stateEntry.SourceSHA256 = hash
	return stateEntry, nil
}

// PlannedState describes what ApplyWithOptions would record for entries,
// without touching the project. Used to compare a planned mount against the
// lock before anything changes.
func PlannedState(entries []SourceEntry, mode MountMode) (workspace.MountState, error) {
	resolved, err := resolveConflictsByPriority(withoutNotesOnly(entries))
	if err != nil {
		return workspace.MountState{}, err
	}
	if mode == "" {
		mode = DefaultMountMode
	}
	var state workspace.MountState
	for _, entry := range resolved {
		if entry.MergeHooks && entry.Content == "" {
			continue
		}
		stateEntry, err := toMountedStateEntry(entry, mode)
		if err != nil {
			return workspace.MountState{}, err
		}
		state = workspace.UpsertMountedEntry(state, stateEntry)
	}
	sort.Slice(state.Entries, func(i, j int) bool {
		return state.Entries[i].RelativePath < state.Entries[j].RelativePath
	})
	return state, nil
}
