package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

type ManifestEntry struct {
	SourcePath string `json:"source_path,omitempty"`
	StashedAt  string `json:"stashed_at"`
	Size       int64  `json:"size"`
	// LinkTarget is set when the file csaw moved aside was a symlink: it
	// is what the link pointed at, and nothing is copied into the stash.
	LinkTarget string `json:"link_target,omitempty"`
	// Mode holds the original's permission bits, so a script comes back
	// executable and a read-only file read-only. Zero in a manifest
	// written before this was recorded, which restores as 0644.
	Mode uint32 `json:"mode,omitempty"`
	// Name is the original's own name on disk when it differs from the
	// mounted path in case alone, which a disk that ignores case allows:
	// the project's Agents.md under a mounted AGENTS.md. The original
	// comes back under this name.
	Name string `json:"name,omitempty"`
}

type Manifest map[string]ManifestEntry

type StateStore interface {
	ReadManifest(projectRoot string) (Manifest, error)
	WriteManifest(projectRoot string, manifest Manifest) error
}

type FileStateStore struct{}

type MountedLink struct {
	RelativePath   string
	FullPath       string
	ActualTarget   string
	ResolvedTarget string
}

func StashDir(projectRoot string) string {
	return filepath.Join(projectRoot, runtime.StashDirName)
}

func ManifestPath(projectRoot string) string {
	return filepath.Join(StashDir(projectRoot), runtime.ManifestName)
}

func (FileStateStore) ReadManifest(projectRoot string) (Manifest, error) {
	content, err := ReadRecord(ManifestPath(projectRoot))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Manifest{}, nil
		}
		return nil, err
	}

	var manifest Manifest
	if err := json.Unmarshal(content, &manifest); err != nil {
		return nil, err
	}
	// Like the mount state, the manifest travels with the project. Its
	// keys are paths csaw restores files to.
	for relativePath := range manifest {
		if !InsideRel(relativePath) || TouchesGitDir(relativePath) {
			return nil, fmt.Errorf("%s lists %q, a path outside the project or inside git's own directory. csaw did not write that; delete %s", ManifestPath(projectRoot), relativePath, runtime.StashDirName)
		}
	}

	return manifest, nil
}

func (store FileStateStore) WriteManifest(projectRoot string, manifest Manifest) error {
	path, err := ProjectPath(projectRoot, runtime.StashDirName+"/"+runtime.ManifestName)
	if err != nil {
		return err
	}
	// Nothing set aside is no file, not a file that says so: an empty one
	// would keep the stash folder in the project after its last original
	// has gone back.
	if len(manifest) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	content, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}

	content = append(content, '\n')
	return runtime.WriteFileAtomic(path, content, 0o644)
}

func StashFile(store StateStore, projectRoot string, relativePath string, sourcePath string) error {
	absolutePath, err := ProjectPath(projectRoot, relativePath)
	if err != nil {
		return err
	}
	info, err := os.Lstat(absolutePath)
	if err != nil {
		return err
	}

	if err := checkStashName(relativePath); err != nil {
		return err
	}
	stashPath, err := stashedPath(projectRoot, relativePath)
	if err != nil {
		return err
	}
	// A copy already sitting where this original goes, which the manifest
	// does not record, is not csaw's to overwrite: it may be the only copy
	// of an original whose record was lost. It is moved to a name of its
	// own first.
	if err := moveUnrecordedCopyAside(store, projectRoot, relativePath, stashPath, absolutePath); err != nil {
		return err
	}

	// A link is set aside as a link: what it points at is recorded and
	// the link is made again on unmount. Copying the file it points at
	// would bring that file's content into the project as a real file
	// when it is restored, and the user would get back something other
	// than what they had.
	if info.Mode()&os.ModeSymlink != 0 {
		linkTarget, err := os.Readlink(absolutePath)
		if err != nil {
			return err
		}
		if err := os.Remove(stashPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		manifest, err := store.ReadManifest(projectRoot)
		if err != nil {
			return err
		}
		manifest[relativePath] = ManifestEntry{
			SourcePath: sourcePath,
			StashedAt:  time.Now().UTC().Format(time.RFC3339),
			LinkTarget: linkTarget,
			Name:       otherSpelling(absolutePath),
		}
		return store.WriteManifest(projectRoot, manifest)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a file or a link, so csaw cannot set it aside", relativePath)
	}

	if err := os.MkdirAll(filepath.Dir(stashPath), 0o755); err != nil {
		return err
	}

	content, err := os.ReadFile(absolutePath)
	if err != nil {
		return err
	}

	// The copy is no more readable than the original was: a file kept to
	// its owner (0600, a note with a token in it) was set aside as 0644,
	// open to every user of the machine for as long as the mount stood.
	if err := runtime.ReplaceFileAtomic(stashPath, content, info.Mode().Perm()|0o600); err != nil {
		return err
	}

	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return err
	}
	manifest[relativePath] = ManifestEntry{
		SourcePath: sourcePath,
		StashedAt:  time.Now().UTC().Format(time.RFC3339),
		Size:       info.Size(),
		Mode:       uint32(info.Mode().Perm()),
		Name:       otherSpelling(absolutePath),
	}
	return store.WriteManifest(projectRoot, manifest)
}

