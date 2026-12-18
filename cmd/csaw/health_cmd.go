package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newCheckCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check",
		Short: "List mounted files that are missing, edited, or behind their source",
		Long: `List every mounted file that is not exactly what csaw put there from a
source that has not changed since, and exit non-zero if any needs attention.

A file that is only behind its source (stale) needs attention unless the
project has a committed lock that the mount matches: the lock then says which
version is wanted, and a newer one is an update on offer.

--json prints every mounted file and what it needs. Exit status is the same.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}

			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			report, err := inspect.BuildReport(context.Background(), projectRoot, paths, manager)
			if err != nil {
				return err
			}
			attention := report.NeedsAttention()
			// Files are compared with the source's checkout. One that is a
			// clone of another repository makes every comparison with it
			// beside the point, healthy or not.
			foreign := report.ForeignCheckouts()
			foreignErr := func() error {
				names := make([]string, 0, len(foreign))
				for _, source := range foreign {
					names = append(names, source.Name)
				}
				return fmt.Errorf("csaw's checkout of %s is a clone of another repository, so what is mounted from it cannot be checked against its source", strings.Join(names, ", "))
			}

			if wantsJSON(cmd) {
				content, err := report.JSON()
				if err != nil {
					return err
				}
				if err := emitRaw(cmd, content); err != nil {
					return err
				}
				if attention > 0 {
					return findingsError("check.attention", fmt.Errorf("%d mounted file(s) need attention", attention))
				}
				if len(foreign) > 0 {
					return findingsError("check.foreign_checkout", foreignErr())
				}
				return nil
			}

			if report.Summary.Mounted == 0 {
				if report.Lock.State == inspect.LockUnmounted {
					output.Muted("nothing is mounted; csaw sync mounts what " + report.Lock.Path + " describes")
					return nil
				}
				output.Muted("no mounted csaw files found")
				return nil
			}

			out := cmd.OutOrStdout()
			settled := report.Settled()
			behindTheMount := map[string]bool{}
			for _, source := range report.BehindTheMount() {
				behindTheMount[source.Name] = true
			}
			for _, file := range report.Files {
				switch {
				case file.Needs == inspect.FileOK:
				case file.Needs == inspect.FileBehind && settled:
					what := "newer in source"
					if behindTheMount[file.Source] {
						// The checkout is not ahead of the mount, so
						// what it holds is not the newer version.
						what = "differs from this machine's checkout of " + file.Source
					}
					if file.Detail == drift.IssueMissingSource {
						what = "no longer in the source"
					}
					fmt.Fprintf(out, "  %s %s %s\n", output.Faint("·"), file.Path, output.Faint(what))
				default:
					fmt.Fprintf(out, "  %s %s %s\n", output.SymbolWarn, file.Path, output.Warn(file.Detail))
				}
			}

			for _, source := range foreign {
				output.Warnf("%s", foreignCheckoutLine(source))
			}
			if attention > 0 {
				fmt.Fprintln(out)
				output.Warnf("%d unhealthy, %d healthy", attention, report.Summary.Mounted-attention)
				printDriftHints(cmd, report)
				return findingsError("check.attention", fmt.Errorf("%d mounted file(s) need attention", attention))
			}
			if len(foreign) > 0 {
				return findingsError("check.foreign_checkout", foreignErr())
			}

			output.Successf("%d files healthy", report.Summary.Mounted)
			if report.Lock.State == inspect.LockDiffers {
				// Every file is what its source holds, and the lock
				// describes something else: a branch with an older
				// lock was checked out, say. status and audit say so;
				// check must not read as all clear beside them.
				ways := len(report.Lock.Differences)
				fmt.Fprintf(out, "  %s\n", output.Faint(fmt.Sprintf("%s describes a different mount (%d %s; csaw audit lists them): csaw sync restores what it describes, csaw update moves it to this", report.Lock.Path, ways, pluralize("difference", ways))))
			}
			if gone := report.GoneFromSource(); settled && report.Summary.Behind-gone > 0 {
				if behind := report.BehindTheMount(); len(behind) > 0 {
					fmt.Fprintf(out, "  %s\n", output.Faint(fmt.Sprintf("%d match the committed lock and differ from their source on this machine: %s", report.Summary.Behind-gone, behindTheMountAdvice(behind))))
				} else {
					fmt.Fprintf(out, "  %s\n", output.Faint(fmt.Sprintf("%d match the committed lock and have a newer version in their source; csaw update moves the project and the lock forward", report.Summary.Behind-gone)))
				}
			}
			if gone := report.GoneFromSource(); settled && gone > 0 {
				fmt.Fprintf(out, "  %s\n", output.Faint(fmt.Sprintf("%d match the committed lock and are no longer in their source; %s mounts without them and moves the lock forward", gone, mountAgain(report.Profiles))))
			}
			return nil
		},
	}

	return cmd
}

func newUpdateCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Refresh mounted files from their sources and move the lock forward",
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil {
				return err
			}
			if isDryRun(cmd) {
				if err := refuseLockToLeaveAlone(projectRoot); err != nil {
					return err
				}
				return showUpdatePlan(cmd, projectRoot)
			}

			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()
			if err := refuseLockToLeaveAlone(projectRoot); err != nil {
				return err
			}
			if err := requirePins(projectRoot); err != nil {
				return err
			}
			// Whatever way this run ends, --json says what the project
			// holds after it.
			var done mount.Result
			keepResultOnFailure()
			defer func() { setMountResult(projectRoot, done, done.KeptModified) }()

			// An update that fails part-way has still refreshed files, and
			// the lock is brought up to date for those before the error
			// is reported.
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			roots, err := recordedSourceRoots(manager)
			if err != nil {
				return err
			}
			// An update copies from each source's checkout and then writes
			// the lock from where the checkout stands.
			if mounted, err := workspace.ReadMountState(projectRoot); err == nil {
				if err := refuseForeignCheckouts(manager, mounted.UsedSources()); err != nil {
					return err
				}
			}
			// And only from a checkout that holds what is mounted: from
			// any other the copy would go backwards.
			if err := refuseCheckoutBehindMount(manager, projectRoot); err != nil {
				return err
			}
			// What the profiles have gained is asked before the update: it
			// moves the record on to where the sources stand now, and the
			// question is about the commit the mount came from.
			var mountedProfiles, additions []string
			if before, err := workspace.ReadMountState(projectRoot); err == nil {
				mountedProfiles = before.Profiles
				additions = profileAdditions(manager, manager.Paths, before)
			}
			sayAdditions := func() {
				if note := profileAdditionsNote(mountedProfiles, additions); note != "" {
					output.Warnf("%s", note)
				}
			}
			codexHooksBefore := codexHooksNow(projectRoot)
			result, statuses, err := mount.Repair(projectRoot, roots)
			done = result
			// Hooks taken out because their source no longer gives the
			// tool any are a change to the mount as well. So is a newer
			// version of a file a personal one covers: nothing in the
			// project changes for it, and the lock does.
			changed := result.Linked + result.Removed + result.CoveredRefreshed
			if err != nil && changed == 0 {
				return err
			}
			repairErr := err
			for _, note := range result.Notes {
				output.Warnf("%s", note)
			}
			if changed > 0 {
				// The refreshed files now come from where their sources
				// stand today, so that is what the lock should say.
				if manager, err := newSourcesManager(); err == nil {
					if state, err := recordProvenance(manager, manager.Paths, projectRoot, result.Sources); err == nil {
						if len(state.Entries) == 0 {
							nothingLeftMounted(manager, projectRoot)
						} else {
							writeLock(manager, manager.Paths, projectRoot, state)
						}
					} else {
						output.Warnf("could not update %s: %v", lock.RelPath, err)
					}
				}
			}
			// Said before any error: a hook that changed before the
			// update stopped is changed all the same.
			reportHookNotes(projectRoot, result, codexHooksBefore)

			if repairErr != nil {
				return repairErr
			}

			unresolved := 0
			for _, status := range statuses {
				if !status.Healthy {
					unresolved++
				}
			}

			if changed == 0 && len(statuses) == 0 {
				output.Infof("nothing is mounted in this project, so there is nothing to update")
				return nil
			}
			if changed == 0 && unresolved == 0 {
				switch {
				case relockLinks(manager, projectRoot):
					output.Successf("the linked files are what their sources hold now; moved %s to match", lock.RelPath)
				case recordSizes(manager, projectRoot):
					output.Successf("all mounted files are already up to date; wrote the size of each into %s, which did not have them", lock.RelPath)
				default:
					output.Infof("all mounted files are already up to date%s", withWhatThisMachineHas(manager, projectRoot))
				}
				sayAdditions()
				return nil
			}

			if result.Linked > 0 {
				output.Successf("refreshed %d mounted file(s)", result.Linked)
			}
			if result.CoveredRefreshed > 0 {
				output.Successf("moved %s on for %d file(s) a personal file of yours is mounted over; those stay as they are in the project", lock.RelPath, result.CoveredRefreshed)
			}
			if result.Removed > 0 {
				output.Successf("took csaw's hooks out of %d file(s): the source no longer has any the tool can run. If it gets some again, csaw update will not bring them in; run csaw use <profile> again for that", result.Removed)
			}
			if unresolved > 0 {
				output.Warnf("%d file(s) left untouched", unresolved)
				for _, status := range statuses {
					if !status.Healthy {
						fmt.Fprintf(cmd.OutOrStdout(), "  %s %s %s\n", output.SymbolWarn, status.RelativePath, output.Warn(status.Issue))
					}
				}
				printUpdateHints(cmd, statuses, mountedProfiles)
			}
			sayAdditions()
			return nil
		},
	}
	addDryRunFlag(cmd)
	return cmd
}

// showUpdatePlan ends the dry run of an update: which mounted files it
// would take again from their source, and which it would leave.
func showUpdatePlan(cmd *cobra.Command, projectRoot string) error {
	paths, err := runtime.ResolvePaths()
	if err != nil {
		return err
	}
	manager, err := newSourcesManager()
	if err != nil {
		return err
	}
	// The run this plans for would refuse such a checkout, so the plan
	// does too, in the same words.
	if err := refuseCheckoutBehindMount(manager, projectRoot); err != nil {
		return err
	}
	report, err := inspect.BuildReport(context.Background(), projectRoot, paths, manager)
	if err != nil {
		return err
	}
	var steps []planStep
	for _, file := range report.Files {
		switch {
		case file.Needs == inspect.FileBehind && file.Detail == drift.IssueMissingSource:
			steps = append(steps, planStep{Action: "leave", Path: file.Path, Source: file.Source, Detail: "no longer in its source; " + mountAgain(report.Profiles) + " mounts without it"})
		case file.Needs == inspect.FileBehind:
			steps = append(steps, planStep{Action: "refresh", Path: file.Path, Source: file.Source, Detail: "the source has a newer version"})
		case file.Needs == inspect.FileRepairable:
			steps = append(steps, planStep{Action: "restore", Path: file.Path, Source: file.Source, Detail: file.Detail})
		case file.Needs == inspect.FileEdited:
			steps = append(steps, planStep{Action: "leave", Path: file.Path, Source: file.Source, Detail: "edited here; an update never writes over an edit"})
		case file.Needs == inspect.FileBroken:
			steps = append(steps, planStep{Action: "leave", Path: file.Path, Source: file.Source, Detail: file.Detail})
		}
	}
	showPlan(cmd, steps, map[string]any{"mounted": report.Summary.Mounted})
	return nil
}

// relockLinks brings the record and the lock up to a mount of links. A
// link is always what its source holds now, so such a mount moves with its
// sources and no file is ever refreshed: an update that only acted on
// refreshed files left the lock at the content and the commit of the day
// the links were made, while csaw status went on saying that csaw update
// moves it. It reports whether the lock changed.
// recordSizes gives a lock the sizes it lacks: one written by a csaw from
// before sizes were kept, which describes this mount in everything else. A
// limit on the context can only be checked against a lock that says how big
// its files are. It reports whether the lock gained any, and changes
// nothing in a lock that describes another mount.
func recordSizes(manager sources.Manager, projectRoot string) bool {
	before, had, err := lock.Read(projectRoot)
	if err != nil || !had {
		return false
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil || len(state.Entries) == 0 {
		return false
	}
	// A record an earlier csaw made has no sizes either. The copy is
	// still there to measure where it holds what was mounted.
	measured := false
	for index, entry := range state.Entries {
		if entry.ContentBytes != 0 || entry.ContentSHA256 == "" || entry.Pending || entry.Generated || entry.IsMerge() || entry.Mode != string(mount.ModeCopy) {
			continue
		}
		full, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			continue
		}
		content, err := runtime.ReadFileNoLink(full)
		if err != nil || workspace.ContentSHA256(content) != entry.ContentSHA256 {
			continue
		}
		state.Entries[index].ContentBytes = int64(len(content))
		measured = true
	}
	built, err := buildLock(manager, manager.Paths, projectRoot, state)
	if err != nil || !lock.Equivalent(before, built) || !(lock.GainsSizes(before, built) || lock.CorrectsSizes(before, built)) {
		return false
	}
	if measured {
		if err := workspace.WriteMountState(projectRoot, state); err != nil {
			return false
		}
	}
	if err := lock.Save(context.Background(), manager.Git, projectRoot, built); err != nil {
		output.Warnf("could not write %s: %v", lock.RelPath, err)
		return false
	}
	return true
}

func relockLinks(manager sources.Manager, projectRoot string) bool {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return false
	}
	linked := map[string]bool{}
	for _, entry := range state.Entries {
		if !entry.Generated && entry.SourceName != "" && (entry.Mode == "" || entry.Mode == string(mount.ModeSymlink)) {
			linked[entry.SourceName] = true
		}
	}
	if len(linked) == 0 {
		return false
	}
	names := make([]string, 0, len(linked))
	for name := range linked {
		names = append(names, name)
	}
	sort.Strings(names)
	before, had, err := lock.Read(projectRoot)
	if err != nil || !had {
		return false
	}
	state, err = recordProvenance(manager, manager.Paths, projectRoot, names)
	if err != nil {
		return false
	}
	writeLock(manager, manager.Paths, projectRoot, state)
	after, found, err := lock.Read(projectRoot)
	return err == nil && found && !lock.Equivalent(before, after)
}

// nothingLeftMounted finishes an update that took out the last thing
// mounted: hooks whose source no longer has any. What is left is what a
// full unmount leaves, so the same is done: csaw's own records go, and so
// does a lock the project has not committed. A committed lock is the
// team's and stays, but it now lists what no source can give, and the
// update says so.
func nothingLeftMounted(manager sources.Manager, projectRoot string) {
	removed, err := mount.Unmount(projectRoot, mount.Selection{})
	reportNotRestored(projectRoot, removed)
	if err != nil {
		output.Warnf("nothing is mounted now, and csaw could not clear its records: %v. Run csaw unmount", err)
		return
	}
	syncLockAfterUnmount(projectRoot, true)
	if tracked, err := lock.Tracked(context.Background(), manager.Git, projectRoot); err == nil && tracked {
		output.Warnf("nothing is mounted now, and the committed %s still lists what was taken out, so csaw sync cannot reproduce it. Mount a profile again and commit the lock, or remove the lock from git", lock.RelPath)
	}
}

// diffReport is csaw diff --json.
type diffReport struct {
	Path string `json:"path"`
	// SourceFile is the file in the source's checkout the mounted one was
	// compared with.
	SourceFile string `json:"source_file,omitempty"`
	// Generated is true for a file csaw writes itself, which has no source
	// file to compare with.
	Generated bool `json:"generated,omitempty"`
	Differs   bool `json:"differs"`
	// Diff is what git diff prints: - lines are the mounted file's, + lines
	// the source's.
	Diff string `json:"diff"`
}

func newDiffCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "diff <path>",
		Short: "Show how a mounted file differs from its source",
		Long: `Show how a mounted file differs from its source, as git diff prints it.

