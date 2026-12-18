package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/bundle"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/reproduce"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/verify"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// bundleResult is the result of csaw bundle.
type bundleResult struct {
	Bundle string `json:"bundle"`
	// SHA256 is the hash of the bundle file itself, to pin it by.
	SHA256     string `json:"sha256,omitempty"`
	Bytes      int    `json:"bytes,omitempty"`
	LockDigest string `json:"lock_digest"`
	// Files counts the source files the lock's entries are made from.
	Files   int      `json:"files"`
	Sources []string `json:"sources"`
	Written bool     `json:"written"`
}

func newBundleCommand() *cobra.Command {
	var outPath string
	cmd := &cobra.Command{
		Use:   "bundle",
		Short: "Pack the context the lock describes into one file, to mount where the sources cannot be reached",
		Long: `Pack what .csaw/lock.yml describes into one file: the lock, and every
source file its entries are made from, at the commits it records.

  csaw bundle                          # writes context.csawbundle
  csaw bundle -o build/context.csawbundle

The file is for a machine that has the project and cannot reach the sources:
a build with no network, a sandbox, an image.

  csaw sync --from context.csawbundle  # mounts from it; nothing is fetched
  csaw verify --bundle context.csawbundle

csaw bundle reads the sources as csaw sync does, so run it where csaw sync
works. It checks the bundle against the lock before writing it. The same
lock gives the same bytes from the same csaw: nothing in the file says when
or where it was made.

A bundle holds your sources' files as they are. Hand it out as you would
the sources themselves.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil {
				return err
			}
			locked, found, err := lock.Read(projectRoot)
			if err != nil {
				return err
			}
			if !found {
				return coded("lock.missing", fmt.Errorf("this project has no %s to bundle. Mount a profile with csaw use <profile> first", lock.RelPath))
			}
			if err := reproduce.Validate(locked); err != nil {
				return err
			}
			if err := refuseLinksInABundle(locked); err != nil {
				return err
			}
			if outPath == "" {
				outPath = bundle.DefaultName
			}
			names := make([]string, 0, len(locked.Sources))
			for _, source := range locked.Sources {
				names = append(names, source.Name)
			}
			sort.Strings(names)
			result := bundleResult{Bundle: outPath, LockDigest: lock.Digest(locked), Files: len(bundledPaths(locked)), Sources: names}

			if isDryRun(cmd) {
				showPlan(cmd, []planStep{{
					Action: "write", Path: outPath,
					Detail: fmt.Sprintf("%s from %s, for the lock %s", countLabel(result.Files, "source file"), strings.Join(names, ", "), result.LockDigest),
				}}, map[string]any{"bundle": result})
				return nil
			}

			// The sources are read as a sync reads them, which can add a
			// worktree for a pinned source: the same hold a sync takes.
			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			lockBytes, err := runtime.ReadFileNoLink(lock.Path(projectRoot))
			if err != nil {
				return err
			}

			resolved, err := reproduce.Resolver{Manager: manager, ProjectRoot: projectRoot}.Resolve(context.Background(), locked)
			if err != nil {
				var declined *reproduce.Declined
				if errors.As(err, &declined) {
					missing := make([]string, 0, len(declined.Sources))
					for _, source := range declined.Sources {
						missing = append(missing, source.Name)
					}
					return coded("bundle.sources_missing", fmt.Errorf("csaw bundle reads the sources on this machine, and %s %s not registered here. Run csaw sync first: it registers and fetches what the lock names", summarizePaths(missing), isAre(len(missing))))
				}
				return err
			}
			defer resolved.Close()
			if _, _, err := reproduce.Plan(locked, resolved.Roots, nil); err != nil {
				var mismatch *reproduce.Mismatch
				if errors.As(err, &mismatch) {
					return explainMismatch(mismatch, resolved, locked)
				}
				return err
			}

			files, err := bundleFiles(locked, resolved.Roots)
			if err != nil {
				return err
			}
			var packed bytes.Buffer
			if _, err := bundle.Write(&packed, lockBytes, files, version); err != nil {
				return err
			}
			// What was packed is read back and held to the lock before it
			// is handed to anyone.
			written, err := bundle.Read(bytes.NewReader(packed.Bytes()))
			if err != nil {
				return err
			}
			report, err := written.Verify(os.TempDir())
			if err != nil {
				return err
			}
			if !report.OK(false) {
				return fmt.Errorf("the bundle does not reproduce the lock (%s), so it was not written. This is a fault in csaw; please report it", describeProblems(report.Problems))
			}

			if dir := filepath.Dir(outPath); dir != "." {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					return err
				}
			}
			if err := runtime.ReplaceFileAtomic(outPath, packed.Bytes(), 0o644); err != nil {
				return err
			}
			sum := sha256.Sum256(packed.Bytes())
			result.SHA256, result.Bytes, result.Written = hex.EncodeToString(sum[:]), packed.Len(), true
			setResult(result)

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s wrote %s: %s from %s (%d bytes)\n", output.SymbolOK, outPath, countLabel(result.Files, "source file"), strings.Join(names, ", "), packed.Len())
			fmt.Fprintf(out, "  %s %s\n", output.Faint("lock digest:"), result.LockDigest)
			fmt.Fprintf(out, "  %s %s\n", output.Faint("file sha256:"), result.SHA256)
			fmt.Fprintf(out, "  %s csaw sync --from %s\n", output.Faint("mount it with:"), outPath)
			return nil
		},
	}
	cmd.Flags().StringVarP(&outPath, "out", "o", "", "the file to write (default "+bundle.DefaultName+")")
	return cmd
}

// refuseLinksInABundle stops a bundle being made from, or mounted for, a
// lock in symlink mode. A link points into a source's checkout so that an
// edit reaches the source; a bundle has no checkout to point into.
func refuseLinksInABundle(locked lock.File) error {
	mode, err := reproduce.Mode(locked)
	if err != nil {
		return err
	}
	if mode == mount.ModeSymlink {
		return coded("bundle.symlink_mode", errors.New("this lock is in symlink mode, which links into a source's checkout, and a bundle holds copies. Mount in copy mode (csaw use <profile> --mode copy) and commit that lock to use a bundle"))
	}
	return nil
}

// bundledPaths lists the source files a lock's entries are made from, as
// source/path, once each.
func bundledPaths(locked lock.File) []string {
	seen := map[string]bool{}
	var keys []string
	for _, entry := range locked.Entries {
		key := entry.Source + "/" + entry.SourcePath
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// bundleFiles reads, from each source's root, the files the lock's entries
// are made from, and each source's csaw.yml where it has one: that file
// says which paths the source protects.
func bundleFiles(locked lock.File, roots []sources.CatalogSource) ([]bundle.File, error) {
	rootOf := make(map[string]string, len(roots))
	for _, root := range roots {
		rootOf[root.Name] = root.Root
	}
	// A bundle is handed to other people, so it holds a source's own
	// files and nothing a link in the source leads to outside it.
	read := func(source string, rel string) (bundle.File, error) {
		full := filepath.Join(rootOf[source], filepath.FromSlash(rel))
		if _, err := os.Lstat(full); err != nil {
			return bundle.File{}, err
		}
		if err := mount.CheckSourceFile(source+"/"+rel, full, rel); err != nil {
			return bundle.File{}, err
		}
		content, err := workspace.ReadFileInside(rootOf[source], full)
		if err != nil {
			return bundle.File{}, err
		}
		info, err := os.Stat(full)
		if err != nil {
			return bundle.File{}, err
		}
		return bundle.File{Source: source, Path: rel, Content: content, Executable: info.Mode()&0o111 != 0}, nil
	}

	var files []bundle.File
	have := map[string]bool{}
	for _, entry := range locked.Entries {
		key := entry.Source + "/" + entry.SourcePath
		if have[key] {
			continue
		}
		have[key] = true
		file, err := read(entry.Source, entry.SourcePath)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	for _, root := range roots {
		if have[root.Name+"/"+runtime.ProfilesFile] {
			continue
		}
		file, err := read(root.Name, runtime.ProfilesFile)
		switch {
		case err == nil:
			files = append(files, file)
		case !errors.Is(err, os.ErrNotExist):
			// A source need not have one. One that is there and cannot
			// be taken is said: without it the bundle would not carry
			// which paths the source protects.
			return nil, err
		}
	}
	return files, nil
}

func describeProblems(problems []verify.Problem) string {
	parts := make([]string, 0, len(problems))
	for _, problem := range problems {
		part := problem.Path + " is " + problem.Problem
		if problem.Detail != "" {
			part += ": " + problem.Detail
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "; ")
}

// openBundle reads the bundle at path and holds it to its own manifest.
func openBundle(path string) (*bundle.Bundle, error) {
	read, err := bundle.ReadFile(path)
	if err != nil {
		var not *bundle.NotABundle
		if errors.As(err, &not) {
			return nil, coded("bundle.invalid", fmt.Errorf("%s is %w", path, err))
		}
		return nil, coded("bundle.unreadable", fmt.Errorf("cannot read the bundle %s: %w", path, err))
	}
	return read, nil
}

// verifyBundle checks a bundle against the lock it carries, for csaw
// verify --bundle. Nothing outside the bundle is read.
func verifyBundle(path string) (lock.File, verify.Report, error) {
	read, err := openBundle(path)
	if err != nil {
		return lock.File{}, verify.Report{}, err
	}
	report, err := read.Verify(os.TempDir())
	return read.Locked, report, err
}

// bundleFor reads the bundle a sync was pointed at and checks that it is
// whole and was made for this project's lock.
func bundleFor(path string, locked lock.File) (*bundle.Bundle, error) {
	read, err := openBundle(path)
	if err != nil {
		return nil, err
	}
	if have, want := lock.Digest(read.Locked), lock.Digest(locked); have != want {
		return nil, coded("bundle.other_lock", fmt.Errorf("%s was made for the lock %s, and this project's %s is %s. Make the bundle again with csaw bundle, from a checkout that has this lock. Nothing was mounted", path, have, lock.RelPath, want))
	}
	if err := refuseLinksInABundle(locked); err != nil {
		return nil, err
	}
	// Checked in full before anything of csaw's own is touched: unpacked
	// in the system's temporary folder, held to the lock, and removed.
	report, err := read.Verify(os.TempDir())
	if err != nil {
		return nil, err
	}
	if !report.OK(false) {
		return nil, coded("bundle.damaged", fmt.Errorf("%s is damaged or was changed: %s. Nothing was mounted", path, describeProblems(report.Problems)))
	}
	return read, nil
}

// bundlesDir is where bundles are unpacked: one folder for each project,
// holding the bundle its last sync read.
func bundlesDir(paths runtime.Paths) string {
	return filepath.Join(paths.State, "bundles")
}

func projectBundleDir(paths runtime.Paths, projectRoot string) string {
	sum := sha256.Sum256([]byte(projectRoot))
	return filepath.Join(bundlesDir(paths), hex.EncodeToString(sum[:])[:12])
}

// unpackBundle unpacks a bundle, checks that its files reproduce the lock,
// and puts them where this project's mount will name them as its sources.
// It returns the folders the lock's sources are read from.
func unpackBundle(paths runtime.Paths, projectRoot string, path string, read *bundle.Bundle) ([]sources.CatalogSource, error) {
	parent := projectBundleDir(paths, projectRoot)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return nil, err
	}
	scratch, err := os.MkdirTemp(parent, "unpack-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(scratch)
	roots, err := read.Extract(scratch)
	if err != nil {
		return nil, err
	}
	problems, err := read.Reproduces(roots)
	if err != nil {
		return nil, err
	}
	if len(problems) > 0 {
		return nil, coded("bundle.damaged", fmt.Errorf("%s does not hold what its lock describes: %s. Nothing was mounted", path, describeProblems(problems)))
	}

	// One folder for each lock, so that the files a mount names stay put
	// until the next one is in place.
	lasting := filepath.Join(parent, strings.TrimPrefix(lock.Digest(read.Locked), "sha256:")[:16])
	if err := os.RemoveAll(lasting); err != nil {
		return nil, err
	}
	if err := os.Rename(scratch, lasting); err != nil {
		return nil, err
	}
	for index := range roots {
		roots[index].Root = filepath.Join(lasting, roots[index].Name)
	}
	return roots, nil
}

// dropOtherBundles removes what earlier bundles left unpacked for this
// project, once a mount from the newest is in place.
func dropOtherBundles(paths runtime.Paths, projectRoot string, keep string) {
	parent := projectBundleDir(paths, projectRoot)
	entries, err := os.ReadDir(parent)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if full := filepath.Join(parent, entry.Name()); full != keep {
			_ = os.RemoveAll(full)
		}
	}
}

// syncFromBundle mounts what the lock describes from a bundle. No source
// is read, registered or fetched, and the project's pins are left as they
// are: they say which commit of a source to read, and no source is read.
func syncFromBundle(cmd *cobra.Command, manager sources.Manager, projectRoot string, locked lock.File, state workspace.MountState, options syncOptions) error {
	read, err := bundleFor(options.from, locked)
	if err != nil {
		return err
	}
	roots, err := unpackBundle(manager.Paths, projectRoot, options.from, read)
	if err != nil {
		return err
	}
	protected := map[string]bool{}
	if resolver, err := profiles.NewCatalogResolver(manager.Paths, roots); err == nil {
		protected = resolver.ProtectedPaths()
	}
	entries, mode, err := reproduce.Plan(locked, roots, protected)
	if err != nil {
		return err
	}
	result, kept, err := replaceMount(cmd, manager, projectRoot, entries, state, options.force, true, mount.ApplyOptions{
		Mode:     mode,
		Tools:    locked.Tools,
		Profiles: locked.Profiles,
	})
	if err != nil {
		return err
	}

	state, err = workspace.ReadMountState(projectRoot)
	if err != nil {
		return err
	}
	state = reproduce.Settle(state, locked, nil)
	if err := workspace.WriteMountState(projectRoot, state); err != nil {
		return err
	}
	if err := workspace.WriteRestoreState(manager.Paths, projectRoot, state); err != nil {
		return err
	}
	if err := lock.SetVisibility(context.Background(), manager.Git, projectRoot); err != nil {
		return err
	}
	if len(roots) > 0 {
		dropOtherBundles(manager.Paths, projectRoot, filepath.Dir(roots[0].Root))
	}

	for _, path := range kept {
		output.Warnf("kept your edits at %s", path)
	}
	current, err := lock.FromState(state, nil)
	if err != nil {
		return err
	}
	if diffs := lock.Diff(locked, current); len(diffs) > 0 {
		return fmt.Errorf("mounted %d %s, but the result differs from the lock:\n  - %s\nFiles you chose to keep are the usual reason; csaw sync --force replaces them",
			result.Linked+result.AlreadyLinked, pluralize("file", result.Linked+result.AlreadyLinked), strings.Join(diffs, "\n  - "))
	}

	fmt.Fprintf(cmd.OutOrStdout(), "%s synced to %s from the bundle %s: %d %s, for %s. No source was read\n",
		output.SymbolOK, lock.RelPath, options.from, len(locked.Entries), pluralize("file", len(locked.Entries)), strings.Join(locked.Tools, ", "))
	if line := personalKeptLine(state); line != "" {
		output.Infof("%s", line)
	}
	noteGitTrackedMounts(cmd, projectRoot, state)
	setMountResult(projectRoot, result, kept)
	options.outcome.set(true, len(locked.Entries))
	return nil
}
