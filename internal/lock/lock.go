// Package lock writes and compares .csaw/lock.yml, a per-project record of
// exactly what csaw mounted: the tools it was projected for, the commit each
// source's files came from, and each mounted file's content hash.
//
// Until a project commits the lock, csaw treats it like the mounted files:
// hidden from git and removed by a full unmount. Once git tracks it, csaw
// keeps it current and leaves it in place, so a teammate can reproduce the
// mount with `csaw sync` and `csaw audit` can prove the context matches.
package lock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

const (
	DirName  = ".csaw"
	FileName = "lock.yml"
	Version  = 1
	// RelPath is the lock's path from the project root, as git names it.
	RelPath = runtime.LockRelPath
)

type File struct {
	Version     int    `yaml:"version"`
	GeneratedAt string `yaml:"generated_at,omitempty"`
	// WrittenBy says which csaw wrote the lock and by which rules it
	// counted. It is for whoever has to explain a lock later; two locks
	// that differ only here describe the same mount.
	WrittenBy *Writer `yaml:"written_by,omitempty"`
	// Tools are the tools the mount was projected for. Entry paths depend
	// on them, so reproducing the lock means projecting for the same tools.
	Tools []string `yaml:"tools,omitempty"`
	// Profiles name the profiles the mount was built from. They are for the
	// reader; reproducing a lock goes by its entries.
	Profiles []string     `yaml:"profiles,omitempty"`
	Sources  []SourceLock `yaml:"sources"`
	Entries  []EntryLock  `yaml:"entries"`
}

// Writer is the csaw that wrote a lock, and the rules it went by.
type Writer struct {
	// Csaw is the version of the csaw that wrote the lock.
	Csaw string `yaml:"csaw"`
	// ContentHash names the hash each entry's content_sha256 is.
	ContentHash string `yaml:"content_hash"`
	// TokenEstimate names the rule a context budget is worked out by from
	// each entry's bytes.
	TokenEstimate string `yaml:"token_estimate"`
}

// ToolVersion is the version of this csaw, as a lock it writes records it.
// The command sets it at start.
var ToolVersion = "dev"

const (
	// ContentHashName is the hash csaw records for every mounted file.
	ContentHashName = "sha256"
	// TokenEstimateName is csaw's fixed estimate: a token for every four
	// bytes, rounded up for each file. It is not a count by any model's
	// tokenizer, and it does not change with the model.
	TokenEstimateName = "bytes/4"
)

type SourceLock struct {
	Name         string `yaml:"name"`
	Kind         string `yaml:"kind"`
	URL          string `yaml:"url,omitempty"`
	RefRequested string `yaml:"ref_requested,omitempty"`
	RefResolved  string `yaml:"ref_resolved,omitempty"`
}

type EntryLock struct {
	Path          string `yaml:"path"`
	Source        string `yaml:"source"`
	SourcePath    string `yaml:"source_path,omitempty"`
	Mode          string `yaml:"mode,omitempty"`
	ContentSHA256 string `yaml:"content_sha256,omitempty"`
	// Bytes is the size of the content the hash is of. A lock written
	// before csaw recorded sizes has none.
	Bytes int64 `yaml:"bytes,omitempty"`
}

// SourceInfo is what the lock records about one configured source.
type SourceInfo struct {
	Root         string
	Kind         string
	URL          string
	RefRequested string
	RefResolved  string
}

func Path(projectRoot string) string {
	return filepath.Join(projectRoot, DirName, FileName)
}

