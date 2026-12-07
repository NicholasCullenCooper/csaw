package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/registry"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newInitCommand() *cobra.Command {
	var name string
	var adopt bool
	var preset string
	var listPresets bool

	cmd := &cobra.Command{
		Use:   "init [dir]",
		Short: "Create a source: a git repository that holds your AI context",
		Long: `Create a source: a git repository that holds the instructions, rules, skills,
agents, hooks, and MCP config you want your AI coding tools to read.

csaw init makes the directory, writes a csaw.yml with a default profile, a
.csawignore, a starter AGENTS.md and two starter skills, runs git init, and
commits. It never overwrites a file that is already there, and in a directory
that is already a git repository it leaves committing to you.

Examples:
  csaw init ~/ai-config                      # a new source with starter files
  csaw init ~/team-config --preset team-go   # a curated starter (--list-presets shows them)
  cd ~/code/my-app && csaw init ~/ai-config --adopt
                                             # start the source from the AI files
                                             # this project already has

Then register it and mount it in a project:
  csaw source add ai-config ~/ai-config
  cd ~/code/my-app && csaw use ai-config/default`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if listPresets {
				fmt.Fprintln(cmd.OutOrStdout(), "Available presets:")
				fmt.Fprintln(cmd.OutOrStdout())
				for _, p := range registry.ListPresets() {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s\n      %s\n\n", p.Name, p.Description)
				}
				fmt.Fprintf(cmd.OutOrStdout(), "Use: csaw init --preset <name>\n")
				return nil
			}

			if adopt && preset != "" {
				return fmt.Errorf("--adopt and --preset are mutually exclusive (adopt copies existing project files; preset writes curated starters)")
			}

			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}

			var initResult registry.InitResult
			var adoptedFiles []string
			var alreadyThere []string
			profileKept := false

			if adopt {
				projectRoot, err := runtime.FindRepoRoot(".")
				if err != nil {
					return fmt.Errorf("--adopt requires being inside a git repository")
				}
				adoptResult, err := registry.InitWithAdopt(context.Background(), git.ExecGit{}, dir, name, projectRoot)
				if err != nil {
					return err
				}
				initResult = adoptResult.InitResult
				adoptedFiles = adoptResult.AdoptedFiles
				profileKept = adoptResult.ProfileKept
				alreadyThere = adoptResult.AlreadyThere
				if len(alreadyThere) > 0 {
					were := "files were"
					if len(alreadyThere) == 1 {
						were = "file was"
					}
					output.Warnf("%d %s not adopted because %s already has a file in that place: %s. csaw init never overwrites a file", len(alreadyThere), were, dir, summarizePaths(alreadyThere))
				}
				if warning := passedOverWarning(adoptResult.PassedOver); warning != "" {
					output.Warnf("%s", warning)
				}
				if len(adoptResult.SkippedLinks) > 0 {
					output.Warnf("%d file(s) were not adopted because they are links to something outside this project: %s. Copy them into the new source yourself if they belong there", len(adoptResult.SkippedLinks), summarizePaths(adoptResult.SkippedLinks))
				}
			} else {
				var err error
				initResult, err = registry.Init(context.Background(), git.ExecGit{}, dir, name, preset)
				if err != nil {
					return err
				}
			}

			output.Successf("created source %q at %s", initResult.Name, initResult.Path)
			if initResult.Committed {
				output.Successf("committed the scaffold")
			} else if initResult.CommitErr != nil {
				output.Warnf("could not commit the scaffold: %v", initResult.CommitErr)
				fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Commit it yourself:", "git -C "+initResult.Path+" add -A && git -C "+initResult.Path+" commit -m \"Initialize csaw source\""))
			}

			if len(adoptedFiles) > 0 {
				var lines []string
				for _, f := range adoptedFiles {
					lines = append(lines, fmt.Sprintf(" %s %s", output.SymbolOK, f))
				}
				fmt.Println(tui.ResultPanel(
					fmt.Sprintf("adopted %d %s", len(adoptedFiles), pluralize("file", len(adoptedFiles))),
					lines,
					nil,
				))
				if profileKept {
					output.Warnf("csaw.yml was already there and was left as it is. Add the adopted paths to a profile in it, or they will not be mounted")
				}
				// The copies are in the source now; the originals are still
				// in the project, and the user should hear what happens to
				// them before the first mount runs into them.
				fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", output.Faint("These files are still in this project. csaw use mounts the source's copies over them and csaw unmount puts yours back. To hand them over for good, git rm them before you mount."))
			} else if adopt && len(alreadyThere) > 0 {
				output.Infof("nothing was adopted: %s already holds every AI file this project has", dir)
			} else if adopt {
				output.Infof("this project has no AI files to adopt, so the source got the starter files instead")
			}

			if !isInteractive() {
				fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Next:", "csaw source add "+initResult.Name+" "+initResult.Path))
				fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Then:", useHintFor(initResult)))
				return nil
			}

			// Offer to register as a source
			wizResult, err := tui.RunWizard([]tui.Step{
				{
					Kind:    tui.StepConfirm,
					Key:     "register",
					Title:   "Register as a source?",
					Default: "y",
				},
			})
			if err != nil || wizResult.Aborted || wizResult.Values["register"] != "y" {
				fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Later:", "csaw source add "+initResult.Name+" "+initResult.Path))
				return nil
			}

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			source := sources.Source{
				Name:     initResult.Name,
				Kind:     sources.KindLocal,
				Path:     initResult.Path,
				Priority: 10,
			}
			if err := manager.Add(source); err != nil {
				return err
			}

			output.Successf("registered source %q with priority 10", initResult.Name)
			fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Next:", useHintFor(initResult)))
			return nil
		},
	}

	cmd.Flags().StringVar(&name, "name", "", "source name (defaults to the directory name)")
	cmd.Flags().BoolVar(&adopt, "adopt", false, "adopt existing AI config files from the current project")
	cmd.Flags().StringVar(&preset, "preset", "", "scaffold from a curated preset (run --list-presets to see options)")
	cmd.Flags().BoolVar(&listPresets, "list-presets", false, "list available presets and exit")
	return cmd
}

// useHintFor names the command that mounts a source init just set up. The
// starter and every preset define a profile called default; a csaw.yml that
// was already in the directory may not, and then the list is the answer.
func useHintFor(result registry.InitResult) string {
	content, err := workspace.ReadFileInside(result.Path, filepath.Join(result.Path, "csaw.yml"))
	if err == nil {
		for _, line := range strings.Split(string(content), "\n") {
			if strings.HasPrefix(line, "default:") {
				return "csaw use " + result.Name + "/default  in a project"
			}
		}
	}
	return "csaw profile list  shows what this source offers;  csaw use " + result.Name + "/<profile>  mounts it"
}

// passedOverWarning says so when a project keeps the same file under two
// tools' folders with different content. A source has one place for it, so
// only one was adopted, and nothing else would tell the user which.
func passedOverWarning(passedOver []string) string {
	if len(passedOver) == 0 {
		return ""
	}
	subject, each := "files are", "one copy of each"
	if len(passedOver) == 1 {
		subject, each = "file is", "one copy"
	}
	return fmt.Sprintf("%d %s in this project twice, under two tools' folders, with different content. csaw adopted %s and left out the other: %s. Compare them and put what you want to keep into the source",
		len(passedOver), subject, each, summarizePaths(passedOver))
}
