package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

func newProfileCommand() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:     "profile",
		Aliases: []string{"profiles"},
		Short:   "List and inspect csaw profiles",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileList(cmd)
		},
	}

	rootCmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List available profiles",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileList(cmd)
		},
	})

	rootCmd.AddCommand(&cobra.Command{
		Use:   "show <profile>",
		Short: "Show the resolved profile recipe",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			resolver, err := profileResolver(manager, paths)
			if err != nil {
				return err
			}

			profile, err := resolver.Resolve(args[0])
			if err != nil {
				return unknownBecauseUnreadable(manager, args[0], err)
			}
			if wantsJSON(cmd) {
				return emitJSON(cmd, profileDocFor(profile))
			}

			fmt.Fprint(cmd.OutOrStdout(), renderProfileDetails(profile))
			return nil
		},
	})

	return rootCmd
}

// profileDoc is one profile as --json gives it: the recipe, as csaw.yml
// states it once extends is followed.
type profileDoc struct {
	Name                string   `json:"name"`
	Description         string   `json:"description,omitempty"`
	Include             []string `json:"include"`
	Exclude             []string `json:"exclude"`
	IncludeIgnored      bool     `json:"include_ignored"`
	IncludeExperimental bool     `json:"include_experimental"`
}

type brokenProfile struct {
	Name  string `json:"name"`
	Error string `json:"error"`
}

type profileListReport struct {
	Profiles []profileDoc `json:"profiles"`
	// Broken lists the profiles csaw.yml declares and csaw cannot use.
	Broken []brokenProfile `json:"broken"`
	// Unreadable says, for each source csaw cannot read, why.
	Unreadable []string `json:"unreadable"`
}

func profileDocFor(profile profiles.Profile) profileDoc {
	return profileDoc{
		Name:                profile.Name,
		Description:         profile.Description,
		Include:             append([]string{}, profile.Include...),
		Exclude:             append([]string{}, profile.Exclude...),
		IncludeIgnored:      profile.IncludeIgnored,
		IncludeExperimental: profile.IncludeExperimental,
	}
}

func runProfileList(cmd *cobra.Command) error {
	paths, err := runtime.ResolvePaths()
	if err != nil {
		return err
	}
	manager, err := newSourcesManager()
	if err != nil {
		return err
	}
	resolver, err := profileResolver(manager, paths)
	if err != nil {
		return err
	}
	allProfiles, err := resolver.All()
	if err != nil {
		return err
	}
	broken := resolver.Broken()

	// A source with nothing here to read has no profile in this list, and
	// nothing else would say why.
	unreadable, _ := manager.UnreadableSources()
	if wantsJSON(cmd) {
		report := profileListReport{Profiles: []profileDoc{}, Broken: []brokenProfile{}, Unreadable: []string{}}
		for _, name := range profiles.SortedNames(allProfiles) {
			report.Profiles = append(report.Profiles, profileDocFor(allProfiles[name]))
		}
		brokenNames := make([]string, 0, len(broken))
		for name := range broken {
			brokenNames = append(brokenNames, name)
		}
		sort.Strings(brokenNames)
		for _, name := range brokenNames {
			report.Broken = append(report.Broken, brokenProfile{Name: name, Error: broken[name].Error()})
		}
		for _, source := range unreadable {
			report.Unreadable = append(report.Unreadable, source.Error())
		}
		return emitJSON(cmd, report)
	}
	sayUnreadable := func() {
		for _, source := range unreadable {
			output.Warnf("%v", source)
		}
	}

	if len(allProfiles) == 0 && len(broken) == 0 {
		fmt.Fprintln(cmd.OutOrStdout(), "no profiles found")
		if len(unreadable) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "add a source: csaw source add <name> <url-or-path>")
			return nil
		}
		registered := len(unreadable)
		if cfg, err := manager.Load(); err == nil {
			registered = len(cfg.Sources)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "%d of your %d %s cannot be read\n", len(unreadable), registered, pluralize("source", registered))
		sayUnreadable()
		return nil
	}

	if len(allProfiles) > 0 {
		fmt.Fprint(cmd.OutOrStdout(), renderProfileList(allProfiles))
	}
	sayUnreadable()
	// A profile that extends one that is not there, or itself, is listed
	// with the reason, after the ones that can be used.
	names := make([]string, 0, len(broken))
	for name := range broken {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		output.Warnf("%s cannot be used: %v", name, broken[name])
	}
	return nil
}

// unknownBecauseUnreadable is the error for a profile nothing defines when
// the source it names is registered and has nothing here to read. Without
// it the user was told to register a source, and the source is registered.
func unknownBecauseUnreadable(manager sources.Manager, name string, err error) error {
	sourceName, _, qualified := strings.Cut(name, "/")
	if err == nil || !qualified {
		return err
	}
	source, getErr := manager.Get(sourceName)
	if getErr != nil {
		return err
	}
	if unreadable, is := manager.WhyUnreadable(source); is {
		return fmt.Errorf("unknown profile %s: %w", name, unreadable)
	}
	return err
}

func profileResolver(manager sources.Manager, paths runtime.Paths) (*profiles.CatalogResolver, error) {
	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return nil, err
	}
	resolver, err := profiles.NewCatalogResolver(paths, catalog)
	if err != nil {
		return nil, err
	}
	warnAboutProfiles(resolver)
	return resolver, nil
}

func renderProfileList(allProfiles map[string]profiles.Profile) string {
	var b strings.Builder
	b.WriteString("profiles\n\n")
	for _, name := range profiles.SortedNames(allProfiles) {
		profile := allProfiles[name]
		fmt.Fprintf(&b, "  %s", profile.Name)
		if profile.Description != "" {
			fmt.Fprintf(&b, "  %s", profile.Description)
		}
		fmt.Fprintf(&b, "\n      %s\n", profileStats(profile))
		fmt.Fprintf(&b, "      use: csaw use %s\n", profile.Name)
	}
	return b.String()
}

func renderProfileDetails(profile profiles.Profile) string {
	var b strings.Builder
	fmt.Fprintf(&b, "profile: %s\n", profile.Name)
	if profile.Description != "" {
		fmt.Fprintf(&b, "description: %s\n", profile.Description)
	}
	fmt.Fprintf(&b, "use: csaw use %s\n", profile.Name)
	fmt.Fprintf(&b, "include_ignored: %t\n", profile.IncludeIgnored)
	fmt.Fprintf(&b, "include_experimental: %t\n", profile.IncludeExperimental)
	writeProfilePatterns(&b, "include", profile.Include)
	writeProfilePatterns(&b, "exclude", profile.Exclude)
	return b.String()
}

func writeProfilePatterns(b *strings.Builder, label string, patterns []string) {
	if len(patterns) == 0 {
		return
	}
	fmt.Fprintf(b, "%s:\n", label)
	for _, pattern := range patterns {
		fmt.Fprintf(b, "  - %s\n", pattern)
	}
}

func profileStats(profile profiles.Profile) string {
	parts := []string{countLabel(len(profile.Include), "include")}
	if len(profile.Exclude) > 0 {
		parts = append(parts, countLabel(len(profile.Exclude), "exclude"))
	}
	if profile.IncludeIgnored {
		parts = append(parts, "includes ignored files")
	}
	if profile.IncludeExperimental {
		parts = append(parts, "includes experimental")
	}
	return strings.Join(parts, " · ")
}

func countLabel(count int, singular string) string {
	label := singular
	if count != 1 {
		label += "s"
	}
	return fmt.Sprintf("%d %s", count, label)
}
