package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newPullCommand() *cobra.Command {
	var stash bool

	cmd := &cobra.Command{
		Use:   "pull [source]",
		Short: "Clone or update configured remote sources",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			if isDryRun(cmd) {
				cfg, err := manager.Load()
				if err != nil {
					return err
				}
				var steps []planStep
				for _, source := range cfg.Sources {
					if len(args) == 1 && source.Name != args[0] {
						continue
					}
					step := planStep{Action: "pull", Source: source.Name, Detail: "fetch " + sources.ShareableURL(source.URL) + " and move csaw's checkout forward"}
					if source.Kind != sources.KindRemote {
						step = planStep{Action: "leave", Source: source.Name, Detail: "a local folder; csaw reads it as it stands"}
					}
					steps = append(steps, step)
				}
				if len(args) == 1 && len(steps) == 0 {
					_, err := manager.Get(args[0])
					return err
				}
				showPlan(cmd, steps, nil)
				return nil
			}
			pulled, failed := []string{}, []string{}
			keepResultOnFailure()
			defer func() { setResult(map[string]any{"pulled": pulled, "failed": failed}) }()

			if len(args) == 1 {
				err := manager.Pull(context.Background(), args[0], stash)
				if err == nil {
					pulled = append(pulled, args[0])
					output.Successf("pulled %s", args[0])
					printStaleAfterPull()
					return nil
				}
				failed = append(failed, args[0])
				return handlePullError(cmd, err)
			}

			results, err := manager.PullAll(context.Background(), stash)
			if err != nil {
				return err
			}
			if len(results) == 0 {
				output.Infof("no sources to pull: csaw source add <name> <git-url> registers one")
				return nil
			}

			var hasErrors bool
			for _, r := range results {
				if r.Err == nil {
					pulled = append(pulled, r.Source)
					output.Successf("pulled %s", r.Source)
					continue
				}
				failed = append(failed, r.Source)
				hasErrors = true
				var dirtyErr *sources.DirtySourceError
				var divErr *sources.DivergedSourceError
				var unreadable sources.UnreadableSource
				if errors.As(r.Err, &dirtyErr) {
					output.Warnf("%s has uncommitted changes (use --stash)", r.Source)
				} else if errors.As(r.Err, &divErr) {
					sayDiverged(cmd, divErr)
				} else if errors.As(r.Err, &unreadable) {
					// It names its source itself.
					output.Errorf("%v", r.Err)
				} else {
					output.Errorf("%s: %v", r.Source, r.Err)
				}
			}

			if hasErrors {
				return fmt.Errorf("some sources failed to pull")
			}
			printStaleAfterPull()
			return nil
		},
	}

	cmd.Flags().BoolVar(&stash, "stash", false, "stash uncommitted changes before pulling")
	return cmd
}

func newPushCommand() *cobra.Command {
	var message string

	cmd := &cobra.Command{
		Use:   "push [source]",
		Short: "Commit and push changes in a source",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			var name string
			if len(args) == 1 {
				name = args[0]
			} else {
				cfg, err := manager.Load()
				if err != nil {
					return err
				}
				var dirty []string
				for _, source := range cfg.Sources {
					if manager.HasWorkToPush(context.Background(), source) {
						dirty = append(dirty, source.Name)
					}
				}
				switch len(dirty) {
				case 0:
					output.Infof("nothing to push")
					if isDryRun(cmd) {
						showPlan(cmd, nil, nil)
					}
					return nil
				case 1:
					name = dirty[0]
				default:
					return fmt.Errorf("multiple sources have changes: %s\nSpecify one: csaw push <source>", strings.Join(dirty, ", "))
				}
			}

			// Counted before the push: a commit made earlier goes out with
			// it, and the person should hear that more than this change went.
			waiting := manager.CommitsWaiting(context.Background(), name)
			if isDryRun(cmd) {
				source, err := manager.Get(name)
				if err != nil {
					return err
				}
				var steps []planStep
				if files, err := manager.DirtyFiles(context.Background(), name); err == nil && len(files) > 0 {
					steps = append(steps, planStep{Action: "commit", Source: name, Detail: fmt.Sprintf("%d changed %s in %s", len(files), pluralize("file", len(files)), source.CheckoutPath(manager.Paths))})
				}
				if len(steps) > 0 || waiting > 0 {
					detail := "to the source's remote"
					if waiting > 0 {
						detail += fmt.Sprintf(", with %d %s made earlier and not pushed", waiting, pluralize("commit", waiting))
					}
					steps = append(steps, planStep{Action: "push", Source: name, Detail: detail})
				}
				showPlan(cmd, steps, map[string]any{"source": name})
				return nil
			}
			err = manager.Push(context.Background(), name, message)
			if errors.Is(err, sources.ErrNothingToPush) {
				output.Infof("nothing to push in %s", name)
				setResult(map[string]any{"source": name, "pushed": false})
				return nil
			}
			if err != nil {
				return err
			}
			setResult(map[string]any{"source": name, "pushed": true, "earlier_commits": waiting})

			if waiting > 0 {
				output.Successf("pushed %s, with %d %s made in the checkout earlier and not pushed until now", name, waiting, pluralize("commit", waiting))
				return nil
			}
			output.Successf("pushed %s", name)
			return nil
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "commit message")
	return cmd
}

