// Package reproduce rebuilds a mount from .csaw/lock.yml: the same files,
// from the same source commits, for the same tools. It is what `csaw sync`
// runs so that everyone working in a project, and CI, gets the context the
// project committed to rather than whatever their machine has checked out.
package reproduce

import (
	"fmt"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// Mismatch says the sources on this machine cannot produce what the lock
// describes. Nothing has been written when it is returned.
type Mismatch struct {
	// Missing are locked paths the sources have no file for.
	Missing []lock.EntryLock
	// Changed are locked paths whose source file has different content.
	Changed []lock.EntryLock
	// Elsewhere are locked paths whose source file is there and which this
	// csaw places at another path: the lock was written by a csaw that
	// lays files out differently, not from different files.
	Elsewhere []Placed
	// Sizes are locked paths whose content is the locked content and
	// whose size the lock records as something else. csaw writes the two
	// together, so a lock that has them apart was changed afterwards, and
	// a context limit checked from it was checked from the wrong numbers.
	Sizes []Sized
}

// Sized is a locked file whose recorded size is not its content's.
type Sized struct {
	Entry lock.EntryLock
	// Bytes is the size of the content the lock's hash names.
	Bytes int64
}

// Placed is a locked file this csaw puts somewhere other than where the
// lock has it.
type Placed struct {
	Entry lock.EntryLock
	// Now are the project paths this csaw places the file at for the
	// lock's tools, sorted. There is at least one.
	Now []string
}

func (m *Mismatch) Error() string {
	var lines []string
	for _, entry := range m.Missing {
		lines = append(lines, fmt.Sprintf("%s: source %s has no %s", entry.Path, entry.Source, orPath(entry)))
	}
	for _, entry := range m.Changed {
		lines = append(lines, fmt.Sprintf("%s: %s in source %s is not the locked content", entry.Path, orPath(entry), entry.Source))
	}
	for _, placed := range m.Elsewhere {
		entry := placed.Entry
		lines = append(lines, fmt.Sprintf("%s: this csaw places %s from source %s at %s", entry.Path, orPath(entry), entry.Source, strings.Join(placed.Now, ", ")))
	}
	for _, sized := range m.Sizes {
		lines = append(lines, fmt.Sprintf("%s: the lock records %d bytes for it, and the locked content is %d bytes", sized.Entry.Path, sized.Entry.Bytes, sized.Bytes))
	}
	return "the sources cannot reproduce the lock:\n  - " + strings.Join(lines, "\n  - ")
}

// Sources lists the sources whose files are missing or changed, sorted. A
// source whose files are only placed elsewhere is not among them: its
// files are the locked ones.
func (m *Mismatch) Sources() []string {
	seen := make(map[string]bool)
	for _, entry := range append(append([]lock.EntryLock(nil), m.Missing...), m.Changed...) {
		seen[entry.Source] = true
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// fileKey names one file of one source.
func fileKey(source string, sourceRel string) string {
	return source + "\x00" + sourceRel
}

func orPath(entry lock.EntryLock) string {
	if entry.SourcePath != "" {
		return entry.SourcePath
	}
	return "file for it"
}

// Mode returns the mount mode a lock was written in. A lock holding both
// copies and symlinks was assembled with --keep across two modes, which a
// single mount cannot reproduce.
func Mode(locked lock.File) (mount.MountMode, error) {
	copies, links := false, false
	for _, entry := range locked.Entries {
		switch entry.Mode {
		case string(mount.ModeCopy):
			copies = true
		case string(mount.ModeSymlink):
			links = true
		}
	}
	switch {
	case copies && links:
		return "", fmt.Errorf("the lock holds both copies and symlinks, which one mount cannot reproduce; remount with a single --mode and commit the lock")
	case links:
		return mount.ModeSymlink, nil
	default:
		return mount.ModeCopy, nil
	}
}

// Validate checks that a lock is safe to act on and says enough to be
// reproduced, before any source is fetched for it.
func Validate(locked lock.File) error {
	if len(locked.Entries) == 0 {
		return fmt.Errorf("the lock lists no files, so there is nothing to mount")
	}
	if err := lock.Validate(locked); err != nil {
		return &lock.InvalidError{Err: fmt.Errorf("the lock holds a value csaw will not act on: %w. Nothing was fetched or mounted", err)}
	}
	if len(locked.Tools) == 0 {
		return fmt.Errorf("the lock does not record which tools it was written for (an earlier csaw wrote it); run csaw use <profile> once to rewrite it")
	}
	if _, err := mount.ToolsByName(locked.Tools); err != nil {
		return fmt.Errorf("the lock was written for a tool this csaw cannot write for: %w", err)
	}
	if _, err := Mode(locked); err != nil {
		return err
	}
	described := make(map[string]bool, len(locked.Sources))
	for _, source := range locked.Sources {
		described[source.Name] = true
	}
	for _, entry := range locked.Entries {
		if entry.SourcePath == "" {
			return fmt.Errorf("the lock does not record where %s comes from in source %s (an earlier csaw wrote it); run csaw use <profile> once to rewrite it", entry.Path, entry.Source)
		}
		if !described[entry.Source] {
			return fmt.Errorf("the lock takes %s from source %s, which it does not describe", entry.Path, entry.Source)
		}
	}
	return nil
}

// Plan builds the entries that reproduce a lock from the given source
// directories, and checks that mounting them would produce exactly the
// locked files. roots says where each locked source's files are read from;
// protected marks qualified paths ("team/AGENTS.md") a source protects.
//
// The lock names every mounted file by source and path, so the plan goes
// by those rather than by profile: a profile may have changed since, and
// .csawignore and experimental folders were already applied when the lock
// was written.
func Plan(locked lock.File, roots []sources.CatalogSource, protected map[string]bool) ([]mount.SourceEntry, mount.MountMode, error) {
	if err := Validate(locked); err != nil {
		return nil, "", err
	}
	tools, err := mount.ToolsByName(locked.Tools)
	if err != nil {
		return nil, "", err
	}
	mode, err := Mode(locked)
	if err != nil {
		return nil, "", err
	}

	rootByName := make(map[string]sources.CatalogSource, len(roots))
	for _, root := range roots {
		rootByName[root.Name] = root
	}

	// Which files of each source the lock uses, and what it expects at
	// each project path.
	wanted := make(map[string]map[string]bool)
	lockedByPath := make(map[string]lock.EntryLock, len(locked.Entries))
	for _, entry := range locked.Entries {
		if _, ok := rootByName[entry.Source]; !ok {
			return nil, "", fmt.Errorf("no directory was given for source %s, which the lock takes %s from", entry.Source, entry.Path)
		}
		if wanted[entry.Source] == nil {
			wanted[entry.Source] = make(map[string]bool)
		}
		wanted[entry.Source][entry.SourcePath] = true
		lockedByPath[entry.Path] = entry
	}

	names := make([]string, 0, len(wanted))
	for name := range wanted {
		names = append(names, name)
	}
	sort.Strings(names)

	var selected []mount.SourceEntry
	for _, name := range names {
		all, err := mount.EnumerateSourceEntries(rootByName[name])
		if err != nil {
			return nil, "", err
		}
		for _, entry := range all {
			if !wanted[name][entry.SourceRel] {
				continue
			}
			entry.Protected = protected[entry.QualifiedPath]
			selected = append(selected, entry)
		}
	}

	// Project for the lock's tools, then keep only what the lock lists: a
	// path the lock's author skipped as a conflict stays skipped here.
	// placedAt remembers where each source file lands as a file of its own,
	// to tell a file the source no longer has from one this csaw places
	// somewhere else. A file merged into a tool's own (hooks) is left out:
	// what it gives each tool depends on what it says, not on a layout.
	inSource := make(map[string]bool, len(selected))
	for _, entry := range selected {
		inSource[fileKey(entry.SourceName, entry.SourceRel)] = true
	}
	placedAt := make(map[string][]string, len(selected))
	merged := make(map[string]bool)
	// A lock written before csaw left mcp/codex.toml to csaw mcp sync
	// lists it as a mounted file. That lock is reproduced as written.
	var asLocked mount.ProjectionOptions
	if want, ok := lockedByPath[mount.CodexMCPFragment]; ok && want.SourcePath == mount.CodexMCPFragment {
		asLocked.KeepCodexServerList = true
	}
	var entries []mount.SourceEntry
	for _, entry := range mount.ExpandToolTargetsWith(selected, tools, asLocked) {
		key := fileKey(entry.SourceName, entry.SourceRel)
		if entry.MergeHooks {
			merged[key] = true
		} else {
			placedAt[key] = append(placedAt[key], entry.RelativePath)
		}
		if want, ok := lockedByPath[entry.RelativePath]; ok && want.Source == entry.SourceName {
			entries = append(entries, entry)
		}
	}

	planned, err := mount.PlannedState(entries, mode)
	if err != nil {
		return nil, "", err
	}
	have, err := lock.FromState(planned, nil)
	if err != nil {
		return nil, "", err
	}
	haveByPath := make(map[string]lock.EntryLock, len(have.Entries))
	for _, entry := range have.Entries {
		haveByPath[entry.Path] = entry
	}

	mismatch := &Mismatch{}
	for _, want := range locked.Entries {
		got, ok := haveByPath[want.Path]
		switch {
		case !ok:
			key := fileKey(want.Source, want.SourcePath)
			now := append([]string(nil), placedAt[key]...)
			sort.Strings(now)
			switch {
			case !inSource[key]:
				mismatch.Missing = append(mismatch.Missing, want)
			case merged[key] || len(now) == 0:
				// The file is there and does not give this path: hooks
				// that no longer hold anything this tool runs, say.
				mismatch.Changed = append(mismatch.Changed, want)
			default:
				mismatch.Elsewhere = append(mismatch.Elsewhere, Placed{Entry: want, Now: now})
			}
		case got.ContentSHA256 != want.ContentSHA256 || got.Mode != want.Mode:
			mismatch.Changed = append(mismatch.Changed, want)
		case want.Bytes > 0 && got.Bytes > 0 && want.Bytes != got.Bytes:
			mismatch.Sizes = append(mismatch.Sizes, Sized{Entry: want, Bytes: got.Bytes})
		}
	}
	if len(mismatch.Missing)+len(mismatch.Changed)+len(mismatch.Elsewhere)+len(mismatch.Sizes) > 0 {
		return nil, "", mismatch
	}
	return entries, mode, nil
}
