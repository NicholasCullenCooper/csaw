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

	"github.com/NicholasCullenCooper/csaw/internal/export"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
)

func newExportCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export a source or profile as a plugin for Claude Code or Codex/ChatGPT",
		Long: `Export turns a csaw source (or one of its profiles) into a plugin the
supported tools' own channels install:

  claude-code    a Claude Code plugin (.claude-plugin/plugin.json, skills/,
                 agents/, hooks/hooks.json + scripts/, .mcp.json), plus a
                 marketplace to list several
  agent-plugins  an Agent Plugins 1.0 directory (plugin.json, skills/, mcp.json)
                 for Codex and ChatGPT

Rules and AGENTS.md are not plugin components in either format; keep mounting
them with csaw. Every omission is printed.`,
	}
	cmd.AddCommand(newExportPluginCommand())
	cmd.AddCommand(newExportMarketplaceCommand())
	return cmd
}

type exportOptions struct {
	format      string
	out         string
	name        string
	version     string
	description string
	author      string
	owner       string
	force       bool
	noMCP       bool
	check       bool
}

// exportDifference is how an output folder differs from the export that
// would be written there, as --json gives it.
type exportDifference struct {
	Missing []string `json:"missing"`
	Changed []string `json:"changed"`
	Extra   []string `json:"extra"`
}

func (d *exportDifference) add(prefix string, diff export.Difference) {
	for _, path := range diff.Missing {
		d.Missing = append(d.Missing, prefix+path)
	}
	for _, path := range diff.Changed {
		d.Changed = append(d.Changed, prefix+path)
	}
	for _, path := range diff.Extra {
		d.Extra = append(d.Extra, prefix+path)
	}
}

func (d exportDifference) any() bool {
	return len(d.Missing)+len(d.Changed)+len(d.Extra) > 0
}

func (d exportDifference) steps() []planStep {
	var steps []planStep
	for _, path := range d.Missing {
		steps = append(steps, planStep{Action: "add", Path: path})
	}
	for _, path := range d.Changed {
		steps = append(steps, planStep{Action: "update", Path: path})
	}
	for _, path := range d.Extra {
		steps = append(steps, planStep{Action: "remove", Path: path, Detail: "the export does not have it"})
	}
	return steps
}

// leftoverStep is the line of a marketplace export's plan for a file the
// export would not write. One in the folder of a plugin the source no
// longer has goes with that folder when --force is given; any other is
// not csaw's to remove.
func leftoverStep(path string, stalePlugins []string, force bool) planStep {
	for _, name := range stalePlugins {
		if !strings.HasPrefix(path, "plugins/"+name+"/") {
			continue
		}
		if force {
			return planStep{Action: "remove", Path: path, Detail: "the source no longer has the plugin " + name}
		}
		return planStep{Action: "leave", Path: path, Detail: "the source no longer has the plugin " + name + "; --force removes it"}
	}
	return planStep{Action: "leave", Path: path, Detail: "this export did not write it; remove it by hand"}
}

// reportStale is the end of export --check: nothing to say when the folder
// matches, and otherwise each difference and an error a pipeline fails on.
func reportStale(cmd *cobra.Command, out string, diff exportDifference) error {
	setResult(map[string]any{"out": out, "up_to_date": !diff.any(), "missing": diff.Missing, "changed": diff.Changed, "extra": diff.Extra})
	if !diff.any() {
		output.Successf("%s is what an export would write: nothing to do", out)
		return nil
	}
	for _, path := range diff.Missing {
		output.Warnf("%s is missing", path)
	}
	for _, path := range diff.Changed {
		output.Warnf("%s is not what the source gives now", path)
	}
	for _, path := range diff.Extra {
		output.Warnf("%s is not part of the export", path)
	}
	count := len(diff.Missing) + len(diff.Changed) + len(diff.Extra)
	// The other flags (a name, a version, an owner) decide what is
	// written too, so the advice is the command as it was typed.
	return findingsError("export.stale", fmt.Errorf("%s is not what the source exports now (%d %s differ). Run the same command with --force in place of --check, and publish the result", out, count, pluralize("file", count)))
}

