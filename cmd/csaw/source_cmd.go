package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// sayWhatRemovalLeaves says what csaw source remove does not touch: the
// checkout on disk, which may hold work, and files already mounted.
func sayWhatRemovalLeaves(source sources.Source, manager sources.Manager) {
	checkout := source.CheckoutPath(manager.Paths)
	if _, err := os.Stat(checkout); err == nil {
		if source.Kind == sources.KindRemote {
			output.Muted(fmt.Sprintf("csaw's checkout of it is left at %s; delete that folder once nothing in it is still wanted", checkout))
		} else {
			output.Muted(fmt.Sprintf("the folder it pointed to is yours and is left as it is: %s", checkout))
		}
	}
	output.Muted(fmt.Sprintf("files mounted from %s in a project stay where they are until csaw unmount", source.Name))
}

// sayMountsNameTheOldCheckout tells what csaw source clone leaves to do in
// projects: a mount record names the file it came from by path, and that
// path was in the checkout the clone replaced.
func sayMountsNameTheOldCheckout(name string, oldCheckout string) {
	if projectRoot, err := runtime.FindRepoRoot("."); err == nil {
		if state, err := workspace.ReadMountState(projectRoot); err == nil {
			here := 0
			for _, entry := range state.Entries {
				if entry.SourceName == name && runtime.PathStartsWith(entry.SourcePath, oldCheckout) {
					here++
				}
			}
			if here > 0 {
				output.Muted(fmt.Sprintf("%d %s mounted here came from the checkout this replaced: %s mounts from the clone. Any other project with files from %s needs the same", here, pluralize("file", here), mountAgain(state.Profiles), name))
				return
			}
		}
	}
	output.Muted(fmt.Sprintf("a project with files mounted from %s still names the checkout this replaced: csaw use <profile> there mounts from the clone", name))
}

// leftoverCheckoutRefusal is what csaw source add says when the folder its
// checkout would go in is a clone of another repository and is kept.
func leftoverCheckoutRefusal(foreign *sources.ForeignCheckoutError) error {
	held := fmt.Sprintf("it holds work that is nowhere else (%s, in %s)", foreign.Holds, strings.Join(foreign.Holds.Places, " and "))
	if foreign.LookErr != nil {
		held = fmt.Sprintf("whether it holds work that is nowhere else could not be told (%v)", foreign.LookErr)
	}
	return fmt.Errorf("there is already a folder at %s, where csaw keeps the checkout of a source named %s (csaw source remove leaves it there). It is a clone of %s, not of %s, and %s, so it is left as it is and source %q was not registered. Push or drop what it holds, delete the folder, and run this again. If the repository only moved, point the folder at it first: git -C %s remote set-url origin %s",
		foreign.Path, foreign.Source, foreign.Origin, foreign.URL, held, foreign.Source, foreign.Path, foreign.URL)
}

func pinOrPins(count int) string {
	if count == 1 {
		return "pins"
	}
	return "pin"
}

// sourceDoc is one registered source, as --json describes it.
type sourceDoc struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	// URL is where a remote source is fetched from, without credentials.
	URL string `json:"url,omitempty"`
	// Path is the folder of a local source.
	Path string `json:"path,omitempty"`
	// Ref is the branch or tag this machine keeps the source at, if not
	// the default branch.
	Ref      string `json:"ref,omitempty"`
	Priority int    `json:"priority"`
	// Personal is true for a source marked personal: its files are
	// mounted over the other sources' and stay out of a project's lock.
	Personal bool `json:"personal,omitempty"`
	// Checkout is the folder csaw reads the source's files from.
	Checkout string `json:"checkout"`
	// Unreadable says why csaw has nothing to read for the source, and
	// Fix what puts that right.
	Unreadable string `json:"unreadable,omitempty"`
	Fix        string `json:"fix,omitempty"`
}

type sourceListReport struct {
	Sources []sourceDoc `json:"sources"`
}

