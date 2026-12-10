package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/fork"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newForkCommand() *cobra.Command {
	var into string

	cmd := &cobra.Command{
		Use:   "fork <source/path | mounted file>",
		Short: "Copy a file from one source into another for personal editing",
		Long: `Copy a file from one source into another, to make a variant of your own.

Name the file as <source>/<path> (csaw fork team/rules/go.md --into personal)
to take the source's version. Name a file mounted in this project
(csaw fork .claude/rules/go.md --into personal) to take the mounted copy,
with the edits you made to it here.

A file the target source already has is never written over.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			if into == "" {
				cfg, err := manager.Load()
				if err != nil {
					return err
				}
				into = cfg.DefaultForkTarget
			}
			if into == "" {
				return usageError(fmt.Errorf("specify target with --into or set default_fork_target in config.yml"))
			}

			catalog, err := manager.ExistingCatalog()
			if err != nil {
				return err
			}

			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}
			resolver, err := profiles.NewCatalogResolver(paths, catalog)
			if err != nil {
				return err
			}

			var result fork.Result
			what := ""
			dry := isDryRun(cmd)
			if entry, full, ok := mountedFileNamed(args[0]); ok {
				result, what, err = forkMounted(entry, full, into, catalog, resolver.ProtectedPaths(), dry)
			} else if dry {
				result, err = fork.Check(args[0], into, catalog, resolver.ProtectedPaths())
			} else {
				result, err = fork.Fork(args[0], into, catalog, resolver.ProtectedPaths())
			}
			if err != nil {
				return err
			}
			described := map[string]any{"from": result.FromSource, "into": result.IntoSource, "path": result.RelativePath, "written": !result.Unchanged && !dry, "file": result.IntoPath}
			if dry {
				var steps []planStep
				if !result.Unchanged {
					steps = append(steps, planStep{Action: "copy", Path: result.RelativePath, Source: result.FromSource, Detail: "into " + result.IntoSource + what + ", at " + result.IntoPath})
				}
				showPlan(cmd, steps, described)
				return nil
			}
			setResult(described)

			if result.Unchanged {
				output.Infof("%s already has %s, and it is the same file; nothing to do", result.IntoSource, result.RelativePath)
				return nil
			}
			output.Successf("forked %s/%s into %s%s", result.FromSource, result.RelativePath, result.IntoSource, what)
			return nil
		},
	}

	cmd.Flags().StringVar(&into, "into", "", "target source to fork into")
	return cmd
}

// mountedFileNamed finds the file csaw mounted at a path the user typed,
// in the project the current directory is in. It returns the record and
// the file's full path.
func mountedFileNamed(arg string) (workspace.MountedStateEntry, string, bool) {
	projectRoot, err := runtime.FindRepoRoot(".")
	if err != nil {
		return workspace.MountedStateEntry{}, "", false
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return workspace.MountedStateEntry{}, "", false
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return workspace.MountedStateEntry{}, "", false
	}
	for _, entry := range state.Entries {
		full, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			continue
		}
		if runtime.PathsEqual(full, abs) {
			return entry, full, true
		}
	}
	return workspace.MountedStateEntry{}, "", false
}

// forkMounted forks the file mounted at a project path. A copy is taken
// as it stands in the project, edits included; a link shows the source's
// file, which is forked as csaw fork <source>/<path> would. what says
// which, for the line the command prints.
func forkMounted(entry workspace.MountedStateEntry, full string, into string, catalog []sources.CatalogSource, protected map[string]bool, checkOnly bool) (fork.Result, string, error) {
	if entry.Generated || entry.IsMerge() || entry.SourceName == "" || entry.SourceRel == "" {
		return fork.Result{}, "", fmt.Errorf("%s is not a copy of a source file (csaw writes it itself, from other files), so there is no file to fork. Fork the file it is made from: csaw fork <source>/<path>", entry.RelativePath)
	}
	qualified := entry.SourceName + "/" + entry.SourceRel
	// The record is a file in the project, and what it says a mounted
	// file came from decides where in a source of the reader's own the
	// fork lands. It is taken only when it is where this csaw places
	// that source file, which is worked out from the path alone.
	if mount.RegistryPathFor(entry.RelativePath) != entry.SourceRel {
		return fork.Result{}, "", fmt.Errorf("%s is on record as %s, which this csaw does not place there (a mount from an earlier version, or an experimental skill). Fork the source's file instead, csaw fork %s --into %s, and copy your edit over it", entry.RelativePath, qualified, qualified, into)
	}
	if entry.Protected {
		return fork.Result{}, "", fmt.Errorf("cannot fork %q: source %q marks this file as protected", qualified, entry.SourceName)
	}
	if entry.Mode != "copy" {
		if checkOnly {
			result, err := fork.Check(qualified, into, catalog, protected)
			return result, "", err
		}
		result, err := fork.Fork(qualified, into, catalog, protected)
		return result, "", err
	}
	content, err := runtime.ReadFileNoLink(full)
	if err != nil {
		return fork.Result{}, "", fmt.Errorf("cannot read the mounted copy to fork it: %w", err)
	}
	if checkOnly {
		result, err := fork.CheckContent(qualified, into, catalog, protected, content)
		return result, ", as it stands in " + entry.RelativePath, err
	}
	result, err := fork.ForkContent(qualified, into, catalog, protected, content)
	return result, ", as it stands in " + entry.RelativePath, err
}

func newPromoteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "promote <source/skills/experimental/name>",
		Short: "Promote an experimental skill to stable",
		Long: `Move a skill from skills/experimental/ to skills/ in a source.

Example:
  csaw promote personal/skills/experimental/debug-strategy

This moves skills/experimental/debug-strategy/ to skills/debug-strategy/
in the personal source.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			parts := strings.SplitN(args[0], "/", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return usageError(fmt.Errorf("usage: csaw promote <source/skills/experimental/name>"))
			}
			sourceName, relPath := parts[0], parts[1]

			// The source is looked up first: with it left off, the first
			// folder of the path was taken for it, and the complaint was
			// about a path the person had not typed.
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			source, err := manager.Get(sourceName)
			if err != nil {
				return fmt.Errorf("%w. csaw promote takes the source first: csaw promote <source>/skills/experimental/<name>", err)
			}

			// Validate it's an experimental skill path
			if !strings.HasPrefix(relPath, "skills/experimental/") {
				return fmt.Errorf("can only promote from skills/experimental/; got %q", relPath)
			}

			skillName := strings.TrimPrefix(relPath, "skills/experimental/")
			skillName = strings.TrimSuffix(skillName, "/")
			if skillName == "" {
				return fmt.Errorf("missing skill name")
			}

			root := source.CheckoutPath(manager.Paths)
			// The name is one folder under skills/, and the move must
			// stay inside the source whatever links it holds.
			if strings.ContainsAny(skillName, `/\`) || skillName == "." || skillName == ".." {
				return fmt.Errorf("invalid skill name %q", skillName)
			}
			srcDir, err := workspace.SourcePath(root, "skills/experimental/"+skillName)
			if err != nil {
				return err
			}
			dstDir, err := workspace.SourcePath(root, "skills/"+skillName)
			if err != nil {
				return err
			}

			if _, err := os.Stat(srcDir); os.IsNotExist(err) {
				var have []string
				if entries, err := os.ReadDir(filepath.Dir(srcDir)); err == nil {
					for _, entry := range entries {
						if entry.IsDir() {
							have = append(have, entry.Name())
						}
					}
				}
				if len(have) == 0 {
					return fmt.Errorf("source %s has no skills/experimental/%s, and no experimental skills at all", sourceName, skillName)
				}
				return fmt.Errorf("source %s has no skills/experimental/%s. Its experimental skills: %s", sourceName, skillName, summarizePaths(have))
			}
			if _, err := os.Stat(dstDir); err == nil {
				return fmt.Errorf("source %s already has skills/%s, so skills/experimental/%s cannot be moved there. Give the experimental one another name, or replace the stable one yourself in %s", sourceName, skillName, skillName, root)
			}

			described := map[string]any{"source": sourceName, "skill": skillName, "from": "skills/experimental/" + skillName, "to": "skills/" + skillName}
			if isDryRun(cmd) {
				showPlan(cmd, []planStep{{Action: "move", Path: "skills/experimental/" + skillName, Source: sourceName, Detail: "to skills/" + skillName + ", in " + root}}, described)
				return nil
			}
			if err := os.Rename(srcDir, dstDir); err != nil {
				return err
			}
			setResult(described)

			output.Successf("promoted %s from experimental to stable", skillName)
			fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Push:", "csaw push "+sourceName+" -m \"promote "+skillName+"\""))
			return nil
		},
	}
}
