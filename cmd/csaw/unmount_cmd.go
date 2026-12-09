package main

import (
	"context"
	"fmt"
	"os"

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
	return &cobra.Command{
		Use:   "unmount [patterns...]",
		Short: "Remove mounted files from the current project",
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil {
				return err
			}

			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()

			result, err := mount.Unmount(projectRoot, mount.Selection{IncludePatterns: append([]string(nil), args...)})
			if err != nil {
				return err
			}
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

			fmt.Printf("%s %s\n", output.SymbolOK, inspect.RenderUnmountResult(result.Removed, result.Restored))
			for _, kept := range result.KeptModified {
				output.Warnf("kept your edits at %s", kept)
			}
			reportNotRestored(projectRoot, result)
			reportUnrecordedStash(projectRoot)
			reportKeptEdits(projectRoot, result)
			syncLockAfterUnmount(projectRoot, true)
			if len(args) == 0 {
				reportMergedMCP(projectRoot)
			}
			fmt.Printf("\n  %s\n", tui.HintLine("Remount:", "csaw mount --restore"))
			return nil
		},
	}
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
