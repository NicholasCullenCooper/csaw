package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	content, err := os.ReadFile(ManifestPath(projectRoot))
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

	stashPath, err := stashedPath(projectRoot, relativePath)
	if err != nil {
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

	if err := runtime.WriteFileAtomic(stashPath, content, 0o644); err != nil {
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
	}
	return store.WriteManifest(projectRoot, manifest)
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
	// Replaces whatever is at the path; a link there is not written through.
	if err := runtime.WriteFileAtomic(absolutePath, content, 0o644); err != nil {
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

// StashModified moves a user-modified generated file out of the project into
// .csaw-stash/modified/<relativePath> and returns that path.
func StashModified(projectRoot string, relativePath string) (string, error) {
	absolutePath, err := ProjectPath(projectRoot, relativePath)
	if err != nil {
		return "", err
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
	if err := runtime.WriteFileAtomic(keptPath, content, 0o644); err != nil {
		return "", err
	}
	if err := os.Remove(absolutePath); err != nil {
		return "", err
	}
	return keptPath, nil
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
		default:
			return nil
		}
	}

	return os.RemoveAll(StashDir(projectRoot))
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

func AddExclusion(projectRoot string, filename string) (bool, error) {
	lines, err := ReadExclude(projectRoot)
	if err != nil {
		return false, err
	}

	trimmed := runtime.NormalizeRegistryPath(filename)
	for _, line := range lines {
		if strings.TrimSpace(line) == trimmed {
			return false, nil
		}
	}

	if len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) != "" {
		lines = append(lines, "")
	}
	lines = append(lines, runtime.ManagedComment, trimmed)
	return true, WriteExclude(projectRoot, lines)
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
		if line == runtime.ManagedComment && index+1 < len(lines) && strings.TrimSpace(lines[index+1]) == trimmed {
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