// Read loads the project lock. found is false when there is none.
func Read(projectRoot string) (File, bool, error) {
	// The lock arrives through git, which can carry a link in its place.
	// csaw never writes one, and a link can lead to a file outside the
	// project or to a device that never ends.
	content, err := runtime.ReadFileNoLink(Path(projectRoot))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return File{}, false, nil
		}
		if errors.Is(err, runtime.ErrNotPlainFile) {
			return File{}, false, fmt.Errorf("%w. csaw reads a lock only from a file of the project's own: restore it from git, or write it again with csaw use", err)
		}
		return File{}, false, err
	}
	file, err := Parse(content)
	if err != nil {
		if IsConflict(err) {
			return File{}, false, &ConflictError{Path: Path(projectRoot)}
		}
		return File{}, false, fmt.Errorf("%s: %w", Path(projectRoot), err)
	}
	return file, true, nil
}

// Parse reads a lock from its bytes: one git has for another revision, or
// one a bundle carries.
func Parse(content []byte) (File, error) {
	if conflicted(content) {
		return File{}, &ConflictError{}
	}
	var file File
	if err := yaml.Unmarshal([]byte(runtime.StripBOM(string(content))), &file); err != nil {
		return File{}, &InvalidError{Err: fmt.Errorf("parse: %w", err)}
	}
	if err := checkVersion(file.Version); err != nil {
		return File{}, err
	}
	return file, nil
}

// InvalidError is the error for a lock csaw cannot act on: text that is
// not a lock at all, or a lock that holds a value csaw refuses (Validate).
// Its text is the text of the error it wraps.
type InvalidError struct {
	Err error
}

func (e *InvalidError) Error() string { return e.Err.Error() }
func (e *InvalidError) Unwrap() error { return e.Err }

// ConflictError is the error for a lock git could not merge: two branches
// changed it, and git left both versions in the file between its markers.
// Neither version is the project's until someone picks one, so csaw reads
// nothing from such a file and never writes over it: a lock written new
// would drop what both sides had agreed on (the tools, the profiles) along
// with what they differed on.
type ConflictError struct {
	// Path is the lock's file. It is empty for a lock that is not the
	// project's own: one from another revision, or one a bundle carries.
	Path string
}

func (e *ConflictError) Error() string {
	where := "this lock"
	if e.Path != "" {
		where = e.Path
	}
	return fmt.Sprintf("%s holds the markers git leaves in a file it could not merge (<<<<<<<, =======, >>>>>>>): two branches changed the lock. Take one side whole with git checkout --theirs %s (or --ours), then git add %s. After that csaw sync mounts what the lock says, and csaw update or csaw use puts back a change from the other side", where, RelPath, RelPath)
}

// IsConflict reports whether err says the lock holds git's merge conflict
// markers.
func IsConflict(err error) bool {
	var conflict *ConflictError
	return errors.As(err, &conflict)
}

// conflicted reports whether content holds the markers git writes into a
// file it could not merge. A lock csaw wrote never starts a line with
// either: every value in it sits behind a key.
func conflicted(content []byte) bool {
	var opened, closed bool
	for _, line := range strings.Split(string(content), "\n") {
		switch {
		case strings.HasPrefix(line, "<<<<<<< "):
			opened = true
		case strings.HasPrefix(line, ">>>>>>> "):
			closed = true
		}
	}
	return opened && closed
}

// NewerError is the error for a lock written in a later format than this
// csaw reads. Such a lock is valid; it is this csaw that is behind. So it
// is refused whole (reading the parts this one knows would mount something
// other than what the lock's author committed to) and never written over.
type NewerError struct {
	Found int
}

func (e *NewerError) Error() string {
	return fmt.Sprintf("this lock was written by a newer csaw (lock version %d; this csaw reads version %d). Upgrade csaw to use it", e.Found, Version)
}

// IsNewer reports whether err says the project's lock is from a newer
// csaw.
func IsNewer(err error) bool {
	var newer *NewerError
	return errors.As(err, &newer)
}

// checkVersion refuses a lock this csaw cannot read.
func checkVersion(version int) error {
	switch {
	case version == Version:
		return nil
	case version > Version:
		return &NewerError{Found: version}
	default:
		return fmt.Errorf("unsupported lock version %d (this csaw reads version %d). If the file was edited by hand, restore it from git or write it again with csaw use", version, Version)
	}
}

