package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

const (
	mountStateFileName   = "mount-state.json"
	restoreStateFileName = "restore-state.json"
)

type MountedStateEntry struct {
	RelativePath string `json:"relative_path"`
	SourceName   string `json:"source_name"`
	SourcePath   string `json:"source_path"`
	// SourceRel is the file's path inside its source ("rules/go.md"). Unlike
	// SourcePath it is the same on every machine, so the lock records it.
	SourceRel    string `json:"source_rel,omitempty"`
	Protected    bool   `json:"protected,omitempty"`
	SourceSHA256 string `json:"source_sha256,omitempty"`
	// Mode is "copy" for entries csaw wrote as plain files and empty or
	// "symlink" for links. Copy entries record ContentSHA256 (the bytes
	// written) and SourceSHA256 (the source at mount time; equal at first)
	// so drift can tell local edits from source updates.
	Mode string `json:"mode,omitempty"`
	// Generated entries are real files csaw wrote from Content (e.g., the
	// CLAUDE.md bridge). ContentSHA256 lets unmount and drift tell csaw's
	// bytes apart from a user's later edits.
	Generated     bool   `json:"generated,omitempty"`
	Content       string `json:"content,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	// ContentBytes is the size of the bytes ContentSHA256 is the hash of,
	// for an entry written as a copy: whatever sets the one sets the
	// other. A record made before csaw kept sizes has none.
	ContentBytes int64 `json:"content_bytes,omitempty"`
	// CreatedFile marks a merge target file that did not exist before csaw
	// merged into it, so unmount can drop its git exclusion when it deletes
	// the file again.
	CreatedFile bool `json:"created_file,omitempty"`
	// AlreadyThere holds, for a merge entry, the groups in Content that the
	// file had before csaw merged into it, encoded like Content. They are
	// the project's own, and unmount leaves them where they are.
	AlreadyThere string `json:"already_there,omitempty"`
	// Pending marks a record that was written before its file, which is
	// how every record starts. It is cleared once the file is in place. A
	// run stopped in between leaves it set, and then the record counts as
	// csaw's only while the path is empty or holds exactly what the record
	// says: anything else at the path was put there by someone else.
	Pending bool `json:"pending,omitempty"`
	// Personal marks a file from a source this machine's configuration
	// calls personal. It is mounted like any other and is left out of the
	// lock: the lock says what the project holds for everyone.
	Personal bool `json:"personal,omitempty"`
}

// ModeMergeHooks marks an entry whose Content is an owned hooks fragment
// merged into a tool's hooks file.
const ModeMergeHooks = "merge-hooks"

// IsMerge reports whether the entry is merged into a shared file rather
// than placed as its own file.
func (e MountedStateEntry) IsMerge() bool {
	return e.Mode == ModeMergeHooks
}

// IsCopy reports whether the entry was written as a plain file rather than
// linked. Generated entries are always plain files.
func (e MountedStateEntry) IsCopy() bool {
	return e.Generated || e.Mode == "copy"
}

// MountedSource records where a source stood when its files were mounted
// or last refreshed: provenance for the bytes in the project. It is written
// at that moment rather than read from the checkout later, because the
// checkout moves on with every `csaw pull` while the mounted copies stay.
type MountedSource struct {
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"`
	URL  string `json:"url,omitempty"`
	// RefRequested is the branch, tag, or commit the source was asked to
	// track (a project pin or the source's own ref); empty means the
	// default branch.
	RefRequested string `json:"ref_requested,omitempty"`
	// RefResolved is the commit the files came from.
	RefResolved string `json:"ref_resolved,omitempty"`
}