// otherSpelling returns the name the file at path has on disk when that is
// not the name path gives it, and "" when the two agree.
func otherSpelling(path string) string {
	base := filepath.Base(path)
	names, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return ""
	}
	found := ""
	for _, name := range names {
		if name.Name() == base {
			return ""
		}
		if strings.EqualFold(name.Name(), base) {
			found = name.Name()
		}
	}
	return found
}

// restorePath returns where an original goes back: its mounted path, under
// the name it had when that differs in case alone. The name comes from the
// manifest, which is a file in the project like any other, so nothing but
// another spelling of the same name is taken from it.
func restorePath(absolutePath string, entry ManifestEntry) string {
	if entry.Name == "" || entry.Name == filepath.Base(absolutePath) || !strings.EqualFold(entry.Name, filepath.Base(absolutePath)) {
		return absolutePath
	}
	return filepath.Join(filepath.Dir(absolutePath), entry.Name)
}

// checkStashName refuses to set aside a project path whose copy would land
// on one of the stash folder's own names: its two record files, and the
// folder edited copies are kept in. Writing an original there would
// overwrite csaw's records or someone's kept edits.
func checkStashName(relativePath string) error {
	if ownStashName(relativePath) {
		return fmt.Errorf("csaw cannot set %s aside: %s uses that name for its own records. Move the file yourself, or mount with --skip-conflicts to leave it where it is", relativePath, runtime.StashDirName)
	}
	return nil
}

// PinStateFileName is the file in the stash folder that holds a project's
// source pins. It is written by the pinning package and named here so the
// stash knows every name that is csaw's own.
const PinStateFileName = "pins.json"

// ownStashName reports whether a path relative to the stash folder is one
// csaw keeps for itself: a record file at the top, or anything under the
// folder for kept edits.
func ownStashName(relativePath string) bool {
	rel := runtime.NormalizeRegistryPath(relativePath)
	first := rel
	if i := strings.Index(rel, "/"); i >= 0 {
		first = rel[:i]
	}
	same := func(a string, b string) bool { return a == b }
	if goruntime.GOOS != "linux" {
		// Names differing only by case are one file on the usual macOS
		// and Windows disks.
		same = strings.EqualFold
	}
	for _, name := range []string{runtime.ManifestName, mountStateFileName, PinStateFileName} {
		if same(rel, name) {
			return true
		}
	}
	return same(first, ModifiedDirName)
}

// moveUnrecordedCopyAside renames whatever sits at stashPath to a free
// numbered name beside it, unless the manifest records it as the original
// for relativePath, in which case it is csaw's to replace.
func moveUnrecordedCopyAside(store StateStore, projectRoot string, relativePath string, stashPath string, absolutePath string) error {
	if _, err := os.Lstat(stashPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return err
	}
	if _, recorded := manifestKey(manifest, relativePath); recorded {
		return nil
	}
	// A copy with the very bytes of the file about to be set aside is
	// what a run leaves when it is stopped between the copy and its
	// record. Writing the same bytes over it loses nothing.
	if sameBytes(stashPath, absolutePath) {
		return nil
	}
	free, err := freeName(stashPath)
	if err != nil {
		return err
	}
	return os.Rename(stashPath, free)
}