// Write stores the lock at .csaw/lock.yml.
func Write(projectRoot string, file File) error {
	// Refuses a .csaw directory that is a link out of the project.
	path, err := workspace.ProjectPath(projectRoot, RelPath)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file.Version = Version
	if file.GeneratedAt == "" {
		file.GeneratedAt = time.Now().UTC().Format(time.RFC3339)
	}
	file.WrittenBy = &Writer{Csaw: ToolVersion, ContentHash: ContentHashName, TokenEstimate: TokenEstimateName}
	content, err := yaml.Marshal(file)
	if err != nil {
		return err
	}
	header := "# csaw lock: what is mounted in this project. Rewritten whenever csaw changes the mount.\n# To share it, commit it with `git add -f .csaw/lock.yml`; teammates can then reproduce the mount with `csaw sync`.\n"
	return runtime.WriteFileAtomic(path, append([]byte(header), content...), 0o644)
}

// Remove deletes the lock file if present.
func Remove(projectRoot string) error {
	path, err := workspace.ProjectPath(projectRoot, RelPath)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Tracked reports whether git tracks the lock, committed or staged.
func Tracked(ctx context.Context, g git.Git, projectRoot string) (bool, error) {
	out, err := g.Run(ctx, projectRoot, "ls-files", "--", RelPath)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// Save writes the lock and sets whether git sees it. An untracked lock is
// hidden through .git/info/exclude like the mounted files. A tracked lock is
// left visible so changes to it show up for review. If git can't say, the
// lock is hidden, which has no effect on a tracked file.
//
// A lock that already says the same thing is left byte-for-byte alone, so
// remounting an unchanged context never shows up as a change to a committed
// lock.
func Save(ctx context.Context, g git.Git, projectRoot string, file File) error {
	existing, found, readErr := Read(projectRoot)
	if IsNewer(readErr) {
		// A teammate's newer csaw wrote this one. Writing over it would
		// take the project back to a format it has left.
		return readErr
	}
	if IsConflict(readErr) {
		// Git is waiting for someone to pick a side. Writing over the
		// file would pick neither and make the merge look settled.
		return readErr
	}
	if readErr == nil && found {
		file = keepURLSpelling(existing, file)
	}
	// A lock written before csaw recorded sizes gains them the next time a
	// mount is recorded, once: a budget cannot be checked against a lock
	// that does not say how big anything is. One that records a wrong size
	// is put right for the same reason.
	if readErr != nil || !found || !Equivalent(existing, file) || GainsSizes(existing, file) || CorrectsSizes(existing, file) {
		if err := Write(projectRoot, file); err != nil {
			return err
		}
	}
	return SetVisibility(ctx, g, projectRoot)
}

// SetVisibility hides an untracked lock from git and stops hiding a tracked
// one. It does not touch the lock itself.
func SetVisibility(ctx context.Context, g git.Git, projectRoot string) error {
	if tracked, err := Tracked(ctx, g, projectRoot); err == nil && tracked {
		_, err := workspace.ReleaseExclusion(projectRoot, RelPath)
		return err
	}
	_, err := workspace.AddExclusion(projectRoot, RelPath)
	return err
}

// RemoveUntracked deletes a lock the project has not committed, along with
// its exclude entry and the .csaw directory if that leaves it empty. A
// tracked lock is left alone, and so is any lock when git can't say whether
// it is tracked. It reports whether it removed the lock.
//
// With no lock there, it still takes out the exclude entry and the empty
// directory: an unmount stopped right after deleting the lock leaves both,
// and the entry would go on hiding a path that holds nothing.
func RemoveUntracked(ctx context.Context, g git.Git, projectRoot string) (bool, error) {
	if _, err := os.Lstat(Path(projectRoot)); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
		if _, err := workspace.ReleaseExclusion(projectRoot, RelPath); err != nil {
			return false, err
		}
		removeEmptyDir(projectRoot)
		return false, nil
	}
	tracked, err := Tracked(ctx, g, projectRoot)
	if err != nil {
		return false, err
	}
	if tracked {
		return false, nil
	}
	if err := Remove(projectRoot); err != nil {
		return false, err
	}
	if _, err := workspace.ReleaseExclusion(projectRoot, RelPath); err != nil {
		return true, err
	}
	removeEmptyDir(projectRoot)
	return true, nil
}

// removeEmptyDir removes the .csaw directory when nothing is left in it
// but what a stopped write of the lock left. It fails harmlessly when the
// directory still holds other files, such as policy.yml, and leaves a
// .csaw that is a link alone.
func removeEmptyDir(projectRoot string) {
	dir := filepath.Join(projectRoot, DirName)
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return
	}
	runtime.RemoveStaleTemps(Path(projectRoot))
	_ = os.Remove(dir)
}

