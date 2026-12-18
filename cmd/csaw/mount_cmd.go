package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type mountRunOptions struct {
	excludes            []string
	profile             string
	includeIgnored      bool
	includeExperimental bool
	forceAll            bool
	skipConflicts       bool
	restore             bool
	keep                bool
	toolsFlag           []string
	modeFlag            string
	frozen              bool
	kindsFlag           []string
	allowPicker         bool
}

func newUseCommand() *cobra.Command {
	options := mountRunOptions{}

	cmd := &cobra.Command{
		Use:   "use <profile>",
		Short: "Mount a profile, replacing what is mounted",
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errors.New("csaw use takes the profile to mount: csaw use <source>/<profile>. csaw profile list shows the ones you can mount here")
			}
			return cobra.ExactArgs(1)(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			options.profile = args[0]
			return runMountCommand(cmd, nil, options)
		},
	}

	addMountFlags(cmd, &options, false, false)
	return cmd
}

func newMountCommand() *cobra.Command {
	options := mountRunOptions{allowPicker: true}

	cmd := &cobra.Command{
		Use:   "mount [--profile name | patterns...]",
		Short: "Mount a profile or paths from your sources (interactive without arguments)",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMountCommand(cmd, args, options)
		},
	}

	addMountFlags(cmd, &options, true, true)
	cmd.AddCommand(newMountProfileCommand())
	cmd.AddCommand(newMountPathsCommand())

	return cmd
}

func newMountProfileCommand() *cobra.Command {
	options := mountRunOptions{}

	cmd := &cobra.Command{
		Use:   "profile <name>",
		Short: "Mount a named profile",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			options.profile = args[0]
			return runMountCommand(cmd, nil, options)
		},
	}

	addMountFlags(cmd, &options, false, false)
	return cmd
}

func newMountPathsCommand() *cobra.Command {
	options := mountRunOptions{}

	cmd := &cobra.Command{
		Use:     "paths <pattern...>",
		Aliases: []string{"path"},
		Short:   "Mount source paths or glob patterns",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMountCommand(cmd, args, options)
		},
	}

	addMountFlags(cmd, &options, false, false)
	return cmd
}

func addMountFlags(cmd *cobra.Command, options *mountRunOptions, includeProfile bool, includeRestore bool) {
	if includeProfile {
		cmd.Flags().StringVar(&options.profile, "profile", "", "named profile to use for mount selection")
	}
	cmd.Flags().StringArrayVar(&options.excludes, "exclude", nil, "exclude matching file or glob")
	cmd.Flags().BoolVar(&options.includeIgnored, "include-ignored", false, "include files matched by .csawignore patterns")
	cmd.Flags().BoolVar(&options.includeExperimental, "include-experimental", false, "include files under any 'experimental/' path segment (built-in convention)")
	cmd.Flags().BoolVar(&options.forceAll, "force", false, "mount over files that are in the way; the originals are kept and come back on unmount")
	cmd.Flags().BoolVar(&options.skipConflicts, "skip-conflicts", false, "leave files that are in the way as they are and mount the rest")
	if includeRestore {
		cmd.Flags().BoolVar(&options.restore, "restore", false, "restore the previous mount selection")
	}
	cmd.Flags().BoolVar(&options.keep, "keep", false, "keep existing mounts instead of replacing them")
	cmd.Flags().StringSliceVar(&options.toolsFlag, "tools", nil, "target tools (claude, codex)")
	cmd.Flags().StringVar(&options.modeFlag, "mode", "", "mount mode: copy (default) or symlink; overrides config mount_mode")
	cmd.Flags().BoolVar(&options.frozen, "frozen", false, "refuse to mount anything that differs from .csaw/lock.yml")
	cmd.Flags().StringSliceVar(&options.kindsFlag, "kind", nil, "filter by kind: instructions, rules, agents, skills, hooks, mcp, ignore (repeatable)")
	addDryRunFlag(cmd)
}