type MountState struct {
	Entries []MountedStateEntry `json:"entries"`
	// Tools are the tools the mount was projected for ("claude", "codex").
	Tools []string `json:"tools,omitempty"`
	// Profiles are the profiles used to build the mount, in the order they
	// were mounted. A mount made from paths alone has none.
	Profiles []string `json:"profiles,omitempty"`
	// Sources holds provenance for each source that has mounted entries.
	Sources []MountedSource `json:"sources,omitempty"`
	// Covered holds, for a path where a personal file is mounted, the
	// record of the file another source has for that path: what the lock
	// describes there, and what comes back when the personal file goes.
	// Nothing in the project is that file while it is covered.
	Covered []MountedStateEntry `json:"covered,omitempty"`
	// PersonalProfiles are the profiles in Profiles that belong to a
	// personal source. The lock does not name them.
	PersonalProfiles []string `json:"personal_profiles,omitempty"`
}

// CoveredAt returns the record of the file a personal one covers at
// relativePath.
func (s MountState) CoveredAt(relativePath string) (MountedStateEntry, bool) {
	want := runtime.NormalizeRegistryPath(relativePath)
	for _, entry := range s.Covered {
		if runtime.NormalizeRegistryPath(entry.RelativePath) == want {
			return entry, true
		}
	}
	return MountedStateEntry{}, false
}

