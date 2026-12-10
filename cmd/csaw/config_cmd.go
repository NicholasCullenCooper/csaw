package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// configValues is the configuration as --json gives it: every key csaw
// config set takes, with the value in force. A key that is not set has the
// value csaw goes by in its place.
func configValues(cfg sources.Config) map[string]any {
	mode, _ := mount.ParseMountMode(cfg.MountMode)
	tools := append([]string{}, cfg.Tools...)
	return map[string]any{
		"tools":               tools,
		"default_fork_target": cfg.DefaultForkTarget,
		"mount_mode":          string(mode),
		"scanner":             cfg.Scanner,
	}
}

func newConfigCommand() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "config",
		Short: "View and set csaw configuration",
	}

	validKeys := []string{"tools", "default_fork_target", "mount_mode", "scanner"}

	rootCmd.AddCommand(&cobra.Command{
		Use:   "set <key> <value>",
		Short: "Set a config value",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			key, value := args[0], args[1]

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			cfg, err := manager.Load()
			if err != nil {
				return err
			}

			switch key {
			case "tools":
				// The names saved are the names checked: a space after a
				// comma is dropped here too, not kept as part of a name
				// that no mount would then recognise.
				tools, unknown := mount.SplitToolNames(strings.Split(value, ","))
				if len(unknown) > 0 {
					return fmt.Errorf("%s; valid tools: %s", mount.DescribeUnknownTools(unknown), strings.Join(mount.AllToolNames(), ", "))
				}
				if len(tools) == 0 {
					return fmt.Errorf("name at least one tool; valid tools: %s", strings.Join(mount.AllToolNames(), ", "))
				}
				cfg.Tools = tools
				value = strings.Join(tools, ",")
			case "default_fork_target":
				if _, err := manager.Get(value); err != nil {
					return fmt.Errorf("source %q not found; add it first with: csaw source add %s <url>", value, value)
				}
				cfg.DefaultForkTarget = value
			case "mount_mode":
				mode, err := mount.ParseMountMode(value)
				if err != nil {
					return err
				}
				cfg.MountMode = string(mode)
			case "scanner":
				cfg.Scanner = strings.TrimSpace(value)
			default:
				return usageError(fmt.Errorf("unknown config key %q; valid keys: %s", key, strings.Join(validKeys, ", ")))
			}

			if isDryRun(cmd) {
				showPlan(cmd, []planStep{{Action: "set", Path: key, Detail: value + ", in " + manager.Paths.Config}}, map[string]any{"key": key, "value": value})
				return nil
			}
			if err := manager.Save(cfg); err != nil {
				return err
			}
			output.Successf("set %s = %s", key, value)
			setResult(map[string]any{"key": key, "value": value})
			return nil
		},
	})

	rootCmd.AddCommand(&cobra.Command{
		Use:   "get <key>",
		Short: "Get a config value",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			key := args[0]

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			cfg, err := manager.Load()
			if err != nil {
				return err
			}

			if wantsJSON(cmd) {
				values := configValues(cfg)
				value, known := values[key]
				if !known {
					return usageError(fmt.Errorf("unknown config key %q; valid keys: %s", key, strings.Join(validKeys, ", ")))
				}
				return emitJSON(cmd, map[string]any{"key": key, "value": value})
			}

			switch key {
			case "tools":
				if len(cfg.Tools) == 0 {
					output.Muted("not set")
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), strings.Join(cfg.Tools, ","))
				}
			case "default_fork_target":
				if cfg.DefaultForkTarget == "" {
					output.Muted("not set")
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), cfg.DefaultForkTarget)
				}
			case "mount_mode":
				mode, _ := mount.ParseMountMode(cfg.MountMode)
				fmt.Fprintln(cmd.OutOrStdout(), string(mode))
			case "scanner":
				if cfg.Scanner == "" {
					output.Muted("not set")
				} else {
					fmt.Fprintln(cmd.OutOrStdout(), cfg.Scanner)
				}
			default:
				return usageError(fmt.Errorf("unknown config key %q; valid keys: %s", key, strings.Join(validKeys, ", ")))
			}
			return nil
		},
	})

	rootCmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "Show all configuration",
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			cfg, err := manager.Load()
			if err != nil {
				return err
			}

			if wantsJSON(cmd) {
				values := configValues(cfg)
				values["sources"] = len(cfg.Sources)
				values["path"] = manager.Paths.Config
				return emitJSON(cmd, values)
			}

			output.Header("csaw config")
			fmt.Fprintln(cmd.OutOrStdout())
			if len(cfg.Tools) > 0 {
				output.Label("tools:", strings.Join(cfg.Tools, ", "))
			} else {
				output.Label("tools:", output.Faint("not set"))
			}
			if cfg.DefaultForkTarget != "" {
				output.Label("fork target:", cfg.DefaultForkTarget)
			} else {
				output.Label("fork target:", output.Faint("not set"))
			}
			mode, _ := mount.ParseMountMode(cfg.MountMode)
			output.Label("mount mode:", string(mode))
			if cfg.Scanner != "" {
				output.Label("scanner:", cfg.Scanner)
			} else {
				output.Label("scanner:", output.Faint("not set (csaw vendor sync runs built-in checks only)"))
			}
			output.Label("sources:", fmt.Sprintf("%d", len(cfg.Sources)))
			return nil
		},
	})

	return rootCmd
}