// configToolsNote says which names in config.yml's tools setting csaw
// leaves out, why, and the command that takes them out of the setting.
func configToolsNote(kept []string, left []string) string {
	set := kept
	if len(set) == 0 {
		set = mount.AllToolNames()
	}
	note := fmt.Sprintf("the tools setting in config.yml names %s: %s. Nothing is mounted for %s",
		strings.Join(left, ", "), mount.DescribeUnknownTools(left), pronounFor(left))
	if len(kept) == 0 {
		note += ", which leaves no tool configured"
	}
	return note + fmt.Sprintf(". To set the tools csaw mounts for: csaw config set tools %s", strings.Join(set, ","))
}

func pronounFor(names []string) string {
	if len(names) == 1 {
		return "it"
	}
	return "them"
}

func runMountCommand(cmd *cobra.Command, args []string, options mountRunOptions) error {
	projectRoot, err := runtime.FindRepoRoot(".")
	if err != nil {
		return err
	}

	// A name given by hand that csaw does not mount for is a mistake to
	// say, before anything is changed, not one to pass by: passed by, the
	// mount would be made for some other set of tools.
	flagTools, unknownTools := mount.SplitToolNames(options.toolsFlag)
	if len(unknownTools) > 0 {
		return usageError(fmt.Errorf("--tools: %s; the tools are %s", mount.DescribeUnknownTools(unknownTools), strings.Join(mount.AllToolNames(), ", ")))
	}
	// The flag given and naming no tool, as a script with an empty
	// variable gives it, is not a request for the configured tools.
	if flag := cmd.Flags().Lookup("tools"); flag != nil && flag.Changed && len(flagTools) == 0 {
		return usageError(fmt.Errorf("--tools names no tool; the tools are %s. Leave the flag out to mount for the configured ones", strings.Join(mount.AllToolNames(), ", ")))
	}
	options.toolsFlag = flagTools

	// A dry run changes nothing, git's exclude file included, so it does
	// not take the hold that tidies that file.
	dry := isDryRun(cmd)
	if !dry {
		release, err := holdMounts(cmd, projectRoot)
		if err != nil {
			return err
		}
		defer release()
	}
	if err := refuseLockToLeaveAlone(projectRoot); err != nil {
		return err
	}
	if err := requirePins(projectRoot); err != nil {
		return err
	}

	paths, err := runtime.ResolvePaths()
	if err != nil {
		return err
	}

	manager, err := newSourcesManager()
	if err != nil {
		return err
	}

	profile := options.profile
	if options.allowPicker && profile == "" && len(args) == 0 && !options.restore {
		cfg, err := manager.Load()
		if err != nil {
			return err
		}
		if len(cfg.Sources) == 0 {
			if !isInteractive() {
				return coded("source.none", errors.New("no sources configured; run: csaw source add <name> <url>"))
			}
			fmt.Fprintln(cmd.OutOrStdout(), tui.ResultPanel("welcome to csaw", []string{
				output.Faint("No sources configured yet. Get started:"),
			}, []string{
				tui.HintLine("Create a source:", "csaw init ~/my-ai-config"),
				tui.HintLine("Add a team source:", "csaw source add team <git-url>"),
			}))
			return nil
		}

		picked, err := pickProfile(manager, paths)
		if err != nil {
			return err
		}
		if picked == "" {
			return nil
		}
		profile = picked
	}

	var kinds []mount.Kind
	for _, raw := range options.kindsFlag {
		kind, err := mount.ParseKind(raw)
		if err != nil {
			return err
		}
		kinds = append(kinds, kind)
	}

	selection := mount.Selection{
		IncludePatterns:     append([]string(nil), args...),
		ExcludePatterns:     append([]string(nil), options.excludes...),
		Profile:             profile,
		IncludeIgnored:      options.includeIgnored,
		IncludeExperimental: options.includeExperimental,
		Kinds:               kinds,
	}

	var entries []mount.SourceEntry
	var restored workspace.MountState
	if options.restore {
		restored, err = workspace.ReadRestoreState(paths, projectRoot)
		if err != nil {
			return err
		}
		entries = mount.EntriesFromMountedState(restored)
		if len(entries) == 0 {
			return errors.New("no previous mount state found to restore")
		}
		// The snapshot is kept under csaw's home, but it is a copy of
		// the project's record, entries kept from an earlier mount
		// included, and that record is a file in the project folder.
		// What it names is read only where a record may point.
		roots, err := recordedSourceRoots(manager)
		if err != nil {
			return err
		}
		for _, entry := range restored.Entries {
			if entry.Generated || entry.SourcePath == "" {
				continue
			}
			if _, err := os.Lstat(entry.SourcePath); err != nil {
				continue // a file that is gone is reported by the mount itself
			}
			if err := mount.CheckRecordedSource(roots, entry.RelativePath, entry.SourcePath); err != nil {
				return fmt.Errorf("cannot restore the last mount: %w", err)
			}
		}
	} else {
		// A dry run reads the sources as they stand: a mount would first
		// fetch a pinned source's ref, and that is a change.
		entries, err = collectEntries(manager, paths, selection, dry)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			if name := profileGivenAsPath(manager, paths, selection); name != "" {
				return coded("mount.nothing_matched", fmt.Errorf("no source files matched %s: csaw mount reads an argument as a path or pattern in a source, and %s is the name of a profile. csaw use %s mounts it in place of what is mounted; csaw mount --profile %s --keep adds it", name, name, name, name))
			}
			return coded("mount.nothing_matched", errors.New("no source files matched the requested mount selection; check the source, profile, path, or kind filter"))
		}
	}

	configuredTools := options.toolsFlag
	if len(configuredTools) == 0 {
		cfg, _ := manager.Load()
		// The setting can be older than this csaw: v0.10.0 mounted for
		// tools this one does not. Such a name is left out, and said, so
		// that files that used to be mounted do not just stop appearing.
		var left []string
		configuredTools, left = mount.SplitToolNames(cfg.Tools)
		if len(left) > 0 {
			output.Warnf("%s", configToolsNote(configuredTools, left))
		}
	}

	if len(configuredTools) == 0 && isInteractive() && !dry {
		detected := mount.ResolveTools(projectRoot, nil)
		hasRealTools := false
		for _, d := range detected {
			if d.Name != mount.StandardFallback.Name {
				hasRealTools = true
				break
			}
		}
		if !hasRealTools {
			items := make([]tui.MultiSelectItem, 0, len(mount.ToolRegistry))
			for _, name := range mount.AllToolNames() {
				items = append(items, tui.MultiSelectItem{
					Key:   name,
					Label: toolDisplayName(name),
				})
			}
			msResult, err := tui.RunMultiSelect("Which AI tools do you use?", items)
			if err == nil && !msResult.Aborted && len(msResult.Selected) > 0 {
				configuredTools = msResult.Selected
				cfg, _ := manager.Load()
				cfg.Tools = configuredTools
				_ = manager.Save(cfg)
			}
		}
	}

	tools := mount.ResolveTools(projectRoot, configuredTools)
	// A committed lock fixes the project's tool list, so two teammates with
	// different tools configured don't rewrite the shared lock back and
	// forth. --tools still overrides it.
	if len(options.toolsFlag) == 0 && !options.restore {
		if locked, ok := committedLockTools(manager, projectRoot); ok && !sameTools(locked, tools) {
			tools = locked
			output.Infof("writing for the tools in the committed lock (%s); pass --tools to change them", strings.Join(mount.ToolNames(tools), ", "))
		} else if !ok && options.keep {
			// Adding to a mount writes for the tools that mount was made
			// for. Detecting them again would not see them: the folders
			// csaw itself made do not count as a tool in use.
			if state, err := workspace.ReadMountState(projectRoot); err == nil && len(state.Entries) > 0 {
				if mounted, err := mount.ToolsByName(state.Tools); err == nil && len(mounted) > 0 && !sameTools(mounted, tools) {
					tools = mounted
				}
			}
		}
	}
	if !options.restore {
		entries = mount.ExpandToolTargets(entries, tools)
		for _, entry := range entries {
			for _, note := range entry.Notes {
				output.Warnf("%s", note)
			}
		}
	}

	mode, err := resolveMountMode(manager, options.modeFlag)
	if err != nil {
		return err
	}

	if options.frozen {
		if err := checkFrozen(manager, paths, projectRoot, entries, mode, options.keep); err != nil {
			return findingsError("mount.frozen", err)
		}
	}
	if dry {
		return showMountPlan(cmd, projectRoot, entries, mountPlanOptions{replace: !options.keep, force: options.forceAll, skip: options.skipConflicts}, true)
	}

	// Auto-unmount previous mount unless --keep is set. Preflight first so
	// noninteractive conflicts cannot clear the active context before failing.
	var setAside map[string]bool
	var keptEdits []string
	replacedEarlier := false
	codexHooksBefore := codexHooksNow(projectRoot)
	// Records a stopped mount left for files it never wrote are settled
	// before anything looks at the state.
	if err := mount.Settle(projectRoot); err != nil {
		return err
	}
	if !options.keep {
		currentState, err := workspace.ReadMountState(projectRoot)
		if err != nil {
			return err
		}
		if err := preflightAutoUnmountConflicts(projectRoot, entries, currentState, options.forceAll, options.skipConflicts); err != nil {
			return err
		}
		if setAside, err = setAsidePaths(projectRoot, currentState); err != nil {
			return err
		}
		if len(currentState.Entries) > 0 {
			// The old mount goes only once the new one is known to be
			// placeable. A mount that cannot go ahead leaves it alone.
			if err := mount.Check(projectRoot, entries); err != nil {
				return err
			}
			removed, err := mount.Unmount(projectRoot, mount.Selection{})
			reportNotRestored(projectRoot, removed)
			if err != nil {
				return err
			}
			keptEdits = removed.KeptModified
			replacedEarlier = true
		}
	}

	applyOptions := mount.ApplyOptions{Mode: mode, Tools: mount.ToolNames(tools)}
	if profile != "" {
		applyOptions.Profiles = []string{profile}
		if personalProfile(manager, paths, profile) {
			applyOptions.PersonalProfiles = []string{profile}
		}
	}
	if options.restore {
		applyOptions.Tools = restored.Tools
		applyOptions.Profiles = restored.Profiles
		applyOptions.PersonalProfiles = restored.PersonalProfiles
	}
	result, err := mount.ApplyWithOptions(projectRoot, paths, entries, promptConflictResolver{
		cmd:      cmd,
		forceAll: options.forceAll,
		skipAll:  options.skipConflicts,
		setAside: setAside,

		projectRoot: projectRoot,
	}, applyOptions)
	for _, path := range append(keptEdits, result.KeptModified...) {
		output.Warnf("kept your edits at %s", path)
	}
	if err != nil {
		// A mount that stops after it began has changed the project,
		// and the error alone does not say so. Hooks that went in
		// before it stopped are in, and what a tool does with them is
		// said as it would be after a whole mount.
		reportHookNotes(projectRoot, result, codexHooksBefore)
		return partWayError(err, result, replacedEarlier)
	}

	displayState, err := recordProvenance(manager, paths, projectRoot, result.Sources)
	if err != nil {
		return err
	}
	writeLock(manager, paths, projectRoot, displayState)
	setMountResult(projectRoot, result, append(keptEdits, result.KeptModified...))

	if line := nothingNewLine(result); line != "" {
		output.Infof("%s", line)
		reportMountNotes(result)
		reportHookNotes(projectRoot, result, codexHooksBefore)
		reportLinkedSkills(projectRoot)
		reportDeepSkills(projectRoot)
		noteGitTrackedMounts(cmd, projectRoot, displayState)
		return nil
	}

	var mountedFiles []string
	var sourceNames []string
	seenSources := make(map[string]bool)
	for _, entry := range displayState.Entries {
		mountedFiles = append(mountedFiles, entry.RelativePath)
		if !seenSources[entry.SourceName] {
			seenSources[entry.SourceName] = true
			sourceNames = append(sourceNames, entry.SourceName)
		}
	}

	displayFiles := mountedFiles
	if len(displayFiles) > 10 {
		displayFiles = append(displayFiles[:9], fmt.Sprintf("... and %d more", len(mountedFiles)-9))
	}

	stats := fmt.Sprintf("%d file(s) mounted", result.Linked)
	if mode == mount.ModeSymlink {
		stats += " · symlink mode"
	}
	if result.Stashed > 0 {
		stats += fmt.Sprintf(" · %d stashed", result.Stashed)
	}
	if result.Skipped > 0 {
		stats += fmt.Sprintf(" · %d left as %s", result.Skipped, itIsTheyAre(result.Skipped))
	}
	if toolDirCount := mountedToolDirCount(mountedFiles); toolDirCount > 0 {
		stats += fmt.Sprintf(" · %d tool dirs", toolDirCount)
	}

	hints := []string{
		tui.HintLine("Inspect:", "csaw inspect"),
		tui.HintLine("Unmount:", "csaw unmount"),
	}

	if !wantsJSON(cmd) {
		fmt.Fprintln(cmd.OutOrStdout(), tui.MountPanel(displayFiles, sourceNames, stats, hints))
	}
	reportMountNotes(result)
	reportHookNotes(projectRoot, result, codexHooksBefore)
	reportLinkedSkills(projectRoot)
	reportDeepSkills(projectRoot)
	noteGitTrackedMounts(cmd, projectRoot, displayState)
	// An interactive run asks which tools to write for. An unattended one
	// falls back to the neutral layout, and should say so: a Claude Code
	// user would otherwise find nothing where Claude Code looks.
	// A restore writes what the record names, for the tools it names: the
	// tools resolved above were not used, and saying they were would be
	// wrong whenever the record was made for Claude Code.
	if !options.restore && len(configuredTools) == 0 && len(tools) == 1 && tools[0].Name == mount.StandardFallback.Name {
		fmt.Fprintf(cmd.OutOrStdout(), "%s no tools are set, so csaw wrote AGENTS.md and .agents/skills, which Codex reads. For Claude Code as well: csaw config set tools claude,codex, then run this again\n", output.SymbolWarn)
	}
	return nil
}

