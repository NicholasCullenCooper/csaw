package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/catalog"
	"github.com/NicholasCullenCooper/csaw/internal/lint"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// standingCatalog is the sources as they are on this machine now, with a
// source this project pins read from the worktree the pin already has.
// Nothing is fetched or checked out to answer.
func standingCatalog(manager sources.Manager) ([]sources.CatalogSource, error) {
	roots, err := manager.ExistingCatalog()
	if err != nil {
		return nil, err
	}
	projectRoot, _ := runtime.FindRepoRoot(".")
	if projectRoot == "" {
		return roots, nil
	}
	pins, err := pinning.Read(projectRoot)
	if err != nil {
		return roots, nil
	}
	for i, root := range roots {
		if _, pinned := pinning.Get(pins, root.Name); !pinned || root.Kind != sources.KindRemote {
			continue
		}
		source, err := manager.Get(root.Name)
		if err != nil {
			continue
		}
		if worktree := manager.WorktreePath(source, projectRoot); dirExists(worktree) {
			roots[i].Root = worktree
		}
	}
	return roots, nil
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// findReport is csaw find --json.
type findReport struct {
	Query []string `json:"query"`
	// Sources counts the sources that were searched, and Searched the
	// items in them.
	Sources  int             `json:"sources"`
	Searched int             `json:"searched"`
	Matches  []catalog.Match `json:"matches"`
}

func newFindCommand() *cobra.Command {
	var kind string
	var sourceName string
	var experimental bool
	var limit int
	cmd := &cobra.Command{
		Use:   "find [words...]",
		Short: "Search every source on this machine for a skill, agent, rule or other file",
		Long: `Search what your sources offer, whether or not it is mounted here.

csaw find reads the sources as they are on this machine. It fetches nothing,
so it works offline and answers at once; csaw pull brings the sources up to
date first if you want that.

Every word has to be found in an item's name, description, path or text. A
word in the name counts most, then the description. With no words it lists
everything.

  csaw find review                      # anything about review
  csaw find deploy staging --kind skill # skills only
  csaw find --source team               # everything the team source offers
  csaw find review --json               # for an agent or a script

Each match gives the file to read as it is (file), and the pattern that
mounts it in this project (mount):

  csaw mount paths "team/skills/code-review/**" --keep`,
		RunE: func(cmd *cobra.Command, args []string) error {
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			query := catalog.Query{Terms: args, Source: sourceName, Experimental: experimental, Limit: limit}
			if kind != "" {
				parsed, err := mount.ParseKind(kind)
				if err != nil {
					return usageError(err)
				}
				query.Kind = string(parsed)
			}
			if sourceName != "" {
				if _, err := findNamedSource(manager, sourceName); err != nil {
					return err
				}
			}
			roots, err := standingCatalog(manager)
			if err != nil {
				return err
			}
			items, err := catalog.List(roots)
			if err != nil {
				return err
			}
			matches := catalog.Search(items, query)
			if matches == nil {
				matches = []catalog.Match{}
			}
			report := findReport{Query: append([]string{}, args...), Sources: len(roots), Searched: len(items), Matches: matches}
			if wantsJSON(cmd) {
				return emitJSON(cmd, report)
			}

			out := cmd.OutOrStdout()
			if len(roots) == 0 {
				fmt.Fprintln(out, "no sources to search: csaw source add <name> <url-or-path> registers one")
				return nil
			}
			what := "everything in " + countLabel(len(roots), "source")
			if len(args) > 0 {
				what = "\"" + strings.Join(args, " ") + "\""
			}
			if len(matches) == 0 {
				fmt.Fprintf(out, "nothing matches %s in %d %s across %s\n", what, len(items), pluralize("item", len(items)), countLabel(len(roots), "source"))
				fmt.Fprintf(out, "  %s\n", output.Faint("csaw pull brings the sources up to date; csaw find with no words lists everything"))
				return nil
			}
			noun := "matches"
			if len(matches) == 1 {
				noun = "match"
			}
			fmt.Fprintf(out, "%d %s for %s\n\n", len(matches), noun, what)
			for _, match := range matches {
				label := match.Source + "/" + strings.TrimSuffix(match.Path, "/SKILL.md")
				fmt.Fprintf(out, "  %s  %s\n", output.Accent(label), output.Faint(match.Kind+", about "+fmt.Sprint(match.Tokens)+" tokens"))
				if match.Description != "" {
					fmt.Fprintf(out, "      %s\n", match.Description)
				}
				fmt.Fprintf(out, "      %s csaw mount paths %q --keep\n", output.Faint("mount:"), match.Mount)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&kind, "kind", "", "only this kind: skills, agents, rules, instructions, hooks, mcp")
	cmd.Flags().StringVar(&sourceName, "source", "", "only this source")
	cmd.Flags().BoolVar(&experimental, "experimental", false, "include items under an experimental/ folder")
	cmd.Flags().IntVar(&limit, "limit", 20, "the most matches to return; 0 for all")
	return cmd
}

// whichReport is csaw which --json: where one mounted file came from.
type whichReport struct {
	// Path is the file in the project; Paths every place the same source
	// file is mounted (one for each tool that reads it).
	Path  string   `json:"path"`
	Paths []string `json:"paths"`
	Kind  string   `json:"kind"`
	// Skill is the skill's name, for a file that belongs to one.
	Skill      string `json:"skill,omitempty"`
	Source     string `json:"source"`
	SourcePath string `json:"source_path,omitempty"`
	URL        string `json:"url,omitempty"`
	Ref        string `json:"ref,omitempty"`
	// Commit is the source's commit the file came from: with the content
	// hash, the file's version.
	Commit        string `json:"commit,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	Mode          string `json:"mode"`
	// From is "mount" when the answer comes from this machine's record of
	// what it mounted, and "lock" when it comes from .csaw/lock.yml alone.
	From       string `json:"from"`
	LockDigest string `json:"lock_digest,omitempty"`
}

func newWhichCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "which <path-or-skill>",
		Short: "Say which source and commit a mounted file or skill came from",
		Long: `Say where one mounted file came from: its source, the file's path in that
source, the commit, and the content hash.

Give a file in the project, a skill's folder, or a skill's name:

  csaw which .claude/skills/code-review/SKILL.md
  csaw which .claude/skills/code-review
  csaw which code-review

It is made to be called by something else: a hook that fires when an agent
uses a skill can record the answer, and so keep the skill's version with
every use.

  csaw which code-review --json

It reads this machine's record of the mount, or .csaw/lock.yml where there is
no such record, and nothing else. A path csaw did not mount is an error
(code which.not_mounted).`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}
			mounted, from, err := mountedAsLock(projectRoot)
			if err != nil {
				return err
			}

			entry, also, err := whichEntry(projectRoot, mounted, args[0])
			if err != nil {
				return err
			}
			report := whichReport{
				Path: entry.Path, Paths: also, Kind: string(mount.KindOfProjectPath(entry.Path)),
				Source: entry.Source, SourcePath: entry.SourcePath, ContentSHA256: entry.ContentSHA256, Mode: entry.Mode, From: from,
			}
			if name, _, ok := mount.SkillParts(entry.Path); ok {
				report.Skill = name
			}
			for _, source := range mounted.Sources {
				if source.Name == entry.Source {
					report.URL, report.Ref, report.Commit = sources.ShareableURL(source.URL), source.RefRequested, source.RefResolved
				}
			}
			if locked, found, err := lock.Read(projectRoot); err == nil && found {
				report.LockDigest = lock.Digest(locked)
			}
			if wantsJSON(cmd) {
				return emitJSON(cmd, report)
			}

			out := cmd.OutOrStdout()
			fmt.Fprintln(out, report.Path)
			label := func(key string, value string) {
				if value != "" {
					fmt.Fprintf(out, "  %-9s %s\n", output.Faint(key), value)
				}
			}
			label("skill:", report.Skill)
			where := report.Source
			if report.URL != "" {
				where += " (" + report.URL + ")"
			}
			label("source:", where)
			label("file:", report.SourcePath)
			commit := report.Commit
			if commit != "" && report.Ref != "" {
				commit += " (" + report.Ref + ")"
			}
			label("commit:", commit)
			label("content:", report.ContentSHA256)
			if len(report.Paths) > 1 {
				label("also at:", strings.Join(report.Paths[1:], ", "))
			}
			return nil
		},
	}
	return cmd
}

// mountedAsLock describes what is mounted in the shape of a lock: from this
// machine's record of the mount when it has one, and otherwise from the
// project's lock.
func mountedAsLock(projectRoot string) (lock.File, string, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err == nil && len(state.Entries) > 0 {
		paths, err := runtime.ResolvePaths()
		if err != nil {
			return lock.File{}, "", err
		}
		manager, err := newSourcesManager()
		if err != nil {
			return lock.File{}, "", err
		}
		infos, err := lock.SourceInfos(context.Background(), manager.Git, paths, projectRoot)
		if err != nil {
			return lock.File{}, "", err
		}
		// What is mounted here, a personal file included: that is what
		// the question is about.
		mounted, err := lock.OfEverythingMounted(state, infos)
		return mounted, "mount", err
	}
	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return lock.File{}, "", err
	}
	if !found {
		return lock.File{}, "", coded("which.not_mounted", fmt.Errorf("nothing is mounted in this project, and it has no %s", lock.RelPath))
	}
	return locked, "lock", nil
}

// whichEntry finds the mounted entry a name refers to: a file, a folder
// that holds a skill, or a skill's name. It returns the entry and every
// project path the same source file is mounted at.
func whichEntry(projectRoot string, mounted lock.File, name string) (lock.EntryLock, []string, error) {
	byPath := map[string]lock.EntryLock{}
	for _, entry := range mounted.Entries {
		byPath[entry.Path] = entry
	}
	sameFile := func(entry lock.EntryLock) []string {
		paths := []string{entry.Path}
		for _, other := range mounted.Entries {
			if other.Path != entry.Path && other.Source == entry.Source && other.SourcePath == entry.SourcePath && entry.SourcePath != "" {
				paths = append(paths, other.Path)
			}
		}
		sort.Strings(paths[1:])
		return paths
	}

	// As a path: the way it was typed, from where csaw was run. Both ends
	// are resolved first, so a project reached through a link (a temporary
	// folder on macOS is one) still holds its own files.
	if absolute, err := filepath.Abs(name); err == nil {
		if dir, err := filepath.EvalSymlinks(filepath.Dir(absolute)); err == nil {
			absolute = filepath.Join(dir, filepath.Base(absolute))
		}
		root := projectRoot
		if resolved, err := filepath.EvalSymlinks(projectRoot); err == nil {
			root = resolved
		}
		if rel, err := filepath.Rel(root, absolute); err == nil && rel != "." && !strings.HasPrefix(filepath.ToSlash(rel), "../") && workspace.InsideRel(filepath.ToSlash(rel)) {
			rel = filepath.ToSlash(rel)
			if entry, ok := byPath[rel]; ok {
				return entry, sameFile(entry), nil
			}
			if entry, ok := byPath[rel+"/SKILL.md"]; ok {
				return entry, sameFile(entry), nil
			}
		}
	}

	// As a skill's name.
	if !strings.ContainsAny(name, `/\`) {
		var found []lock.EntryLock
		for _, entry := range mounted.Entries {
			if skill, rest, ok := mount.SkillParts(entry.Path); ok && skill == name && rest == "SKILL.md" {
				found = append(found, entry)
			}
		}
		if len(found) > 0 {
			sort.Slice(found, func(i, j int) bool { return found[i].Path < found[j].Path })
			first := found[0]
			for _, other := range found[1:] {
				if other.Source != first.Source || other.SourcePath != first.SourcePath {
					return lock.EntryLock{}, nil, coded("which.ambiguous", fmt.Errorf("two different skills named %s are mounted here: %s (from %s) and %s (from %s). Name the file", name, first.Path, first.Source, other.Path, other.Source))
				}
			}
			return first, sameFile(first), nil
		}
	}
	return lock.EntryLock{}, nil, coded("which.not_mounted", fmt.Errorf("csaw did not mount %s in this project. csaw inspect lists what it mounted", name))
}

func newLintCommand() *cobra.Command {
	var sourceName string
	var strict bool
	var listRules bool
	cmd := &cobra.Command{
		Use:   "lint [dir]",
		Short: "Check a source's skills against rules that pass or fail",
		Long: `Check every skill in a source against a fixed set of rules.

Run it in the source's folder, name the folder, or name a registered source
with --source. It reads files and changes nothing, so it suits the source
repository's own CI.

  csaw lint                  # the source in this folder
  csaw lint ~/ai-config
  csaw lint --source team
  csaw lint --strict         # warnings fail too
  csaw lint --rules          # list the rules

An error is a rule a tool enforces, or csaw enforces when it mounts: a name
the tools disagree on, a missing description, MCP server configuration
inside a skill. A warning is about how well an agent can follow the skill:
numbered steps, commands given exactly, a way to check the result, a section
on what to do when a step fails, and a body and description short enough to
be worth their context.

Exit status is 4 when a skill breaks an error rule, and with --strict when
one breaks any rule.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if listRules {
				if wantsJSON(cmd) {
					return emitJSON(cmd, map[string]any{"rules": lint.Rules})
				}
				out := cmd.OutOrStdout()
				for _, rule := range lint.Rules {
					fmt.Fprintf(out, "  %-5s %-30s %s\n", rule.Severity, rule.ID, rule.Says)
				}
				return nil
			}

			root := "."
			switch {
			case sourceName != "" && len(args) == 1:
				return usageError(fmt.Errorf("name a folder or --source, not both"))
			case sourceName != "":
				manager, err := newSourcesManager()
				if err != nil {
					return err
				}
				source, err := findNamedSource(manager, sourceName)
				if err != nil {
					return err
				}
				root = source.CheckoutPath(manager.Paths)
			case len(args) == 1:
				root = args[0]
			}
			absolute, err := filepath.Abs(root)
			if err != nil {
				return err
			}
			if !looksLikeASource(absolute) {
				return usageError(fmt.Errorf("%s is not a csaw source: it has no csaw.yml and no skills folder. Run csaw lint in a source's folder, name the folder, or use --source <name>", absolute))
			}

			report, err := lint.Source(absolute)
			if err != nil {
				return err
			}
			if wantsJSON(cmd) {
				if err := emitJSON(cmd, report); err != nil {
					return err
				}
			} else {
				out := cmd.OutOrStdout()
				for _, finding := range report.Findings {
					symbol := output.SymbolWarn
					if finding.Severity == lint.SeverityError {
						symbol = output.SymbolErr
					}
					fmt.Fprintf(out, "%s %s  %s\n    %s\n", symbol, finding.Path, output.Faint(finding.Rule), finding.Message)
				}
				switch {
				case report.Skills == 0:
					fmt.Fprintf(out, "no skills in %s\n", absolute)
				case len(report.Findings) == 0:
					fmt.Fprintf(out, "%s %s: every rule passes\n", output.SymbolOK, countLabel(report.Skills, "skill"))
				default:
					fmt.Fprintf(out, "\n%s: %d %s, %d %s\n", countLabel(report.Skills, "skill"), report.Errors, pluralize("error", report.Errors), report.Warnings, pluralize("warning", report.Warnings))
				}
			}
			if report.Failed(strict) {
				what := fmt.Sprintf("%d %s", report.Errors, pluralize("error", report.Errors))
				if report.Errors == 0 {
					what = fmt.Sprintf("%d %s, and --strict fails on them", report.Warnings, pluralize("warning", report.Warnings))
				}
				return findingsError("lint.failed", fmt.Errorf("csaw lint found %s", what))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&sourceName, "source", "", "lint this registered source in place of a folder")
	cmd.Flags().BoolVar(&strict, "strict", false, "fail on warnings as well as errors")
	cmd.Flags().BoolVar(&listRules, "rules", false, "list the rules and exit")
	return cmd
}

// looksLikeASource reports whether a folder is one csaw lint should walk:
// it has a csaw.yml or a skills folder at its top.
func looksLikeASource(root string) bool {
	if _, err := os.Lstat(filepath.Join(root, "csaw.yml")); err == nil {
		return true
	}
	return dirExists(filepath.Join(root, "skills"))
}