// keepURLSpelling writes each source's URL the way the existing lock spells
// it when both name the same repository. One teammate clones over SSH and
// another over HTTPS; without this a shared lock would flip between the two
// spellings with every update.
func keepURLSpelling(existing File, file File) File {
	spelled := indexSources(existing.Sources)
	out := file
	out.Sources = append([]SourceLock(nil), file.Sources...)
	for index, source := range out.Sources {
		if previous, ok := spelled[source.Name]; ok && sources.SameRepo(previous.URL, source.URL) {
			out.Sources[index].URL = previous.URL
		}
	}
	return out
}

// GainsSizes reports whether file records the size of an entry that the
// lock on disk has without one.
func GainsSizes(existing File, file File) bool {
	have := indexEntries(existing.Entries)
	for _, entry := range file.Entries {
		if before, ok := have[entry.Path]; ok && before.Bytes == 0 && entry.Bytes > 0 {
			return true
		}
	}
	return false
}

// CorrectsSizes reports whether file records, for an entry the lock on disk
// has with the same content, another size than the one on disk. The size
// csaw records is the size of the content, so the one on disk is wrong.
func CorrectsSizes(existing File, file File) bool {
	have := indexEntries(existing.Entries)
	for _, entry := range file.Entries {
		before, ok := have[entry.Path]
		if ok && before.ContentSHA256 == entry.ContentSHA256 && before.Bytes > 0 && entry.Bytes > 0 && before.Bytes != entry.Bytes {
			return true
		}
	}
	return false
}

// Equivalent reports whether two locks describe the same mount in every
// recorded detail. The timestamp and the writer are ignored, and so are
// the sizes: the content hash already says what the content is.
func Equivalent(left File, right File) bool {
	return reflect.DeepEqual(comparable(left), comparable(right))
}

// comparable returns file with the timestamp cleared and every list in a
// canonical form, so a lock read from disk compares equal to one just built.
func comparable(file File) File {
	out := File{Version: Version}
	out.Tools = append(out.Tools, file.Tools...)
	sort.Strings(out.Tools)
	out.Profiles = append(out.Profiles, file.Profiles...)
	out.Sources = append(out.Sources, file.Sources...)
	sort.Slice(out.Sources, func(i, j int) bool { return out.Sources[i].Name < out.Sources[j].Name })
	out.Entries = append(out.Entries, file.Entries...)
	for index := range out.Entries {
		out.Entries[index].Bytes = 0
	}
	sort.Slice(out.Entries, func(i, j int) bool { return out.Entries[i].Path < out.Entries[j].Path })
	return out
}

