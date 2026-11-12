package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type promptConflictResolver struct {
	cmd      *cobra.Command
	forceAll bool
	skipAll  bool
}

func (r promptConflictResolver) Resolve(conflict mount.Conflict) (mount.ConflictAction, error) {
	if r.forceAll {
		return mount.ConflictOverwrite, nil
	}
	if r.skipAll {
		return mount.ConflictSkip, nil
	}

	info, err := os.Stdin.Stat()
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return "", errors.New("conflict requires interaction; rerun with --force or --skip-conflicts")
	}

	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Fprintf(r.cmd.OutOrStdout(), "%s already exists. [o]verwrite [s]kip [d]iff > ", conflict.RelativePath)
		answer, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		answer = strings.TrimSpace(strings.ToLower(answer))
		switch answer {
		case "o", "overwrite":
			return mount.ConflictOverwrite, nil
		case "s", "skip":
			return mount.ConflictSkip, nil
		case "d", "diff":
			diffCmd := exec.Command("git", "diff", "--no-index", "--", conflict.TargetPath, conflict.SourcePath)
			diffCmd.Stdout = r.cmd.OutOrStdout()
			diffCmd.Stderr = r.cmd.ErrOrStderr()
			if err := diffCmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
					return "", err
				}
			}
		default:
			fmt.Fprintln(r.cmd.OutOrStdout(), "answer with overwrite, skip, or diff")
		}
	}
}

func preflightAutoUnmountConflicts(projectRoot string, entries []mount.SourceEntry, currentState workspace.MountState, forceAll bool, skipAll bool) error {
	if forceAll || skipAll || isInteractive() {
		return nil
	}

	store := workspace.FileStateStore{}
	manifest, err := store.ReadManifest(projectRoot)
	if err != nil {
		return err
	}

	mounted := make(map[string]workspace.MountedStateEntry, len(currentState.Entries))
	for _, entry := range currentState.Entries {
		mounted[runtime.NormalizeRegistryPath(entry.RelativePath)] = entry
	}

	lm := linkmode.Detect()
	conflicts := map[string]bool{}
	for _, entry := range entries {
		if entry.MergeHooks || entry.RelativePath == "" {
			continue // merges and note-only entries never conflict with files
		}
		relPath := runtime.NormalizeRegistryPath(entry.RelativePath)
		if mountedEntry, ok := mounted[relPath]; ok {
			targetPath := filepath.Join(projectRoot, filepath.FromSlash(relPath))
			if _, err := os.Lstat(targetPath); err == nil {
				if !mountedEntryIntact(lm, targetPath, mountedEntry) {
					conflicts[relPath] = true
					continue
				}
			} else if !os.IsNotExist(err) {
				return err
			}
			if _, restoresOriginal := manifest[relPath]; restoresOriginal {
				conflicts[relPath] = true
			}
			continue
		}

		targetPath := filepath.Join(projectRoot, filepath.FromSlash(relPath))
		if _, err := os.Lstat(targetPath); err == nil {
			conflicts[relPath] = true
		} else if !os.IsNotExist(err) {
			return err
		}
	}

	if len(conflicts) == 0 {
		return nil
	}

	paths := make([]string, 0, len(conflicts))
	for path := range conflicts {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return fmt.Errorf("conflict requires interaction for %s; rerun with --force or --skip-conflicts", strings.Join(paths, ", "))
}

// mountedEntryIntact reports whether a previously mounted path still holds
// what csaw put there: the expected link, or for generated files the same
// bytes. A generated file the user edited is preserved by unmount rather
// than treated as a conflict.
func mountedEntryIntact(lm linkmode.Mode, targetPath string, entry workspace.MountedStateEntry) bool {
	if entry.IsMerge() {
		return true // user groups may coexist; Apply re-merges what is missing
	}
	if !entry.IsCopy() {
		return linkmode.IsLink(lm, targetPath, entry.SourcePath)
	}
	info, err := os.Lstat(targetPath)
	return err == nil && info.Mode().IsRegular()
}

func collectMountEntries(manager sources.Manager, paths runtime.Paths, selection mount.Selection) ([]mount.SourceEntry, error) {
	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return nil, err
	}

	// Resolve pinned sources to worktree paths
	projectRoot, _ := runtime.FindRepoRoot(".")
	if projectRoot != "" {
		pinState, _ := pinning.Read(projectRoot)
		for i, entry := range catalog {
			ref, ok := pinning.Get(pinState, entry.Name)
			if !ok || entry.Kind != sources.KindRemote {
				continue
			}
			source, err := manager.Get(entry.Name)
			if err != nil {
				continue
			}
			worktreePath, err := manager.WorktreeCheckout(context.Background(), source, ref, projectRoot)
			if err != nil {
				return nil, fmt.Errorf("pin %s@%s: %w", entry.Name, ref, err)
			}
			catalog[i].Root = worktreePath
		}
	}

	// Always build resolver so we can read policies (protected paths)
	resolver, err := profiles.NewCatalogResolver(paths, catalog)
	if err != nil {
		return nil, err
	}
	protectedPaths := resolver.ProtectedPaths()

	if selection.Profile != "" {
		profile, err := resolver.Resolve(selection.Profile)
		if err != nil {
			return nil, err
		}
		selection.IncludePatterns = append(append([]string(nil), profile.Include...), selection.IncludePatterns...)
		selection.ExcludePatterns = append(append([]string(nil), profile.Exclude...), selection.ExcludePatterns...)
		selection.IncludeIgnored = selection.IncludeIgnored || profile.IncludeIgnored
		selection.IncludeExperimental = selection.IncludeExperimental || profile.IncludeExperimental
	}

	var entries []mount.SourceEntry
	for _, source := range catalog {
		sourceEntries, err := mount.EnumerateSourceEntries(source)
		if err != nil {
			return nil, err
		}
		if !selection.IncludeIgnored {
			patterns, err := mount.ReadIgnorePatterns(source.Root)
			if err != nil {
				return nil, err
			}
			sourceEntries, err = mount.ApplyIgnore(sourceEntries, patterns)
			if err != nil {
				return nil, err
			}
		}
		if !selection.IncludeExperimental {
			sourceEntries, _ = mount.FilterExperimental(sourceEntries)
		}
		// Mark protected entries
		for i := range sourceEntries {
			if protectedPaths[sourceEntries[i].QualifiedPath] {
				sourceEntries[i].Protected = true
			}
		}
		entries = append(entries, sourceEntries...)
	}

	return mount.FilterSourceEntries(entries, selection)
}

