package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mcpmerge"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newUnmountCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unmount [patterns...]",
		Short: "Remove mounted files from the current project",
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil {
				return err
			}
			selection := mount.Selection{IncludePatterns: append([]string(nil), args...)}
			if isDryRun(cmd) {
				return showUnmountPlan(cmd, projectRoot, selection)
			}

			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()

			result, err := mount.Unmount(projectRoot, selection)
			if err != nil {
				return err
			}
			defer func() { setMountResult(projectRoot, result, result.KeptModified) }()
			// Where a personal file was mounted over another source's, that
			// file has its path back.
			back, left := bringBackUncovered(projectRoot, result.Uncovered)
			if result.Removed == 0 && result.Restored == 0 {
				output.Infof("no mounted files matched the requested selection")
				reportNotRestored(projectRoot, result)
				reportUnrecordedStash(projectRoot)
				reportKeptEdits(projectRoot, result)
				syncLockAfterUnmount(projectRoot, false)
				if len(args) == 0 {
					reportMergedMCP(projectRoot)
				}
				return nil
			}

			fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", output.SymbolOK, inspect.RenderUnmountResult(result.Removed, result.Restored))
			for _, kept := range result.KeptModified {
				output.Warnf("kept your edits at %s", kept)
			}
			if len(back) > 0 {
				output.Successf("%s: back to the %s your personal %s mounted over", summarizePaths(back), pluralize("file", len(back)), oneWasOnesWere(len(back)))
			}
			if len(left) > 0 {
				output.Warnf("%s: the %s your personal %s mounted over could not be put back as recorded, because the source has moved on or cannot be read. csaw sync puts back what the lock describes; csaw update takes what the source holds now", summarizePaths(left), pluralize("file", len(left)), oneWasOnesWere(len(left)))
			}
			reportNotRestored(projectRoot, result)
			reportUnrecordedStash(projectRoot)
			reportKeptEdits(projectRoot, result)
			syncLockAfterUnmount(projectRoot, true)
			if len(args) == 0 {
				reportMergedMCP(projectRoot)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Remount:", "csaw mount --restore"))
			return nil
		},
	}
	addDryRunFlag(cmd)
	return cmd
}

// bringBackUncovered puts in place the files an unmount took a personal
// file off, and says which are back and which are not. A failure is said
// and not returned: the unmount itself is done.
func bringBackUncovered(projectRoot string, uncovered []string) (back []string, left []string) {
	if len(uncovered) == 0 {
		return nil, nil
	}
	manager, err := newSourcesManager()
	if err != nil {
		return nil, uncovered
	}
	roots, err := recordedSourceRoots(manager)
	if err != nil {
		return nil, uncovered
	}
	back, left, err = mount.BringBack(projectRoot, uncovered, roots)
	if err != nil {
		output.Warnf("%v", err)
	}
	return back, left
}

func oneWasOnesWere(count int) string {
	if count == 1 {
		return "one was"
	}
	return "ones were"
}

// showUnmountPlan ends the dry run of an unmount: the files it would take
// out, and for each whether the project's own file comes back.
func showUnmountPlan(cmd *cobra.Command, projectRoot string, selection mount.Selection) error {
	entries, err := mount.MountedMatching(projectRoot, selection)
	if err != nil {
		return err
	}
	uncovers, err := mount.Uncovers(projectRoot, selection)
	if err != nil {
		return err
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return err
	}
	aside, err := setAsidePaths(projectRoot, state)
	if err != nil {
		return err
	}
	steps := make([]planStep, 0, len(entries))
	for _, entry := range entries {
		step := planStep{Action: "remove", Path: entry.RelativePath, Source: entry.SourceName}
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return err
		}
		switch {
		case entry.IsMerge():
			step.Action, step.Detail = "unmerge", "csaw's hooks are taken out; the file's own stay"
		case uncovers[entry.RelativePath] != "":
			step.Detail = "the file from " + uncovers[entry.RelativePath] + " it was mounted over comes back"
		case aside[runtime.NormalizeRegistryPath(entry.RelativePath)]:
			step.Detail = "the project's own file comes back"
		}
		if entry.IsCopy() && !entry.IsMerge() {
			if hash, hashErr := workspace.FileSHA256(targetPath); hashErr == nil && entry.ContentSHA256 != "" && hash != entry.ContentSHA256 {
				step.Detail = strings.TrimPrefix(step.Detail+"; your edited copy is kept in "+runtime.StashDirName+"/"+workspace.ModifiedDirName, "; ")
			}
		}
		steps = append(steps, step)
	}
	showPlan(cmd, steps, nil)
	return nil
}

// reportMergedMCP says what a full unmount leaves in a tool's settings
// file. csaw mcp sync put it there and is what takes it out: the file is
// the user's, and unmount only removes what a mount wrote.
func reportMergedMCP(projectRoot string) {
	for _, merged := range mcpmerge.FindMerged(projectRoot) {
		output.Infof("%s still has %s that csaw mcp sync merged in; csaw mcp sync %s --remove takes them out",
			merged.Target.ProjectPath, merged.Summary(), merged.Target.Name)
	}
}

// syncLockAfterUnmount keeps .csaw/lock.yml describing what is still
// mounted. Once nothing is mounted, the lock is deleted unless the project
// has committed it. After a partial unmount that changed something, an
// existing lock is rewritten for the files that remain. Failures are
// reported, not returned: the unmount itself already succeeded.
func syncLockAfterUnmount(projectRoot string, changed bool) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		output.Warnf("could not update %s: %v", lock.RelPath, err)
		return
	}
	if len(state.Entries) == 0 {
		if _, err := lock.RemoveUntracked(context.Background(), git.ExecGit{}, projectRoot); err != nil {
			output.Warnf("could not remove %s: %v", lock.RelPath, err)
		}
		return
	}
	if !changed {
		return
	}
	if _, err := os.Stat(lock.Path(projectRoot)); err != nil {
		return // no lock to keep current
	}
	manager, err := newSourcesManager()
	if err != nil {
		output.Warnf("could not update %s: %v", lock.RelPath, err)
		return
	}
	writeLock(manager, manager.Paths, projectRoot, state)
}
