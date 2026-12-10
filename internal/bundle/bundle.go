// Package bundle packs the context a lock describes into one file, and
// reads such a file back.
//
// A bundle holds the lock, and every source file the lock's entries are
// made from, under the name of the source and the file's path in it. With
// it csaw sync can mount what the lock describes on a machine that cannot
// reach the sources, and csaw verify can check the bundle against its own
// lock with nothing else to hand.
//
// A bundle is untrusted input, like every other file csaw is given. Read
// holds it to what Write produces: plain files, at names that stay inside
// the bundle, within fixed size limits. What the files say is checked
// against the lock by hash before anything is mounted from them.
package bundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/reproduce"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/verify"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

const (
	// Format is the bundle format this csaw writes and reads.
	Format = 1
	// ManifestName and LockName are the two files at the top of a bundle.
	ManifestName = "csaw-bundle.json"
	LockName     = "lock.yml"
	// SourcesDir holds the source files: sources/<source>/<path>.
	SourcesDir = "sources"
	// DefaultName is the file csaw bundle writes when no name is given.
	DefaultName = "context.csawbundle"
)

// The limits a bundle is read within. Context is text: a bundle past
// these is not one csaw wrote.
const (
	MaxFiles     = 20000
	MaxFileBytes = 32 << 20
	MaxBytes     = 512 << 20
)

// Manifest is csaw-bundle.json: what the bundle holds.
type Manifest struct {
	Bundle int `json:"bundle"`
	// Csaw is the version that wrote the bundle.
	Csaw string `json:"csaw,omitempty"`
	// LockDigest is the digest of the lock in the bundle.
	LockDigest string           `json:"lock_digest"`
	Sources    []ManifestSource `json:"sources"`
	Files      []ManifestFile   `json:"files"`
}