func mountedToolDirCount(files []string) int {
	known := map[string]bool{}
	for _, dir := range mount.KnownTopLevelDirs() {
		known[dir] = true
	}

	seen := map[string]bool{}
	for _, file := range files {
		dir, _, ok := strings.Cut(filepath.ToSlash(file), "/")
		if !ok || !known[dir] {
			continue
		}
		seen[dir] = true
	}
	return len(seen)
}

// resolveMountMode picks the mount mode from the --mode flag, then the
// configured mount_mode, then the default (copy).
func resolveMountMode(manager sources.Manager, flag string) (mount.MountMode, error) {
	if flag != "" {
		return mount.ParseMountMode(flag)
	}
	cfg, err := manager.Load()
	if err != nil {
		return "", err
	}
	return mount.ParseMountMode(cfg.MountMode)
}

// profileGivenAsPath returns the first pattern of a mount that names a
// profile, when no profile was asked for. csaw use takes a profile as its
// argument and csaw mount takes paths, so the name of one handed to the
// other matched nothing, and the error did not say why.
func profileGivenAsPath(manager sources.Manager, paths runtime.Paths, selection mount.Selection) string {
	if selection.Profile != "" || len(selection.IncludePatterns) == 0 {
		return ""
	}
	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return ""
	}
	resolver, err := profiles.NewCatalogResolver(paths, catalog)
	if err != nil {
		return ""
	}
	known, _ := resolver.All()
	for _, pattern := range selection.IncludePatterns {
		if _, ok := known[pattern]; ok {
			return pattern
		}
	}
	return ""
}
