package main

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/mcpmerge"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newStatusCommand() *cobra.Command {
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
			if wantsJSON(cmd) {
				content, err := report.JSON()
				if err != nil {
					return err
				}
				return emitRaw(cmd, content)
			}

			// shown names a pinned source with its pin, as csaw pin takes it.
			var names, shown []string
			for _, source := range report.Sources {
				if source.Registered {
					names = append(names, source.Name)
					if source.Pin != "" && !source.PinIgnored {
						shown = append(shown, source.Name+"@"+source.Pin)
					} else {
						shown = append(shown, source.Name)
					}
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
				sourcesSummary += " " + output.Faint("("+strings.Join(shown, ", ")+")")
			}
			label("sources:", sourcesSummary)
			// Counted above like the rest, and no profile of one can be
			// mounted until it is put right.
			unreadable, _ := manager.UnreadableSources()
			for _, source := range unreadable {
				label("source:", output.Warn(fmt.Sprintf("%s cannot be read: %s. %s", source.Source.Name, source.Why, source.Fix)))
			}

			mountedSummary := fmt.Sprintf("%d", report.Summary.Mounted)
			if report.Summary.Stashed > 0 {
				mountedSummary += output.Faint(fmt.Sprintf(" · %d stashed", report.Summary.Stashed))
			}
			label("mounted:", mountedSummary)
			if line := personalStatusLine(report); line != "" {
				label("personal:", line)
			}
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
			if report.Lock.Digest != "" {
				label("digest:", output.Faint(report.Lock.Digest))
			}
			if report.Budget != nil && report.Budget.Files+report.Budget.Unsized > 0 {
				label("context:", budget.Describe(*report.Budget))
			}
			// Still in the project after unmount, so said with nothing
			// mounted too.
			if kept, _ := workspace.KeptEdits(report.ProjectRoot); len(kept) > 0 {
				label("kept edits:", fmt.Sprintf("%d in %s/%s %s", len(kept), runtime.StashDirName, workspace.ModifiedDirName,
					output.Faint("("+summarizePaths(kept)+"; yours to move or delete)")))
			}
			// Not mounted files, so no count above includes them.
			for _, merged := range mcpmerge.FindMerged(report.ProjectRoot) {
				line := fmt.Sprintf("%s, merged into %s", merged.Summary(), merged.Target.ProjectPath)
				if merged.Section.Edited {
					line += output.Warn(" · edited by hand")
				}
				label(merged.Target.Name+" mcp:", line+output.Faint(fmt.Sprintf(" (csaw mcp sync %s)", merged.Target.Name)))
			}
			if line := driftStatusLine(report); line != "" {
				label("drift:", output.Warn(line))
			}
			if tracked := report.TrackedByGit(); len(tracked) > 0 {
				label("git:", fmt.Sprintf("tracks %d mounted %s %s", len(tracked), pluralize("path", len(tracked)),
					output.Faint("("+summarizePaths(tracked)+"; git shows a change whenever one differs from the commit)")))
			}
			// What is mounted from such a checkout did not come from the
			// repository the source names.
			for _, source := range report.Sources {
				if source.ForeignOrigin != "" {
					label("checkout:", output.Warn(foreignCheckoutLine(source)))
				}
			}
			for _, source := range report.Sources {
				if source.PinIgnored {
					label("pin:", output.Warn(fmt.Sprintf("%s is pinned to %s here, and the pin is not in force: %s is a local folder, and csaw mounts a local source as the folder stands. csaw unpin %s drops the pin", source.Name, source.Pin, source.Name, source.Name)))
				}
			}
			for _, source := range report.Sources {
				if source.Mounted == 0 || source.MountedCommit == "" || source.Commit == "" || source.MountedCommit == source.Commit {
					continue
				}
				if source.LacksMountedCommit {
					label("", output.Warn(fmt.Sprintf("%s: mounted from %.12s; the checkout is at %.12s, which does not include it", source.Name, source.MountedCommit, source.Commit)))
					continue
				}
				if source.Pin == "" || source.PinIgnored {
					label("", output.Faint(fmt.Sprintf("%s: mounted from %.12s, checkout is at %.12s", source.Name, source.MountedCommit, source.Commit)))
					continue
				}
				line := fmt.Sprintf("%s: mounted from %.12s, pinned to %s at %.12s", source.Name, source.MountedCommit, source.Pin, source.Commit)
				if mountedBeforePin(manager, projectRoot, source.Name) {
					line += fmt.Sprintf(" (%s mounts the pinned files)", mountAgain(report.Profiles))
				}
				label("", output.Faint(line))
			}

			if next := statusNextStep(report, len(names), len(names)-len(unreadable)); next != "" {
				fmt.Fprintf(out, "\n  %s\n", tui.HintLine("Next:", next))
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
				fmt.Fprintln(out)
				fmt.Fprintln(out, output.Bold("uncommitted edits in source checkouts"))
				fmt.Fprintln(out)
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
				fmt.Fprintln(out)
				fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine(
					"Next:",
					"csaw push <source> -m \"...\"  to share, or  csaw fork <path> --into personal  to keep private",
				))
			}

			return nil
		},
	}

	return cmd
}