func findNamedSource(manager sources.Manager, name string) (sources.Source, error) {
	return manager.Get(name)
}

func targetProjectRoot() (string, error) {
	projectRoot, err := runtime.FindRepoRoot(".")
	if err == nil {
		return projectRoot, nil
	}
	return os.Getwd()
}

func entriesFromRestoreState(paths runtime.Paths, projectRoot string) ([]mount.SourceEntry, error) {
	state, err := workspace.ReadRestoreState(paths, projectRoot)
	if err != nil {
		return nil, err
	}
	return mount.EntriesFromMountedState(state), nil
}

func pickProfile(manager sources.Manager, paths runtime.Paths) (string, error) {
	// Check if stdin is a terminal
	info, err := os.Stdin.Stat()
	if err != nil {
		return "", nil
	}
	if info.Mode()&os.ModeCharDevice == 0 {
		return "", errors.New("no profile specified; use --profile or run interactively")
	}

	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return "", err
	}

	resolver, err := profiles.NewCatalogResolver(paths, catalog)
	if err != nil {
		return "", err
	}

	allProfiles, err := resolver.All()
	if err != nil {
		return "", err
	}

	if len(allProfiles) == 0 {
		return "", errors.New("no profiles found in any configured source")
	}

	items := make([]tui.PickerItem, 0, len(allProfiles))
	for _, name := range profiles.SortedNames(allProfiles) {
		p := allProfiles[name]
		detail := fmt.Sprintf("%d includes", len(p.Include))
		if len(p.Exclude) > 0 {
			detail += fmt.Sprintf(", %d excludes", len(p.Exclude))
		}
		items = append(items, tui.PickerItem{
			Name:        name,
			Description: p.Description,
			Detail:      detail,
		})
	}

	result, err := tui.RunPicker(items, "Select a profile")
	if err != nil {
		return "", err
	}

	if result.Aborted {
		output.Muted("cancelled")
		return "", nil
	}

	return result.Selected, nil
}

// buildLock describes the given mount state as a lock file, resolving each
// source's checkout commit.
func buildLock(manager sources.Manager, paths runtime.Paths, projectRoot string, state workspace.MountState) (lock.File, error) {
	infos, err := lock.SourceInfos(context.Background(), manager.Git, paths, projectRoot)
	if err != nil {
		return lock.File{}, err
	}
	return lock.FromState(state, infos)
}

// writeLock records the current mount in .csaw/lock.yml, hidden from git
// unless the project already tracks it. A failure to write the lock is
// reported but does not undo a mount that already succeeded.
func writeLock(manager sources.Manager, paths runtime.Paths, projectRoot string, state workspace.MountState) {
	if len(state.Entries) == 0 {
		return
	}
	file, err := buildLock(manager, paths, projectRoot, state)
	if err == nil {
		err = lock.Save(context.Background(), manager.Git, projectRoot, file)
	}
	if err != nil {
		output.Warnf("could not write %s: %v", filepath.ToSlash(filepath.Join(lock.DirName, lock.FileName)), err)
	}
}

// checkFrozen refuses a mount whose planned result differs from the
// committed lock.
func checkFrozen(manager sources.Manager, paths runtime.Paths, projectRoot string, entries []mount.SourceEntry, mode mount.MountMode) error {
	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("--frozen needs %s; mount once without --frozen to create it", filepath.ToSlash(filepath.Join(lock.DirName, lock.FileName)))
	}
	planned, err := mount.PlannedState(entries, mode)
	if err != nil {
		return err
	}
	current, err := buildLock(manager, paths, projectRoot, planned)
	if err != nil {
		return err
	}
	if diffs := lock.Diff(locked, current); len(diffs) > 0 {
		return fmt.Errorf("mount differs from %s:\n  - %s\nMount without --frozen to accept the change and rewrite the lock",
			filepath.ToSlash(filepath.Join(lock.DirName, lock.FileName)), strings.Join(diffs, "\n  - "))
	}
	return nil
}