Lines marked - are the mounted file's and lines marked + are the source's,
so the diff reads as what taking the source's version would change: for a
file that is behind, what csaw update brings; for one you edited, your edit
shows as the - lines.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := args[0]
			if _, err := os.Lstat(target); err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return fmt.Errorf("%s is not there. csaw diff takes a file csaw mounted in this project (csaw inspect lists them)", target)
				}
				return err
			}

			// Try resolving via symlink first
			resolvedTarget, err := os.Readlink(target)
			if err != nil {
				// Not a symlink — look up the source from mount state (hardlink case)
				projectRoot, prErr := runtime.FindRepoRoot(filepath.Dir(target))
				if prErr != nil {
					return fmt.Errorf("%s is not a mounted file", target)
				}
				state, stErr := workspace.ReadMountState(projectRoot)
				if stErr != nil {
					return fmt.Errorf("%s is not a mounted file", target)
				}
				absTarget, _ := filepath.Abs(target)
				found := false
				for _, entry := range state.Entries {
					entryPath := filepath.Join(projectRoot, filepath.FromSlash(entry.RelativePath))
					if runtime.PathsEqual(entryPath, absTarget) {
						// The record is a file in the project. What it
						// names is shown only when it is a source's file.
						if err := refuseForeignRecord(entry); err != nil {
							return err
						}
						// A file csaw writes itself (CLAUDE.md, so that
						// Claude Code loads AGENTS.md) is no copy of the
						// source file its record names, and a diff of the
						// two read as if updating would replace it.
						if entry.Generated {
							if wantsJSON(cmd) {
								return emitJSON(cmd, diffReport{Path: target, Generated: true})
							}
							output.Infof("%s is written by csaw, not copied from a file in the source, so there is nothing to compare it with. csaw check says whether it is still what csaw wrote", target)
							return nil
						}
						resolvedTarget = entry.SourcePath
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("%s is not a mounted file", target)
				}
			} else if !filepath.IsAbs(resolvedTarget) {
				resolvedTarget = filepath.Join(filepath.Dir(target), resolvedTarget)
			}

			if wantsJSON(cmd) {
				var text bytes.Buffer
				diffCmd := exec.Command("git", "diff", "--no-index", "--no-color", "--", target, resolvedTarget)
				diffCmd.Stdout = &text
				diffCmd.Stderr = cmd.ErrOrStderr()
				if err := diffCmd.Run(); err != nil {
					var exitErr *exec.ExitError
					if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
						return err
					}
				}
				return emitJSON(cmd, diffReport{Path: target, SourceFile: resolvedTarget, Differs: text.Len() > 0, Diff: text.String()})
			}

			diffCmd := exec.Command("git", "diff", "--no-index", "--", target, resolvedTarget)
			diffCmd.Stdout = cmd.OutOrStdout()
			diffCmd.Stderr = cmd.ErrOrStderr()
			if err := diffCmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
					return nil
				}
				return err
			}

			return nil
		},
	}
}