// SourceInfos describes every configured source as it stands now: checkout
// root (the pinned worktree when the project pins it), requested ref, and
// the commit currently checked out. A local source's path is not recorded:
// it differs on every machine and would leak a local path into a committed
// lock. If a local source is a git clone, its origin URL is recorded
// instead, so another machine can fetch the same repository. URLs are
// recorded without credentials: the lock is meant to be committed.
func SourceInfos(ctx context.Context, g git.Git, paths runtime.Paths, projectRoot string) (map[string]SourceInfo, error) {
	manager := sources.Manager{Paths: paths, Git: g}
	cfg, err := manager.Load()
	if err != nil {
		return nil, err
	}
	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return nil, err
	}
	roots := make(map[string]string, len(catalog))
	for _, entry := range catalog {
		roots[entry.Name] = entry.Root
	}
	// Without the pins a pinned source would be described at its default
	// branch, and a lock written from that would name the wrong commit.
	pinState, err := pinning.Read(projectRoot)
	if err != nil {
		return nil, err
	}

	infos := make(map[string]SourceInfo, len(cfg.Sources))
	for _, source := range cfg.Sources {
		info := SourceInfo{Kind: source.Kind, RefRequested: source.Ref, Root: roots[source.Name]}
		// A local source that is a folder inside a larger repository has
		// no remote or commit of its own: that repository's would send a
		// teammate to the wrong place, at paths the source does not use.
		ownRepo := source.Kind != sources.KindLocal || (info.Root != "" && manager.IsRepoRoot(ctx, info.Root))
		if source.Kind != sources.KindLocal {
			info.URL = sources.ShareableURL(source.URL)
		} else if ownRepo {
			if origin, err := g.Run(ctx, info.Root, "remote", "get-url", "origin"); err == nil {
				info.URL = sources.ShareableURL(strings.TrimSpace(origin))
			}
		}
		if ref, ok := pinning.Get(pinState, source.Name); ok && source.Kind == sources.KindRemote {
			info.RefRequested = ref
			worktree := manager.WorktreePath(source, projectRoot)
			if _, err := os.Stat(worktree); err == nil {
				info.Root = worktree
			}
		}
		if info.Root != "" && ownRepo {
			if sha, err := g.Run(ctx, info.Root, "rev-parse", "HEAD"); err == nil {
				info.RefResolved = strings.TrimSpace(sha)
			}
		}
		infos[source.Name] = info
	}
	return infos, nil
}

// Provenance turns what is known about a source now into the record a mount
// state keeps for it.
func Provenance(name string, info SourceInfo) workspace.MountedSource {
	return workspace.MountedSource{
		Name:         name,
		Kind:         info.Kind,
		URL:          info.URL,
		RefRequested: info.RefRequested,
		RefResolved:  info.RefResolved,
	}
}

// FromState builds the lock for a mount state. Each source is described by
// the provenance the state recorded when its files were mounted; infos, the
// sources as they stand now, fill in for state written before provenance was
// recorded. Symlink-mode entries carry no content hash in state, so the
// source file is hashed now. A link whose source file is gone has no
// content, and a lock that is going to be written cannot hold it: that is
// an error here.
func FromState(state workspace.MountState, infos map[string]SourceInfo) (File, error) {
	return fromState(state, infos, false)
}

// FromStateToCompare is FromState for a command that compares the result
// with a lock and never writes it. A link whose source file is gone is
// described with no content, which no lock matches and Diff names for what
// it is. csaw status, check and audit report on a mount in that state;
// they used to stop at it.
func FromStateToCompare(state workspace.MountState, infos map[string]SourceInfo) (File, error) {
	return fromState(state, infos, true)
}

// OfEverythingMounted describes the files in the project as a lock would,
// the personal ones included and the files they cover left out. No lock is
// ever written from it: it is for a command that asks what an agent in this
// project reads on this machine, such as the context budget. Like
// FromStateToCompare, it describes a link whose source file is gone with no
// content.
func OfEverythingMounted(state workspace.MountState, infos map[string]SourceInfo) (File, error) {
	state.Covered = nil
	return describe(state, infos, true)
}

// fromState describes the part of the mount a lock is for: see
// workspace.MountState.LockView. A personal file never reaches a lock, and
// the file it covers stays in it.
func fromState(state workspace.MountState, infos map[string]SourceInfo, toCompare bool) (File, error) {
	return describe(state.LockView(), infos, toCompare)
}