func handlePullError(cmd *cobra.Command, err error) error {
	var dirtyErr *sources.DirtySourceError
	var divErr *sources.DivergedSourceError

	switch {
	case errors.As(err, &dirtyErr):
		output.Warnf("%s has uncommitted changes", dirtyErr.Source)
		fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Commit:", "cd "+shellQuote(dirtyErr.Path)+" && git add -A && git commit -m \"...\""))
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Or stash:", "csaw pull "+dirtyErr.Source+" --stash"))
		return fmt.Errorf("pull aborted for %s", dirtyErr.Source)

	case errors.As(err, &divErr):
		sayDiverged(cmd, divErr)
		return fmt.Errorf("pull aborted for %s", divErr.Source)

	default:
		return err
	}
}

// sayDiverged says what a source needs when its checkout and its remote
// each hold commits the other lacks. csaw picks neither side, since one
// way out drops commits: when the commits here are the reader's own they
// go on top of the remote's, and when the remote's history was rewritten
// the commits here are the ones it dropped.
func sayDiverged(cmd *cobra.Command, err *sources.DivergedSourceError) {
	output.Warnf("%s has diverged (%d local, %d remote commits)", err.Source, err.Ahead, err.Behind)
	out := cmd.OutOrStdout()
	dir := shellQuote(err.Path)
	upstream := err.Upstream
	if upstream == "" {
		upstream = "'@{u}'"
	}
	fmt.Fprintf(out, "\n  %s\n", tui.HintLine("Commits of yours there:", "cd "+dir+" && git pull --rebase, then csaw push "+err.Source))
	fmt.Fprintf(out, "  %s\n\n", tui.HintLine("None of yours (the remote's history was rewritten):", "cd "+dir+" && git reset --hard "+upstream+", which drops the "+pluralize("commit", err.Ahead)+" that "+isOrAre(err.Ahead)+" only there"))
}

// shellQuote wraps a path in quotes when a shell would split it or read
// something else into it. Double quotes where they are enough, since
// cmd.exe, PowerShell and sh all take them and they keep a Windows
// path's backslashes; single quotes when the path holds a character
// that still means something inside double quotes.
func shellQuote(path string) string {
	if !strings.ContainsAny(path, " \t'\"$&;()<>|*?[]#~`") {
		return path
	}
	if !strings.ContainsAny(path, "\"$`") {
		return `"` + path + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

func isOrAre(count int) string {
	if count == 1 {
		return "is"
	}
	return "are"
}

// printStaleAfterPull tells the user when a pull left mounted copies behind
// their sources, so the next step is obvious.
func printStaleAfterPull() {
	projectRoot, err := runtime.FindRepoRoot(".")
	if err != nil {
		return
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil || len(state.Entries) == 0 {
		return
	}
	stale := 0
	for _, status := range drift.InspectMountState(projectRoot, state, linkmode.Detect()) {
		if status.Issue == drift.IssueStale || status.Issue == drift.IssueStaleAndModified {
			stale++
		}
	}
	if stale > 0 {
		output.Infof("%d mounted copies are behind their sources; run csaw update to refresh them", stale)
	}
}