// freeName returns path if nothing is there, and otherwise the first of
// path.1, path.2, ... that is free.
func freeName(path string) (string, error) {
	candidate := path
	for n := 1; n < 10000; n++ {
		if _, err := os.Lstat(candidate); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return candidate, nil
			}
			return "", err
		}
		candidate = fmt.Sprintf("%s.%d", path, n)
	}
	return "", fmt.Errorf("no free name left beside %s", path)
}

// RestoreFile puts back the original csaw set aside for relativePath, if
// the manifest records one, and clears it out of the stash.
//
// Only what the manifest records is restored. A copy sitting in the stash
// without a record is not an original of the mount being removed: an
// earlier csaw restored files without deleting its copy, and putting such
// a copy back would add a file to a project that has since removed it.
func RestoreFile(store StateStore, projectRoot string, relativePath string) (bool, error) {
	stashPath, err := stashedPath(projectRoot, relativePath)
	if err != nil {
		return false, err
	}

	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return false, err
	}
	key, ok := manifestKey(manifest, relativePath)
	if !ok {
		return false, nil
	}
	entry := manifest[key]

	absolutePath, err := ProjectPath(projectRoot, relativePath)
	if err != nil {
		return false, err
	}
	absolutePath = restorePath(absolutePath, entry)

	// A link that was set aside comes back as the link it was.
	if entry.LinkTarget != "" {
		if err := os.MkdirAll(filepath.Dir(absolutePath), 0o755); err != nil {
			return false, err
		}
		if err := os.Remove(absolutePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if err := os.Symlink(entry.LinkTarget, absolutePath); err != nil {
			return false, fmt.Errorf("restore the link %s -> %s: %w", relativePath, entry.LinkTarget, err)
		}
		delete(manifest, key)
		if err := store.WriteManifest(projectRoot, manifest); err != nil {
			return false, err
		}
		return true, nil
	}

	// csaw stashes plain files. A link in the stash is not one it put
	// there, and reading through it would copy some other file's content
	// into the project.
	if info, err := os.Lstat(stashPath); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		// The record outlived the copy. There is nothing to put back, and
		// a record of an original that is gone would make csaw treat the
		// path as taken care of from now on.
		delete(manifest, key)
		return false, store.WriteManifest(projectRoot, manifest)
	} else if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%s is not a plain file, so csaw did not stash it and will not restore from it", stashPath)
	}
	content, err := os.ReadFile(stashPath)
	if err != nil {
		return false, err
	}

	if err := os.MkdirAll(filepath.Dir(absolutePath), 0o755); err != nil {
		return false, err
	}
	perm := os.FileMode(entry.Mode).Perm()
	if perm == 0 {
		perm = 0o644
	}
	// Replaces whatever is at the path; a link there is not written through.
	if err := runtime.WriteFileAtomic(absolutePath, content, perm); err != nil {
		return false, err
	}

	delete(manifest, key)
	if err := store.WriteManifest(projectRoot, manifest); err != nil {
		return false, err
	}

	// The original is back in the project, so the copy has done its job.
	// Left behind it would keep the stash folder in the project for good.
	if err := os.Remove(stashPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return true, err
	}
	removeEmptyStashDirs(projectRoot, filepath.Dir(stashPath))

	return true, nil
}

// manifestKey finds the manifest's record for relativePath. Records are
// keyed by the path as it was mounted; the same path written with other
// separators is the same record.
func manifestKey(manifest Manifest, relativePath string) (string, bool) {
	if _, ok := manifest[relativePath]; ok {
		return relativePath, true
	}
	want := runtime.NormalizeRegistryPath(relativePath)
	for key := range manifest {
		if runtime.NormalizeRegistryPath(key) == want {
			return key, true
		}
	}
	return "", false
}

