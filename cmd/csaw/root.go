package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

var version = "dev"

// Command groups, in the order `csaw --help` lists them.
const (
	groupProject = "project"
	groupVerify  = "verify"
	groupSources = "sources"
	groupOther   = "other"
)

func newRootCommand() *cobra.Command {
	// List commands in the order they are added: the order someone would
	// reach for them, not the alphabet.
	cobra.EnableCommandSorting = false

	cmd := &cobra.Command{
		Use:   "csaw",
		Short: "AI context as a dependency: sourced from git, mounted per project, locked, and audited.",
		Long: `csaw treats the context your AI coding agents read as a dependency of the
project, not as files that happen to be lying in it.

Keep instructions, rules, skills, agents, hooks, and MCP config in git
repositories you control (sources): one for the company, one per team, one of
your own. Mount the mix a project needs for Claude Code and Codex. csaw
writes the files where each tool reads them, hides them from the project's
git, and records exactly what it mounted in .csaw/lock.yml.

  On your own      csaw use <profile>    the same context in every repository,
                                         including ones you don't own
  With a team      csaw sync             commit the lock; everyone and CI get
                                         the same files from the same commits
  Under policy     csaw audit            say which sources and kinds a project
                                         may use, and prove what is mounted

csaw unmount puts the project back exactly as it was.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			return guardProjectState(cmd)
		},
	}

	cmd.AddGroup(
		&cobra.Group{ID: groupProject, Title: "Mount context in a project:"},
		&cobra.Group{ID: groupVerify, Title: "See and verify what is mounted:"},
		&cobra.Group{ID: groupSources, Title: "Manage sources:"},
		&cobra.Group{ID: groupOther, Title: "Other:"},
	)
	add := func(group string, commands ...*cobra.Command) {
		for _, command := range commands {
			command.GroupID = group
			cmd.AddCommand(command)
		}
	}

	add(groupProject,
		newUseCommand(),
		newMountCommand(),
		newSyncCommand(),
		newUpdateCommand(),
		newUnmountCommand(),
		newPinCommand(),
		newUnpinCommand(),
	)
	add(groupVerify,
		newStatusCommand(),
		newCheckCommand(),
		newInspectCommand(),
		newDiffCommand(),
		newAuditCommand(),
	)
	add(groupSources,
		newInitCommand(),
		newSourceCommand(),
		newProfileCommand(),
		newPullCommand(),
		newPushCommand(),
		newForkCommand(),
		newPromoteCommand(),
		newVendorCommand(),
		newExportCommand(),
	)
	add(groupOther,
		newMCPCommand(),
		newShowCommand(),
		newHideCommand(),
		newConfigCommand(),
		newVersionCommand(),
	)
	cmd.SetHelpCommandGroupID(groupOther)
	cmd.SetCompletionCommandGroupID(groupOther)
	sayUsage(cmd)

	return cmd
}

// sayUsage makes a wrong number of arguments name what the command takes.
// The message that comes with the check ("accepts 1 arg(s), received 0")
// says what went wrong and not what to type.
func sayUsage(cmd *cobra.Command) {
	for _, child := range cmd.Commands() {
		sayUsage(child)
	}
	check := cmd.Args
	if check == nil {
		return
	}
	cmd.Args = func(c *cobra.Command, args []string) error {
		err := check(c, args)
		if err == nil || !(strings.HasPrefix(err.Error(), "accepts ") || strings.HasPrefix(err.Error(), "requires ")) {
			return err
		}
		return fmt.Errorf("%s %w. Usage: %s (%s --help says more)", c.CommandPath(), err, c.UseLine(), c.CommandPath())
	}
}

func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the current version",
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(cmd.OutOrStdout(), version)
		},
	}
}

func pluralize(word string, count int) string {
	if count == 1 {
		return word
	}
	return word + "s"
}

func toolDisplayName(key string) string {
	return mount.ToolDisplayName(key)
}

// isInteractive reports whether csaw may prompt. It may not when stdin is
// a pipe or a file, when stdin is the null device (a character device, but
// nobody is typing into it), or when the CI environment variable says the
// run is unattended.
func isInteractive() bool {
	if os.Getenv("CI") != "" {
		return false
	}
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(info, null) {
		return false
	}
	return true
}

func newSourcesManager() (sources.Manager, error) {
	paths, err := runtime.ResolvePaths()
	if err != nil {
		return sources.Manager{}, err
	}

	return sources.Manager{
		Paths: paths,
		Git:   git.ExecGit{},
	}, nil
}