func describe(state workspace.MountState, infos map[string]SourceInfo, toCompare bool) (File, error) {
	file := File{Version: Version}
	file.Tools = append(file.Tools, state.Tools...)
	sort.Strings(file.Tools)
	file.Profiles = append(file.Profiles, state.Profiles...)

	state.Covered = nil
	for _, name := range state.UsedSources() {
		recorded, ok := state.Source(name)
		if !ok {
			recorded = Provenance(name, infos[name])
		}
		file.Sources = append(file.Sources, SourceLock{
			Name:         name,
			Kind:         sharedKind(recorded.URL),
			URL:          recorded.URL,
			RefRequested: recorded.RefRequested,
			RefResolved:  recorded.RefResolved,
		})
	}

	for _, entry := range state.Entries {
		locked := EntryLock{
			Path:          entry.RelativePath,
			Source:        entry.SourceName,
			Mode:          entry.Mode,
			ContentSHA256: entry.ContentSHA256,
		}
		if entry.Generated {
			locked.Mode = "generated"
		}
		if locked.Mode == "" {
			locked.Mode = "symlink"
		}
		switch {
		case entry.Generated || entry.IsMerge():
			locked.Bytes = int64(len(entry.Content))
		default:
			locked.Bytes = entry.ContentBytes
		}
		if locked.ContentSHA256 == "" {
			hash, err := workspace.FileSHA256(entry.SourcePath)
			switch {
			case err == nil:
				locked.ContentSHA256 = hash
				if info, statErr := os.Stat(entry.SourcePath); statErr == nil {
					locked.Bytes = info.Size()
				}
			case toCompare && errors.Is(err, os.ErrNotExist):
				// Left empty: the file it links to is gone.
			case errors.Is(err, os.ErrNotExist):
				return File{}, fmt.Errorf("%s links to %s, which is no longer in its source, so a lock cannot say what it holds. Mount the profile again to go on without it (csaw use <profile>), or take it out (csaw unmount %s)", entry.RelativePath, entry.SourcePath, entry.RelativePath)
			default:
				return File{}, fmt.Errorf("hash %s: %w", entry.SourcePath, err)
			}
		}
		if entry.SourceRel != "" {
			locked.SourcePath = entry.SourceRel
		} else if root := infos[entry.SourceName].Root; root != "" {
			if rel, err := filepath.Rel(root, entry.SourcePath); err == nil && !strings.HasPrefix(rel, "..") {
				locked.SourcePath = filepath.ToSlash(rel)
			}
		}
		file.Entries = append(file.Entries, locked)
	}
	sort.Slice(file.Entries, func(i, j int) bool { return file.Entries[i].Path < file.Entries[j].Path })

	return file, nil
}

// sharedKind is the kind a lock records for a source. A lock is read on
// other machines, so it says whether the source can be fetched (it has a
// URL), not how this machine happens to hold it: a teammate's working copy
// of the team repository and a managed clone of it are the same source.
func sharedKind(url string) string {
	if url == "" {
		return sources.KindLocal
	}
	return sources.KindRemote
}