// removeEmptyStashDirs removes dir and its parents while they are empty,
// stopping at the stash directory itself.
func removeEmptyStashDirs(projectRoot string, dir string) {
	stashDir := StashDir(projectRoot)
	for dir != stashDir && strings.HasPrefix(dir, stashDir+string(filepath.Separator)) {
		if err := os.Remove(dir); err != nil {
			return // not empty, or not ours to remove
		}
		dir = filepath.Dir(dir)
	}
}

// stashedPath returns where a project path's stashed copy lives, refusing a
// path that would leave the stash or a stash directory that is itself a
// link out of the project.
func stashedPath(projectRoot string, relativePath string) (string, error) {
	return ProjectPath(projectRoot, runtime.StashDirName+"/"+filepath.ToSlash(relativePath))
}

// ModifiedDirName is the subdirectory of the stash where csaw preserves
// generated files a user edited before unmount. Nothing csaw removes is ever
// the user's only copy.
const ModifiedDirName = "modified"

// StashModified moves a file the user changed out of the project into
// .csaw-stash/modified/<relativePath> and returns where it went. A copy kept
// there earlier is never overwritten: the new one takes the next free
// numbered name (AGENTS.md.1, AGENTS.md.2), unless a kept copy already holds
// the same bytes, in which case that one is the answer.
func StashModified(projectRoot string, relativePath string) (string, error) {
	absolutePath, err := ProjectPath(projectRoot, relativePath)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(absolutePath)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a plain file, so csaw cannot keep a copy of it", relativePath)
	}
	content, err := os.ReadFile(absolutePath)
	if err != nil {
		return "", err
	}
	keptPath, err := stashedPath(projectRoot, ModifiedDirName+"/"+filepath.ToSlash(relativePath))
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(keptPath), 0o755); err != nil {
		return "", err
	}
	keptPath, alreadyKept, err := keptName(keptPath, content)
	if err != nil {
		return "", err
	}
	if !alreadyKept {
		if err := runtime.WriteFileAtomic(keptPath, content, info.Mode().Perm()|0o600); err != nil {
			return "", err
		}
	}
	if err := os.Remove(absolutePath); err != nil {
		return "", err
	}
	return keptPath, nil
}

// keptName picks where a kept copy with this content goes: an existing
// kept copy with the same bytes if there is one, else the first free name.
func keptName(path string, content []byte) (string, bool, error) {
	want := ContentSHA256(content)
	candidate := path
	for n := 1; n < 10000; n++ {
		info, err := os.Lstat(candidate)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return candidate, false, nil
			}
			return "", false, err
		}
		if info.Mode().IsRegular() {
			if have, err := FileSHA256(candidate); err == nil && have == want {
				return candidate, true, nil
			}
		}
		candidate = fmt.Sprintf("%s.%d", path, n)
	}
	return "", false, fmt.Errorf("no free name left beside %s", path)
}

