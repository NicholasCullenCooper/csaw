package mount

import (
	"errors"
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
	// MountedFrom names the source whose file is in the way, when the file
	// is one csaw mounted and nobody has changed. Empty when the file is
	// the project's own or has been edited.
	MountedFrom string
	// KeptAsEdit is true when mounting over the file moves it to
	// .csaw-stash/modified/ and unmount does not bring it back: an edited
	// copy, or a file put where an original is already set aside.
	KeptAsEdit bool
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
	// SkippedPaths lists the paths left as they were because the resolver
	// said to skip them. Skipped is their count.
	SkippedPaths []string
	// ReplacedHooks lists the hooks files where this run took out the
	// hooks an earlier mount had merged from another source and put this
	// one's in. A file holds one source's hooks at a time.
	ReplacedHooks []HooksReplaced
	// MergedHooks lists the hooks files this run put hooks into, by path
	// in the project. A file that already held them all is not listed.
	MergedHooks []string
	// KeptModified lists files a user edited after csaw placed them; unmount
	// preserves them under .csaw-stash/modified/ instead of deleting the edits.
	KeptModified []string
	// NotRestored lists paths whose original csaw could not put back
	// because something it did not place is there now. The original
	// stays in .csaw-stash, recorded.
	NotRestored []string
	// Sources names every source whose files this run wrote or confirmed
	// identical to the source, sorted. Their provenance is current.
	Sources []string
	// Notes say what an update that made hooks again from their source
	// left out, and why.
	Notes []string
	// NotBridged lists the generated files this run did not write because
	// the file each one loads was left as it is.
	NotBridged []Unbridged
	// Shadowed lists the paths that more than one source had a file for,
	// with the source whose file was mounted and the ones it was mounted
	// in place of.
	Shadowed []Shadow
	// Uncovered lists the paths an unmount took a personal file from
	// where it covered another source's file. That file's record is the
	// mounted one again; BringBack puts the file itself there.
	Uncovered []string
	// CoveredRefreshed counts the covered files whose record an update
	// brought up to what their source holds now.
	CoveredRefreshed int
}

// Shadow is one path two or more sources hold a file for.
type Shadow struct {
	RelativePath string
	// Winner is the source whose file is mounted at the path.
	Winner string
	// Losers are the sources whose file for the path was left out, sorted.
	Losers []string
	// Protected is true when the winner won because its source protects
	// the path.
	Protected bool
	// Why is one of the WonBy constants.
	Why string
}

// Resolve settles which source's file goes to each path, and says which
// files that left out. It changes nothing; a mount does the same before it
// writes.
func Resolve(entries []SourceEntry) ([]SourceEntry, []Shadow, error) {
	resolved, _, shadows, err := resolve(entries)
	return resolved, shadows, err
}

// resolve is Resolve, with the files that lost their path to a personal
// one: the lock still describes those.
func resolve(entries []SourceEntry) (resolved []SourceEntry, covered []SourceEntry, shadows []Shadow, err error) {
	resolved, covered, err = resolveLayers(withoutNotesOnly(entries))
	if err != nil {
		return nil, nil, nil, err
	}
	return resolved, covered, shadowsIn(entries, resolved), nil
}

// shadowsIn lists the paths where resolved holds one source's file and
// entries had another's as well.
func shadowsIn(entries []SourceEntry, resolved []SourceEntry) []Shadow {
	winners := make(map[string]SourceEntry, len(resolved))
	for _, entry := range resolved {
		winners[entry.RelativePath] = entry
	}
	losers := map[string]map[string]bool{}
	lost := map[string][]SourceEntry{}
	for _, entry := range withoutNotesOnly(entries) {
		winner, ok := winners[entry.RelativePath]
		if !ok || winner.SourceName == entry.SourceName {
			continue
		}
		if losers[entry.RelativePath] == nil {
			losers[entry.RelativePath] = map[string]bool{}
		}
		losers[entry.RelativePath][entry.SourceName] = true
		lost[entry.RelativePath] = append(lost[entry.RelativePath], entry)
	}
	shadows := make([]Shadow, 0, len(losers))
	for path, names := range losers {
		shadows = append(shadows, Shadow{
			RelativePath: path,
			Winner:       winners[path].SourceName,
			Losers:       sortedKeys(names),
			Protected:    winners[path].Protected,
			Why:          whyWon(winners[path], lost[path]),
		})
	}
	sort.Slice(shadows, func(i, j int) bool { return shadows[i].RelativePath < shadows[j].RelativePath })
	return shadows
}

// Unbridged is a generated file csaw did not write, the file it would have
// loaded, and the source both come from.
type Unbridged struct {
	RelativePath string
	Loads        string
	SourceName   string
}

// recordChanges reports whether placing next where prior is recorded puts
// other content there, or the same content from somewhere else.
func recordChanges(prior workspace.MountedStateEntry, next workspace.MountedStateEntry) bool {
	return prior.SourceName != next.SourceName ||
		prior.SourcePath != next.SourcePath ||
		prior.Mode != next.Mode ||
		prior.ContentSHA256 != next.ContentSHA256
}

// HooksReplaced says whose hooks made way for whose in one file.
type HooksReplaced struct {
	RelativePath string
	From         string
	By           string
}

// Apply places entries using the default mount mode (copy).
func Apply(projectRoot string, paths runtime.Paths, entries []SourceEntry, resolver ConflictResolver) (Result, error) {
	return ApplyWithOptions(projectRoot, paths, entries, resolver, ApplyOptions{Mode: DefaultMountMode})
}

// ApplyWithOptions places entries in the project as copies or links,
// stashing displaced originals, recording mount state, and hiding paths
// from git.
func ApplyWithOptions(projectRoot string, paths runtime.Paths, entries []SourceEntry, resolver ConflictResolver, options ApplyOptions) (Result, error) {
	entries, covered, shadowed, err := resolve(entries)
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
	// A covered file is not placed, but its record is made from the
	// source file like any other's.
	for _, entry := range covered {
		if entry.Generated {
			continue
		}
		if err := CheckSourceFile(entry.QualifiedPath, entry.FullPath, entry.SourceRel); err != nil {
			return Result{}, err
		}
	}

	currentState, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Result{}, err
	}
	currentState, _ = settlePending(projectRoot, linkmode.Detect(), currentState)
	if err := checkSpellings(projectRoot, entries, currentState.Entries); err != nil {
		return Result{}, err
	}
	currentState.Tools = workspace.AddUnique(currentState.Tools, options.Tools...)
	sort.Strings(currentState.Tools)
	currentState.Profiles = workspace.AddUnique(currentState.Profiles, options.Profiles...)
	currentState.PersonalProfiles = workspace.AddUnique(currentState.PersonalProfiles, options.PersonalProfiles...)

	// Where a personal file and another source's meet at a path that is
	// already mounted, which of them the project holds is settled here.
	entries, over, met, coveredSources, err := settleLayers(entries, covered, &currentState, mode)
	if err != nil {
		return Result{}, err
	}
	shadowed = append(shadowed, met...)
	sort.SliceStable(shadowed, func(i, j int) bool { return shadowed[i].RelativePath < shadowed[j].RelativePath })

	// csaw's records go into the stash folder from the first file on, so
	// the folder is hidden from git before anything is written to it.
	if len(entries) > 0 {
		if _, err := workspace.AddExclusion(projectRoot, runtime.StashDirName); err != nil {
			return Result{}, err
		}
	}

	result, applyErr := placeEntries(projectRoot, entries, mode, resolver, &currentState, over)
	result.Shadowed = shadowed
	// A source whose file is only recorded, under a personal one, is one
	// whose provenance this run made current as well.
	if len(coveredSources) > 0 {
		named := map[string]bool{}
		for _, name := range append(result.Sources, coveredSources...) {
			named[name] = true
		}
		result.Sources = sortedKeys(named)
	}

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
	return checkSpellings(projectRoot, entries, nil)
}