// printDriftHints explains what to do about the files csaw check listed:
// csaw never overwrites an edit, so the user has to choose.
func printDriftHints(cmd *cobra.Command, report inspect.Report) {
	refreshable, gone := report.Summary.Repairable, 0
	if !report.Settled() {
		gone = report.GoneFromSource()
		refreshable += report.Summary.Behind - gone
	}
	// A link to a source file that is gone, or a copy that was also
	// edited away, is broken and not behind; the way out is the same.
	for _, file := range report.Files {
		if file.Needs == inspect.FileBroken && file.Detail == drift.IssueMissingSource {
			gone++
		}
	}
	writeDriftHints(cmd, refreshable, report.Summary.Edited, gone, report.Profiles)
}

// printUpdateHints does the same for what csaw update left untouched.
func printUpdateHints(cmd *cobra.Command, statuses []drift.Status, profiles []string) {
	modified, refreshable, gone := 0, 0, 0
	for _, status := range statuses {
		switch {
		case status.LocallyModified():
			modified++
		case status.NeedsUpdate():
			refreshable++
		case status.Issue == drift.IssueMissingSource:
			gone++
		}
	}
	writeDriftHints(cmd, refreshable, modified, gone, profiles)
}

// writeDriftHints names the command for each kind of trouble. A file whose
// source file is gone is none of csaw update's: there is nothing to refresh
// it from, and sending the user there would send them round in a circle.
func writeDriftHints(cmd *cobra.Command, refreshable int, modified int, gone int, profiles []string) {
	if modified == 0 && refreshable == 0 && gone == 0 {
		return
	}
	fmt.Fprintln(cmd.OutOrStdout())
	if refreshable > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Refresh:", "csaw update  (rewrites missing and stale copies from their sources)"))
	}
	if gone > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("No longer in the source:", mountAgain(profiles)+"  (mounts the "+pluralize("profile", max(len(profiles), 1))+" as the source has "+itOrThem(len(profiles))+" now, without those files); csaw unmount <path> takes out one"))
	}
	if modified > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Edited files:", "csaw diff <path> to review, csaw fork <path> --into <a source of yours> to keep the edit as your own variant, or csaw unmount <path> to drop it (edits are kept under .csaw-stash/modified/)"))
	}
}

// foreignCheckoutLine says whose clone a source's checkout is, for status
// and check.
func foreignCheckoutLine(source inspect.SourceReport) string {
	return fmt.Sprintf("csaw's checkout of %s is a clone of %s, not of %s, where the source is registered. csaw pull %s puts it right or says what is in the way",
		source.Name, source.ForeignOrigin, source.URL, source.Name)
}