// KeptEdits lists the edited files csaw has set aside in
// .csaw-stash/modified, each by its path under that folder, sorted. They
// are the user's: csaw never deletes one, and unmount leaves them, so they
// are what is still in a project once everything else of csaw's is out.
// A folder reached through a link is not read.
func KeptEdits(projectRoot string) ([]string, error) {
	keptDir, err := stashedPath(projectRoot, ModifiedDirName)
	if err != nil {
		return nil, nil
	}
	if info, err := os.Lstat(keptDir); err != nil || !info.IsDir() {
		return nil, nil
	}
	var kept []string
	err = filepath.WalkDir(keptDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.Type().IsRegular() || runtime.IsTempName(entry.Name()) {
			return nil
		}
		rel, err := filepath.Rel(keptDir, path)
		if err != nil {
			return err
		}
		kept = append(kept, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(kept)
	return kept, nil
}

// UnrecordedStashFiles lists, relative to the stash folder, the files in it
// that are none of csaw's own: not a record file, not a kept edit, and not
// an original the manifest records. Such a file is never restored and never
// deleted, so the user has to be told it is there.
func UnrecordedStashFiles(store StateStore, projectRoot string) ([]string, error) {
	stashDir := StashDir(projectRoot)
	if info, err := os.Lstat(stashDir); err != nil || !info.IsDir() {
		return nil, nil
	}
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return nil, err
	}
	recorded := make(map[string]bool, len(manifest))
	for key := range manifest {
		recorded[runtime.NormalizeRegistryPath(key)] = true
	}
	var found []string
	err = filepath.WalkDir(stashDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(stashDir, path)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if rel == ModifiedDirName {
				return filepath.SkipDir
			}
			return nil
		}
		if ownStashName(rel) || recorded[rel] {
			return nil
		}
		if runtime.IsTempName(filepath.Base(path)) {
			return nil // a write that was cut short; never held the only copy
		}
		found = append(found, rel)
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(found)
	return found, nil
}

func CleanupStash(store StateStore, projectRoot string) error {
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return err
	}
	if len(manifest) != 0 {
		return nil
	}

	if state, err := ReadMountState(projectRoot); err == nil && len(state.Entries) != 0 {
		return nil
	} else if err != nil {
		return err
	}

	entries, err := os.ReadDir(StashDir(projectRoot))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case runtime.ManifestName, mountStateFileName:
			continue
		}
		// Empty folders and the temporary files of a write that was cut
		// short are what a stopped run leaves. Neither ever held the
		// only copy of anything, so neither keeps the stash alive.
		if !onlyLeftovers(filepath.Join(StashDir(projectRoot), entry.Name())) {
			return nil
		}
	}

	return os.RemoveAll(StashDir(projectRoot))
}

// SweepStashTemps removes the temporary files a stopped csaw left anywhere
// in the stash. Only csaw writes there, and each such file was to be
// renamed over a file that is still in its place.
func SweepStashTemps(projectRoot string) {
	stashDir := StashDir(projectRoot)
	if info, err := os.Lstat(stashDir); err != nil || !info.IsDir() {
		return
	}
	_ = filepath.WalkDir(stashDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if entry.IsDir() {
			runtime.RemoveStaleTempsIn(path)
		}
		return nil
	})
}

// onlyLeftovers reports whether path is nothing but what a stopped csaw
// leaves in the stash: one of its temporary files, or a folder that holds
// only those and other such folders.
func onlyLeftovers(path string) bool {
	info, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if !info.IsDir() {
		return info.Mode().IsRegular() && runtime.IsTempName(filepath.Base(path))
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if !onlyLeftovers(filepath.Join(path, entry.Name())) {
			return false
		}
	}
	return true
}

func ReadExclude(projectRoot string) ([]string, error) {
	path, err := ExcludePath(projectRoot)
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}

	lines := strings.Split(runtime.StripBOM(string(content)), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, nil
}

func WriteExclude(projectRoot string, lines []string) error {
	path, err := ExcludePath(projectRoot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	content := strings.Join(lines, "\n")
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return runtime.WriteFileAtomic(path, []byte(content), 0o644)
}

// excludeEntry is the line csaw writes in git's exclude file for a path.
//
// git reads a line with no slash in it as a name to ignore at every depth:
// "AGENTS.md" on a line of its own hides packages/api/AGENTS.md too. A
// leading slash holds the line to the project root, which is the one file
// csaw mounted. A path with a slash inside it is held to the root by git
// already and is written as it is, and so is a pattern, which only the
// user writes (csaw hide "*.log").
func excludeEntry(path string) string {
	path = runtime.NormalizeRegistryPath(path)
	if path == "" || strings.Contains(path, "/") || strings.HasPrefix(path, "!") || strings.ContainsAny(path, "*?[") {
		return path
	}
	return "/" + path
}

// excludeLineNames reports whether a line of the exclude file is an entry
// for path: as csaw writes it now, or as releases before the leading slash
// wrote it.
func excludeLineNames(line string, path string) bool {
	line = strings.TrimSpace(line)
	return line == path || line == excludeEntry(path)
}

func AddExclusion(projectRoot string, filename string) (bool, error) {
	lines, err := ReadExclude(projectRoot)
	if err != nil {
		return false, err
	}

	trimmed := runtime.NormalizeRegistryPath(filename)
	for _, line := range lines {
		if excludeLineNames(line, trimmed) {
			return false, nil
		}
	}

	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
		lines = append(lines, "")
	}
	lines = append(lines, runtime.ManagedComment, excludeEntry(trimmed))
	return true, WriteExclude(projectRoot, lines)
}