// Diff lists every way want differs from have, ignoring GeneratedAt. An
// empty result means the two describe the same mount.
func Diff(want File, have File) []string {
	var diffs []string

	// A lock written before tools were recorded says nothing about them.
	if len(want.Tools) > 0 && len(have.Tools) > 0 {
		wantTools := strings.Join(sortedCopy(want.Tools), ", ")
		haveTools := strings.Join(sortedCopy(have.Tools), ", ")
		if wantTools != haveTools {
			diffs = append(diffs, fmt.Sprintf("tools %s, locked %s", haveTools, wantTools))
		}
	}

	wantSources := indexSources(want.Sources)
	haveSources := indexSources(have.Sources)
	for _, name := range sortedSourceNames(wantSources, haveSources) {
		w, inWant := wantSources[name]
		h, inHave := haveSources[name]
		switch {
		case !inHave:
			diffs = append(diffs, fmt.Sprintf("source %s: locked but not mounted", name))
		case !inWant:
			diffs = append(diffs, fmt.Sprintf("source %s: mounted but not locked", name))
		default:
			// A source may have no URL (a plain local directory), so compare
			// only when both sides have one. The SSH and HTTPS URLs of one
			// repository are the same source.
			if w.URL != "" && h.URL != "" && !sources.SameRepo(w.URL, h.URL) {
				diffs = append(diffs, fmt.Sprintf("source %s: url %s, locked %s", name, h.URL, w.URL))
			}
			if w.RefRequested != h.RefRequested {
				diffs = append(diffs, fmt.Sprintf("source %s: ref %s, locked %s", name, orNone(h.RefRequested), orNone(w.RefRequested)))
			}
			if w.RefResolved != "" && h.RefResolved != "" && w.RefResolved != h.RefResolved {
				diffs = append(diffs, fmt.Sprintf("source %s: commit %s, locked %s", name, short(h.RefResolved), short(w.RefResolved)))
			}
		}
	}

	wantEntries := indexEntries(want.Entries)
	haveEntries := indexEntries(have.Entries)
	for _, path := range sortedEntryPaths(wantEntries, haveEntries) {
		w, inWant := wantEntries[path]
		h, inHave := haveEntries[path]
		switch {
		case !inHave:
			diffs = append(diffs, fmt.Sprintf("%s: locked but not mounted", path))
		case !inWant:
			diffs = append(diffs, fmt.Sprintf("%s: mounted but not locked", path))
		default:
			if w.Source != h.Source {
				diffs = append(diffs, fmt.Sprintf("%s: from %s, locked %s", path, h.Source, w.Source))
			}
			if w.Mode != h.Mode {
				diffs = append(diffs, fmt.Sprintf("%s: mode %s, locked %s", path, h.Mode, w.Mode))
			}
			switch {
			case w.ContentSHA256 == h.ContentSHA256:
				// One hash is one content, so it has one size. A lock
				// that records another was changed after it was written.
				if w.Bytes > 0 && h.Bytes > 0 && w.Bytes != h.Bytes {
					diffs = append(diffs, fmt.Sprintf("%s: %d bytes, locked %d bytes for the same content", path, h.Bytes, w.Bytes))
				}
			case h.ContentSHA256 == "":
				diffs = append(diffs, fmt.Sprintf("%s: its source file is gone, locked %s", path, short(w.ContentSHA256)))
			default:
				diffs = append(diffs, fmt.Sprintf("%s: content %s, locked %s", path, short(h.ContentSHA256), short(w.ContentSHA256)))
			}
		}
	}

	return diffs
}

func indexSources(items []SourceLock) map[string]SourceLock {
	out := make(map[string]SourceLock, len(items))
	for _, item := range items {
		out[item.Name] = item
	}
	return out
}

func indexEntries(items []EntryLock) map[string]EntryLock {
	out := make(map[string]EntryLock, len(items))
	for _, item := range items {
		out[item.Path] = item
	}
	return out
}

func sortedSourceNames(a, b map[string]SourceLock) []string {
	seen := make(map[string]bool)
	for name := range a {
		seen[name] = true
	}
	for name := range b {
		seen[name] = true
	}
	return sortedKeys(seen)
}

func sortedEntryPaths(a, b map[string]EntryLock) []string {
	seen := make(map[string]bool)
	for path := range a {
		seen[path] = true
	}
	for path := range b {
		seen[path] = true
	}
	return sortedKeys(seen)
}

func sortedCopy(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func short(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	if hash == "" {
		return "(none)"
	}
	return hash
}

func orNone(value string) string {
	if value == "" {
		return "(default branch)"
	}
	return value
}