func newExportPluginCommand() *cobra.Command {
	var options exportOptions
	cmd := &cobra.Command{
		Use:   "plugin <source>[/<profile>]",
		Short: "Write one plugin directory from a source or profile",
		Example: `  csaw export plugin team --format claude-code --out ./dist/team-plugin
  csaw export plugin team/backend --format agent-plugins --out ./dist/team-backend`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := export.ParseFormat(options.format)
			if err != nil {
				return err
			}
			if options.out == "" {
				return usageError(fmt.Errorf("--out <dir> is required"))
			}
			ctx, err := newExportContext()
			if err != nil {
				return err
			}
			sourceName, profileName, _ := strings.Cut(args[0], "/")
			input, err := ctx.input(sourceName, profileName, options)
			if err != nil {
				return err
			}
			buildOptions := export.Options{NoMCP: options.noMCP}
			if options.check || isDryRun(cmd) {
				built, err := export.Build(format, input, buildOptions)
				if err != nil {
					return err
				}
				found, err := export.Compare(built.Files, options.out)
				if err != nil {
					return err
				}
				diff := exportDifference{Missing: []string{}, Changed: []string{}, Extra: []string{}}
				diff.add("", found)
				if options.check {
					return reportStale(cmd, options.out, diff)
				}
				if _, err := export.CheckOut(options.out, options.force); err != nil {
					return err
				}
				showPlan(cmd, diff.steps(), map[string]any{"format": string(format), "name": input.Name, "out": options.out, "files": len(built.Files), "omitted": append([]string{}, built.Omitted...)})
				return nil
			}
			result, err := export.PluginWith(format, input, options.out, options.force, buildOptions)
			if err != nil {
				return err
			}
			setResult(map[string]any{"format": string(format), "name": input.Name, "out": options.out, "written": append([]string{}, result.Written...), "omitted": append([]string{}, result.Omitted...)})
			output.Successf("wrote %s plugin %q to %s (%d files)", format, input.Name, options.out, len(result.Written))
			for _, note := range result.Omitted {
				output.Warnf("%s", note)
			}
			printExportHint(cmd, format, options.out)
			return nil
		},
	}
	cmd.Flags().StringVar(&options.format, "format", string(export.FormatClaudeCode), "claude-code or agent-plugins")
	cmd.Flags().StringVar(&options.out, "out", "", "directory to write the plugin into (required)")
	cmd.Flags().StringVar(&options.name, "name", "", "plugin name (default: <source> or <source>-<profile>)")
	cmd.Flags().StringVar(&options.version, "version", "", "plugin version (default: the source's checked-out commit)")
	cmd.Flags().StringVar(&options.description, "description", "", "plugin description (default: the profile description)")
	cmd.Flags().StringVar(&options.author, "author", "", "who publishes the plugin, recorded in a Claude Code plugin.json")
	cmd.Flags().BoolVar(&options.force, "force", false, "replace an earlier export in --out (a folder that is not one is left alone; a .git there is kept)")
	cmd.Flags().BoolVar(&options.noMCP, "no-mcp", false, "leave the source's MCP servers out of the plugin")
	cmd.Flags().BoolVar(&options.check, "check", false, "write nothing: exit 4 when --out is not what an export would write now (for a pipeline)")
	return cmd
}