// managedEntry returns the entry under csaw's marker, when lines[index] is
// the marker and an entry follows it. A marker with a comment or another
// marker under it has no entry (a hand edit that took a path out and left
// its marker). Read as one, the second marker was rewritten as a path and
// dropped with the first, and the entry under it was left without a marker,
// where no csaw command takes it out.
func managedEntry(lines []string, index int) (string, bool) {
	if strings.TrimSpace(lines[index]) != runtime.ManagedComment || index+1 >= len(lines) {
		return "", false
	}
	entry := strings.TrimSpace(lines[index+1])
	if entry == "" || strings.HasPrefix(entry, "#") {
		return "", false
	}
	return entry, true
}

// AnchorExclusions rewrites the csaw-managed entries that earlier releases
// wrote as a bare name ("AGENTS.md") to the form that names the file at
// the project root only ("/AGENTS.md"), and returns the names it rewrote.
// Until then such an entry also hides every file of that name in a
// subfolder. Lines without csaw's marker above them are the user's and
// stay as they are.
func AnchorExclusions(projectRoot string) ([]string, error) {
	lines, err := ReadExclude(projectRoot)
	if err != nil {
		return nil, err
	}
	var anchored []string
	for index := range lines {
		name, ok := managedEntry(lines, index)
		if !ok {
			continue
		}
		if want := excludeEntry(name); want != name {
			lines[index+1] = want
			anchored = append(anchored, name)
		}
	}
	if len(anchored) == 0 {
		return nil, nil
	}
	return anchored, WriteExclude(projectRoot, lines)
}

// RemoveExclusion removes the csaw-managed entry for filename, along with
// the blank lines directly above it. AddExclusion writes one blank separator
// before each entry, so dropping it here keeps repeated mount and unmount
// cycles from piling up blank lines.
func RemoveExclusion(projectRoot string, filename string) (bool, error) {
	lines, err := ReadExclude(projectRoot)
	if err != nil {
		return false, err
	}

	trimmed := runtime.NormalizeRegistryPath(filename)
	filtered := make([]string, 0, len(lines))
	removed := false

	for index := 0; index < len(lines); index++ {
		line := strings.TrimSpace(lines[index])
		if line == runtime.ManagedComment && index+1 < len(lines) && excludeLineNames(lines[index+1], trimmed) {
			for len(filtered) > 0 && strings.TrimSpace(filtered[len(filtered)-1]) == "" {
				filtered = filtered[:len(filtered)-1]
			}
			index++
			removed = true
			continue
		}
		filtered = append(filtered, lines[index])
	}

	if !removed {
		return false, nil
	}

	return true, WriteExclude(projectRoot, filtered)
}

// ReleaseExclusion removes the csaw-managed entry for filename unless another
// worktree of the same repository still needs it. Every worktree shares one
// exclude file, so dropping an entry that a sibling worktree's mount relies
// on would make its mounted files show up in git status there.
func ReleaseExclusion(projectRoot string, filename string) (bool, error) {
	if exclusionUsedElsewhere(projectRoot, filename) {
		return false, nil
	}
	return RemoveExclusion(projectRoot, filename)
}

// exclusionUsedElsewhere reports whether any other worktree of the
// repository has csaw state at filename: a mounted entry, its stash
// directory, or its lock.
func exclusionUsedElsewhere(projectRoot string, filename string) bool {
	rel := runtime.NormalizeRegistryPath(filename)
	for _, other := range OtherWorktrees(projectRoot) {
		if rel == runtime.StashDirName || rel == runtime.LockRelPath {
			if _, err := os.Lstat(filepath.Join(other, filepath.FromSlash(rel))); err == nil {
				return true
			}
			continue
		}
		state, err := ReadMountState(other)
		if err != nil {
			continue
		}
		for _, entry := range state.Entries {
			if runtime.NormalizeRegistryPath(entry.RelativePath) == rel {
				return true
			}
		}
	}
	return false
}