// ignoresCase reports whether the project's disk takes names that differ
// only in case for the same file, as the usual macOS and Windows disks do.
// Every project has a .git at its root, so that is what it asks about.
func ignoresCase(projectRoot string) bool {
	lower, err := os.Lstat(filepath.Join(projectRoot, ".git"))
	if err != nil {
		return false
	}
	upper, err := os.Lstat(filepath.Join(projectRoot, ".GIT"))
	return err == nil && os.SameFile(lower, upper)
}

// checkSpellings refuses a mount in which two paths differ only by case on
// a disk that ignores case: two entries of the mount, or an entry and a
// file that is already mounted. They would be one file, and csaw keeps its
// records by name: it would take its own first copy for the project's file
// and lose track of the real original.
func checkSpellings(projectRoot string, entries []SourceEntry, mounted []workspace.MountedStateEntry) error {
	type owner struct{ path, from string }
	seen := map[string]owner{}
	var first *[2]owner
	note := func(path string, from string) {
		if path == "" {
			return
		}
		path = runtime.NormalizeRegistryPath(path)
		key := strings.ToLower(path)
		if earlier, ok := seen[key]; ok {
			if earlier.path != path && first == nil {
				first = &[2]owner{earlier, {path, from}}
			}
			return
		}
		seen[key] = owner{path, from}
	}
	for _, entry := range mounted {
		note(entry.RelativePath, "already mounted from "+entry.SourceName)
	}
	for _, entry := range entries {
		note(entry.RelativePath, "from "+entry.SourceName)
	}
	if first == nil || !ignoresCase(projectRoot) {
		return nil
	}
	return fmt.Errorf("%s (%s) and %s (%s) are the same file on this disk, which does not tell upper case from lower. csaw cannot mount both. Leave one out with the profile or .csawignore, or, if one of them is already mounted, unmount it first",
		first[0].path, first[0].from, first[1].path, first[1].from)
}