func newExportMarketplaceCommand() *cobra.Command {
	var options exportOptions
	cmd := &cobra.Command{
		Use:   "marketplace <source>",
		Short: "Write a Claude Code marketplace with one plugin per profile of a source",
		Example: `  csaw export marketplace team --out ./dist/team-marketplace
  claude plugin marketplace add ./dist/team-marketplace`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if options.out == "" {
				return usageError(fmt.Errorf("--out <dir> is required"))
			}
			ctx, err := newExportContext()
			if err != nil {
				return err
			}
			sourceName := args[0]
			buildOptions := export.Options{NoMCP: options.noMCP}
			readOnly := options.check || isDryRun(cmd)
			diff := exportDifference{Missing: []string{}, Changed: []string{}, Extra: []string{}}
			plugins := []string{}
			profileNames, err := ctx.profilesOf(sourceName)
			if err != nil {
				return err
			}
			if len(profileNames) == 0 {
				return fmt.Errorf("source %q has no profiles to export", sourceName)
			}
			marketplaceName := options.name
			if marketplaceName == "" {
				marketplaceName = sourceName
			}
			var entries []export.MarketplaceEntry
			for _, profileName := range profileNames {
				// The marketplace's owner publishes each plugin in it.
				input, err := ctx.input(sourceName, profileName, exportOptions{version: options.version, author: options.owner})
				if err != nil {
					return err
				}
				plugins = append(plugins, input.Name)
				entries = append(entries, export.MarketplaceEntry{
					Name:        input.Name,
					Source:      "./plugins/" + input.Name,
					Description: input.Description,
				})
				if readOnly {
					built, err := export.Build(export.FormatClaudeCode, input, buildOptions)
					if err != nil {
						return fmt.Errorf("profile %s: %w", profileName, err)
					}
					dir := filepath.Join(options.out, "plugins", input.Name)
					found, err := export.Compare(built.Files, dir)
					if err != nil {
						return fmt.Errorf("profile %s: %w", profileName, err)
					}
					diff.add("plugins/"+input.Name+"/", found)
					if !options.check {
						if _, err := export.CheckOut(dir, options.force); err != nil {
							return fmt.Errorf("profile %s: %w", profileName, err)
						}
					}
					continue
				}
				pluginDir, err := export.PluginDir(options.out, input.Name)
				if err != nil {
					return fmt.Errorf("profile %s: %w", profileName, err)
				}
				result, err := export.PluginWith(export.FormatClaudeCode, input, pluginDir, options.force, buildOptions)
				if err != nil {
					return fmt.Errorf("profile %s: %w", profileName, err)
				}
				output.Successf("wrote plugin %q (%d files)", input.Name, len(result.Written))
				for _, note := range result.Omitted {
					output.Warnf("%s: %s", input.Name, note)
				}
			}
			if readOnly {
				content, err := export.MarketplaceDoc(marketplaceName, options.owner, options.description, entries)
				if err != nil {
					return err
				}
				have, readErr := runtime.ReadFileNoLink(filepath.Join(options.out, filepath.FromSlash(export.MarketplaceFile)))
				switch {
				case errors.Is(readErr, os.ErrNotExist):
					diff.Missing = append(diff.Missing, export.MarketplaceFile)
				case readErr != nil || string(have) != string(content):
					diff.Changed = append(diff.Changed, export.MarketplaceFile)
				}
				// The folders an export writes into hold nothing else:
				// what is left of a plugin the source no longer has is
				// as stale as a changed file.
				extras, err := export.MarketplaceExtras(options.out, plugins)
				if err != nil {
					return err
				}
				if options.check {
					diff.Extra = append(diff.Extra, extras...)
					return reportStale(cmd, options.out, diff)
				}
				steps := diff.steps()
				stale, err := export.StalePlugins(options.out, plugins)
				if err != nil {
					return err
				}
				for _, path := range extras {
					steps = append(steps, leftoverStep(path, stale, options.force))
				}
				showPlan(cmd, steps, map[string]any{"name": marketplaceName, "out": options.out, "plugins": plugins})
				return nil
			}
			removed := []string{}
			if options.force {
				// A profile the source had at the last export and no
				// longer has left a plugin behind. --force replaces
				// what is there with what the source gives now.
				gone, err := export.RemoveStalePlugins(options.out, plugins)
				if err != nil {
					return err
				}
				for _, name := range gone {
					removed = append(removed, name)
					output.Successf("removed plugin %q: the source no longer has it", name)
				}
			}
			if err := export.Marketplace(marketplaceName, options.owner, options.description, entries, options.out); err != nil {
				return err
			}
			setResult(map[string]any{"name": marketplaceName, "out": options.out, "plugins": plugins, "removed": removed})
			if left, err := export.MarketplaceExtras(options.out, plugins); err == nil && len(left) > 0 {
				output.Warnf("%d %s in %s that this export did not write: %s. csaw left %s, and csaw export marketplace --check will name %s until %s gone", len(left), pluralize("file", len(left)), options.out, summarizePaths(left), itOrThem(len(left)), itOrThem(len(left)), itOrThey(len(left)))
			}
			output.Successf("wrote marketplace %q with %d plugin(s) to %s", marketplaceName, len(entries), options.out)
			fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n", tui.HintLine("Register:", "claude plugin marketplace add "+options.out))
			fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Install:", "claude plugin install "+entries[0].Name+"@"+marketplaceName))
			return nil
		},
	}
	cmd.Flags().StringVar(&options.out, "out", "", "directory to write the marketplace into (required)")
	cmd.Flags().StringVar(&options.name, "name", "", "marketplace name (default: the source name)")
	cmd.Flags().StringVar(&options.owner, "owner", "", "who publishes the marketplace, recorded in marketplace.json and as each plugin's author (default: csaw, with no plugin author)")
	cmd.Flags().StringVar(&options.description, "description", "", "what the marketplace offers, recorded in marketplace.json")
	cmd.Flags().StringVar(&options.version, "version", "", "version for every exported plugin (default: the source's checked-out commit)")
	cmd.Flags().BoolVar(&options.force, "force", false, "replace existing plugin directories under --out")
	cmd.Flags().BoolVar(&options.noMCP, "no-mcp", false, "leave the source's MCP servers out of every plugin")
	cmd.Flags().BoolVar(&options.check, "check", false, "write nothing: exit 4 when --out is not what an export would write now (for a pipeline)")
	return cmd
}

