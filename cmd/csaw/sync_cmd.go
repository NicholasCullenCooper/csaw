package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/reproduce"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type syncOptions struct {
	yes   bool
	force bool
	// expectDigest, when set, is the digest the lock must have.
	expectDigest string
	// from, when set, names a bundle to read the locked files from in
	// place of the sources.
	from string
	// outcome, when set, is told what the sync did.
	outcome *syncOutcome
}

// syncOutcome is what a sync did, for a caller that goes on from it.
type syncOutcome struct {
	// changed is false when the project already held what the lock
	// describes.
	changed bool
	files   int
	// kept are the copies of files edited in the project that the sync
	// set aside before it wrote the locked ones.
	kept []string
}

func (o *syncOutcome) keep(paths []string) {
	if o != nil {
		o.kept = append(o.kept, paths...)
	}
}

func (o *syncOutcome) set(changed bool, files int) {
	if o != nil {
		o.changed, o.files = changed, files
	}
}

func newSyncCommand() *cobra.Command {
	options := syncOptions{}

	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Mount exactly what the project's lock describes",
		Long: `Mount the context this project committed to: the files listed in
.csaw/lock.yml, from the source commits it records, for the tools it names.

Run it after cloning a project, after pulling a change to the lock, and in
CI. It never rewrites the lock. To move the project to newer source content
and record that, use csaw update or csaw use.

  - Sources the lock names that this machine does not have are registered
    and cloned, after asking. --yes answers for you; use it in CI.
  - Source checkouts shared with other projects are not moved backwards. A
    checkout that is ahead of the lock is left alone and the locked commit
    is read beside it.
  - A lock the project's own .csaw/policy.yml forbids is refused.

With --from <bundle> the files are read from a bundle csaw bundle wrote, in
place of the sources: no source is registered, read or fetched. The bundle
has to be the one made for this project's lock, and is checked against it
by hash first.

In a git worktree with no lock of its own, sync mounts what the main
checkout has mounted, so every worktree of a repository gets the same
context.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSync(cmd, options)
		},
	}

	cmd.Flags().BoolVar(&options.yes, "yes", false, "register and clone sources the lock names without asking")
	cmd.Flags().BoolVar(&options.force, "force", false, "replace files that are in the way; the originals are kept and come back on unmount")
	cmd.Flags().StringVar(&options.expectDigest, "expect-digest", "", "mount only if the lock has this digest (csaw lock digest prints it)")
	cmd.Flags().StringVar(&options.from, "from", "", "read the locked files from this bundle (csaw bundle writes one) instead of the sources; nothing is fetched")
	addDryRunFlag(cmd)
	return cmd
}

func runSync(cmd *cobra.Command, options syncOptions) error {
	projectRoot, err := runtime.FindRepoRoot(".")
	if err != nil {
		return err
	}

	dry := isDryRun(cmd)
	if !dry {
		release, err := holdMounts(cmd, projectRoot)
		if err != nil {
			return err
		}
		defer release()
	}
	if err := requirePins(projectRoot); err != nil {
		return err
	}
	manager, err := newSourcesManager()
	if err != nil {
		return err
	}
	ctx := context.Background()
	out := cmd.OutOrStdout()

	var wantDigest string
	if options.expectDigest != "" {
		if wantDigest, err = lock.ParseDigest(options.expectDigest); err != nil {
			return usageError(fmt.Errorf("--expect-digest: %w", err))
		}
	}

	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return err
	}
	if !found {
		if mainRoot, ok := workspace.MainWorktree(projectRoot); ok && wantDigest == "" && options.from == "" {
			return syncFromMainCheckout(cmd, manager, projectRoot, mainRoot, options)
		}
		if options.from != "" {
			return coded("lock.missing", fmt.Errorf("this project has no %s. A bundle is mounted against the project's own lock, so that the project says what it holds and the bundle only supplies the files: commit the lock in the project (git add -f %s) before bundling", lock.RelPath, lock.RelPath))
		}
		return coded("lock.missing", fmt.Errorf("this project has no %s to sync to. Mount a profile with csaw use <profile>; to share the result, commit the lock with git add -f %s", lock.RelPath, lock.RelPath))
	}

	if err := reproduce.Validate(locked); err != nil {
		return err
	}
	// Before anything else is done with the lock: a digest given from
	// outside the project is the one thing in this run the project's own
	// files cannot have changed.
	if wantDigest != "" {
		if got := lock.Digest(locked); got != wantDigest {
			return findingsError("lock.digest_mismatch", fmt.Errorf("%s has the digest %s, and %s was expected: the lock is not the one that digest was taken from. Nothing was mounted", lock.RelPath, got, wantDigest))
		}
	}
	if err := refuseForbiddenLock(projectRoot); err != nil {
		return err
	}

	if dry {
		state, err := workspace.ReadMountState(projectRoot)
		if err != nil {
			return err
		}
		return showSyncPlan(cmd, manager, projectRoot, locked, state, options)
	}

	if err := mount.Settle(projectRoot); err != nil {
		return err
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return err
	}
	if mountMatchesLock(manager, projectRoot, locked, state) {
		if err := lock.SetVisibility(ctx, manager.Git, projectRoot); err != nil {
			return err
		}
		fmt.Fprintf(out, "%s already in sync with %s (%d %s)\n", output.SymbolOK, lock.RelPath, len(locked.Entries), pluralize("file", len(locked.Entries)))
		setMountResult(projectRoot, mount.Result{AlreadyLinked: len(locked.Entries)}, nil)
		options.outcome.set(false, len(locked.Entries))
		return nil
	}
	if options.from != "" {
		return syncFromBundle(cmd, manager, projectRoot, locked, state, options)
	}

	mode, err := reproduce.Mode(locked)
	if err != nil {
		return err
	}
	resolved, err := reproduce.Resolver{
		Manager:     manager,
		ProjectRoot: projectRoot,
		Symlink:     mode == mount.ModeSymlink,
		Confirm:     confirmLockedSources(cmd, options.yes),
	}.Resolve(ctx, locked)
	if err != nil {
		return err
	}
	defer resolved.Close()
	for _, name := range resolved.Registered {
		fmt.Fprintf(out, "%s registered and cloned source %s\n", output.SymbolOK, name)
	}

	protected := map[string]bool{}
	if resolver, err := profiles.NewCatalogResolver(manager.Paths, resolved.Roots); err == nil {
		protected = resolver.ProtectedPaths()
	}
	entries, mode, err := reproduce.Plan(locked, resolved.Roots, protected)
	if err != nil {
		var mismatch *reproduce.Mismatch
		if errors.As(err, &mismatch) {
			return explainMismatch(mismatch, resolved, locked)
		}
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

	// Name the lasting checkouts, not the temporary ones, and record that
	// these bytes came from the commits the lock names.
	state, err = workspace.ReadMountState(projectRoot)
	if err != nil {
		return err
	}
	state = reproduce.Settle(state, locked, resolved.Stable)
	if err := workspace.WriteMountState(projectRoot, state); err != nil {
		return err
	}
	if err := workspace.WriteRestoreState(manager.Paths, projectRoot, state); err != nil {
		return err
	}
	if err := applyLockedPins(ctx, manager, projectRoot, locked, resolved.Pins); err != nil {
		return err
	}
	if err := lock.SetVisibility(ctx, manager.Git, projectRoot); err != nil {
		return err
	}

	for _, path := range kept {
		output.Warnf("kept your edits at %s", path)
	}
	for _, note := range resolved.Notes {
		fmt.Fprintf(out, "%s %s\n", output.Faint("·"), note)
	}

	current, err := lock.FromState(state, nil)
	if err != nil {
		return err
	}
	if diffs := lock.Diff(locked, current); len(diffs) > 0 {
		return fmt.Errorf("mounted %d %s, but the result differs from the lock:\n  - %s\nFiles you chose to keep are the usual reason; csaw sync --force replaces them",
			result.Linked+result.AlreadyLinked, pluralize("file", result.Linked+result.AlreadyLinked), strings.Join(diffs, "\n  - "))
	}

	fmt.Fprintf(out, "%s synced to %s: %d %s from %s, for %s\n",
		output.SymbolOK, lock.RelPath, len(locked.Entries), pluralize("file", len(locked.Entries)),
		strings.Join(state.LockView().UsedSources(), ", "), strings.Join(locked.Tools, ", "))
	if line := personalKeptLine(state); line != "" {
		output.Infof("%s", line)
	}
	noteGitTrackedMounts(cmd, projectRoot, state)
	setMountResult(projectRoot, result, kept)
	options.outcome.set(true, len(locked.Entries))
	options.outcome.keep(kept)
	return nil
}

// personalKeptLine says, after a sync, that the personal files in the
// project are where they were: a sync mounts what the lock describes, and
// the lock says nothing about them.
func personalKeptLine(state workspace.MountState) string {
	count := 0
	from := map[string]bool{}
	for _, entry := range state.Entries {
		if entry.Personal {
			count++
			from[entry.SourceName] = true
		}
	}
	if count == 0 {
		return ""
	}
	names := make([]string, 0, len(from))
	for name := range from {
		names = append(names, name)
	}
	sort.Strings(names)
	if count == 1 {
		return fmt.Sprintf("1 personal file from %s left as it was: the lock says nothing about it", strings.Join(names, ", "))
	}
	return fmt.Sprintf("%d personal files from %s left as they were: the lock says nothing about them", count, strings.Join(names, ", "))
}

// syncFromMainCheckout mounts, in a linked git worktree that has no lock,
// the same selection the repository's main checkout has mounted. The
// sources are on this machine already, so nothing is fetched; the files are
// read as the sources stand now and this worktree gets its own lock.
func syncFromMainCheckout(cmd *cobra.Command, manager sources.Manager, projectRoot string, mainRoot string, options syncOptions) error {
	// The main checkout can sit on any branch, including one where
	// someone committed a .csaw-stash. Its record is obeyed here just as
	// this checkout's own would be, so it gets the same check.
	if err := refuseTrackedLocalState(mainRoot); err != nil {
		return fmt.Errorf("the main checkout (%s) cannot be copied from: %w", mainRoot, err)
	}
	mainState, err := workspace.ReadMountState(mainRoot)
	if err != nil {
		return err
	}
	if len(mainState.Entries) == 0 {
		return fmt.Errorf("this worktree has no %s, and the main checkout (%s) has nothing mounted to copy. Mount a profile with csaw use <profile>", lock.RelPath, mainRoot)
	}
	// Every file is read from where the main checkout's record says it
	// came from, and that record is a file in a folder, like this one's.
	roots, err := recordedSourceRoots(manager)
	if err != nil {
		return err
	}
	for _, entry := range mainState.Entries {
		if entry.Generated || entry.SourcePath == "" {
			continue
		}
		if _, err := os.Lstat(entry.SourcePath); err != nil {
			continue // a missing file is reported by the mount itself
		}
		if err := mount.CheckRecordedSource(roots, entry.RelativePath, entry.SourcePath); err != nil {
			return fmt.Errorf("the main checkout (%s) cannot be copied from: %w", mainRoot, err)
		}
	}

	if isDryRun(cmd) {
		// The same mount, planned: a dry run that said there is no lock
		// here would be describing another command than the one it
		// stands in for.
		return showMountPlan(cmd, projectRoot, mount.EntriesFromMountedState(mainState), mountPlanOptions{replace: true, force: options.force}, false)
	}

	if err := mount.Settle(projectRoot); err != nil {
		return err
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return err
	}
	// The main checkout's personal files are this person's too, so the
	// whole mount is copied, and whatever is here makes way for it.
	result, kept, err := replaceMount(cmd, manager, projectRoot, mount.EntriesFromMountedState(mainState), state, options.force, false, mount.ApplyOptions{
		Mode:             modeOfState(mainState),
		Tools:            mainState.Tools,
		Profiles:         mainState.Profiles,
		PersonalProfiles: mainState.PersonalProfiles,
	})
	if err != nil {
		return err
	}

	state, err = recordProvenance(manager, manager.Paths, projectRoot, mainState.UsedSources())
	if err != nil {
		return err
	}
	writeLock(manager, manager.Paths, projectRoot, state)

	for _, path := range kept {
		output.Warnf("kept your edits at %s", path)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s mounted the main checkout's context in this worktree: %d %s from %s\n",
		output.SymbolOK, len(state.Entries), pluralize("file", len(state.Entries)), strings.Join(state.UsedSources(), ", "))
	noteGitTrackedMounts(cmd, projectRoot, state)
	setMountResult(projectRoot, result, kept)
	options.outcome.set(true, len(state.Entries))
	options.outcome.keep(kept)
	return nil
}

// replaceMount swaps whatever is mounted for entries. Conflicts are
// checked before the current mount is removed, so an unattended run that
// cannot finish leaves the project as it found it.
//
// With keepPersonal the personal files stay as they are and entries take
// the place of the rest: a sync mounts what the lock describes, and the
// lock has nothing to say about a personal file. Where one of entries is
// for a path a personal file holds, the mount itself keeps the personal
// file and records the other under it.
func replaceMount(cmd *cobra.Command, manager sources.Manager, projectRoot string, entries []mount.SourceEntry, current workspace.MountState, force bool, keepPersonal bool, apply mount.ApplyOptions) (mount.Result, []string, error) {
	if !force && !isInteractive() {
		// A personal file the person has edited is theirs to keep, and
		// nothing here is going to be mounted over it.
		asked := entries
		if keepPersonal {
			asked = offPersonalPaths(entries, current)
		}
		conflicts, err := unattendedConflicts(projectRoot, asked, current)
		if err != nil {
			return mount.Result{}, nil, err
		}
		if len(conflicts) > 0 {
			return mount.Result{}, nil, mountConflict(fmt.Errorf("these paths hold something csaw did not put there: %s. Nothing was changed. Run csaw sync --force to mount over them; the originals are kept in %s and come back on csaw unmount",
				strings.Join(conflicts, ", "), runtime.StashDirName), conflicts, false)
		}
	}

	setAside, err := setAsidePaths(projectRoot, current)
	if err != nil {
		return mount.Result{}, nil, err
	}
	codexHooksBefore := codexHooksNow(projectRoot)
	var kept []string
	replacedEarlier := false
	if len(current.Entries) > 0 {
		// The old mount goes only once the new one is known to be
		// placeable.
		if err := mount.Check(projectRoot, entries); err != nil {
			return mount.Result{}, nil, err
		}
		var removed mount.Result
		if keepPersonal {
			removed, err = mount.UnmountKeepingPersonal(projectRoot)
		} else {
			removed, err = mount.Unmount(projectRoot, mount.Selection{})
		}
		reportNotRestored(projectRoot, removed)
		if err != nil {
			return mount.Result{}, nil, err
		}
		kept = removed.KeptModified
		replacedEarlier = true
	}
	result, err := mount.ApplyWithOptions(projectRoot, manager.Paths, entries, promptConflictResolver{cmd: cmd, forceAll: force, setAside: setAside, projectRoot: projectRoot, noSkip: true}, apply)
	if err != nil {
		for _, path := range append(kept, result.KeptModified...) {
			output.Warnf("kept your edits at %s", path)
		}
		reportHookNotes(projectRoot, result, codexHooksBefore)
		return result, nil, partWayError(err, result, replacedEarlier)
	}
	reportMountNotes(result)
	reportHookNotes(projectRoot, result, codexHooksBefore)
	reportLinkedSkills(projectRoot)
	reportDeepSkills(projectRoot)
	return result, append(kept, result.KeptModified...), nil
}

// mountMatchesLock reports whether the project already holds exactly what
// the lock describes. A source that has moved on since (stale, or a file
// gone from it) does not count against the mount: the project's own copies
// are still the locked ones.
func mountMatchesLock(manager sources.Manager, projectRoot string, locked lock.File, state workspace.MountState) bool {
	if len(state.Entries) == 0 {
		return false
	}
	current, err := buildLock(manager, manager.Paths, projectRoot, state)
	if err != nil || len(lock.Diff(locked, current)) > 0 {
		return false
	}
	// The state of a personal file is not the lock's to settle: a sync
	// would leave it as it is.
	personal := map[string]bool{}
	for _, entry := range state.Entries {
		if entry.Personal {
			personal[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
		}
	}
	for _, status := range drift.InspectMountState(projectRoot, state, linkmode.Detect()) {
		if personal[runtime.NormalizeRegistryPath(status.RelativePath)] {
			continue
		}
		if !status.Healthy && !status.SourceOnly() {
			return false
		}
	}
	return true
}

// offPersonalPaths returns the entries that are not for a path a personal
// file is mounted at.
func offPersonalPaths(entries []mount.SourceEntry, state workspace.MountState) []mount.SourceEntry {
	personal := map[string]bool{}
	for _, entry := range state.Entries {
		if entry.Personal && !entry.Pending {
			personal[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
		}
	}
	if len(personal) == 0 {
		return entries
	}
	kept := make([]mount.SourceEntry, 0, len(entries))
	for _, entry := range entries {
		if !personal[runtime.NormalizeRegistryPath(entry.RelativePath)] {
			kept = append(kept, entry)
		}
	}
	return kept
}

// refuseForbiddenLock stops a sync that would mount what the project's own
// policy forbids. Rules about what must be present are left to csaw audit:
// mounting an incomplete context does no harm, mounting a forbidden one
// can.
func refuseForbiddenLock(projectRoot string) error {
	report, err := audit.RunLock(projectRoot)
	if err != nil {
		return err
	}
	forbidding := map[string]bool{
		"source.blocked.active":        true,
		"source.allowed.unlisted":      true,
		"source.required.url_mismatch": true,
		"kind.blocked.active":          true,
		"path.blocked.active":          true,
		"budget.exceeded":              true,
		"budget.always.exceeded":       true,
	}
	var reasons []string
	fromOrg, fromProject := false, false
	for _, finding := range report.Findings {
		if finding.Severity != audit.SeverityError || !forbidding[finding.ID] {
			continue
		}
		reason := finding.Message
		if finding.Policy == audit.PolicyOrg {
			fromOrg = true
			reason = "organization policy: " + reason
		} else {
			fromProject = true
		}
		if finding.Detail != "" {
			reason += " (" + finding.Detail + ")"
		}
		reasons = append(reasons, reason)
	}
	if len(reasons) == 0 {
		return nil
	}
	which := audit.PolicyDirName + "/" + audit.PolicyFileName
	switch {
	case fromOrg && fromProject:
		which += " and your organization's policy"
	case fromOrg:
		which = "your organization's policy"
	}
	return findingsError("sync.forbidden", fmt.Errorf("%s asks for context that %s %s, so nothing was mounted:\n  - %s\nRun csaw audit --lock for the full report",
		lock.RelPath, which, map[bool]string{true: "forbid", false: "forbids"}[fromOrg && fromProject], strings.Join(reasons, "\n  - ")))
}

// confirmLockedSources asks before sources named by a lock are registered
// on this machine. Unattended runs must pass --yes: cloning and mounting a
// repository because a file in the project named it is a decision.
func confirmLockedSources(cmd *cobra.Command, yes bool) func([]lock.SourceLock) (bool, error) {
	return func(missing []lock.SourceLock) (bool, error) {
		if yes {
			return true, nil
		}
		if !isInteractive() {
			return false, nil
		}
		out := cmd.OutOrStdout()
		fmt.Fprintf(out, "This project's lock uses %d %s not registered on this machine:\n", len(missing), pluralize("source", len(missing)))
		for _, source := range missing {
			fmt.Fprintf(out, "  %s  %s\n", output.Accent(source.Name), source.URL)
		}
		fmt.Fprintln(out, "Mounting a source means trusting it: its instructions steer your agent and its hooks run commands.")
		fmt.Fprint(out, "Register and clone? [y/N] ")
		answer, err := stdinLines().ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		answer = strings.ToLower(strings.TrimSpace(answer))
		return answer == "y" || answer == "yes", nil
	}
}

// explainMismatch says, for each source that could not produce the locked
// files, whose move it is.
func explainMismatch(mismatch *reproduce.Mismatch, resolved *reproduce.Resolved, locked lock.File) error {
	commits := make(map[string]string, len(locked.Sources))
	for _, source := range locked.Sources {
		commits[source.Name] = source.RefResolved
	}
	var b strings.Builder
	b.WriteString(mismatch.Error())
	for _, name := range mismatch.Sources() {
		b.WriteString("\n")
		switch {
		case resolved.Exact[name]:
			fmt.Fprintf(&b, "Source %s was read at the locked commit, so the lock itself is off: it was written from files that were not committed. Whoever wrote it should commit and push %s, then run csaw update and commit the lock.", name, name)
		case resolved.Dirty[name]:
			fmt.Fprintf(&b, "Source %s has uncommitted changes on this machine, so its files are not the locked commit's. Commit them or set them aside (git stash) in that directory, then run csaw sync again.", name)
		case commits[name] != "":
			fmt.Fprintf(&b, "Source %s is a directory of your own, which csaw reads as it is. Check out commit %s there, or run csaw use <profile> to mount what you have and move the lock.", name, commits[name])
		default:
			fmt.Fprintf(&b, "Source %s is a directory of your own and the lock records no commit for it. Run csaw use <profile> to mount what you have and move the lock.", name)
		}
	}
	if len(mismatch.Elsewhere) > 0 {
		fmt.Fprintf(&b, "\nWhere the lock has a file at a path this csaw does not put it, the lock was written by another version of csaw (csaw version says which this is). Whoever keeps the lock should mount again with the newer one (%s) and commit the lock.", mountAgain(locked.Profiles))
	}
	if len(mismatch.Sizes) > 0 {
		fmt.Fprintf(&b, "\nWhere the lock records a size its content does not have, the lock was changed after csaw wrote it, and a context limit checked from it was checked from the wrong sizes. Whoever keeps the lock should run csaw update where its context is mounted, which writes the sizes again, and commit the lock.")
	}
	b.WriteString("\nNothing was changed.")
	// The explanation is new text, and the code of the mismatch it
	// explains goes with it.
	return coded("sync.mismatch", errors.New(b.String()))
}

// applyLockedPins makes the project's pins agree with the lock: a source
// the lock follows on its own ref is pinned to it, and a pin the lock does
// not have is dropped.
func applyLockedPins(ctx context.Context, manager sources.Manager, projectRoot string, locked lock.File, pins map[string]string) error {
	pinState, err := pinning.Read(projectRoot)
	if err != nil {
		return err
	}
	changed := false
	for _, lockedSource := range locked.Sources {
		source, err := manager.Get(lockedSource.Name)
		if err != nil || source.Kind != sources.KindRemote {
			continue
		}
		want, pinned := pins[source.Name]
		have, has := pinning.Get(pinState, source.Name)
		switch {
		case pinned && (!has || have != want):
			pinState = pinning.Set(pinState, source.Name, want)
			changed = true
		case !pinned && has:
			pinState = pinning.Remove(pinState, source.Name)
			changed = true
			// Nothing mounted reads from the old pin's checkout any more.
			_ = manager.WorktreeRemove(ctx, source, projectRoot)
		}
	}
	if !changed {
		return nil
	}
	return pinning.Write(projectRoot, pinState)
}

// modeOfState returns the mode a mount state was written in. A state that
// holds both kinds is replayed as copies, which need no privilege.
func modeOfState(state workspace.MountState) mount.MountMode {
	links := false
	for _, entry := range state.Entries {
		switch {
		case entry.Generated || entry.IsMerge():
		case entry.IsCopy():
			return mount.ModeCopy
		default:
			links = true
		}
	}
	if links {
		return mount.ModeSymlink
	}
	return mount.ModeCopy
}