func newSourceCommand() *cobra.Command {
	var rootCmd = &cobra.Command{
		Use:   "source",
		Short: "Manage configured csaw sources",
	}

	addCmd := &cobra.Command{
		Use:   "add <name> <url-or-path>",
		Short: "Register a source in ~/.csaw/config.yml",
		Long: `Register a source. Accepts:
  - A local path (./team-config, ~/configs/team)
  - A full git URL (https://github.com/co/team-source.git, git@github.com:co/team.git)
  - Host shorthand: gh:org/repo, gl:org/repo, bb:org/repo (with optional #ref)

Examples:
  csaw source add team ./team-config
  csaw source add team https://github.com/co/team-source.git
  csaw source add team gh:co/team-source
  csaw source add team gh:co/team-source#main
  csaw source add team gh:co/team-source#v1.2.0`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			source, err := sources.NewSource(args[0], args[1])
			if err != nil {
				return err
			}

			priority, _ := cmd.Flags().GetInt("priority")
			source.Priority = priority
			source.Personal, _ = cmd.Flags().GetBool("personal")

			// A folder left by another source of this name, cloned from
			// another repository and holding work, is found before the
			// source is registered: registered, it would be mounted from.
			if foreign := manager.ForeignCheckout(context.Background(), source); foreign != nil && (foreign.LookErr != nil || foreign.Holds.Any()) {
				return leftoverCheckoutRefusal(foreign)
			}

			described := sourceDoc{Name: source.Name, Kind: string(source.Kind), URL: sources.ShareableURL(source.URL), Path: source.Path, Priority: source.Priority, Personal: source.Personal, Checkout: source.CheckoutPath(manager.Paths)}
			if isDryRun(cmd) {
				if _, err := manager.Get(source.Name); err == nil {
					return fmt.Errorf("source %q is already registered; csaw source remove %s takes it out first", source.Name, source.Name)
				}
				steps := []planStep{{Action: "register", Source: source.Name, Detail: "in " + manager.Paths.Config}}
				if source.Kind == sources.KindRemote {
					steps = append(steps, planStep{Action: "clone", Source: source.Name, Detail: sources.ShareableURL(source.URL) + " into " + source.CheckoutPath(manager.Paths)})
				}
				showPlan(cmd, steps, map[string]any{"source": described})
				return nil
			}

			if err := manager.Add(source); err != nil {
				return err
			}
			setResult(map[string]any{"source": described})

			output.Successf("registered source %q", source.Name)
			if source.Personal {
				output.Infof("%s is personal: its files are mounted over the other sources' files, except the ones they protect and their hooks, and are never written into a project's lock", source.Name)
			}

			// Auto-pull remote sources
			if source.Kind == sources.KindRemote {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s cloning...\n", output.Faint("→"))
				if err := manager.Pull(context.Background(), source.Name, false); err != nil {
					// A folder of another repository stands where the
					// checkout would go. Left registered, the source
					// would be mounted from that folder.
					var foreign *sources.ForeignCheckoutError
					if errors.As(err, &foreign) {
						if removeErr := manager.Remove(source.Name); removeErr == nil {
							return fmt.Errorf("%w\nsource %q was not registered", err, source.Name)
						}
						return err
					}
					// The registration stays, so the fix is one command.
					return fmt.Errorf("%w\nsource %q is registered but not cloned. Once git can reach it, csaw pull %s clones it; csaw source remove %s takes the registration back", err, source.Name, source.Name, source.Name)
				}
				output.Successf("cloned %s", source.Name)
			}

			// Show available profiles and offer to mount
			if isInteractive() {
				paths, err := runtime.ResolvePaths()
				if err != nil {
					return nil
				}
				catalog, err := manager.ExistingCatalog()
				if err != nil {
					return nil
				}

				resolver, err := profiles.NewCatalogResolver(paths, catalog)
				if err != nil {
					return nil
				}
				allProfiles, err := resolver.All()
				if err != nil || len(allProfiles) == 0 {
					return nil
				}

				// Build picker items for profiles from this source
				items := []tui.PickerItem{{Name: "skip", Description: "I'll mount later"}}
				for _, name := range profiles.SortedNames(allProfiles) {
					items = append(items, tui.PickerItem{
						Name:        name,
						Description: allProfiles[name].Description,
					})
				}

				fmt.Fprintln(cmd.OutOrStdout())
				wizResult, err := tui.RunWizard([]tui.Step{
					{
						Kind:    tui.StepSelect,
						Key:     "profile",
						Title:   "Mount a profile now?",
						Options: items,
					},
				})
				if err != nil || wizResult.Aborted {
					return nil
				}

				selected := wizResult.Values["profile"]
				if selected != "" && selected != "skip" {
					fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Run:", "csaw use "+selected))
				}
			}

			return nil
		},
	}
	addCmd.Flags().Int("priority", 0, "source priority (higher wins on conflict)")
	addCmd.Flags().Bool("personal", false, "your own source: mounted over the other sources' files and left out of a project's lock")
	rootCmd.AddCommand(addCmd)

	rootCmd.AddCommand(&cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a source from ~/.csaw/config.yml",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			// Looked up before it goes, to say what the removal leaves.
			source, getErr := manager.Get(args[0])
			if isDryRun(cmd) {
				if getErr != nil {
					return getErr
				}
				showPlan(cmd, []planStep{{Action: "unregister", Source: source.Name, Detail: "from " + manager.Paths.Config + "; csaw's checkout of it and anything mounted from it stay"}}, map[string]any{"source": source.Name})
				return nil
			}
			if err := manager.Remove(args[0]); err != nil {
				return err
			}
			setResult(map[string]any{"source": args[0], "removed": true})

			output.Successf("removed source %q", args[0])
			if getErr == nil {
				sayWhatRemovalLeaves(source, manager)
			}
			return nil
		},
	})

	rootCmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List configured sources",
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			cfg, err := manager.Load()
			if err != nil {
				return err
			}

			items := append([]sources.Source(nil), cfg.Sources...)
			sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
			if wantsJSON(cmd) {
				report := sourceListReport{Sources: []sourceDoc{}}
				for _, source := range items {
					doc := sourceDoc{Name: source.Name, Kind: string(source.Kind), URL: sources.ShareableURL(source.URL), Path: source.Path, Ref: source.Ref, Priority: source.Priority, Personal: source.Personal, Checkout: source.CheckoutPath(manager.Paths)}
					if unreadable, isUnreadable := manager.WhyUnreadable(source); isUnreadable {
						doc.Unreadable, doc.Fix = unreadable.Why, unreadable.Fix
					}
					report.Sources = append(report.Sources, doc)
				}
				return emitJSON(cmd, report)
			}

			if len(cfg.Sources) == 0 {
				output.Muted("no sources configured")
				return nil
			}
			for _, source := range items {
				meta := string(source.Kind)
				if source.Priority != 0 {
					meta += fmt.Sprintf(", priority %d", source.Priority)
				}
				if source.Personal {
					meta += ", personal"
				}
				// A source with nothing here to read is marked: listed
				// like the rest, it looked ready to mount from.
				unreadable, isUnreadable := manager.WhyUnreadable(source)
				mark := ""
				if isUnreadable {
					mark = "  " + output.SymbolErr + " " + output.Warn(unreadable.Short)
				}
				fmt.Fprintf(
					cmd.OutOrStdout(),
					"  %s %s %s %s%s\n",
					output.Accent(source.Name),
					output.Faint("("+meta+")"),
					output.Faint("→"),
					source.CheckoutPath(manager.Paths),
					mark,
				)
				if isUnreadable {
					fmt.Fprintf(cmd.OutOrStdout(), "      %s\n", output.Faint(unreadable.Fix))
				}
			}

			return nil
		},
	})

	rootCmd.AddCommand(&cobra.Command{
		Use:   "clone <name> <dir>",
		Short: "Clone a remote source to a local directory for contributing",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			name, dir := args[0], args[1]

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			source, err := manager.Get(name)
			if err != nil {
				return err
			}

			if source.Kind != sources.KindRemote {
				return fmt.Errorf("source %q is already local at %s", name, source.Path)
			}

			absDir, err := filepath.Abs(dir)
			if err != nil {
				return err
			}

			// The clone takes the place of csaw's own checkout, which is
			// removed. A commit made there and never pushed, an edit not
			// committed, or a stash would go with it, so look before
			// anything is cloned or moved.
			oldCheckout := source.CheckoutPath(manager.Paths)
			unshared, err := manager.UnsharedWork(context.Background(), source)
			if err != nil {
				return fmt.Errorf("could not tell whether csaw's checkout of %s holds work that is nowhere else, so nothing was changed (%s): %w", name, oldCheckout, err)
			}
			if unshared.Any() {
				places := make([]string, 0, len(unshared.Places))
				for _, place := range unshared.Places {
					places = append(places, shellQuote(place))
				}
				return fmt.Errorf("csaw's checkout of %s holds work that is nowhere else, and this command removes that checkout: %s, in %s. Push or drop it there first (csaw push %s sends what the checkout itself has on its branch), then run this again", name, unshared, strings.Join(places, " and "), name)
			}
			pinned := manager.PinWorktrees(source)

			if isDryRun(cmd) {
				showPlan(cmd, []planStep{
					{Action: "clone", Source: name, Detail: sources.ShareableURL(source.URL) + " into " + absDir},
					{Action: "repoint", Source: name, Detail: "the source becomes the local folder " + absDir},
					{Action: "remove", Path: oldCheckout, Detail: "csaw's own checkout, which the clone takes the place of"},
				}, map[string]any{"source": name, "path": absDir})
				return nil
			}

			// Clone to the specified directory
			if _, err := manager.Git.Run(context.Background(), ".", git.CloneArgs(source.URL, absDir)...); err != nil {
				return err
			}

			// Point the source at the clone before the old checkout goes:
			// if the configuration cannot be written, nothing is lost.
			if err := manager.Remove(name); err != nil {
				return err
			}
			localSource := sources.Source{
				Name:     name,
				Kind:     sources.KindLocal,
				Path:     absDir,
				Priority: source.Priority,
				Personal: source.Personal,
			}
			if err := manager.Add(localSource); err != nil {
				return err
			}

			output.Successf("cloned %s to %s", name, absDir)
			output.Infof("source %q now points to local clone", name)
			setResult(map[string]any{"source": name, "path": absDir})
			if _, err := os.Stat(oldCheckout); err == nil {
				if err := os.RemoveAll(oldCheckout); err != nil {
					output.Warnf("csaw's old checkout could not be removed and is still at %s: %v", oldCheckout, err)
				}
			}
			sayMountsNameTheOldCheckout(name, oldCheckout)
			if pinned > 0 {
				output.Warnf("%d %s %s %s to a branch or tag, and a pin holds only for a source csaw keeps its own checkout of: there, csaw status says so, and csaw unpin %s drops the pin", pinned, pluralize("project", pinned), pinOrPins(pinned), name, name)
			}
			return nil
		},
	})

	return rootCmd
}
