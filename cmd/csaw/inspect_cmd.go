package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// inspectReport is csaw inspect --json: the sources this machine has, the
// project's pins, and every file csaw mounted in it.
type inspectReport struct {
	Project string        `json:"project"`
	Sources []sourceDoc   `json:"sources"`
	Pins    []pinning.Pin `json:"pins"`
	Mounted []mountedDoc  `json:"mounted"`
}

type mountedDoc struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	// Mode is how the file is there: link, copy, generated (written by
	// csaw, such as a bridge file) or merge (hooks merged into a tool's
	// own file).
	Mode    string `json:"mode"`
	Healthy bool   `json:"healthy"`
	// Issue says what is wrong when Healthy is false.
	Issue     string `json:"issue,omitempty"`
	Protected bool   `json:"protected"`
}

func newInspectCommand() *cobra.Command {
	var sourceName string

	cmd := &cobra.Command{
		Use:   "inspect",
		Short: "List sources, pins, and every mounted file by source and kind",
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			if sourceName != "" {
				source, err := findNamedSource(manager, sourceName)
				if err != nil {
					return err
				}

				if wantsJSON(cmd) {
					doc := sourceDoc{Name: source.Name, Kind: string(source.Kind), URL: sources.ShareableURL(source.URL), Path: source.Path, Ref: source.Ref, Priority: source.Priority, Personal: source.Personal, Checkout: source.CheckoutPath(paths)}
					files := []string{}
					// As they stand: nothing is fetched to answer a question.
					entries, err := collectEntries(manager, paths, mount.Selection{IncludePatterns: []string{source.Name + "/**"}}, true)
					if err != nil {
						return err
					}
					for _, entry := range entries {
						if entry.SourceName == source.Name {
							files = append(files, entry.SourceRel)
						}
					}
					sort.Strings(files)
					return emitJSON(cmd, map[string]any{"source": doc, "files": files})
				}

				details, err := inspect.RenderSourceDetails(source, paths)
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), details)

				previewPath := filepath.Join(source.CheckoutPath(paths), "AGENTS.md")
				if _, err := os.Stat(previewPath); err == nil {
					rendered, err := inspect.RenderMarkdownPreview(previewPath)
					if err != nil {
						return err
					}
					fmt.Fprintln(cmd.OutOrStdout(), rendered)
				}

				return nil
			}

			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}

			summary, err := inspect.BuildSummary(context.Background(), projectRoot, paths, manager)
			if err != nil {
				return err
			}

			if wantsJSON(cmd) {
				report := inspectReport{Project: summary.ProjectRoot, Sources: []sourceDoc{}, Pins: append([]pinning.Pin{}, summary.Pins...), Mounted: []mountedDoc{}}
				for _, source := range summary.Sources {
					report.Sources = append(report.Sources, sourceDoc{Name: source.Name, Kind: string(source.Kind), URL: sources.ShareableURL(source.URL), Path: source.Path, Ref: source.Ref, Priority: source.Priority, Personal: source.Personal, Checkout: source.CheckoutPath(paths)})
				}
				for _, status := range summary.Mounted {
					mode := "link"
					switch {
					case status.Merge:
						mode = "merge"
					case status.Generated:
						mode = "generated"
					case status.Copy:
						mode = "copy"
					}
					report.Mounted = append(report.Mounted, mountedDoc{Path: status.RelativePath, Source: status.SourceName, Mode: mode, Healthy: status.Healthy, Issue: status.Issue, Protected: status.Protected})
				}
				return emitJSON(cmd, report)
			}

			fmt.Fprintln(cmd.OutOrStdout(), inspect.RenderSummary(summary))
			return nil
		},
	}

	cmd.Flags().StringVar(&sourceName, "source", "", "show details for a single configured source")

	return cmd
}