// ManifestSource says where one source's files came from, as the lock does.
type ManifestSource struct {
	Name   string `json:"name"`
	URL    string `json:"url,omitempty"`
	Ref    string `json:"ref,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// ManifestFile is one source file in the bundle.
type ManifestFile struct {
	Source     string `json:"source"`
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
	Executable bool   `json:"executable,omitempty"`
}

// File is a source file to put in a bundle, or one read from it.
type File struct {
	Source     string
	Path       string
	Content    []byte
	Executable bool
}

func (f File) key() string { return f.Source + "/" + f.Path }

// Bundle is a bundle that has been read.
type Bundle struct {
	Manifest Manifest
	// LockBytes is the lock as it is in the bundle, and Locked the same,
	// parsed.
	LockBytes []byte
	Locked    lock.File
	Files     []File
}

// Write packs the lock and the files into w. The same lock and files
// always give the same bytes from the same csaw: entries are in a fixed
// order and carry no time, owner or machine name.
func Write(w io.Writer, lockBytes []byte, files []File, version string) (Manifest, error) {
	locked, err := lock.Parse(lockBytes)
	if err != nil {
		return Manifest{}, err
	}
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].key() < sorted[j].key() })

	manifest := Manifest{Bundle: Format, Csaw: version, LockDigest: lock.Digest(locked), Sources: []ManifestSource{}, Files: []ManifestFile{}}
	for _, source := range locked.Sources {
		manifest.Sources = append(manifest.Sources, ManifestSource{Name: source.Name, URL: source.URL, Ref: source.RefRequested, Commit: source.RefResolved})
	}
	sort.Slice(manifest.Sources, func(i, j int) bool { return manifest.Sources[i].Name < manifest.Sources[j].Name })
	seen := map[string]bool{}
	for _, file := range sorted {
		if err := validFileName(file.Source, file.Path); err != nil {
			return Manifest{}, err
		}
		if seen[strings.ToLower(file.key())] {
			return Manifest{}, fmt.Errorf("%s is in the bundle twice", file.key())
		}
		seen[strings.ToLower(file.key())] = true
		if len(file.Content) > MaxFileBytes {
			return Manifest{}, fmt.Errorf("%s is %d bytes; a bundle holds files up to %d", file.key(), len(file.Content), MaxFileBytes)
		}
		sum := sha256.Sum256(file.Content)
		manifest.Files = append(manifest.Files, ManifestFile{Source: file.Source, Path: file.Path, SHA256: hex.EncodeToString(sum[:]), Bytes: int64(len(file.Content)), Executable: file.Executable})
	}
	if len(manifest.Files) > MaxFiles {
		return Manifest{}, fmt.Errorf("the bundle would hold %d files; the limit is %d", len(manifest.Files), MaxFiles)
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	manifestBytes = append(manifestBytes, '\n')

	compressed, err := gzip.NewWriterLevel(w, gzip.BestCompression)
	if err != nil {
		return Manifest{}, err
	}
	archive := tar.NewWriter(compressed)
	add := func(name string, content []byte, executable bool) error {
		mode := int64(0o644)
		if executable {
			mode = 0o755
		}
		if err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: int64(len(content)), ModTime: time.Unix(0, 0)}); err != nil {
			return err
		}
		_, err := archive.Write(content)
		return err
	}
	if err := add(ManifestName, manifestBytes, false); err != nil {
		return Manifest{}, err
	}
	if err := add(LockName, lockBytes, false); err != nil {
		return Manifest{}, err
	}
	for _, file := range sorted {
		if err := add(SourcesDir+"/"+file.key(), file.Content, file.Executable); err != nil {
			return Manifest{}, err
		}
	}
	if err := archive.Close(); err != nil {
		return Manifest{}, err
	}
	return manifest, compressed.Close()
}

// NotABundle is the error for a file that is not a bundle csaw wrote: it
// cannot be read as one, or it holds something a bundle never does.
type NotABundle struct {
	Why string
}

func (e *NotABundle) Error() string { return "not a csaw bundle: " + e.Why }

func notABundle(format string, args ...any) error {
	return &NotABundle{Why: fmt.Sprintf(format, args...)}
}

// ReadFile reads the bundle at path.
func ReadFile(path string) (*Bundle, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return Read(file)
}

// Read reads a bundle. It checks the bundle's shape and nothing more:
// Check and Reproduces say whether its files are the ones its lock needs.
func Read(r io.Reader) (*Bundle, error) {
	compressed, err := gzip.NewReader(r)
	if err != nil {
		return nil, notABundle("it is not gzip data")
	}
	defer compressed.Close()

	bundle := &Bundle{}
	var manifestBytes []byte
	seen := map[string]bool{}
	total := int64(0)
	archive := tar.NewReader(compressed)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, notABundle("it cannot be read as an archive (%v)", err)
		}
		if header.Typeflag != tar.TypeReg {
			return nil, notABundle("%q is not a plain file", header.Name)
		}
		name := header.Name
		if seen[strings.ToLower(name)] {
			return nil, notABundle("%q is in it twice", name)
		}
		seen[strings.ToLower(name)] = true
		if len(seen) > MaxFiles+2 {
			return nil, notABundle("it holds more than %d files", MaxFiles)
		}
		if header.Size < 0 || header.Size > MaxFileBytes {
			return nil, notABundle("%q is %d bytes; the limit for one file is %d", name, header.Size, MaxFileBytes)
		}
		if total += header.Size; total > MaxBytes {
			return nil, notABundle("it holds more than %d bytes", MaxBytes)
		}
		content, err := io.ReadAll(io.LimitReader(archive, header.Size+1))
		if err != nil {
			return nil, notABundle("%q cannot be read (%v)", name, err)
		}
		if int64(len(content)) != header.Size {
			return nil, notABundle("%q is not the size the archive says", name)
		}

		switch {
		case name == ManifestName:
			manifestBytes = content
		case name == LockName:
			bundle.LockBytes = content
		case strings.HasPrefix(name, SourcesDir+"/"):
			source, rel, ok := strings.Cut(strings.TrimPrefix(name, SourcesDir+"/"), "/")
			if !ok {
				return nil, notABundle("%q names no file in a source", name)
			}
			if err := validFileName(source, rel); err != nil {
				return nil, notABundle("%v", err)
			}
			bundle.Files = append(bundle.Files, File{Source: source, Path: rel, Content: content, Executable: header.Mode&0o111 != 0})
		default:
			return nil, notABundle("%q is not a file a bundle holds", name)
		}
	}
	if manifestBytes == nil {
		return nil, notABundle("it has no %s", ManifestName)
	}
	if bundle.LockBytes == nil {
		return nil, notABundle("it has no %s", LockName)
	}

	decoder := json.NewDecoder(bytes.NewReader(manifestBytes))
	if err := decoder.Decode(&bundle.Manifest); err != nil {
		return nil, notABundle("%s cannot be read (%v)", ManifestName, err)
	}
	if bundle.Manifest.Bundle > Format {
		return nil, fmt.Errorf("this bundle is in format %d, and this csaw reads up to %d: it was written by a newer csaw. Upgrade csaw to use it", bundle.Manifest.Bundle, Format)
	}
	if bundle.Manifest.Bundle < 1 {
		return nil, notABundle("%s does not say which format it is in", ManifestName)
	}
	locked, err := lock.Parse(bundle.LockBytes)
	if err != nil {
		return nil, fmt.Errorf("the lock in the bundle cannot be read: %w", err)
	}
	if err := reproduce.Validate(locked); err != nil {
		return nil, fmt.Errorf("the lock in the bundle: %w", err)
	}
	bundle.Locked = locked
	sort.Slice(bundle.Files, func(i, j int) bool { return bundle.Files[i].key() < bundle.Files[j].key() })
	return bundle, nil
}

// validFileName holds a source's name and a file's path in it to what can
// be a folder and a file below it, on every system csaw runs on.
func validFileName(source string, rel string) error {
	if err := sources.ValidName(source); err != nil {
		return err
	}
	bad := func(why string) error {
		return fmt.Errorf("the path %q in source %s %s", rel, source, why)
	}
	if rel == "" {
		return bad("is empty")
	}
	if !workspace.InsideRel(rel) || path.Clean(rel) != rel || strings.Contains(rel, `\`) {
		return bad("does not stay inside the source")
	}
	if workspace.TouchesGitDir(rel) {
		return bad("is inside git's own directory")
	}
	for _, r := range source + rel {
		if unicode.IsControl(r) {
			return bad("holds a control character")
		}
	}
	return nil
}

// Check compares the bundle with its own manifest and lock, reading
// nothing else: every file is the one the manifest lists, by hash, the
// manifest lists nothing that is not there, and the lock is the one the
// manifest was written for. It returns what is wrong, by the path a user
// would know it by.
func (b *Bundle) Check() []verify.Problem {
	var problems []verify.Problem
	if digest := lock.Digest(b.Locked); digest != b.Manifest.LockDigest {
		problems = append(problems, verify.Problem{Path: LockName, Problem: verify.Changed, Detail: fmt.Sprintf("the bundle was written for the lock %s, and the lock in it is %s", b.Manifest.LockDigest, digest)})
	}
	listed := make(map[string]ManifestFile, len(b.Manifest.Files))
	for _, file := range b.Manifest.Files {
		listed[file.Source+"/"+file.Path] = file
	}
	held := make(map[string]bool, len(b.Files))
	for _, file := range b.Files {
		held[file.key()] = true
		want, ok := listed[file.key()]
		sum := sha256.Sum256(file.Content)
		switch {
		case !ok:
			problems = append(problems, verify.Problem{Path: SourcesDir + "/" + file.key(), Source: file.Source, Problem: verify.Replaced, Detail: "the manifest does not list it"})
		case hex.EncodeToString(sum[:]) != want.SHA256:
			problems = append(problems, verify.Problem{Path: SourcesDir + "/" + file.key(), Source: file.Source, Problem: verify.Changed, Detail: "its content is not what the manifest records"})
		}
	}
	for _, file := range b.Manifest.Files {
		if !held[file.Source+"/"+file.Path] {
			problems = append(problems, verify.Problem{Path: SourcesDir + "/" + file.Source + "/" + file.Path, Source: file.Source, Problem: verify.Missing, Detail: "the manifest lists it"})
		}
	}
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].Path < problems[j].Path })
	return problems
}

// Extract writes the bundle's source files below dir, one folder for each
// source, and returns those folders as the roots the lock's sources are
// read from. dir must be new and empty: nothing in it is followed or
// replaced.
func (b *Bundle) Extract(dir string) ([]sources.CatalogSource, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	if len(entries) > 0 {
		return nil, fmt.Errorf("%s is not empty", dir)
	}
	for _, source := range b.Locked.Sources {
		if err := os.Mkdir(filepath.Join(dir, source.Name), 0o755); err != nil {
			return nil, err
		}
	}
	known := make(map[string]bool, len(b.Locked.Sources))
	for _, source := range b.Locked.Sources {
		known[source.Name] = true
	}
	for _, file := range b.Files {
		if !known[file.Source] {
			return nil, notABundle("it holds %s, and its lock names no source %s", SourcesDir+"/"+file.key(), file.Source)
		}
		target := filepath.Join(dir, file.Source, filepath.FromSlash(file.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		perm := os.FileMode(0o644)
		if file.Executable {
			perm = 0o755
		}
		// O_EXCL: two names that are one file on this system (README.md
		// and readme.md) stop here.
		out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
		if err != nil {
			return nil, err
		}
		if _, err := out.Write(file.Content); err != nil {
			out.Close()
			return nil, err
		}
		if err := out.Close(); err != nil {
			return nil, err
		}
	}
	roots := make([]sources.CatalogSource, 0, len(b.Locked.Sources))
	for _, source := range b.Locked.Sources {
		roots = append(roots, sources.CatalogSource{Name: source.Name, Kind: sources.KindRemote, Root: filepath.Join(dir, source.Name)})
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].Name < roots[j].Name })
	return roots, nil
}

// Reproduces checks that mounting the files at roots, which Extract
// returned, gives exactly what the bundle's lock describes: every entry's
// path, from its source file, with the content hash the lock records. It
// returns what does not, in the words csaw verify uses.
func (b *Bundle) Reproduces(roots []sources.CatalogSource) ([]verify.Problem, error) {
	_, _, err := reproduce.Plan(b.Locked, roots, nil)
	if err == nil {
		return nil, nil
	}
	var mismatch *reproduce.Mismatch
	if !errors.As(err, &mismatch) {
		return nil, err
	}
	var problems []verify.Problem
	for _, entry := range mismatch.Missing {
		problems = append(problems, verify.Problem{Path: entry.Path, Source: entry.Source, Problem: verify.Missing, Detail: "the bundle does not hold " + entry.Source + "/" + entry.SourcePath})
	}
	for _, entry := range mismatch.Changed {
		problems = append(problems, verify.Problem{Path: entry.Path, Source: entry.Source, Problem: verify.Changed, Detail: entry.Source + "/" + entry.SourcePath + " in the bundle is not the file the lock records"})
	}
	for _, placed := range mismatch.Elsewhere {
		problems = append(problems, verify.Problem{Path: placed.Entry.Path, Source: placed.Entry.Source, Problem: verify.Changed, Detail: "this csaw mounts " + placed.Entry.Source + "/" + placed.Entry.SourcePath + " at " + strings.Join(placed.Now, ", ")})
	}
	for _, sized := range mismatch.Sizes {
		problems = append(problems, verify.Problem{Path: sized.Entry.Path, Source: sized.Entry.Source, Problem: verify.Changed, Detail: fmt.Sprintf("the lock records %d bytes for it, and the file in the bundle is %d bytes", sized.Entry.Bytes, sized.Bytes)})
	}
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].Path < problems[j].Path })
	return problems, nil
}

// Verify checks a bundle in full: against its manifest, and that it
// reproduces its lock. scratch is a folder to unpack into, removed again
// before Verify returns.
func (b *Bundle) Verify(scratch string) (verify.Report, error) {
	report := verify.Report{Files: len(b.Locked.Entries), Problems: []verify.Problem{}, Unchecked: []verify.Problem{}}
	report.Problems = append(report.Problems, b.Check()...)

	if err := os.MkdirAll(scratch, 0o755); err != nil {
		return verify.Report{}, err
	}
	dir, err := os.MkdirTemp(scratch, "verify-*")
	if err != nil {
		return verify.Report{}, err
	}
	defer os.RemoveAll(dir)
	roots, err := b.Extract(dir)
	if err != nil {
		return verify.Report{}, err
	}
	unmatched, err := b.Reproduces(roots)
	if err != nil {
		return verify.Report{}, err
	}
	report.Problems = append(report.Problems, unmatched...)
	report.Verified = report.Files - len(unmatched)
	return report, nil
}
