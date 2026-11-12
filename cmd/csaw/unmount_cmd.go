package main

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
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

			result, err := mount.Unmount(projectRoot, mount.Selection{IncludePatterns: append([]string(nil), args...)})
			if err != nil {
				return err
			}
			if result.Removed == 0 && result.Restored == 0 {
				output.Infof("no mounted files matched the requested selection")
				removeUncommittedLock(projectRoot)
				return nil
			}

			fmt.Printf("%s %s\n", output.SymbolOK, inspect.RenderUnmountResult(result.Removed, result.Restored))
			for _, kept := range result.KeptModified {
				output.Warnf("kept your edits at %s", kept)
			}
			removeUncommittedLock(projectRoot)
			fmt.Printf("\n  %s\n", tui.HintLine("Remount:", "csaw mount --restore"))
			return nil
		},
	}
}

// removeUncommittedLock deletes .csaw/lock.yml once nothing is mounted,
// unless the project has committed it. A failure is reported, not returned:
// the unmount itself already succeeded.
func removeUncommittedLock(projectRoot string) {
	state, err := workspace.ReadMountState(projectRoot)
	if err == nil && len(state.Entries) > 0 {
		return
	}
	if err == nil {
		_, err = lock.RemoveUntracked(context.Background(), git.ExecGit{}, projectRoot)
	}
	if err != nil {
		output.Warnf("could not remove %s: %v", lock.RelPath, err)
	}
}
