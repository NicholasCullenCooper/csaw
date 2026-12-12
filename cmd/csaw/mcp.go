package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/mcpmerge"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// newMCPCommand wires up `csaw mcp ...` subcommands.
//
// MCP support in csaw splits across two pipelines:
//   - Symlink projection (existing) for tools with a dedicated MCP file
//     (.mcp.json, .cursor/mcp.json, .vscode/mcp.json). Handled by csaw use/mount.
//   - Merged-config projection (this command, since v0.9.0) for tools whose
//     MCP config lives inside a shared file alongside user-owned settings
//     (Codex's config.toml today; OpenCode/Copilot/VS Code-settings on demand).
//     See docs/planning/mcp-merge-design.md for the architecture.
func newMCPCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "mcp",
		Short: "Merge MCP servers into Codex's config file",
		Long: `Codex keeps MCP servers in .codex/config.toml, next to your own settings,
so csaw can't place that file the way it places Claude Code's .mcp.json.
Instead, csaw mcp sync writes a clearly marked section at the end of the file
and leaves everything else byte-for-byte intact; --remove deletes only that
section. This runs separately from csaw use and csaw unmount.`,
	}
	root.AddCommand(newMCPSyncCommand())
	return root
}

func newMCPSyncCommand() *cobra.Command {
	var (
		fromSource string
		apply      bool
		remove     bool
		force      bool
	)

	cmd := &cobra.Command{
		Use:   "sync <target>",
		Short: "Merge MCP entries from a source into a target tool's config file",
		Long: `Merge MCP server entries from a csaw source into a target tool's
shared config file. Bounded section approach: csaw's entries live in a clearly
marked block; user content elsewhere in the file is untouched.

Supported targets:
  codex  - Codex (.codex/config.toml, TOML format)

Examples:
  csaw mcp sync codex --from team                     # dry-run: show what would change
  csaw mcp sync codex --from team --apply             # write the merge
  csaw mcp sync codex --remove                        # take the section out again
  csaw mcp sync codex --remove --force                # take it out even though it was edited by hand

The section carries a checksum of what csaw wrote. When someone has edited
inside it, --apply and --remove leave the file as it is and say so, since
either would lose the edit; --force goes ahead. Servers of your own belong
outside the section, where csaw never writes.

Source fragments live at <source>/mcp/<fragment-name>. For codex, the
fragment is mcp/codex.toml — a TOML file containing one or more
[mcp_servers.<name>] tables. Literal secrets in sensitive-named fields
(token, password, api_key, etc.) are refused at parse time. Codex passes
a value in env as it is written and reads no variable named in it, so a
secret goes in by name: env_vars = ["VAR_NAME"] for a server Codex starts,
bearer_token_env_var = "VAR_NAME" for one reached over HTTP.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			targetName := args[0]
			target, ok := mcpmerge.GetTarget(targetName)
			if !ok {
				return usageError(fmt.Errorf("unknown target %q (supported: %s)",
					targetName, strings.Join(mcpmerge.ListTargetNames(), ", ")))
			}
			// Without --apply this command has always only shown what it
			// would do. --dry-run says the same in the words every other
			// command uses, and holds for --remove too.
			dry := isDryRun(cmd)

			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}
			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}
			// A mount merges into the same file, so a run that writes
			// takes its turn with the commands that change mounts. A dry
			// run only reads.
			if (apply || remove) && !dry {
				release, err := holdMounts(cmd, projectRoot)
				if err != nil {
					return err
				}
				defer release()
			}
			stateDir := filepath.Join(paths.State, "mcpmerge")

			// --remove path: no source required, no fragment read.
			if remove {
				if apply || fromSource != "" {
					return usageError(fmt.Errorf("--remove is exclusive with --apply / --from"))
				}
				if dry {
					var steps []planStep
					for _, merged := range mcpmerge.FindMerged(projectRoot) {
						if merged.Target.Name != target.Name {
							continue
						}
						step := planStep{Action: "remove", Path: filepath.ToSlash(target.ProjectPath), Detail: "the section csaw merged in: " + merged.Summary()}
						if mcpmerge.HoldsOnlySection(target, projectRoot) {
							step.Detail += "; nothing else is in the file, so the file goes too"
						}
						if merged.Section.Edited && !force {
							step = planStep{Action: "leave", Path: filepath.ToSlash(target.ProjectPath), Detail: "the section was edited by hand; --force removes it as it is"}
						}
						steps = append(steps, step)
					}
					showPlan(cmd, steps, map[string]any{"target": target.Name})
					return nil
				}
				return runRemove(cmd, target, projectRoot, stateDir, force)
			}
			if force && !apply {
				return usageError(fmt.Errorf("--force goes with --apply or --remove: it replaces or removes a section that was edited by hand"))
			}

			// --apply or dry-run path: needs source.
			if fromSource == "" {
				return usageError(fmt.Errorf("--from <source> is required (specify which csaw source to read mcp/%s from)", target.FragmentName))
			}

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			source, err := manager.Get(fromSource)
			if err != nil {
				return err
			}
			// The servers are read from csaw's checkout of the source. One
			// that is a clone of another repository is not that source.
			if err := refuseForeignCheckouts(manager, []string{fromSource}); err != nil {
				return err
			}
			fragPath := filepath.Join(source.CheckoutPath(paths), "mcp", target.FragmentName)
			// What the fragment says is merged into the project, so it
			// must be the source's own file, not a link to another.
			if _, statErr := os.Lstat(fragPath); statErr == nil {
				if err := mount.CheckSourceFile(fromSource+"/mcp/"+target.FragmentName, fragPath, "mcp/"+target.FragmentName); err != nil {
					return err
				}
			}

			frag, err := mcpmerge.ReadFragment(target, fragPath, fromSource)
			if err != nil {
				return err
			}
			for _, note := range frag.Notes {
				output.Warnf("%s", note)
			}

			plan, err := mcpmerge.PlanMerge(target, projectRoot, frag)
			if err != nil {
				return err
			}

			if dry {
				// The same plan, in the words and the shape every other
				// dry run uses.
				path := filepath.ToSlash(target.ProjectPath)
				var steps []planStep
				switch {
				case plan.SectionEdited && !force:
					steps = append(steps, planStep{Action: "leave", Path: path, Detail: "the section csaw merged in was edited by hand; --force replaces it"})
				default:
					for _, server := range plan.WillApply {
						steps = append(steps, planStep{Action: "merge", Path: path, Source: fromSource, Detail: "MCP server " + server.Name})
					}
				}
				for _, conflict := range plan.Conflicts {
					steps = append(steps, planStep{Action: "leave", Path: path, Detail: "MCP server " + conflict.ServerName + ": " + conflict.Reason})
				}
				showPlan(cmd, steps, map[string]any{"target": target.Name, "from": fromSource, "path": path, "applied": false})
				return nil
			}
			renderPlan(cmd, plan, apply)
			setResult(map[string]any{"target": target.Name, "from": fromSource, "path": filepath.ToSlash(target.ProjectPath), "applied": apply})

			if !apply {
				return nil
			}

			plan.Force = force
			res, err := mcpmerge.Apply(plan, stateDir)
			if err != nil {
				return err
			}
			output.Successf("wrote %s (%d → %d bytes)", trimProjectPath(res.TargetPath, projectRoot), res.BytesBefore, res.BytesAfter)
			// A mounted file is hidden from git. This one is the tool's
			// own settings file, which a project may well commit, so csaw
			// does not hide it; say so where it has just appeared.
			path := filepath.ToSlash(target.ProjectPath)
			if res.Created && !workspace.IsGitIgnored(projectRoot, path) {
				output.Infof("%s is new, and git shows it: csaw does not hide a tool's own settings file as it hides mounted files. Commit it to share these servers, or keep it out of your commits; csaw mcp sync %s --remove takes it away again", path, target.Name)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&fromSource, "from", "", "csaw source to read the MCP fragment from")
	cmd.Flags().BoolVar(&apply, "apply", false, "actually write the merge (default is dry-run)")
	cmd.Flags().BoolVar(&remove, "remove", false, "remove csaw-managed section from target file")
	cmd.Flags().BoolVar(&force, "force", false, "with --apply or --remove: replace or remove csaw's section even though it was edited by hand")
	return cmd
}

func runRemove(cmd *cobra.Command, target mcpmerge.MergeTarget, projectRoot, stateDir string, force bool) error {
	res, err := mcpmerge.RemoveWithOptions(target, projectRoot, stateDir, mcpmerge.RemoveOptions{Force: force})
	if err != nil {
		return err
	}
	if res.Edited {
		output.Warnf("the section had been edited by hand; --force removed it as it was")
	}
	setResult(map[string]any{"target": target.Name, "removed": true, "file_removed": res.FileRemoved})
	output.Successf("removed csaw-managed section from %s (%d → %d bytes)", trimProjectPath(res.TargetPath, projectRoot), res.BytesBefore, res.BytesAfter)
	for _, name := range res.Removed {
		fmt.Fprintf(cmd.OutOrStdout(), "  %s %s\n", output.Faint("-"), name)
	}
	if res.FileRemoved {
		output.Infof("nothing else was in %s, so the file was removed", filepath.ToSlash(target.ProjectPath))
	}
	return nil
}

func renderPlan(cmd *cobra.Command, plan mcpmerge.Plan, willApply bool) {
	header := fmt.Sprintf("Plan: merge from %s into %s (%s)", plan.Fragment.SourceName, plan.Target.ProjectPath, plan.Target.Format)
	output.Header(header)
	fmt.Fprintln(cmd.OutOrStdout())

	if !plan.TargetExists {
		fmt.Fprintf(cmd.OutOrStdout(), "  target file does not exist yet — will be created\n")
	} else {
		extra := ""
		if plan.HasManagedSection {
			extra = " (has existing csaw-managed section — will replace)"
		}
		if plan.SectionEdited {
			extra = " (has a csaw-managed section that was edited by hand since csaw wrote it — --apply replaces it only with --force)"
		}
		fmt.Fprintf(cmd.OutOrStdout(), "  target exists%s\n", extra)
	}
	if len(plan.UserOwnedServers) > 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "  user-owned mcp_servers: %d (%s)\n", len(plan.UserOwnedServers), strings.Join(plan.UserOwnedServers, ", "))
	}
	fmt.Fprintln(cmd.OutOrStdout())

	if len(plan.WillApply) > 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "  Will add:")
		for _, s := range plan.WillApply {
			fmt.Fprintf(cmd.OutOrStdout(), "    %s %s\n", output.Faint("+"), s.Name)
		}
		fmt.Fprintln(cmd.OutOrStdout())
	}

	if len(plan.Conflicts) > 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "  Skipped (conflict with user-defined entry):")
		for _, c := range plan.Conflicts {
			fmt.Fprintf(cmd.OutOrStdout(), "    %s %s — %s\n", output.Faint("⚠"), c.ServerName, c.Reason)
		}
		fmt.Fprintln(cmd.OutOrStdout())
	}

	if !willApply {
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", output.Faint("Dry run only. Re-run with --apply to write."))
	}
}

func trimProjectPath(abs, projectRoot string) string {
	if rel, err := filepath.Rel(projectRoot, abs); err == nil {
		return rel
	}
	return abs
}