// statusNextStep is the one command worth running when the project has
// nothing mounted and the status alone would leave a new user guessing.
// A lock with nothing mounted already names csaw sync on its own line.
// mountedBeforePin reports whether anything mounted here from a pinned
// source was taken from another checkout than the pin's: csaw pin was run
// after the mount, and the profile has not been mounted since.
func mountedBeforePin(manager sources.Manager, projectRoot string, sourceName string) bool {
	source, err := manager.Get(sourceName)
	if err != nil {
		return false
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return false
	}
	return mountedOutsidePin(state, sourceName, manager.WorktreePath(source, projectRoot)) > 0
}

func statusNextStep(report inspect.Report, registeredSources int, readableSources int) string {
	if report.Summary.Mounted > 0 || report.Lock.Present {
		return ""
	}
	if registeredSources == 0 {
		return "csaw init <dir>  to create a source, or  csaw source add <name> <git-url>  to use one that exists"
	}
	if readableSources == 0 {
		// The lines above say what each source needs first.
		return ""
	}
	return "csaw profile list  shows what you can mount here;  csaw use <source>/<profile>  mounts it"
}

// lockStatusLine says in a few words how the mount relates to the lock and
// what to run when they disagree.
// personalStatusLine says how many of the mounted files are the person's
// own, and which of them stand where the lock has another source's file.
func personalStatusLine(report inspect.Report) string {
	if report.Summary.Personal == 0 {
		return ""
	}
	from := map[string]bool{}
	var covering []string
	for _, file := range report.Files {
		if !file.Personal {
			continue
		}
		from[file.Source] = true
		if file.Covers != "" {
			covering = append(covering, file.Path)
		}
	}
	names := make([]string, 0, len(from))
	for name := range from {
		names = append(names, name)
	}
	sort.Strings(names)
	line := fmt.Sprintf("%d of them, from %s %s", report.Summary.Personal, strings.Join(names, ", "), output.Faint("(not in the lock; csaw sync leaves them)"))
	if len(covering) > 0 {
		line += fmt.Sprintf(" · %d mounted over a file the lock describes %s", len(covering), output.Faint("("+summarizePaths(covering)+")"))
	}
	return line
}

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

// behindTheMountAdvice says what to do about sources whose checkout does
// not hold the commit the project was mounted from: bring the checkout up
// to date. csaw update is not it; it would copy the checkout's files in.
func behindTheMountAdvice(behind []inspect.SourceReport) string {
	names := make([]string, 0, len(behind))
	for _, source := range behind {
		names = append(names, source.Name)
	}
	checkout := "the checkout of " + names[0] + " does not include the commit this project is mounted from"
	if len(names) > 1 {
		checkout = "the checkouts of " + strings.Join(names, ", ") + " do not include the commits this project is mounted from"
	}
	pulls := make([]string, 0, len(names))
	for _, name := range names {
		pulls = append(pulls, "csaw pull "+name)
	}
	return checkout + "; " + strings.Join(pulls, ", ") + " first, then csaw update"
}

// driftStatusLine counts the mounted files that are not simply fine.
func driftStatusLine(report inspect.Report) string {
	var parts []string
	gone := report.GoneFromSource()
	if count := report.Summary.Behind - gone; count > 0 {
		if behind := report.BehindTheMount(); len(behind) > 0 {
			parts = append(parts, fmt.Sprintf("%d differ from their source on this machine (%s)", count, behindTheMountAdvice(behind)))
		} else if report.Settled() {
			parts = append(parts, fmt.Sprintf("%d newer in source (csaw update moves the project and the lock)", count))
		} else {
			parts = append(parts, fmt.Sprintf("%d stale (csaw update)", count))
		}
	}
	if gone > 0 {
		parts = append(parts, fmt.Sprintf("%d no longer in the source (%s)", gone, mountAgain(report.Profiles)))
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
