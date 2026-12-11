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

	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/propose"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// proposalDoc is one branch csaw propose made, or would make.
type proposalDoc struct {
	Source string `json:"source"`
	Branch string `json:"branch"`
	// Commit is the commit on the branch that holds the edit, and Base the
	// commit of the source it was made from.
	Commit string `json:"commit,omitempty"`
	Base   string `json:"base,omitempty"`
	// Pushed says the branch is on the source's remote. Remote is that
	// remote, where there is one.
	Pushed bool   `json:"pushed"`
	Remote string `json:"remote,omitempty"`
	// Existed says the branch was already there with this edit.
	Existed bool              `json:"existed,omitempty"`
	Files   []proposedFileDoc `json:"files"`
}

type proposedFileDoc struct {
	Path       string `json:"path"`
	SourcePath string `json:"source_path"`
}

func newProposeCommand() *cobra.Command {
	var message string
	var branch string
	var noPush bool
	cmd := &cobra.Command{
		Use:   "propose [path...]",
		Short: "Send the edits made to mounted copies to their source, as a branch to review",
		Long: `Take the mounted files that were edited in this project and put those edits
on a new branch of the source they came from.

A mounted copy is this project's own file, so an edit to it stays here. When
the edit is worth keeping (an agent fixed a step in a skill while using it,
you corrected a rule), csaw propose sends it back for the source's owners to
review:

  csaw propose                               # every edited copy
  csaw propose .claude/skills/code-review    # only these
  csaw propose -m "Say how to run the tests" # the commit message
  csaw propose --no-push                     # make the branch, do not send it

For each source it makes one branch, at the commit the copies were mounted
from, holding one commit: the edit and nothing else. It pushes the branch to
the source's remote and prints its name. Open a pull request for it where
the source is hosted; csaw makes no connection of its own, so it cannot.

Nothing is merged, the source's own checkout is not touched, and the project
keeps its edited copies. Once the edit is merged, csaw pull and csaw update
bring the project back in line with the source.

Proposing the same edit again finds the same branch, so it is safe to
repeat after a push that failed.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil {
				return err
			}
			dry := isDryRun(cmd)
			if !dry {
				release, err := holdMounts(cmd, projectRoot)
				if err != nil {
					return err
				}
				defer release()
			}
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			state, err := workspace.ReadMountState(projectRoot)
			if err != nil {
				return err
			}
			if len(state.Entries) == 0 {
				return coded("propose.nothing_mounted", errors.New("nothing is mounted in this project, so there is no edit to propose"))
			}
			bySource, err := editedCopies(projectRoot, state, args)
			if err != nil {
				return err
			}
			names := make([]string, 0, len(bySource))
			for name := range bySource {
				names = append(names, name)
			}
			sort.Strings(names)
			if branch != "" && len(names) > 1 {
				return usageError(fmt.Errorf("--branch names one branch, and the edited files come from %d sources (%s). Name the paths of one source, or leave --branch out", len(names), strings.Join(names, ", ")))
			}

			ctx := context.Background()
			out := cmd.OutOrStdout()
			var proposals []proposalDoc
			var steps []planStep
			for _, name := range names {
				files := bySource[name]
				source, err := manager.Get(name)
				if err != nil {
					return coded("propose.source_unknown", fmt.Errorf("the edited files came from source %s, which is not registered on this machine (a mount from a bundle has no source behind it). Register it with csaw source add %s <url> to propose to it", name, name))
				}
				if foreign := manager.ForeignCheckout(ctx, source); foreign != nil {
					return foreign
				}
				checkout := source.CheckoutPath(manager.Paths)
				if !manager.IsRepoRoot(ctx, checkout) {
					return coded("propose.not_a_repository", fmt.Errorf("source %s (%s) is not a git repository of its own, so it has no branches. Make the edit in that folder directly", name, checkout))
				}
				base := ""
				if recorded, ok := state.Source(name); ok {
					base = recorded.RefResolved
				}
				if base != "" {
					if err := manager.EnsureCommit(ctx, checkout, base); err != nil {
						return fmt.Errorf("source %s: %w", name, err)
					}
				}

				doc := proposalDoc{Source: name, Base: base, Files: []proposedFileDoc{}, Remote: manager.RemoteURL(ctx, source)}
				for _, file := range files {
					doc.Files = append(doc.Files, proposedFileDoc{Path: file.ProjectPath, SourcePath: file.SourcePath})
				}
				doc.Branch = branch
				if doc.Branch == "" {
					doc.Branch = propose.DefaultBranch(base, files)
				}

				if dry {
					steps = append(steps, planStep{Action: "branch", Source: name, Detail: fmt.Sprintf("%s, from commit %s", doc.Branch, orHead(base))})
					for _, file := range files {
						steps = append(steps, planStep{Action: "commit", Path: file.SourcePath, Source: name, Detail: "the edit made at " + file.ProjectPath})
					}
					switch {
					case noPush:
					case doc.Remote == "":
						steps = append(steps, planStep{Action: "keep", Source: name, Detail: "the branch stays in " + checkout + ": the source has no remote to push to"})
					default:
						steps = append(steps, planStep{Action: "push", Source: name, Detail: doc.Branch + " to " + doc.Remote})
					}
					proposals = append(proposals, doc)
					continue
				}

				made, err := propose.Branch(ctx, propose.Request{
					Git: manager.Git, Checkout: checkout, Base: base, Branch: branch, Message: message, Files: files,
					Scratch: filepath.Join(manager.Paths.State, "sync"),
				})
				if err != nil {
					var moved *propose.BaseMoved
					var taken *propose.BranchTaken
					switch {
					case errors.As(err, &moved):
						return coded("propose.base_moved", err)
					case errors.As(err, &taken):
						return coded("propose.branch_taken", err)
					}
					return fmt.Errorf("source %s: %w", name, err)
				}
				doc.Branch, doc.Commit, doc.Base, doc.Existed = made.Branch, made.Commit, made.Base, made.Existed

				verb := "made"
				if made.Existed {
					verb = "found"
				}
				fmt.Fprintf(out, "%s %s branch %s on source %s: %s at commit %.12s\n", output.SymbolOK, verb, output.Accent(made.Branch), name, countLabel(len(files), "edited file"), made.Commit)
				for _, file := range files {
					fmt.Fprintf(out, "    %s  %s\n", file.SourcePath, output.Faint("from "+file.ProjectPath))
				}
				switch {
				case noPush:
					fmt.Fprintf(out, "  %s not pushed (--no-push). It is in %s\n", output.Faint("·"), checkout)
				default:
					pushed, err := manager.PushBranch(ctx, source, made.Branch)
					if err != nil {
						// The branch is made and is not pushed: the
						// result says so beside the error.
						proposals = append(proposals, doc)
						keepResultOnFailure()
						setResult(map[string]any{"proposals": proposals})
						return err
					}
					doc.Pushed = pushed
					if pushed {
						fmt.Fprintf(out, "  %s pushed to %s. Open a pull request for %s where the source is hosted\n", output.SymbolOK, doc.Remote, made.Branch)
					} else {
						fmt.Fprintf(out, "  %s not pushed: the source has no remote. The branch is in %s\n", output.Faint("·"), checkout)
					}
				}
				proposals = append(proposals, doc)
			}

			if dry {
				showPlan(cmd, steps, map[string]any{"proposals": proposals})
				return nil
			}
			setResult(map[string]any{"proposals": proposals})
			return nil
		},
	}
	cmd.Flags().StringVarP(&message, "message", "m", "", "the commit message (default: names the files)")
	cmd.Flags().StringVar(&branch, "branch", "", "the branch to make (default: csaw/propose-<id>, the same for the same edit)")
	cmd.Flags().BoolVar(&noPush, "no-push", false, "make the branch in the source's repository on this machine and do not push it")
	return cmd
}

func orHead(commit string) string {
	if commit == "" {
		return "the source's current commit"
	}
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

// editedCopies finds the mounted copies that were edited, among the paths
// named or among all of them, and groups them by the source they came
// from. A path that names something csaw cannot propose from is an error
// that says why.
func editedCopies(projectRoot string, state workspace.MountState, args []string) (map[string][]propose.File, error) {
	wanted, err := projectRelPaths(projectRoot, args)
	if err != nil {
		return nil, err
	}
	matches := func(rel string) (string, bool) {
		if len(wanted) == 0 {
			return "", true
		}
		for _, want := range wanted {
			if rel == want || strings.HasPrefix(rel, want+"/") {
				return want, true
			}
		}
		return "", false
	}

	matched := map[string]bool{}
	var links, generated []string
	// One source file can be mounted in two places, one for each tool.
	type key struct{ source, rel string }
	chosen := map[key]propose.File{}
	var order []key
	for _, entry := range state.Entries {
		rel := runtime.NormalizeRegistryPath(entry.RelativePath)
		want, ok := matches(rel)
		if !ok || entry.Pending {
			continue
		}
		matched[want] = true
		switch {
		case entry.Generated || entry.IsMerge():
			generated = append(generated, entry.RelativePath)
			continue
		case entry.Mode != "copy":
			links = append(links, entry.RelativePath)
			continue
		case entry.SourceRel == "":
			continue
		}
		target, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return nil, err
		}
		content, err := runtime.ReadFileNoLink(target)
		if err != nil {
			continue // gone, or replaced by something that is not a file
		}
		if workspace.ContentSHA256(content) == entry.ContentSHA256 {
			continue
		}
		info, _ := os.Stat(target)
		file := propose.File{
			ProjectPath: entry.RelativePath, SourcePath: entry.SourceRel, Content: content,
			Executable: info != nil && info.Mode()&0o111 != 0, MountedSHA256: entry.ContentSHA256,
		}
		// The record is a file in the project, and what it says a copy
		// came from decides which file of a source the edit is sent to.
		// It is taken only when the path alone agrees.
		if !placedFrom(entry.RelativePath, entry.SourceRel) {
			return nil, fmt.Errorf("%s is on record as %s/%s, which this csaw does not mount there (a mount from an earlier version, or a record csaw did not write). Mount again with csaw use <profile>, make the edit on the fresh copy, then propose it", entry.RelativePath, entry.SourceName, entry.SourceRel)
		}
		id := key{entry.SourceName, entry.SourceRel}
		if earlier, seen := chosen[id]; seen {
			if string(earlier.Content) != string(content) {
				return nil, coded("propose.two_edits", fmt.Errorf("%s and %s are two copies of %s from source %s, and they were edited differently. Name the one to propose: csaw propose %s", earlier.ProjectPath, entry.RelativePath, entry.SourceRel, entry.SourceName, earlier.ProjectPath))
			}
			continue
		}
		chosen[id] = file
		order = append(order, id)
	}

	for _, want := range wanted {
		if !matched[want] {
			return nil, coded("propose.not_mounted", fmt.Errorf("csaw did not mount %s in this project, so it has no source to propose to. csaw inspect lists what it mounted", want))
		}
	}
	if len(chosen) == 0 {
		switch {
		case len(wanted) > 0 && len(links) > 0:
			return nil, coded("propose.nothing_edited", fmt.Errorf("%s %s a link into the source, so an edit to it is already in the source's own folder. csaw push <source> commits and sends it", summarizePaths(links), isAre(len(links))))
		case len(wanted) > 0 && len(generated) > 0:
			return nil, coded("propose.nothing_edited", fmt.Errorf("%s %s written by csaw from other files of the source, not copied from one, so there is no file in the source to send an edit to", summarizePaths(generated), isAre(len(generated))))
		}
		return nil, coded("propose.nothing_edited", errors.New("no mounted copy has been edited, so there is nothing to propose. csaw check lists edited copies"))
	}

	bySource := map[string][]propose.File{}
	for _, id := range order {
		bySource[id.source] = append(bySource[id.source], chosen[id])
	}
	for name := range bySource {
		files := bySource[name]
		sort.Slice(files, func(i, j int) bool { return files[i].SourcePath < files[j].SourcePath })
	}
	return bySource, nil
}

// placedFrom reports whether sourceRel is a file this csaw mounts at
// projectPath, going by the two paths alone.
func placedFrom(projectPath string, sourceRel string) bool {
	sourceRel = runtime.NormalizeRegistryPath(sourceRel)
	want := mount.RegistryPathFor(projectPath)
	if sourceRel == want {
		return true
	}
	// An experimental skill is mounted where a stable one would be.
	if rest, ok := strings.CutPrefix(want, "skills/"); ok && sourceRel == "skills/experimental/"+rest {
		return true
	}
	// An ignore file has its own name in the project.
	for _, target := range mount.KnownIgnoreTargets {
		if filepath.ToSlash(projectPath) == target.ProjectPath && sourceRel == "ignore/"+target.RegistryFile {
			return true
		}
	}
	return false
}

// projectRelPaths turns paths typed at the command line into paths from
// the project's root.
func projectRelPaths(projectRoot string, args []string) ([]string, error) {
	root := projectRoot
	if resolved, err := filepath.EvalSymlinks(projectRoot); err == nil {
		root = resolved
	}
	var out []string
	for _, arg := range args {
		absolute, err := filepath.Abs(arg)
		if err != nil {
			return nil, err
		}
		if dir, err := filepath.EvalSymlinks(filepath.Dir(absolute)); err == nil {
			absolute = filepath.Join(dir, filepath.Base(absolute))
		}
		rel, err := filepath.Rel(root, absolute)
		if err != nil || rel == "." || strings.HasPrefix(filepath.ToSlash(rel), "../") || !workspace.InsideRel(filepath.ToSlash(rel)) {
			return nil, usageError(fmt.Errorf("%s is not a path inside this project", arg))
		}
		out = append(out, runtime.NormalizeRegistryPath(filepath.ToSlash(rel)))
	}
	return out, nil
}