// persistMountState writes the mount state after an apply. The restore
// snapshot, which `csaw mount --restore` replays, is only replaced when the
// whole apply succeeded.
func persistMountState(projectRoot string, paths runtime.Paths, state workspace.MountState, complete bool) error {
	if len(state.Entries) == 0 {
		// Nothing ended up mounted. Records written ahead of the files
		// go, and so does a stash folder that holds nothing else.
		if err := workspace.WriteMountState(projectRoot, state); err != nil {
			return err
		}
		if err := workspace.CleanupStash(workspace.FileStateStore{}, projectRoot); err != nil {
			return err
		}
		if _, err := os.Lstat(workspace.StashDir(projectRoot)); os.IsNotExist(err) {
			_, err := workspace.ReleaseExclusion(projectRoot, runtime.StashDirName)
			return err
		}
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
//
// A record always reaches the disk before the file it describes. If the run
// is cut short, csaw still knows which files are its own: a file csaw wrote
// but had no record of would look like the project's to the next mount, be
// set aside as an original, and be left behind by unmount.
//
// over names the paths where the file in place is one csaw mounted from
// another layer and the entry takes its place by rule: nobody is asked.
func placeEntries(projectRoot string, entries []SourceEntry, mode MountMode, resolver ConflictResolver, state *workspace.MountState, over map[string]bool) (result Result, err error) {
	lm := linkmode.Detect()
	store := workspace.FileStateStore{}
	currentState := *state
	touched := make(map[string]bool)
	// ahead holds the paths recorded before their files were written.
	// Whatever is still in it when this returns was never placed, and its
	// record is taken back out.
	ahead := map[string]bool{}
	defer func() {
		if len(ahead) > 0 {
			currentState = workspace.RemoveMountedEntries(currentState, sortedKeys(ahead))
		}
		*state = currentState
		result.Sources = sortedKeys(touched)
	}()

	// Read once: which paths already have an original set aside.
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return result, err
	}

	// A bridge is decided after the file it loads, whatever order the
	// entries came in. left holds the paths this run left as they were.
	entries = bridgesLast(entries)
	left := map[string]bool{}

	// Every file that goes where nothing is now is recorded in one write.
	// A path that holds something is recorded in the loop, once it has
	// been cleared: recording it sooner would call the project's own file
	// csaw's if the run stopped in between.
	for _, entry := range entries {
		if entry.MergeHooks || entry.RelativePath == "" {
			continue
		}
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return result, err
		}
		if _, err := os.Lstat(targetPath); !os.IsNotExist(err) {
			continue
		}
		// A record a stopped run made ahead for this path is made again:
		// the source may have moved on since, and the record has to say
		// what this run will write.
		if prior, recorded := mountedEntryAt(currentState, entry.RelativePath); recorded && !prior.Pending {
			continue
		}
		stateEntry, err := toMountedStateEntry(entry, mode)
		if err != nil {
			return result, err
		}
		stateEntry.Pending = true
		currentState = workspace.UpsertMountedEntry(currentState, stateEntry)
		ahead[entry.RelativePath] = true
	}
	if len(ahead) > 0 {
		if err := workspace.WriteMountState(projectRoot, currentState); err != nil {
			return result, err
		}
	}

	for _, entry := range entries {
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return result, err
		}
		if loads := entry.Loads(); loads != "" && left[loads] {
			// The file this one loads was left as it is, so the bridge
			// would load that file and be recorded as its source's
			// instructions. One an earlier mount wrote is not taken out
			// here: it goes through the loop like any file in place.
			if prior, recorded := mountedEntryAt(currentState, entry.RelativePath); !recorded || prior.Pending {
				result.NotBridged = append(result.NotBridged, Unbridged{RelativePath: entry.RelativePath, Loads: loads, SourceName: entry.SourceName})
				continue
			}
		}
		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return result, err
		}

		if entry.MergeHooks {
			if entry.Content == "" {
				continue // nothing this tool can run; notes explain why
			}
			// The record goes to disk before the hooks go into the
			// file, as it does for a file: stopped in between, csaw
			// still knows which hooks are its own to take out.
			prior, recorded := mountedEntryAt(currentState, entry.RelativePath)
			stateEntry, changed, err := hooksRecord(targetPath, entry, prior, recorded)
			if err != nil {
				return result, err
			}
			if changed {
				notYet := stateEntry
				notYet.Pending = true
				currentState = workspace.UpsertMountedEntry(currentState, notYet)
				ahead[entry.RelativePath] = true
				if err := workspace.WriteMountState(projectRoot, currentState); err != nil {
					return result, err
				}
			}
			merged, err := mergeHooksEntry(targetPath, entry)
			if err != nil {
				return result, err
			}
			if merged {
				result.MergedHooks = append(result.MergedHooks, entry.RelativePath)
			}
			if recorded && !prior.Pending && prior.IsMerge() && prior.SourceName != entry.SourceName && prior.Content != entry.Content {
				result.ReplacedHooks = append(result.ReplacedHooks, HooksReplaced{RelativePath: entry.RelativePath, From: prior.SourceName, By: entry.SourceName})
			}
			// The hooks are in: from here the record stays whatever
			// else fails.
			delete(ahead, entry.RelativePath)
			currentState = workspace.UpsertMountedEntry(currentState, stateEntry)
			touched[entry.SourceName] = true
			if stateEntry.CreatedFile && !workspace.IsGitIgnored(projectRoot, entry.RelativePath) {
				if _, err := workspace.AddExclusion(projectRoot, entry.RelativePath); err != nil {
					return result, err
				}
			}
			if merged {
				result.Linked++
			} else {
				result.AlreadyLinked++
			}
			continue
		}

		stashed := false
		prior, recorded := mountedEntryAt(currentState, entry.RelativePath)
		if _, err := os.Lstat(targetPath); err == nil {
			// Whose is the thing at this path? csaw's own only when csaw
			// has a record of putting it there: an entry in the mount
			// state, or an original it set aside to make room. Without a
			// record it is a file the project had before this mount, and
			// unmount must bring it back whatever it holds. A record made
			// ahead in this run is not one: nothing was there then, so
			// whatever is there now came from somewhere else.
			placedEntry, placed := prior, recorded && !ahead[entry.RelativePath]
			aside := originalAside(manifest, entry.RelativePath)
			same := alreadyMounted(lm, mode, targetPath, entry)
			// mine: csaw's file, as csaw left it. edited: csaw's file with
			// the user's changes in it. sameSource: the file being mounted
			// is a newer version of the one that is there.
			mine := placed && untouchedPlacement(lm, targetPath, placedEntry)
			edited := placed && !mine && editedPlacement(targetPath, placedEntry)
			sameSource := placed && placedEntry.SourceName == entry.SourceName
			// stillOriginal: the original for this path is aside and
			// the path still holds that very original. A mount stopped
			// between recording a file and removing it leaves that.
			stillOriginal := false
			if aside && !mine {
				stillOriginal, err = workspace.HoldsStashedOriginal(store, projectRoot, entry.RelativePath)
				if err != nil {
					return result, err
				}
			}

			switch {
			case same && (placed || aside):
				stateEntry, err := toMountedStateEntry(entry, mode)
				if err != nil {
					return result, err
				}
				currentState = workspace.UpsertMountedEntry(currentState, stateEntry)
				delete(ahead, entry.RelativePath)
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
				if !same && !SameAsEntry(targetPath, entry) && !(placed && over[entry.RelativePath]) {
					conflict := Conflict{
						RelativePath: entry.RelativePath,
						SourceName:   entry.SourceName,
						SourcePath:   entry.FullPath,
						TargetPath:   targetPath,
						KeptAsEdit:   !mine && !stillOriginal && (edited || aside),
					}
					if mine {
						conflict.MountedFrom = placedEntry.SourceName
					}
					action, err = resolver.Resolve(conflict)
					if err != nil {
						return result, err
					}
				}
				if action == ConflictSkip {
					result.Skipped++
					result.SkippedPaths = append(result.SkippedPaths, entry.RelativePath)
					left[entry.RelativePath] = true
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
				case stillOriginal:
					// The original itself, already safe aside. It only
					// has to make room; keeping it as an edit would
					// duplicate it.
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

		// The path is clear. A path csaw has no record for is recorded
		// now, before the file goes in. So is one whose record is about
		// to say something else: another source's file, or a newer one.
		// Stopped after the write, the old record would call the new
		// file an edited copy of the old one.
		stateEntry, err := toMountedStateEntry(entry, mode)
		if err == nil && (!recorded || recordChanges(prior, stateEntry)) {
			notYet := stateEntry
			notYet.Pending = true
			currentState = workspace.UpsertMountedEntry(currentState, notYet)
			if !recorded {
				// A record that replaces an earlier one stays if the
				// file cannot be placed: the path's exclude line and
				// its original, if one is aside, still hang on it.
				ahead[entry.RelativePath] = true
			}
			err = workspace.WriteMountState(projectRoot, currentState)
		}
		if err == nil {
			err = placeEntry(lm, mode, entry, targetPath)
		}
		if err != nil {
			// The file is not there, so its record goes (ahead, on
			// return) and the original it displaced comes back now.
			if stashed {
				if _, restoreErr := workspace.RestoreFile(store, projectRoot, entry.RelativePath); restoreErr == nil {
					result.Stashed--
				}
			}
			return result, err
		}
		delete(ahead, entry.RelativePath)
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

// bridgesLast returns the entries with every generated bridge after the
// rest, each group in the order it came.
func bridgesLast(entries []SourceEntry) []SourceEntry {
	ordered := make([]SourceEntry, 0, len(entries))
	var bridges []SourceEntry
	for _, entry := range entries {
		if entry.Loads() != "" {
			bridges = append(bridges, entry)
			continue
		}
		ordered = append(ordered, entry)
	}
	return append(ordered, bridges...)
}

// hooksRecord returns the mount-state record for a merge entry. changed
// says it differs from the record csaw already has for the path, and has
// to be written before the hooks go into the file.
//
// The record says which of the entry's groups the file held before csaw
// came to it: those are the project's own, and unmount leaves them. When an
// earlier mount's hooks are recorded for the path and this entry's are
// different, the earlier ones are taken out here, the way an earlier
// mount's file is replaced; otherwise they would stay in the file with no
// record left to remove them by.
func hooksRecord(targetPath string, entry SourceEntry, prior workspace.MountedStateEntry, recorded bool) (workspace.MountedStateEntry, bool, error) {
	owned, err := hooks.Decode(entry.Content)
	if err != nil {
		return workspace.MountedStateEntry{}, false, err
	}
	record := workspace.MountedStateEntry{
		RelativePath:  entry.RelativePath,
		SourceName:    entry.SourceName,
		SourcePath:    entry.FullPath,
		SourceRel:     entry.SourceRel,
		Protected:     entry.Protected,
		Mode:          workspace.ModeMergeHooks,
		Content:       entry.Content,
		ContentSHA256: workspace.ContentSHA256([]byte(entry.Content)),
	}
	earlier := recorded && prior.IsMerge()
	_, statErr := os.Lstat(targetPath)
	gone := os.IsNotExist(statErr)
	if earlier && prior.Content == entry.Content {
		record.CreatedFile = prior.CreatedFile
		record.AlreadyThere = prior.AlreadyThere
		if gone && (!prior.CreatedFile || prior.AlreadyThere != "") {
			// The file has been deleted since, and what the project had
			// in it went too. The one csaw writes now is all csaw's.
			record.CreatedFile = true
			record.AlreadyThere = ""
			return record, true, nil
		}
		return record, false, nil
	}
	if earlier {
		mine, err := ownHooks(prior)
		if err != nil {
			return workspace.MountedStateEntry{}, false, err
		}
		if _, err := hooks.Remove(targetPath, mine, prior.CreatedFile); err != nil {
			return workspace.MountedStateEntry{}, false, err
		}
		record.CreatedFile = prior.CreatedFile
	}
	there, err := hooks.Present(targetPath, owned)
	if err != nil {
		return workspace.MountedStateEntry{}, false, err
	}
	if hooks.Count(there) > 0 {
		record.AlreadyThere = hooks.Encode(there)
	}
	if _, err := os.Lstat(targetPath); os.IsNotExist(err) {
		record.CreatedFile = true
	}
	return record, true, nil
}

// ownHooks returns the groups csaw added for a merge entry: what it merged,
// less what the file already held. They are what unmount takes out.
func ownHooks(entry workspace.MountedStateEntry) (hooks.Config, error) {
	owned, err := hooks.Decode(entry.Content)
	if err != nil {
		return hooks.Config{}, err
	}
	if entry.AlreadyThere == "" {
		return owned, nil
	}
	there, err := hooks.Decode(entry.AlreadyThere)
	if err != nil {
		return hooks.Config{}, err
	}
	return hooks.Without(owned, there), nil
}

// mergeHooksEntry merges an owned hooks fragment into the tool's hooks file.
// The target existing is normal, not a conflict: user groups stay, csaw's
// are appended. merged is false when the file already held every group.
func mergeHooksEntry(targetPath string, entry SourceEntry) (bool, error) {
	owned, err := hooks.Decode(entry.Content)
	if err != nil {
		return false, err
	}
	if _, missing, err := hooks.Inspect(targetPath, owned); err == nil && missing == 0 {
		return false, nil
	}
	if _, err := hooks.Merge(targetPath, owned); err != nil {
		return false, err
	}
	return true, nil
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
	return IsMountedLink(lm, targetPath, entry.FullPath)
}

// settlePending decides what each record made ahead of its file stands
// for now. csaw writes a record before the file it describes, so a run
// stopped in between leaves records for paths it never wrote to. Such a
// record still holds while its path is empty: csaw meant to fill it. Once
// something is there, the record is right only if that something is what it
// describes, the same bytes or the same link; csaw writes a file whole or
// not at all. Anything else was put there since by the user, the record is
// dropped, and the file is the project's from then on.
//
// Hooks share their file with the project, so a hooks file that holds none
// of the hooks on record is the empty path, not the user's file in the
// way: the record stays and the hooks are still to go in. What it no longer
// says is that csaw made the file.
//
// The one case this cannot tell apart is a file the user made at such a
// path with exactly the bytes csaw would have written. It is taken for
// csaw's; the same bytes are still in the source.
func settlePending(projectRoot string, lm linkmode.Mode, state workspace.MountState) (workspace.MountState, bool) {
	changed := false
	var void []string
	for index := range state.Entries {
		entry := &state.Entries[index]
		if !entry.Pending {
			continue
		}
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			continue
		}
		// The write this record was made for may have stopped half way
		// and left its temporary file. It goes here: when the record is
		// dropped below, nothing else will look beside this path.
		runtime.RemoveStaleTemps(targetPath)
		if _, err := os.Lstat(targetPath); err != nil {
			continue
		}
		if entry.IsMerge() {
			own, err := ownHooks(*entry)
			if err != nil {
				continue
			}
			present, _, err := hooks.Inspect(targetPath, own)
			if err != nil {
				continue
			}
			if present == 0 {
				// The hooks never went in, and they are still owed:
				// an update that had taken the earlier ones out to
				// put these in has nothing else to make them from.
				// The record stays, so check reports them missing
				// and update puts them in. The file is someone
				// else's all the same: csaw did not make what is
				// there, nothing in it is csaw's, and git is not
				// asked to hide it.
				if _, err := workspace.ReleaseExclusion(projectRoot, entry.RelativePath); err != nil {
					continue
				}
				entry.CreatedFile = false
				entry.AlreadyThere = ""
			}
			entry.Pending = false
			changed = true
			continue
		}
		if untouchedPlacement(lm, targetPath, *entry) {
			entry.Pending = false
		} else {
			void = append(void, entry.RelativePath)
		}
		changed = true
	}
	for _, relativePath := range void {
		// The line that hides the path from git goes while the record
		// still names it.
		_, _ = workspace.ReleaseExclusion(projectRoot, relativePath)
	}
	if len(void) > 0 {
		state = workspace.RemoveMountedEntries(state, void)
	}
	return state, changed
}

// Settle applies settlePending to the project's mount state on disk.
// Commands that look at the state before they mount call it first, so what
// they see is what the mount will act on.
func Settle(projectRoot string) error {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return err
	}
	settled, changed := settlePending(projectRoot, linkmode.Detect(), state)
	if !changed {
		return nil
	}
	return workspace.WriteMountState(projectRoot, settled)
}

// IsMountedLink reports whether targetPath holds the link csaw makes for
// sourcePath. A link that points anywhere else is not csaw's, whatever the
// mount state says about the path: the user put it there, and it is theirs
// to keep.
func IsMountedLink(lm linkmode.Mode, targetPath string, sourcePath string) bool {
	if !linkmode.IsLink(lm, targetPath, sourcePath) {
		return false
	}
	healthy, _ := linkmode.Verify(lm, targetPath, sourcePath, runtime.PathsEqual)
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
		return IsMountedLink(lm, targetPath, placed.SourcePath)
	}
	info, err := os.Lstat(targetPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	actualHash, err := workspace.FileSHA256(targetPath)
	return err == nil && actualHash == placed.ContentSHA256
}

// editedPlacement reports whether targetPath holds a file csaw placed that
// has been changed since: a copy with other bytes in it, or a plain file
// where csaw put a link, which is what an editor leaves when it saves by
// writing a new file over the old name. Call it after untouchedPlacement
// said no.
func editedPlacement(targetPath string, placed workspace.MountedStateEntry) bool {
	if placed.IsMerge() {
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

// Check reports, without writing anything, whether entries can be mounted.
// Commands that replace a mount run it before removing the old one, so a
// mount that cannot go ahead leaves the old one in place.
func Check(projectRoot string, entries []SourceEntry) error {
	resolved, _, err := resolveLayers(withoutNotesOnly(entries))
	if err != nil {
		return err
	}
	return ValidateTargets(projectRoot, resolved)
}

// Unmount removes the selected mounted files and puts back the originals
// they displaced.
//
// It can be stopped at any point and run again. The mount state on disk
// stops listing a path before that path's original comes back, so a second
// run never takes a restored original for one of csaw's copies.
func Unmount(projectRoot string, selection Selection) (result Result, err error) {
	return unmount(projectRoot, selection, false)
}

// UnmountKeepingPersonal removes every mounted file but the personal ones,
// which stay exactly as they are. It is the first half of a sync: the lock
// says what the other sources' files should be, and has nothing to say
// about a personal file. The records of the files they cover go too, and
// the mount that follows makes them again from what it places.
func UnmountKeepingPersonal(projectRoot string) (Result, error) {
	return unmount(projectRoot, Selection{}, true)
}

func unmount(projectRoot string, selection Selection, keepPersonal bool) (result Result, err error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Result{}, err
	}
	lm := linkmode.Detect()
	// A record a stopped mount made ahead of its file is settled first:
	// what is at such a path now may be the user's, and then it is not
	// csaw's to remove.
	if settled, changed := settlePending(projectRoot, lm, state); changed {
		state = settled
		if err := workspace.WriteMountState(projectRoot, state); err != nil {
			return Result{}, err
		}
	}

	selected, err := filterMountedStateEntries(state.Entries, selection)
	if err != nil {
		return Result{}, err
	}
	// Its own copy: state.Entries is rewritten as paths are dropped below.
	selected = append([]workspace.MountedStateEntry(nil), selected...)
	if keepPersonal {
		shared := selected[:0]
		for _, entry := range selected {
			if !entry.Personal {
				shared = append(shared, entry)
			}
		}
		selected = shared
		// The tools and the profiles on record are those of the mount
		// that is going, and the one that follows names its own. Only the
		// personal profiles stay with the personal files.
		state.Tools = nil
		state.Profiles = append([]string(nil), state.PersonalProfiles...)
	}
	// A covered file the selection reaches goes with it: nothing in the
	// project is that file, so its record is all there is to take out. One
	// the selection does not reach has its path back once the personal file
	// over it is gone.
	reached, err := filterMountedStateEntries(state.Covered, selection)
	if err != nil {
		return Result{}, err
	}
	gone := make([]string, 0, len(reached))
	for _, entry := range reached {
		gone = append(gone, entry.RelativePath)
	}
	state = workspace.DropCovered(state, gone)

	store := workspace.FileStateStore{}

	// What can be known to fail is settled before anything is removed.
	for _, entry := range selected {
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return Result{}, err
		}
		if !entry.IsMerge() {
			continue
		}
		owned, err := ownHooks(entry)
		if err != nil {
			return Result{}, err
		}
		// A link where csaw's merged file was is something put there
		// since. It holds nothing of csaw's, and unmount leaves it alone.
		if _, _, err := hooks.Inspect(targetPath, owned); err != nil && !errors.Is(err, runtime.ErrNotPlainFile) {
			return Result{}, fmt.Errorf("%w\ncsaw has to take its hooks back out of that file. Nothing was changed; fix the file and run this again", err)
		}
	}

	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return Result{}, err
	}

	var removedPaths []string
	// However this ends, the state on disk says how far it got.
	defer func() {
		if err == nil {
			return
		}
		state = workspace.RemoveMountedEntries(state, removedPaths)
		_ = workspace.WriteMountState(projectRoot, state)
		removeTempsBeside(projectRoot, removedPaths)
		cleanupEmptyDirs(projectRoot, removedPaths)
	}()

	for _, entry := range selected {
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return result, err
		}
		if entry.IsMerge() {
			// Only what csaw added comes out, and only a file csaw made
			// is deleted when that leaves it empty.
			owned, err := ownHooks(entry)
			if err != nil {
				return result, err
			}
			deleted, err := hooks.Remove(targetPath, owned, entry.CreatedFile)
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
				if actualHash == entry.ContentSHA256 || sameAsSource(entry, actualHash) {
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
			case !entry.IsCopy() && IsMountedLink(lm, targetPath, entry.SourcePath):
				if err := os.Remove(targetPath); err != nil {
					return result, err
				}
				result.Removed++
			case !entry.IsCopy() && info.Mode().IsRegular():
				// A plain file where csaw placed a link: an editor that
				// saves by writing a new file over the old name leaves
				// this. It holds the user's work and is kept like an
				// edited copy.
				kept, err := workspace.StashModified(projectRoot, entry.RelativePath)
				if err != nil {
					return result, err
				}
				result.KeptModified = append(result.KeptModified, kept)
				result.Removed++
			}
		} else if !os.IsNotExist(err) {
			return result, err
		}

		if entry.Personal {
			if uncovered, was := workspace.Uncover(state, entry.RelativePath); was {
				// The file this one covered has the path again, so the
				// path stays mounted: hidden from git, with the project's
				// own file, if there was one, still aside. Only the record
				// is put back here. The file is read from a source, and
				// BringBack does that for the command that can say which
				// sources this machine has.
				state = uncovered
				if err := workspace.WriteMountState(projectRoot, state); err != nil {
					return result, err
				}
				result.Uncovered = append(result.Uncovered, entry.RelativePath)
				continue
			}
		}

		if originalAside(manifest, entry.RelativePath) {
			if _, err := os.Lstat(targetPath); err == nil {
				// Something csaw did not place is still here: a folder,
				// or a link put where a copy was. The original stays
				// aside and the path stays recorded, so unmount can be
				// run again once the path is clear.
				result.NotRestored = append(result.NotRestored, entry.RelativePath)
				continue
			} else if !os.IsNotExist(err) {
				return result, err
			}
			// The line that hides this path from git goes while the
			// record still says csaw holds the path: after the record
			// nothing would remember the line, and it would go on
			// hiding the user's file.
			if _, err := workspace.ReleaseExclusion(projectRoot, entry.RelativePath); err != nil {
				return result, err
			}
			// Then the record, before the original comes back. Were
			// the original restored first, a run stopped in between
			// would leave a record calling the user's file csaw's copy,
			// and the next unmount would remove it.
			state = workspace.RemoveMountedEntries(state, []string{entry.RelativePath})
			if err := workspace.WriteMountState(projectRoot, state); err != nil {
				return result, err
			}
			restored, err := workspace.RestoreFile(store, projectRoot, entry.RelativePath)
			if err != nil {
				return result, err
			}
			if restored {
				result.Restored++
			}
			removedPaths = append(removedPaths, entry.RelativePath)
			continue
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

	restored, blocked, err := restoreStranded(store, projectRoot, state)
	result.Restored += restored
	result.NotRestored = append(result.NotRestored, blocked...)
	if err != nil {
		return result, err
	}

	// A copy the manifest does not record, with the bytes of the file
	// in place, is what a stopped run leaves. It has nothing to add.
	stillMounted := func(relativePath string) bool {
		_, mounted := mountedEntryAt(state, relativePath)
		return mounted
	}
	if err := workspace.DropCopiesOfFilesInPlace(store, projectRoot, stillMounted); err != nil {
		return result, err
	}
	workspace.SweepStashTemps(projectRoot)
	if err := workspace.CleanupStash(store, projectRoot); err != nil {
		return result, err
	}
	if _, err := os.Stat(workspace.StashDir(projectRoot)); os.IsNotExist(err) {
		if _, err := workspace.ReleaseExclusion(projectRoot, runtime.StashDirName); err != nil {
			return result, err
		}
	}

	removeTempsBeside(projectRoot, removedPaths)
	// The exclude file is rewritten on most runs, which clears what a
	// stopped write of it left. An unmount with no line to take out does
	// not rewrite it, so it looks here.
	if excludePath, err := workspace.ExcludePath(projectRoot); err == nil {
		runtime.RemoveStaleTemps(excludePath)
	}
	cleanupEmptyDirs(projectRoot, removedPaths)

	return result, nil
}

// removeTempsBeside removes, beside each path that is no longer mounted,
// the temporary files a stopped csaw left while writing it.
func removeTempsBeside(projectRoot string, relativePaths []string) {
	for _, relativePath := range relativePaths {
		if targetPath, err := workspace.ProjectPath(projectRoot, relativePath); err == nil {
			runtime.RemoveStaleTemps(targetPath)
		}
	}
}

// sameAsSource reports whether hash is that of the entry's source file as
// it is now. A copy that differs from its record but holds exactly what
// its source holds has nothing of the user's in it: a mount or an update
// that was killed after writing the file and before recording it leaves
// that. Keeping it as an edit would only duplicate the source's file.
func sameAsSource(entry workspace.MountedStateEntry, hash string) bool {
	if entry.Generated || entry.SourcePath == "" {
		return false
	}
	if err := CheckSourceFile(entry.SourceName+"/"+entry.SourceRel, entry.SourcePath, entry.SourceRel); err != nil {
		return false
	}
	sourceHash, err := workspace.FileSHA256(entry.SourcePath)
	return err == nil && sourceHash == hash
}

// restoreStranded puts back originals whose paths are no longer mounted. A
// mount or an unmount that was cut short can leave one: set aside, with
// nothing of csaw's in its place. It returns how many came back and the
// paths where something else is in the way.
func restoreStranded(store workspace.StateStore, projectRoot string, state workspace.MountState) (int, []string, error) {
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil || len(manifest) == 0 {
		return 0, nil, err
	}
	paths := make([]string, 0, len(manifest))
	for relativePath := range manifest {
		paths = append(paths, relativePath)
	}
	sort.Strings(paths)

	restored := 0
	var blocked []string
	for _, relativePath := range paths {
		if _, mounted := mountedEntryAt(state, relativePath); mounted {
			continue
		}
		targetPath, err := workspace.ProjectPath(projectRoot, relativePath)
		if err != nil {
			return restored, blocked, err
		}
		if _, err := os.Lstat(targetPath); err == nil {
			// The original itself, when a mount stopped between copying
			// it aside and removing it: the copy has nothing to add.
			// Anything else is the user's, and the original waits.
			dropped, err := workspace.DropStashedIfSame(store, projectRoot, relativePath)
			if err != nil {
				return restored, blocked, err
			}
			if !dropped {
				blocked = append(blocked, relativePath)
			}
			continue
		} else if !os.IsNotExist(err) {
			return restored, blocked, err
		}
		ok, err := workspace.RestoreFile(store, projectRoot, relativePath)
		if err != nil {
			return restored, blocked, err
		}
		if ok {
			restored++
		}
	}
	return restored, blocked, nil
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
	// The files personal ones cover are part of the mount the record
	// describes: mounted again, each is covered again.
	for _, entry := range append(append([]workspace.MountedStateEntry(nil), state.Entries...), coveredRecords(state)...) {
		entries = append(entries, SourceEntry{
			SourceName:    entry.SourceName,
			RelativePath:  entry.RelativePath,
			QualifiedPath: entry.SourceName + "/" + entry.RelativePath,
			FullPath:      entry.SourcePath,
			SourceRel:     entry.SourceRel,
			Protected:     entry.Protected,
			Personal:      entry.Personal,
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
//
// What it reads, it reads from where the project's mount record says the
// file came from. sourceRoots are the directories the sources registered
// on this machine are in, and a record that names a file anywhere else
// stops the repair: see CheckRecordedSource.
func Repair(projectRoot string, sourceRoots []string) (result Result, statuses []drift.Status, err error) {
	return repair(projectRoot, nil, recordedIn(sourceRoots))
}

// RepairHooks is Repair for the hooks files named and nothing else. A
// command that has moved those files' records to another checkout calls it
// to bring the hooks to what that checkout holds, without taking newer
// versions of anything the command was not asked about: not other files,
// and not hooks whose record it did not move.
func RepairHooks(projectRoot string, relativePaths []string, sourceRoots []string) (Result, error) {
	return repairHooks(projectRoot, relativePaths, recordedIn(sourceRoots))
}

func repairHooks(projectRoot string, relativePaths []string, allowed func(workspace.MountedStateEntry) error) (Result, error) {
	if len(relativePaths) == 0 {
		return Result{}, nil
	}
	named := make(map[string]bool, len(relativePaths))
	for _, relativePath := range relativePaths {
		named[relativePath] = true
	}
	result, _, err := repair(projectRoot, func(entry workspace.MountedStateEntry) bool {
		return entry.IsMerge() && named[entry.RelativePath]
	}, allowed)
	return result, err
}

// repair is Repair for the entries only picks, or for all of them when it
// is nil. allowed is asked about a record before the source file it names
// is read into the project.
func repair(projectRoot string, only func(workspace.MountedStateEntry) bool, allowed func(workspace.MountedStateEntry) error) (result Result, statuses []drift.Status, err error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Result{}, nil, err
	}

	lm := linkmode.Detect()
	state, stateChanged := settlePending(projectRoot, lm, state)

	statuses = drift.InspectMountState(projectRoot, state, lm)

	entryIndex := make(map[string]int, len(state.Entries))
	for i, entry := range state.Entries {
		entryIndex[entry.RelativePath] = i
	}
	refreshed := make(map[string]bool)
	// Hooks files the source no longer gives anything to: their records
	// go once csaw's hooks are out.
	var dropped []string
	// However this ends, the state on disk says what was refreshed. A
	// copy written here and left with its old hash on record would look
	// like the user's edit from then on.
	defer func() {
		result.Sources = sortedKeys(refreshed)
		if err != nil && stateChanged {
			_ = workspace.WriteMountState(projectRoot, workspace.RemoveMountedEntries(state, dropped))
		}
	}()

	for _, status := range statuses {
		if status.Healthy {
			continue
		}
		index, ok := entryIndex[status.RelativePath]
		if !ok {
			continue
		}
		entry := &state.Entries[index]
		if only != nil && !only(*entry) {
			continue
		}
		if holdsSourceAlready(status) {
			// The copy is already what update would write: an update
			// that was killed after writing it, or the same change made
			// on both sides. There is nothing to overwrite; the record
			// catches up.
			entry.ContentSHA256 = status.ActualHash
			entry.SourceSHA256 = status.ActualHash
			if held, pathErr := workspace.ProjectPath(projectRoot, entry.RelativePath); pathErr == nil {
				entry.ContentBytes = workspace.FileSize(held)
			}
			stateChanged = true
			refreshed[entry.SourceName] = true
			result.Linked++
			continue
		}
		if !status.NeedsUpdate() {
			continue
		}
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return result, statuses, err
		}

		if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
			return result, statuses, err
		}

		switch {
		case entry.IsMerge():
			// Merged hooks are made from the source's hooks file, so
			// they are made again from that file as it is now, the way
			// a copy is taken again from a file that changed. A file
			// that is gone is not read, and what is merged stays.
			if _, statErr := os.Lstat(entry.SourcePath); entry.SourcePath != "" && statErr == nil {
				if err := allowed(*entry); err != nil {
					return result, statuses, err
				}
			}
			now, notes, known := hooksFromSourceNow(*entry)
			if !known || now != entry.Content {
				result.Notes = append(result.Notes, notes...)
			}
			if known && now != entry.Content {
				if now == "" {
					// The source gives this tool nothing to run any
					// more. csaw's hooks come out, as they would on
					// mounting the profile again.
					mine, err := ownHooks(*entry)
					if err != nil {
						return result, statuses, err
					}
					deleted, err := hooks.Remove(targetPath, mine, entry.CreatedFile)
					if err != nil {
						return result, statuses, err
					}
					if deleted || entry.CreatedFile {
						if _, err := workspace.ReleaseExclusion(projectRoot, entry.RelativePath); err != nil {
							return result, statuses, err
						}
					}
					dropped = append(dropped, entry.RelativePath)
					stateChanged = true
					refreshed[entry.SourceName] = true
					result.Removed++
					continue
				}
				next := SourceEntry{
					SourceName:   entry.SourceName,
					RelativePath: entry.RelativePath,
					FullPath:     entry.SourcePath,
					SourceRel:    entry.SourceRel,
					Protected:    entry.Protected,
					MergeHooks:   true,
					Content:      now,
				}
				// What was merged before comes out here, and the
				// record goes to disk before the new hooks go in, as
				// on a mount.
				record, _, err := hooksRecord(targetPath, next, *entry, true)
				if err != nil {
					return result, statuses, err
				}
				*entry = record
				entry.Pending = true
				stateChanged = true
				if err := workspace.WriteMountState(projectRoot, state); err != nil {
					return result, statuses, err
				}
				if _, err := mergeHooksEntry(targetPath, next); err != nil {
					return result, statuses, err
				}
				entry.Pending = false
				result.Notes = append(result.Notes, scriptsNotMounted(projectRoot, *entry)...)
			} else {
				owned, err := hooks.Decode(entry.Content)
				if err != nil {
					return result, statuses, err
				}
				if _, missing, err := hooks.Inspect(targetPath, owned); err == nil && missing == 0 {
					// Every hook on record is in the file. What is
					// wrong is in the source, which cannot be read
					// as it is now, and nothing here changes that.
					continue
				}
				// Hooks the file held before csaw came to it are the
				// project's, and unmount leaves them. One of those
				// that has since been deleted is put back here by
				// csaw, and is csaw's from now on. The record says so
				// before the hook goes in.
				still, err := stillThere(targetPath, entry.AlreadyThere)
				if err != nil {
					return result, statuses, err
				}
				if still != entry.AlreadyThere {
					entry.AlreadyThere = still
					stateChanged = true
					if err := workspace.WriteMountState(projectRoot, state); err != nil {
						return result, statuses, err
					}
				}
				created, err := hooks.Merge(targetPath, owned)
				if err != nil {
					return result, statuses, err
				}
				if created {
					// The file was deleted and csaw wrote it again:
					// nothing in it is the project's any more.
					entry.CreatedFile = true
					entry.AlreadyThere = ""
					stateChanged = true
				}
			}
			if entry.Pending {
				// A record a stopped run made ahead: its hooks are in now.
				entry.Pending = false
				stateChanged = true
			}
			result.MergedHooks = append(result.MergedHooks, entry.RelativePath)
			if entry.CreatedFile && !workspace.IsGitIgnored(projectRoot, entry.RelativePath) {
				if _, err := workspace.AddExclusion(projectRoot, entry.RelativePath); err != nil {
					return result, statuses, err
				}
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
			if err := allowed(*entry); err != nil {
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
			entry.ContentBytes = workspace.FileSize(targetPath)
			stateChanged = true
		default:
			if err := CheckSourceFile(entry.SourceName+"/"+entry.SourceRel, entry.SourcePath, entry.SourceRel); err != nil {
				return result, statuses, err
			}
			if err := allowed(*entry); err != nil {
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
		if entry.Pending {
			// A record a stopped mount made ahead: its file is in now.
			entry.Pending = false
			stateChanged = true
		}
		if _, err := workspace.AddExclusion(projectRoot, status.RelativePath); err != nil {
			return result, statuses, err
		}
		refreshed[entry.SourceName] = true
		result.Linked++
	}
	// A file a personal one covers is not in the project, so there is no
	// copy to refresh. Its record is what the lock is written from, and it
	// has to move with its source like the files beside it: left behind,
	// the lock would name the source's new commit and this file's old
	// content, which no one could mount.
	if only == nil {
		for index := range state.Covered {
			under := &state.Covered[index]
			if under.Generated || under.IsMerge() || under.Mode != string(ModeCopy) || under.SourcePath == "" {
				continue
			}
			if _, statErr := os.Lstat(under.SourcePath); statErr != nil {
				continue // gone from its source: left as recorded
			}
			if err := CheckSourceFile(under.SourceName+"/"+under.SourceRel, under.SourcePath, under.SourceRel); err != nil {
				return result, statuses, err
			}
			if err := allowed(*under); err != nil {
				return result, statuses, err
			}
			hash, err := workspace.FileSHA256(under.SourcePath)
			if err != nil {
				return result, statuses, err
			}
			if hash == under.ContentSHA256 {
				continue
			}
			under.ContentSHA256 = hash
			under.SourceSHA256 = hash
			under.ContentBytes = workspace.FileSize(under.SourcePath)
			stateChanged = true
			refreshed[under.SourceName] = true
			result.CoveredRefreshed++
		}
	}
	if len(dropped) > 0 {
		state = workspace.RemoveMountedEntries(state, dropped)
	}
	if stateChanged {
		if err := workspace.WriteMountState(projectRoot, state); err != nil {
			return result, statuses, err
		}
	}
	cleanupEmptyDirs(projectRoot, dropped)

	return result, drift.InspectMountState(projectRoot, state, lm), nil
}

// hooksFromSourceNow plans a merge record's hooks again, from the source
// file they were made from and for the same tool. content is what a mount
// would record today, "" when the file gives the tool nothing it can run,
// and notes say what was left out. known is false when there is nothing to
// plan from, and what is merged stays as it is: the record names no tool
// csaw merges hooks for, the source file is gone, or the file cannot be
// read as hooks today. A file that does not parse, or that has become a
// link out of its source, is a mistake in the source and not a decision to
// have no hooks, and hooks are often what keeps an agent from something:
// taking them out over a typing error would fail open. The note says so.
func hooksFromSourceNow(entry workspace.MountedStateEntry) (content string, notes []string, known bool) {
	tool, ok := hooksToolAt(entry.RelativePath)
	if !ok || entry.SourcePath == "" {
		return "", nil, false
	}
	if _, err := os.Lstat(entry.SourcePath); err != nil {
		return "", nil, false
	}
	qualified := entry.SourceName + "/" + entry.SourceRel
	err := CheckSourceFile(qualified, entry.SourcePath, entry.SourceRel)
	if err == nil {
		if _, loadErr := hooks.Load(entry.SourcePath); loadErr != nil {
			err = fmt.Errorf("%s: %w", qualified, loadErr)
		}
	}
	if err != nil {
		return "", []string{fmt.Sprintf("%v. The hooks in %s were left as they are; fix the source and run csaw update again", err, entry.RelativePath)}, false
	}
	planned := planHookMerges(SourceEntry{
		SourceName:    entry.SourceName,
		RelativePath:  entry.SourceRel,
		QualifiedPath: entry.SourceName + "/" + entry.SourceRel,
		FullPath:      entry.SourcePath,
		SourceRel:     entry.SourceRel,
		Protected:     entry.Protected,
	}, []ToolSpec{tool})
	for _, one := range planned {
		notes = append(notes, one.Notes...)
		if one.Content != "" {
			content = one.Content
		}
	}
	return content, notes, true
}

// stillThere returns the part of a record's AlreadyThere, the hooks a file
// held before csaw merged the same ones, that the file holds now.
func stillThere(targetPath string, alreadyThere string) (string, error) {
	if alreadyThere == "" {
		return "", nil
	}
	was, err := hooks.Decode(alreadyThere)
	if err != nil {
		return "", err
	}
	now, err := hooks.Present(targetPath, was)
	if err != nil {
		return "", err
	}
	if hooks.Count(now) == 0 {
		return "", nil
	}
	return hooks.Encode(now), nil
}

// scriptsNotMounted says which scripts the hooks just merged call that are
// not in the project. An update takes a source's changed hooks and no file
// that is new to the profile, so a hook that calls a script added with it
// would fail until the profile is mounted again.
func scriptsNotMounted(projectRoot string, entry workspace.MountedStateEntry) []string {
	target, ok := hooks.TargetAt(entry.RelativePath)
	if !ok {
		return nil
	}
	owned, err := hooks.Decode(entry.Content)
	if err != nil {
		return nil
	}
	var notes []string
	for _, script := range hooks.ScriptsCalled(owned, target) {
		scriptPath, err := workspace.ProjectPath(projectRoot, script)
		if err != nil {
			continue
		}
		if _, err := os.Lstat(scriptPath); os.IsNotExist(err) {
			notes = append(notes, fmt.Sprintf("the hooks now in %s call %s, which is not mounted. csaw update takes changed files, not new ones: run csaw use <profile> again to mount it", entry.RelativePath, script))
		}
	}
	return notes
}

// hooksToolAt returns the tool whose hooks file is at path in a project.
func hooksToolAt(path string) (ToolSpec, bool) {
	for _, tool := range sortedTools(allToolSpecs()) {
		if target, ok := hooks.Targets[tool.HooksMerge]; ok && target.Path == path {
			return tool, true
		}
	}
	return ToolSpec{}, false
}

// holdsSourceAlready reports whether a mounted copy that does not match its
// record holds exactly what its source holds now.
func holdsSourceAlready(status drift.Status) bool {
	if !status.Copy || status.ActualHash == "" || status.ActualHash != status.SourceHash {
		return false
	}
	return status.Issue == drift.IssueStaleAndModified || status.Issue == drift.IssueProtectedContentDrift
}

func resolveConflictsByPriority(entries []SourceEntry) ([]SourceEntry, error) {
	groups := make(map[string][]SourceEntry)
	for _, entry := range entries {
		groups[entry.RelativePath] = append(groups[entry.RelativePath], entry)
	}

	resolved := make([]SourceEntry, 0, len(entries))
	var problems []string
	var withinSource []string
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
			// The protected file wins over other sources. Two files of
			// its own source on the path are still two files, and
			// protection says nothing about which of them is meant.
			var own []SourceEntry
			for _, candidate := range group {
				if candidate.SourceName == protected.SourceName {
					own = append(own, candidate)
				}
			}
			if within := collidingInOneSource(own); within != "" {
				withinSource = append(withinSource, fmt.Sprintf("%s (%s)", entry.RelativePath, within))
				continue
			}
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
			// Two files of one source that land on one path: priority is
			// between sources and cannot settle it.
			if within := collidingInOneSource(group); within != "" {
				withinSource = append(withinSource, fmt.Sprintf("%s (%s)", entry.RelativePath, within))
				continue
			}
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

	if len(withinSource) > 0 {
		sort.Strings(withinSource)
		deduped := dedupeStrings(withinSource)
		hint := "Rename one of the two in the source, or leave one out of the profile"
		if strings.Contains(strings.Join(deduped, " "), "/experimental/") {
			hint = "A file under an experimental/ folder is mounted where the stable one of that name goes, so the two cannot be mounted together. Rename the experimental one, or mount without experimental files (includeExperimental in the profile, --include-experimental on the command)"
		}
		return nil, fmt.Errorf("two files of one source would be mounted at the same path: %s\n%s", strings.Join(deduped, "; "), hint)
	}

	if len(problems) > 0 {
		sort.Strings(problems)
		deduped := dedupeStrings(problems)
		return nil, fmt.Errorf("ambiguous mount selection; multiple sources with equal priority provide the same target path: %s\nUse source priority to resolve: csaw source add <name> <url> --priority <n>", strings.Join(deduped, "; "))
	}

	return resolved, nil
}

// collidingInOneSource describes the first pair of entries in group that
// come from the same source, by the paths they have in it, or returns ""
// when every entry is from a different source.
func collidingInOneSource(group []SourceEntry) string {
	for i := range group {
		for j := i + 1; j < len(group); j++ {
			if group[i].SourceName != group[j].SourceName {
				continue
			}
			paths := []string{group[i].SourceRel, group[j].SourceRel}
			sort.Strings(paths)
			return fmt.Sprintf("%s and %s, both in %s", paths[0], paths[1], group[i].SourceName)
		}
	}
	return ""
}

// withoutNotesOnly drops entries that exist only to carry Notes, which the
// CLI prints and the engine must not place: one with no project path, and
// one for a hooks file that gives a tool nothing it can run. The second
// names the tool's hooks file and no source. Left in, it stood against
// another source's hooks for that file as a rival of equal priority, which
// stopped the mount, and it had the tool's folder made for nothing.
func withoutNotesOnly(entries []SourceEntry) []SourceEntry {
	kept := make([]SourceEntry, 0, len(entries))
	for _, entry := range entries {
		if entry.RelativePath == "" || (entry.MergeHooks && entry.Content == "") {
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
		Personal:     entry.Personal,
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
		if info, err := os.Stat(entry.FullPath); err == nil {
			stateEntry.ContentBytes = info.Size()
		}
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
	resolved, covered, err := resolveLayers(withoutNotesOnly(entries))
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
	for _, entry := range covered {
		stateEntry, err := toMountedStateEntry(entry, mode)
		if err != nil {
			return workspace.MountState{}, err
		}
		state = workspace.SetCovered(state, stateEntry)
	}
	sort.Slice(state.Entries, func(i, j int) bool {
		return state.Entries[i].RelativePath < state.Entries[j].RelativePath
	})
	return state, nil
}

// MountedMatching lists the mounted entries a selection covers, as an
// unmount of that selection would take them. It changes nothing.
func MountedMatching(projectRoot string, selection Selection) ([]workspace.MountedStateEntry, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return nil, err
	}
	return filterMountedStateEntries(state.Entries, selection)
}