type exportContext struct {
	manager  sources.Manager
	paths    runtime.Paths
	resolver *profiles.CatalogResolver
	roots    map[string]lock.SourceInfo
}

func newExportContext() (*exportContext, error) {
	paths, err := runtime.ResolvePaths()
	if err != nil {
		return nil, err
	}
	manager, err := newSourcesManager()
	if err != nil {
		return nil, err
	}
	resolver, err := profileResolver(manager, paths)
	if err != nil {
		return nil, err
	}
	projectRoot, _ := runtime.FindRepoRoot(".")
	roots, err := lock.SourceInfos(context.Background(), manager.Git, paths, projectRoot)
	if err != nil {
		return nil, err
	}
	return &exportContext{manager: manager, paths: paths, resolver: resolver, roots: roots}, nil
}

// profilesOf lists the profile names defined by one source, sorted.
func (c *exportContext) profilesOf(sourceName string) ([]string, error) {
	all, err := c.resolver.All()
	if err != nil {
		return nil, err
	}
	// Every profile of the source becomes a plugin; one that cannot be
	// resolved would be left out of the marketplace without a word.
	broken := c.resolver.Broken()
	var brokenHere []string
	for qualified := range broken {
		if source, _, ok := strings.Cut(qualified, "/"); ok && source == sourceName {
			brokenHere = append(brokenHere, qualified)
		}
	}
	if len(brokenHere) > 0 {
		sort.Strings(brokenHere)
		return nil, broken[brokenHere[0]]
	}
	var names []string
	for qualified := range all {
		if source, profile, ok := strings.Cut(qualified, "/"); ok && source == sourceName {
			names = append(names, profile)
		}
	}
	sort.Strings(names)
	return names, nil
}

// input gathers a source's (or profile's) entries and manifest metadata.
func (c *exportContext) input(sourceName string, profileName string, options exportOptions) (export.Input, error) {
	if _, err := findNamedSource(c.manager, sourceName); err != nil {
		return export.Input{}, err
	}
	selection := mount.Selection{IncludePatterns: []string{sourceName + "/**"}}
	description := options.description
	if profileName != "" {
		qualified := sourceName + "/" + profileName
		profile, err := c.resolver.Resolve(qualified)
		if err != nil {
			return export.Input{}, unknownBecauseUnreadable(c.manager, qualified, err)
		}
		selection = mount.Selection{Profile: qualified}
		if description == "" {
			description = profile.Description
		}
	}
	entries, err := collectMountEntries(c.manager, c.paths, selection)
	if err != nil {
		return export.Input{}, err
	}
	var own []mount.SourceEntry
	for _, entry := range entries {
		if entry.SourceName == sourceName {
			own = append(own, entry)
		}
	}
	if len(own) == 0 {
		return export.Input{}, fmt.Errorf("nothing to export from %s", sourceName)
	}

	name := options.name
	if name == "" {
		name = sourceName
		if profileName != "" {
			name += "-" + profileName
		}
		name = strings.NewReplacer(" ", "-", "@", "-", ":", "-", "/", "-").Replace(name)
	}
	version := options.version
	if version == "" {
		if info, ok := c.roots[sourceName]; ok && len(info.RefResolved) >= 12 {
			version = "0.0.0+" + info.RefResolved[:12]
		}
	}
	return export.Input{Name: name, Version: version, Description: description, Author: options.author, Entries: own}, nil
}

func printExportHint(cmd *cobra.Command, format export.Format, out string) {
	fmt.Fprintln(cmd.OutOrStdout())
	switch format {
	case export.FormatClaudeCode:
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Validate:", "claude plugin validate "+out))
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Try it:", "claude --plugin-dir "+out))
	case export.FormatAgentPlugins:
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", tui.HintLine("Next:", "list "+out+" in a Codex marketplace (.agents/plugins/marketplace.json) or share the directory"))
	}
}
