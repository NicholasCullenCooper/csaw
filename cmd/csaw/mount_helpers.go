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

	"github.com/NicholasCullenCooper/csaw/internal/git"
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
	// setAside holds the paths whose originals the mount being replaced
	// had already moved aside. The user settled those when they were first
	// mounted over, so replacing the mount does not ask again.
	setAside map[string]bool
}

func (r promptConflictResolver) Resolve(conflict mount.Conflict) (mount.ConflictAction, error) {
	if r.forceAll {
		return mount.ConflictOverwrite, nil
	}
	if r.skipAll {
		return mount.ConflictSkip, nil
	}
	if r.setAside[runtime.NormalizeRegistryPath(conflict.RelativePath)] {
		return mount.ConflictOverwrite, nil
	}

	if !isInteractive() {
		return "", inTheWayError([]string{conflict.RelativePath}, false)
	}

	reader := bufio.NewReader(os.Stdin)
	for {
		fmt.Fprintf(r.cmd.OutOrStdout(), "%s is already here and csaw did not put it there.\n  [o]verwrite (yours is kept in %s and comes back on csaw unmount)  [s]kip  [d]iff > ", conflict.RelativePath, runtime.StashDirName)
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
	conflicts, err := unattendedConflicts(projectRoot, entries, currentState)
	if err != nil || len(conflicts) == 0 {
		return err
	}
	return inTheWayError(conflicts, true)
}

// noteGitTrackedMounts says so when git tracks files csaw has just mounted
// over. csaw hides what it mounts through git's exclude file, which does
// nothing for a tracked path, so without this the first the user hears of
// it is a change in git status they did not make. Hook merges are left
// out: those go into a file that is the user's own to track.
func noteGitTrackedMounts(cmd *cobra.Command, projectRoot string, state workspace.MountState) {
	var placed []string
	for _, entry := range state.Entries {
		if entry.IsMerge() || entry.RelativePath == "" {
			continue
		}
		placed = append(placed, entry.RelativePath)
	}
	tracked := workspace.GitTracked(projectRoot, placed)
	if len(tracked) == 0 {
		return
	}
	it, copyWord := "them", "a mounted copy"
	if len(tracked) == 1 {
		it, copyWord = "it", "the mounted copy"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s git tracks %d %s csaw mounted over (%s). csaw can't hide a tracked file, so git shows a change whenever %s differs from the commit. If this project now takes %s from the source, stop tracking %s: git rm --cached <path>, then commit\n",
		output.SymbolWarn, len(tracked), pluralize("file", len(tracked)), summarizePaths(tracked), copyWord, it, it)
}

// inTheWayError is what an unattended mount says when it would have to ask
// about files it did not place. untouched is true when the check ran before
// anything was written.
func inTheWayError(paths []string, untouched bool) error {
	subject, over, kept, left := "these paths hold", "them", "the originals are kept in %s and come back", "them as they are"
	if len(paths) == 1 {
		subject, over, kept, left = "this path holds", "it", "the original is kept in %s and comes back", "it as it is"
	}
	nothing := ""
	if untouched {
		nothing = " Nothing was changed."
	}
	return fmt.Errorf("%s something csaw did not put there: %s.%s Rerun with --force to mount over %s ("+kept+" on csaw unmount), or with --skip-conflicts to leave %s and mount the rest",
		subject, strings.Join(paths, ", "), nothing, over, runtime.StashDirName, left)
}

// setAsidePaths lists the mounted paths whose originals csaw has already
// moved aside in this project. Replacing the mount keeps them aside: the
// original goes back only when the path is no longer mounted.
func setAsidePaths(projectRoot string, state workspace.MountState) (map[string]bool, error) {
	manifest, err := workspace.FileStateStore{}.ReadManifest(projectRoot)
	if err != nil {
		return nil, err
	}
	paths := map[string]bool{}
	for _, entry := range state.Entries {
		rel := runtime.NormalizeRegistryPath(entry.RelativePath)
		if _, ok := manifest[rel]; ok {
			paths[rel] = true
		} else if _, ok := manifest[entry.RelativePath]; ok {
			paths[rel] = true
		}
	}
	return paths, nil
}

// unattendedConflicts lists the project paths where replacing the current
// mount with entries would need a decision from the user: a file csaw did
// not put there, or a mounted path that now holds something else. Two
// things need no decision. A file that already holds exactly what would be
// mounted is set aside and comes back on unmount. And an original the
// current mount already moved aside stays aside while its path is still
// mounted: the user settled that the first time.
func unattendedConflicts(projectRoot string, entries []mount.SourceEntry, currentState workspace.MountState) ([]string, error) {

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
				return nil, err
			}
			continue
		}

		targetPath := filepath.Join(projectRoot, filepath.FromSlash(relPath))
		if _, err := os.Lstat(targetPath); err == nil {
			if !mount.SameAsEntry(targetPath, entry) {
				conflicts[relPath] = true
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}

	paths := make([]string, 0, len(conflicts))
	for path := range conflicts {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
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

// guardProjectState runs before every command that could act on the
// project in the current directory.
func guardProjectState(cmd *cobra.Command) error {
	switch cmd.Name() {
	case "version", "help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return nil
	}
	projectRoot, err := runtime.FindRepoRoot(".")
	if err != nil {
		return nil
	}
	return refuseTrackedLocalState(projectRoot)
}

// refuseTrackedLocalState stops csaw acting on a .csaw-stash directory that
// git tracks. That directory is csaw's record of what it did on one
// machine: which files it placed, what it moved aside, where the sources
// are. csaw removes, rewrites, and restores files by it, so a copy that
// arrived with a checkout (someone ran git add -f, by mistake or not) must
// not be obeyed. csaw hides the directory from git; only a deliberate add
// gets it tracked.
//
// What counts is the directory csaw would open, not the name git has for
// it. A filesystem that ignores case opens ".CSAW-STASH" as .csaw-stash,
// and one that folds Unicode opens ".cſaw-stash" (with a long s) as it
// too. So a tracked name is refused when it matches without regard to
// case, and also when what it names on this disk is the stash directory
// itself, whatever it is called.
func refuseTrackedLocalState(projectRoot string) error {
	out, err := git.ExecGit{}.Run(context.Background(), projectRoot, "ls-files", "-z")
	if err != nil {
		return nil // not a git checkout, or no git: nothing arrived through git
	}

	stashPath := filepath.Join(projectRoot, runtime.StashDirName)
	stashItself, itselfErr := os.Lstat(stashPath)
	stashTarget, targetErr := os.Stat(stashPath)
	isStash := func(name string) bool {
		if strings.EqualFold(name, runtime.StashDirName) {
			return true
		}
		path := filepath.Join(projectRoot, name)
		if info, err := os.Lstat(path); err == nil && itselfErr == nil && os.SameFile(info, stashItself) {
			return true
		}
		// The same directory reached another way: the stash is a link
		// to a tracked directory, or the other way round.
		info, err := os.Stat(path)
		return err == nil && targetErr == nil && os.SameFile(info, stashTarget)
	}

	var tracked []string
	trackedAs := runtime.StashDirName
	checked := map[string]bool{}
	for _, path := range strings.Split(out, "\x00") {
		if path == "" {
			continue
		}
		top, _, _ := strings.Cut(path, "/")
		match, seen := checked[top]
		if !seen {
			match = isStash(top)
			checked[top] = match
		}
		if match {
			tracked = append(tracked, path)
			trackedAs = top
		}
	}
	if len(tracked) == 0 {
		return nil
	}

	named := runtime.StashDirName
	if trackedAs != runtime.StashDirName {
		named = fmt.Sprintf("%s under the name %s", runtime.StashDirName, trackedAs)
	}
	return fmt.Errorf("git tracks %s in this project (%s). It is csaw's record of one machine's mount, and csaw does not act on one that came with the checkout. If you committed it by mistake, untrack it: git rm -r --cached %s. If it came from someone else's branch, delete the directory, then mount again",
		named, summarizePaths(tracked), trackedAs)
}

// recordProvenance stamps the mount state with where each named source
// stands now, and returns the updated state. Call it right after csaw wrote
// or refreshed files from those sources, while "now" still describes the
// bytes in the project. Sources not named keep what was recorded for them;
// a source with no record yet gets one either way.
func recordProvenance(manager sources.Manager, paths runtime.Paths, projectRoot string, names []string) (workspace.MountState, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil || len(state.Entries) == 0 {
		return state, err
	}
	infos, err := lock.SourceInfos(context.Background(), manager.Git, paths, projectRoot)
	if err != nil {
		return state, err
	}
	refresh := make(map[string]bool, len(names))
	for _, name := range names {
		refresh[name] = true
	}
	for _, name := range state.UsedSources() {
		if _, recorded := state.Source(name); recorded && !refresh[name] {
			continue
		}
		state = workspace.SetMountedSource(state, lock.Provenance(name, infos[name]))
	}
	state = workspace.PruneSources(state)
	return state, workspace.WriteMountState(projectRoot, state)
}

// committedLockTools returns the tools named by the project's lock when git
// tracks that lock. An uncommitted lock is private to this machine and says
// nothing about what the project wants.
func committedLockTools(manager sources.Manager, projectRoot string) ([]mount.ToolSpec, bool) {
	locked, found, err := lock.Read(projectRoot)
	if err != nil || !found || len(locked.Tools) == 0 {
		return nil, false
	}
	if tracked, err := lock.Tracked(context.Background(), manager.Git, projectRoot); err != nil || !tracked {
		return nil, false
	}
	tools, err := mount.ToolsByName(locked.Tools)
	if err != nil {
		return nil, false
	}
	return tools, true
}

func sameTools(left []mount.ToolSpec, right []mount.ToolSpec) bool {
	return strings.Join(mount.ToolNames(left), ",") == strings.Join(mount.ToolNames(right), ",")
}

func pickProfile(manager sources.Manager, paths runtime.Paths) (string, error) {
	if !isInteractive() {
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
		return
	}
	for _, warning := range sharedLockWarnings(manager, projectRoot, file) {
		output.Warnf("%s", warning)
	}
}

// sharedLockWarnings says what would stop a teammate reproducing a lock
// the project has committed: a source nobody else can fetch, source files
// that were never committed, or a commit that was never pushed. An
// uncommitted lock is private, and none of this matters for it.
func sharedLockWarnings(manager sources.Manager, projectRoot string, file lock.File) []string {
	ctx := context.Background()
	if tracked, err := lock.Tracked(ctx, manager.Git, projectRoot); err != nil || !tracked {
		return nil
	}
	used := make(map[string][]string, len(file.Sources))
	for _, entry := range file.Entries {
		if entry.SourcePath != "" {
			used[entry.Source] = append(used[entry.Source], entry.SourcePath)
		}
	}
	var warnings []string
	for _, locked := range file.Sources {
		source, err := manager.Get(locked.Name)
		if err != nil {
			continue
		}
		if locked.URL == "" {
			warnings = append(warnings, fmt.Sprintf("the committed lock uses source %s, which has no remote URL, so teammates cannot fetch it", locked.Name))
			continue
		}
		checkout := source.CheckoutPath(manager.Paths)
		if converted := manager.ConvertedLineEndings(ctx, checkout, used[locked.Name]); len(converted) > 0 {
			warnings = append(warnings, fmt.Sprintf("source %s is checked out with Windows line endings (%s), so the committed lock records content other machines will not get from the same commit. Turn the conversion off in that checkout (git config core.autocrlf false) and check its files out again, or register the source by URL so csaw makes its own clone; then csaw update and commit the lock", locked.Name, summarizePaths(converted)))
			continue
		}
		if dirty, err := manager.DirtyFiles(ctx, locked.Name); err == nil && len(dirty) > 0 {
			warnings = append(warnings, fmt.Sprintf("source %s has uncommitted changes, so the committed lock records content its commit does not have; run csaw push %s, then csaw update, before committing the lock", locked.Name, locked.Name))
			continue
		}
		if locked.RefResolved != "" && !manager.CommitPublished(ctx, checkout, locked.RefResolved) {
			warnings = append(warnings, fmt.Sprintf("commit %.12s of source %s is not on its remote, so teammates cannot sync to the committed lock; push it (csaw push %s)", locked.RefResolved, locked.Name, locked.Name))
		}
	}
	return warnings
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

// summarizePaths names up to three paths and counts the rest.
func summarizePaths(paths []string) string {
	if len(paths) <= 3 {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(paths[:3], ", "), len(paths)-3)
}
