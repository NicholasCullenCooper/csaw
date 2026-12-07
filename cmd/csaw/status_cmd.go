package main

import (
	"context"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
)

func newStatusCommand() *cobra.Command {
	var jsonOut bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show what is mounted, where it came from, and whether it matches the lock",
		Long: `Show this project's context at a glance: the sources on this machine, what
is mounted and for which tools, how the mount relates to .csaw/lock.yml, and
whether any mounted file needs a look.

--json prints the same facts for scripts. The field names are stable.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}

			ctx := context.Background()
			report, err := inspect.BuildReport(ctx, projectRoot, paths, manager)
			if err != nil {
				return err
			}
			if jsonOut {
				content, err := report.JSON()
				if err != nil {
					return err
				}
				_, err = cmd.OutOrStdout().Write(content)
				return err
			}

			var names []string
			for _, source := range report.Sources {
				if source.Registered {
					names = append(names, source.Name)
				}
			}

			out := cmd.OutOrStdout()
			label := func(key string, value string) {
				fmt.Fprintf(out, "%s %s\n", output.Faint(fmt.Sprintf("%-14s", key)), value)
			}

			fmt.Fprintln(out, output.Bold("csaw status"))
			fmt.Fprintln(out)
			label("project:", report.ProjectRoot)
			label("csaw home:", report.CsawHome)

			sourcesSummary := fmt.Sprintf("%d", len(names))
			if len(names) > 0 {
				sourcesSummary += " " + output.Faint("("+strings.Join(names, ", ")+")")
			}
			label("sources:", sourcesSummary)

			mountedSummary := fmt.Sprintf("%d", report.Summary.Mounted)
			if report.Summary.Stashed > 0 {
				mountedSummary += output.Faint(fmt.Sprintf(" · %d stashed", report.Summary.Stashed))
			}
			label("mounted:", mountedSummary)
			if report.Summary.Mounted > 0 {
				if len(report.Profiles) > 0 {
					label("profile:", strings.Join(report.Profiles, ", "))
				}
				if len(report.Tools) > 0 {
					label("tools:", strings.Join(report.Tools, ", "))
				}
			}
			if line := lockStatusLine(report); line != "" {
				label("lock:", line)
			}
			if line := driftStatusLine(report); line != "" {
				label("drift:", output.Warn(line))
			}
			for _, source := range report.Sources {
				if source.Mounted == 0 || source.MountedCommit == "" || source.Commit == "" || source.MountedCommit == source.Commit {
					continue
				}
				label("", output.Faint(fmt.Sprintf("%s: mounted from %.12s, checkout is at %.12s", source.Name, source.MountedCommit, source.Commit)))
			}

			// Surface uncommitted edits in source repos so users see the
			// edit-while-mounted state without having to run `pull` and
			// hit DirtySourceError.
			type dirtyReport struct {
				name  string
				files []sources.DirtyFile
			}
			var dirty []dirtyReport
			for _, name := range names {
				files, err := manager.DirtyFiles(ctx, name)
				if err != nil {
					continue
				}
				if len(files) > 0 {
					dirty = append(dirty, dirtyReport{name: name, files: files})
				}
			}

			if len(dirty) > 0 {
				fmt.Println()
				output.Header("uncommitted edits in source checkouts")
				fmt.Println()
				for _, d := range dirty {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s %s %s\n",
						output.Faint("•"),
						d.name,
						output.Faint(fmt.Sprintf("(%d %s)", len(d.files), pluralize("file", len(d.files)))),
					)
					// Show up to 5 file paths to give a sense of what changed
					// without flooding the terminal.
					const maxShown = 5
					for i, f := range d.files {
						if i >= maxShown {
							fmt.Fprintf(cmd.OutOrStdout(), "      %s\n",
								output.Faint(fmt.Sprintf("... +%d more", len(d.files)-maxShown)))
							break
						}
						fmt.Fprintf(cmd.OutOrStdout(), "      %s %s\n", output.Faint(f.Status), f.Path)
					}
				}
				fmt.Println()
				fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine(
					"Next:",
					"csaw push <source> -m \"...\"  to share, or  csaw fork <path> --into personal  to keep private",
				))
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&jsonOut, "json", false, "print the status as JSON")
	return cmd
}

// lockStatusLine says in a few words how the mount relates to the lock and
// what to run when they disagree.
func lockStatusLine(report inspect.Report) string {
	shared := "private (not committed)"
	if report.Lock.Committed {
		shared = "committed"
	}
	switch report.Lock.State {
	case inspect.LockUnmounted:
		return output.Warn(shared+" · not mounted") + output.Faint("  (csaw sync)")
	case inspect.LockMatch:
		return shared + " · " + output.Success("matches the mount")
	case inspect.LockDiffers:
		return output.Warn(fmt.Sprintf("%s · differs from the mount in %d %s", shared, len(report.Lock.Differences), pluralize("way", len(report.Lock.Differences)))) +
			output.Faint("  (csaw sync restores the lock; csaw update moves it)")
	default:
		return ""
	}
}

// driftStatusLine counts the mounted files that are not simply fine.
func driftStatusLine(report inspect.Report) string {
	var parts []string
	if count := report.Summary.Behind; count > 0 {
		if report.Settled() {
			parts = append(parts, fmt.Sprintf("%d newer in source (csaw update moves the project and the lock)", count))
		} else {
			parts = append(parts, fmt.Sprintf("%d stale (csaw update)", count))
		}
	}
	if count := report.Summary.Repairable; count > 0 {
		parts = append(parts, fmt.Sprintf("%d missing (csaw update)", count))
	}
	if count := report.Summary.Edited; count > 0 {
		parts = append(parts, fmt.Sprintf("%d edited locally (csaw check)", count))
	}
	if count := report.Summary.Broken; count > 0 {
		parts = append(parts, fmt.Sprintf("%d unhealthy (csaw check)", count))
	}
	return strings.Join(parts, " · ")
}