// personalPaths lists the paths that hold a personal file.
func (s MountState) personalPaths() map[string]bool {
	paths := make(map[string]bool)
	for _, entry := range s.Entries {
		if entry.Personal {
			paths[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
		}
	}
	return paths
}

// HasPersonal reports whether any mounted file is from a personal source.
func (s MountState) HasPersonal() bool {
	for _, entry := range s.Entries {
		if entry.Personal {
			return true
		}
	}
	return false
}

// LockView returns the part of the mount a lock describes: every file but
// the personal ones, with the file each of those covers in its place. A
// lock is read on other machines, and a personal source is on this one
// only. A covered record with no personal file over it is left out: a
// stopped run can leave one, and it stands for nothing.
func (s MountState) LockView() MountState {
	view := MountState{
		Tools: append([]string(nil), s.Tools...),
	}
	personal := make(map[string]bool, len(s.PersonalProfiles))
	for _, name := range s.PersonalProfiles {
		personal[name] = true
	}
	for _, name := range s.Profiles {
		if !personal[name] {
			view.Profiles = append(view.Profiles, name)
		}
	}
	covering := s.personalPaths()
	for _, entry := range s.Entries {
		if !entry.Personal {
			view.Entries = append(view.Entries, entry)
		}
	}
	for _, entry := range s.Covered {
		if covering[runtime.NormalizeRegistryPath(entry.RelativePath)] {
			view.Entries = append(view.Entries, entry)
		}
	}
	sort.Slice(view.Entries, func(i, j int) bool { return view.Entries[i].RelativePath < view.Entries[j].RelativePath })
	view.Sources = append([]MountedSource(nil), s.Sources...)
	return PruneSources(view)
}

// SetCovered records entry as the file a personal one covers at its path,
// in place of any earlier record for that path.
func SetCovered(state MountState, entry MountedStateEntry) MountState {
	entry.Pending = false
	want := runtime.NormalizeRegistryPath(entry.RelativePath)
	for index, existing := range state.Covered {
		if runtime.NormalizeRegistryPath(existing.RelativePath) == want {
			state.Covered[index] = entry
			return state
		}
	}
	state.Covered = append(state.Covered, entry)
	sort.Slice(state.Covered, func(i, j int) bool { return state.Covered[i].RelativePath < state.Covered[j].RelativePath })
	return state
}

// DropCovered removes the covered records for paths.
func DropCovered(state MountState, paths []string) MountState {
	if len(paths) == 0 || len(state.Covered) == 0 {
		return state
	}
	lookup := make(map[string]bool, len(paths))
	for _, path := range paths {
		lookup[runtime.NormalizeRegistryPath(path)] = true
	}
	kept := make([]MountedStateEntry, 0, len(state.Covered))
	for _, entry := range state.Covered {
		if !lookup[runtime.NormalizeRegistryPath(entry.RelativePath)] {
			kept = append(kept, entry)
		}
	}
	state.Covered = kept
	return state
}

// Uncover puts the covered record for relativePath back as the mounted
// entry there, in place of the personal one. The file itself is not
// written: the record says what belongs at the path, and it reads as
// missing until csaw sync or csaw update puts it there. It reports whether
// there was a record to put back.
func Uncover(state MountState, relativePath string) (MountState, bool) {
	under, ok := state.CoveredAt(relativePath)
	if !ok {
		return state, false
	}
	under.Pending = false
	state = DropCovered(state, []string{relativePath})
	return UpsertMountedEntry(state, under), true
}

// withoutStrayCovered returns state without the covered records that no
// personal file is over, and without the personal profiles no longer among
// the profiles.
func withoutStrayCovered(state MountState) MountState {
	if len(state.Covered) > 0 {
		covering := state.personalPaths()
		kept := make([]MountedStateEntry, 0, len(state.Covered))
		for _, entry := range state.Covered {
			if covering[runtime.NormalizeRegistryPath(entry.RelativePath)] {
				kept = append(kept, entry)
			}
		}
		state.Covered = kept
	}
	if len(state.PersonalProfiles) > 0 {
		named := make(map[string]bool, len(state.Profiles))
		for _, name := range state.Profiles {
			named[name] = true
		}
		kept := make([]string, 0, len(state.PersonalProfiles))
		for _, name := range state.PersonalProfiles {
			if named[name] {
				kept = append(kept, name)
			}
		}
		state.PersonalProfiles = kept
	}
	return state
}

// Source returns the recorded provenance for a source.
func (s MountState) Source(name string) (MountedSource, bool) {
	for _, source := range s.Sources {
		if source.Name == name {
			return source, true
		}
	}
	return MountedSource{}, false
}

// UsedSources lists the names of sources that have mounted entries, sorted.
// A source whose only file here is covered by a personal one is among them:
// the lock still names it, and its provenance is kept for that.
func (s MountState) UsedSources() []string {
	seen := make(map[string]bool)
	for _, entry := range s.Entries {
		if entry.SourceName != "" {
			seen[entry.SourceName] = true
		}
	}
	for _, entry := range s.Covered {
		if entry.SourceName != "" {
			seen[entry.SourceName] = true
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// SetMountedSource records provenance for a source, replacing any earlier
// record, and keeps the list sorted by name.
func SetMountedSource(state MountState, source MountedSource) MountState {
	replaced := false
	for index, existing := range state.Sources {
		if existing.Name == source.Name {
			state.Sources[index] = source
			replaced = true
			break
		}
	}
	if !replaced {
		state.Sources = append(state.Sources, source)
	}
	sort.Slice(state.Sources, func(i, j int) bool { return state.Sources[i].Name < state.Sources[j].Name })
	return state
}

// PruneSources drops provenance for sources that no longer have entries.
func PruneSources(state MountState) MountState {
	used := make(map[string]bool)
	for _, name := range state.UsedSources() {
		used[name] = true
	}
	kept := state.Sources[:0]
	for _, source := range state.Sources {
		if used[source.Name] {
			kept = append(kept, source)
		}
	}
	state.Sources = kept
	return state
}

// AddUnique appends values to list, skipping ones already present, and
// keeps first-seen order.
func AddUnique(list []string, values ...string) []string {
	seen := make(map[string]bool, len(list))
	for _, value := range list {
		seen[value] = true
	}
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		list = append(list, value)
	}
	return list
}

func mountStatePath(projectRoot string) string {
	return filepath.Join(StashDir(projectRoot), mountStateFileName)
}

func restoreStatePath(paths runtime.Paths, projectRoot string) string {
	sum := sha256.Sum256([]byte(runtime.NormalizeFSPath(projectRoot)))
	return filepath.Join(paths.State, hex.EncodeToString(sum[:])+"-"+restoreStateFileName)
}

func ReadMountState(projectRoot string) (MountState, error) {
	return readStateFile(mountStatePath(projectRoot))
}

func WriteMountState(projectRoot string, state MountState) error {
	// Refuses a .csaw-stash directory that is a link out of the project,
	// for the delete as much as for the write.
	path, err := ProjectPath(projectRoot, runtime.StashDirName+"/"+mountStateFileName)
	if err != nil {
		return err
	}
	if len(state.Entries) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// The caller's slices are left as they are: a mount records a covered
	// file before the personal one is in place over it.
	state.Covered = append([]MountedStateEntry(nil), state.Covered...)
	state.PersonalProfiles = append([]string(nil), state.PersonalProfiles...)
	return writeStateFile(path, withoutStrayCovered(state))
}

func ReadRestoreState(paths runtime.Paths, projectRoot string) (MountState, error) {
	return readStateFile(restoreStatePath(paths, projectRoot))
}

func WriteRestoreState(paths runtime.Paths, projectRoot string, state MountState) error {
	if len(state.Entries) == 0 {
		if err := os.Remove(restoreStatePath(paths, projectRoot)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(paths.State, 0o755); err != nil {
		return err
	}
	return writeStateFile(restoreStatePath(paths, projectRoot), state)
}

// ReadRecord reads one of csaw's own records in a project: the mount
// state, the list of what was set aside, the pins. csaw writes each as a
// plain file, and they sit in the project, where a checkout or an archive
// can put a link instead: one that leads to a file elsewhere, or to a
// device that never ends. A link is not read.
func ReadRecord(path string) ([]byte, error) {
	content, err := runtime.ReadFileNoLink(path)
	if errors.Is(err, runtime.ErrNotPlainFile) {
		return nil, fmt.Errorf("%w. csaw keeps a plain file there and did not write this; remove it", err)
	}
	return content, err
}

func readStateFile(path string) (MountState, error) {
	content, err := ReadRecord(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return MountState{}, nil
		}
		return MountState{}, err
	}

	var state MountState
	if err := json.Unmarshal(content, &state); err != nil {
		return MountState{}, err
	}
	// The state file sits in the project, so it can arrive with a checkout
	// or an archive. csaw removes and rewrites the paths it lists; one
	// that leaves the project is not something csaw wrote.
	// A covered record becomes a mounted one when the personal file over it
	// is unmounted, so it is held to the same.
	for _, entry := range append(append([]MountedStateEntry(nil), state.Entries...), state.Covered...) {
		if !InsideRel(entry.RelativePath) {
			return MountState{}, fmt.Errorf("%s lists %q, a path outside the project. csaw did not write that; delete the file and mount again with csaw use <profile>", path, entry.RelativePath)
		}
		if TouchesGitDir(entry.RelativePath) {
			return MountState{}, fmt.Errorf("%s lists %q, a path inside git's own directory. csaw did not write that; delete the file and mount again with csaw use <profile>", path, entry.RelativePath)
		}
	}
	return state, nil
}

func writeStateFile(path string, state MountState) error {
	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	content = append(content, '\n')
	return runtime.WriteFileAtomic(path, content, 0o644)
}

func UpsertMountedEntry(state MountState, entry MountedStateEntry) MountState {
	for index, existing := range state.Entries {
		if existing.RelativePath == entry.RelativePath {
			state.Entries[index] = entry
			return state
		}
	}
	state.Entries = append(state.Entries, entry)
	return state
}

func RemoveMountedEntries(state MountState, paths []string) MountState {
	if len(paths) == 0 {
		return state
	}

	lookup := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		lookup[runtime.NormalizeRegistryPath(path)] = struct{}{}
	}

	filtered := state.Entries[:0]
	for _, entry := range state.Entries {
		if _, ok := lookup[runtime.NormalizeRegistryPath(entry.RelativePath)]; ok {
			continue
		}
		filtered = append(filtered, entry)
	}
	state.Entries = filtered
	return PruneSources(state)
}