// DropUnusedExclusions removes the csaw-managed entries nothing needs any
// longer and returns their paths: an entry for a path that no checkout of
// the repository has mounted and where no checkout has a file.
//
// Unmounting takes a path's entry out. A worktree that is removed with its
// files still mounted (git worktree remove says nothing: the files are
// ignored) leaves its entries behind, and one of those then hides a file
// the user later writes at that path from git status, in every checkout.
//
// It drops nothing when it cannot tell what is in use: while git records a
// worktree whose folder is not there, or when a checkout's mount state
// cannot be read. An entry that is a pattern is left alone as well; csaw
// writes paths, so a pattern is the user's.
func DropUnusedExclusions(projectRoot string) ([]string, error) {
	lines, err := ReadExclude(projectRoot)
	if err != nil {
		return nil, err
	}
	var managed []string
	for index := range lines {
		if path, ok := managedEntry(lines, index); ok {
			managed = append(managed, path)
		}
	}
	if len(managed) == 0 || !EveryWorktreePresent(projectRoot) {
		return nil, nil
	}

	checkouts := append([]string{projectRoot}, OtherWorktrees(projectRoot)...)
	mounted := map[string]bool{}
	for _, checkout := range checkouts {
		state, err := ReadMountState(checkout)
		if err != nil {
			return nil, nil
		}
		for _, entry := range state.Entries {
			mounted[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
		}
	}

	unused := map[string]bool{}
	var dropped []string
	for _, line := range managed {
		// The line is a path from the project root, with or without the
		// leading slash that says so.
		path := strings.TrimPrefix(line, "/")
		if mounted[runtime.NormalizeRegistryPath(path)] || strings.ContainsAny(line, "*?[!") || unused[line] {
			continue
		}
		inUse := false
		for _, checkout := range checkouts {
			full, err := ProjectPath(checkout, path)
			if err != nil {
				inUse = true
				break
			}
			if _, err := os.Lstat(full); err == nil || !errors.Is(err, os.ErrNotExist) {
				inUse = true
				break
			}
		}
		if !inUse {
			unused[line] = true
			dropped = append(dropped, path)
		}
	}
	if len(dropped) == 0 {
		return nil, nil
	}

	filtered := make([]string, 0, len(lines))
	for index := 0; index < len(lines); index++ {
		if entry, ok := managedEntry(lines, index); ok && unused[entry] {
			for len(filtered) > 0 && strings.TrimSpace(filtered[len(filtered)-1]) == "" {
				filtered = filtered[:len(filtered)-1]
			}
			index++
			continue
		}
		filtered = append(filtered, lines[index])
	}
	return dropped, WriteExclude(projectRoot, filtered)
}

func FindMountedLinks(root string, csawRoot string) ([]MountedLink, error) {
	var links []MountedLink

	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}

		name := d.Name()
		if d.IsDir() && (name == ".git" || name == runtime.StashDirName || name == "node_modules") {
			return filepath.SkipDir
		}
		if runtime.IsNoiseFile(name) {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink == 0 {
			return nil
		}

		actualTarget, err := os.Readlink(path)
		if err != nil {
			return err
		}

		resolved := actualTarget
		if !filepath.IsAbs(resolved) {
			resolved = filepath.Join(filepath.Dir(path), resolved)
		}
		resolved = runtime.NormalizeFSPath(resolved)
		if !runtime.PathStartsWith(resolved, csawRoot) {
			return nil
		}

		relativePath, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}

		links = append(links, MountedLink{
			RelativePath:   runtime.NormalizeRegistryPath(relativePath),
			FullPath:       path,
			ActualTarget:   actualTarget,
			ResolvedTarget: resolved,
		})
		return nil
	})

	return links, err
}

