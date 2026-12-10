package main

import (
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newShowCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show <path>...",
		Short: "Make mounted files visible to git (remove from git exclude)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}
			if isDryRun(cmd) {
				showPlan(cmd, visibilityPlan(projectRoot, args, false), nil)
				return nil
			}

			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()
			setResult(map[string]any{"paths": args})

			for _, path := range args {
				removed, err := workspace.RemoveExclusion(projectRoot, path)
				if err != nil {
					return err
				}
				if !removed {
					if workspace.IsGitIgnored(projectRoot, path) {
						file, pattern := workspace.GitIgnoreSource(projectRoot, path)
						output.Infof("%s is hidden by .gitignore (%s: %s), not by csaw", path, file, pattern)
					} else {
						output.Infof("%s was not in git exclude", path)
					}
				} else {
					// Check if still ignored by .gitignore
					file, pattern := workspace.GitIgnoreSource(projectRoot, path)
					if file != "" {
						output.Warnf("%s removed from git exclude, but still ignored by %s (pattern: %s)", path, file, pattern)
					} else {
						output.Successf("%s is now visible to git", path)
					}
				}
			}

			return nil
		},
	}
}

func newHideCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "hide <path>...",
		Short: "Hide mounted files from git (add to git exclude)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}
			if isDryRun(cmd) {
				showPlan(cmd, visibilityPlan(projectRoot, args, true), nil)
				return nil
			}

			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()
			setResult(map[string]any{"paths": args})

			for _, path := range args {
				if workspace.IsGitIgnored(projectRoot, path) {
					output.Infof("%s is already hidden by .gitignore", path)
					continue
				}

				// git's exclude file is not read for a path git tracks, so
				// an entry there would hide nothing and say it had.
				if len(workspace.GitTracked(projectRoot, []string{path})) > 0 {
					output.Warnf("git tracks %s, so it cannot be hidden: git shows a tracked file whatever is excluded. git rm --cached %s stops git tracking it and leaves the file", path, path)
					continue
				}

				// An entry for a path where nothing is would hide the
				// next file written there, and nothing now.
				if !strings.ContainsAny(path, "*?[") && !somethingAt(projectRoot, path) {
					output.Warnf("nothing is at %s and nothing is mounted there, so there is nothing to hide", path)
					continue
				}

				added, err := workspace.AddExclusion(projectRoot, path)
				if err != nil {
					return err
				}
				if !added {
					output.Infof("%s was already in git exclude", path)
				} else {
					output.Successf("%s is now hidden from git", path)
				}
			}

			return nil
		},
	}
}

// somethingAt reports whether the project has a file or folder at path, or
// a mount that puts one there.
// visibilityPlan says what csaw hide (or show) would do with each path,
// from git's exclude file as it stands.
func visibilityPlan(projectRoot string, paths []string, hide bool) []planStep {
	excluded := map[string]bool{}
	if lines, err := workspace.ReadExclude(projectRoot); err == nil {
		for _, line := range lines {
			excluded[strings.TrimPrefix(strings.TrimSpace(line), "/")] = true
		}
	}
	steps := make([]planStep, 0, len(paths))
	for _, path := range paths {
		listed := excluded[strings.TrimPrefix(runtime.NormalizeRegistryPath(path), "/")]
		switch {
		case hide && len(workspace.GitTracked(projectRoot, []string{path})) > 0:
			steps = append(steps, planStep{Action: "leave", Path: path, Detail: "git tracks it, and a tracked file cannot be hidden"})
		case hide && listed:
			steps = append(steps, planStep{Action: "leave", Path: path, Detail: "already in git's exclude file"})
		case hide:
			steps = append(steps, planStep{Action: "hide", Path: path, Detail: "add it to git's exclude file"})
		case listed:
			steps = append(steps, planStep{Action: "show", Path: path, Detail: "take it out of git's exclude file"})
		default:
			steps = append(steps, planStep{Action: "leave", Path: path, Detail: "not in git's exclude file"})
		}
	}
	return steps
}

func somethingAt(projectRoot string, path string) bool {
	full, err := workspace.ProjectPath(projectRoot, path)
	if err != nil {
		return false
	}
	if _, err := os.Lstat(full); err == nil || !errors.Is(err, os.ErrNotExist) {
		return true
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return false
	}
	want := runtime.NormalizeRegistryPath(path)
	for _, entry := range state.Entries {
		if runtime.NormalizeRegistryPath(entry.RelativePath) == want {
			return true
		}
	}
	return false
}