// sameBytes reports whether two paths are both plain files with the same
// content.
func sameBytes(left string, right string) bool {
	for _, path := range []string{left, right} {
		if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
			return false
		}
	}
	have, err := FileSHA256(left)
	if err != nil {
		return false
	}
	other, err := FileSHA256(right)
	return err == nil && have == other
}

// holdsOriginal reports whether what is at absolutePath is the original
// the manifest entry records: the link it describes, or a plain file with
// the bytes of the stashed copy.
func holdsOriginal(absolutePath string, stashPath string, entry ManifestEntry) bool {
	if entry.LinkTarget != "" {
		info, err := os.Lstat(absolutePath)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			return false
		}
		target, err := os.Readlink(absolutePath)
		return err == nil && target == entry.LinkTarget
	}
	return sameBytes(absolutePath, stashPath)
}

// HoldsStashedOriginal reports whether the project still has, at
// relativePath, the very original csaw has set aside for that path. A
// mount stopped between recording a file and removing it leaves that. What
// is there is then not something new to keep: it is the original, and its
// copy or record is already safe.
func HoldsStashedOriginal(store StateStore, projectRoot string, relativePath string) (bool, error) {
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return false, err
	}
	key, ok := manifestKey(manifest, relativePath)
	if !ok {
		return false, nil
	}
	absolutePath, err := ProjectPath(projectRoot, relativePath)
	if err != nil {
		return false, err
	}
	stashPath, err := stashedPath(projectRoot, relativePath)
	if err != nil {
		return false, err
	}
	return holdsOriginal(absolutePath, stashPath, manifest[key]), nil
}

// DropCopiesOfFilesInPlace removes from the stash each copy the manifest
// does not record whose bytes are those of the project's file at the same
// path. A run stopped between restoring an original and deleting its copy,
// or between copying a file aside and recording it, leaves one. A copy
// that differs from the file in place, or has no file in place, stays: it
// may be the only copy of something. So does one whose path is mounted:
// the file in place is then csaw's, which goes on unmount, and the copy
// may be all that is left of the project's own.
func DropCopiesOfFilesInPlace(store StateStore, projectRoot string, mounted func(relativePath string) bool) error {
	unrecorded, err := UnrecordedStashFiles(store, projectRoot)
	if err != nil {
		return err
	}
	for _, rel := range unrecorded {
		if mounted != nil && mounted(rel) {
			continue
		}
		absolutePath, err := ProjectPath(projectRoot, rel)
		if err != nil {
			continue
		}
		stashPath, err := stashedPath(projectRoot, rel)
		if err != nil || !sameBytes(absolutePath, stashPath) {
			continue
		}
		if err := os.Remove(stashPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		removeEmptyStashDirs(projectRoot, filepath.Dir(stashPath))
	}
	return nil
}

// DropStashedIfSame forgets the original set aside for relativePath when
// the project already holds that same file: the record and the stashed copy
// go, and the project file is left as it is. It reports whether it did.
// Anything else at the path, or an original that was a link, is left alone.
func DropStashedIfSame(store StateStore, projectRoot string, relativePath string) (bool, error) {
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return false, err
	}
	key, ok := manifestKey(manifest, relativePath)
	if !ok {
		return false, nil
	}
	absolutePath, err := ProjectPath(projectRoot, relativePath)
	if err != nil {
		return false, err
	}
	stashPath, err := stashedPath(projectRoot, relativePath)
	if err != nil {
		return false, err
	}
	if !holdsOriginal(absolutePath, stashPath, manifest[key]) {
		return false, nil
	}
	linked := manifest[key].LinkTarget != ""
	delete(manifest, key)
	if err := store.WriteManifest(projectRoot, manifest); err != nil {
		return false, err
	}
	if linked {
		return true, nil // a link is recorded, not copied: nothing to remove
	}
	if err := os.Remove(stashPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return true, err
	}
	removeEmptyStashDirs(projectRoot, filepath.Dir(stashPath))
	return true, nil
}
