package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// shadowDoc is one path more than one source had a file for.
type shadowDoc struct {
	Path string `json:"path"`
	// From is the source whose file is mounted there.
	From string `json:"from"`
	// Over are the sources whose file for the path was left out.
	Over []string `json:"over"`
	// Why is "priority", "protected", "personal" (From is a personal
	// source, whose files go over the others') or "hooks" (a personal
	// source's hooks give way to another source's).
	Why string `json:"why"`
}

// lockDoc says where a project's lock is and what it commits to.
type lockDoc struct {
	Path    string `json:"path"`
	Present bool   `json:"present"`
	Digest  string `json:"digest,omitempty"`
}

// mountDoc is the result of a command that changes what is mounted: use,
// mount, sync, update and unmount.
type mountDoc struct {
	Profiles []string `json:"profiles"`
	Tools    []string `json:"tools"`
	// Files are the paths mounted in the project now.
	Files []string `json:"files"`
	// Sources are the sources those files come from.
	Sources []string `json:"sources"`
	// Placed counts the files this run wrote, Unchanged the ones that
	// already held what it would have written, Removed the ones it took
	// out, Restored the project's own files it put back.
	Placed    int `json:"placed"`
	Unchanged int `json:"unchanged"`
	Removed   int `json:"removed"`
	Restored  int `json:"restored"`
	// Stashed counts the project's own files set aside to mount over them.
	Stashed int `json:"stashed"`
	// Skipped are the paths left as they were because something else is
	// there.
	Skipped []string `json:"skipped"`
	// KeptEdits are the copies of edited files csaw set aside.
	KeptEdits []string    `json:"kept_edits"`
	Shadowed  []shadowDoc `json:"shadowed"`
	Lock      lockDoc     `json:"lock"`
}

func shadowDocs(shadows []mount.Shadow) []shadowDoc {
	docs := make([]shadowDoc, 0, len(shadows))
	for _, shadow := range shadows {
		docs = append(docs, shadowDoc{Path: shadow.RelativePath, From: shadow.Winner, Over: shadow.Losers, Why: whyShadowed(shadow)})
	}
	return docs
}

// lockDocFor describes the project's lock as it is on disk now.
func lockDocFor(projectRoot string) lockDoc {
	doc := lockDoc{Path: lock.RelPath}
	if file, found, err := lock.Read(projectRoot); err == nil && found {
		doc.Present = true
		doc.Digest = lock.Digest(file)
	}
	return doc
}

// setMountResult records, for --json, what the project holds after a
// command that changed the mount, and what that command did.
func setMountResult(projectRoot string, result mount.Result, kept []string) {
	if current == nil || !current.json {
		return
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return
	}
	doc := mountDoc{
		Profiles:  append([]string{}, state.Profiles...),
		Tools:     append([]string{}, state.Tools...),
		Files:     []string{},
		Sources:   append([]string{}, state.UsedSources()...),
		Placed:    result.Linked,
		Unchanged: result.AlreadyLinked,
		Removed:   result.Removed,
		Restored:  result.Restored,
		Stashed:   result.Stashed,
		Skipped:   append([]string{}, result.SkippedPaths...),
		KeptEdits: append([]string{}, kept...),
		Shadowed:  shadowDocs(result.Shadowed),
		Lock:      lockDocFor(projectRoot),
	}
	for _, entry := range state.Entries {
		doc.Files = append(doc.Files, entry.RelativePath)
	}
	sort.Strings(doc.Files)
	setResult(doc)
}

// whyShadowed is why a shadow's winner has the path. A shadow made before
// the reason was kept says only whether the path is protected.
func whyShadowed(shadow mount.Shadow) string {
	switch {
	case shadow.Why != "":
		return shadow.Why
	case shadow.Protected:
		return mount.WonByProtected
	default:
		return mount.WonByPriority
	}
}

// shadowNotes says, once for each pair of sources, which paths one of them
// supplied where the other had a file as well.
func shadowNotes(shadows []mount.Shadow) []string {
	type pair struct {
		winner string
		losers string
		why    string
	}
	paths := map[pair][]string{}
	var order []pair
	for _, shadow := range shadows {
		key := pair{winner: shadow.Winner, losers: strings.Join(shadow.Losers, ", "), why: whyShadowed(shadow)}
		if _, seen := paths[key]; !seen {
			order = append(order, key)
		}
		paths[key] = append(paths[key], shadow.RelativePath)
	}
	notes := make([]string, 0, len(order))
	for _, key := range order {
		why := fmt.Sprintf("%s has the higher priority (csaw source list shows them)", key.winner)
		switch key.why {
		case mount.WonByProtected:
			why = fmt.Sprintf("%s protects %s", key.winner, pronounFor(paths[key]))
		case mount.WonByPersonal:
			why = fmt.Sprintf("%s is your personal source. The lock goes on describing the %s from %s, and unmounting yours brings %s back",
				key.winner, oneOrOnes(paths[key]), key.losers, pronounFor(paths[key]))
		case mount.WonByHooks:
			why = fmt.Sprintf("a hooks file holds one source's hooks at a time, and a personal source's give way to %s's", key.winner)
		}
		notes = append(notes, fmt.Sprintf("%s: mounted from %s, not from %s, which %s too; %s",
			summarizePaths(paths[key]), key.winner, key.losers, haveOne(paths[key]), why))
	}
	return notes
}

func oneOrOnes(paths []string) string {
	if len(paths) == 1 {
		return "one"
	}
	return "ones"
}

func haveOne(paths []string) string {
	if len(paths) == 1 {
		return "has one"
	}
	return "has them"
}

// mountConflict is the stop an unattended mount makes at files it did not
// place, as an error that names the flags which settle it.
func mountConflict(err error, paths []string, skippable bool) error {
	asked := decision{
		Question: "Mount over what is at these paths?",
		Paths:    append([]string{}, paths...),
		Options: []decisionOption{
			{Flag: "--force", Does: "mounts over them; the project's own files are kept in " + runtime.StashDirName + " and come back on csaw unmount"},
		},
	}
	if skippable {
		asked.Options = append(asked.Options, decisionOption{Flag: "--skip-conflicts", Does: "leaves them as they are and mounts the rest"})
	}
	return needsDecision("mount.conflict", err, asked)
}

// mountPlanOptions says how the mount a plan is for was asked for.
type mountPlanOptions struct {
	// replace is true when the mount takes the place of the one that is
	// there, and false when it is added to it (--keep).
	replace bool
	force   bool
	skip    bool
}

// planMount lists what a mount of entries would do to the project, without
// doing it. blocked holds the paths the mount would have to ask about.
func planMount(projectRoot string, entries []mount.SourceEntry, options mountPlanOptions) (steps []planStep, shadows []mount.Shadow, blocked []string, err error) {
	resolved, shadows, err := mount.Resolve(entries)
	if err != nil {
		return nil, nil, nil, err
	}
	if err := mount.ValidateTargets(projectRoot, resolved); err != nil {
		return nil, nil, nil, err
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return nil, nil, nil, err
	}
	mounted := make(map[string]workspace.MountedStateEntry, len(state.Entries))
	for _, entry := range state.Entries {
		if !entry.Pending {
			mounted[runtime.NormalizeRegistryPath(entry.RelativePath)] = entry
		}
	}
	aside, err := setAsidePaths(projectRoot, state)
	if err != nil {
		return nil, nil, nil, err
	}

	// What a replacing mount finds in the way once the old mount is out.
	inTheWay := map[string]bool{}
	if options.replace {
		conflicts, err := unattendedConflicts(projectRoot, resolved, state)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, path := range conflicts {
			inTheWay[path] = true
		}
	}

	lm := linkmode.Detect()
	wanted := map[string]bool{}
	ask := func(entry mount.SourceEntry, what string) {
		switch {
		case options.force:
			steps = append(steps, planStep{Action: "replace", Path: entry.RelativePath, Source: entry.SourceName, Detail: what + "; it is kept and comes back on csaw unmount"})
		case options.skip:
			steps = append(steps, planStep{Action: "skip", Path: entry.RelativePath, Source: entry.SourceName, Detail: what + "; it is left as it is"})
		default:
			blocked = append(blocked, entry.RelativePath)
			steps = append(steps, planStep{Action: "ask", Path: entry.RelativePath, Source: entry.SourceName, Detail: what + "; --force mounts over it, --skip-conflicts leaves it"})
		}
	}
	for _, entry := range resolved {
		relPath := runtime.NormalizeRegistryPath(entry.RelativePath)
		wanted[relPath] = true
		// A mount that adds to what is there meets the other layer's file
		// at a path as the mount itself settles it: nobody is asked.
		layered := false
		if other, there := mounted[relPath]; there && !options.replace && other.Personal != entry.Personal && other.SourceName != entry.SourceName {
			hooks := other.IsMerge() || entry.MergeHooks
			switch {
			case entry.Personal && other.Protected:
				steps = append(steps, planStep{Action: "skip", Path: entry.RelativePath, Source: entry.SourceName, Detail: other.SourceName + " protects the file mounted there, and it stays"})
				continue
			case entry.Personal && hooks:
				steps = append(steps, planStep{Action: "skip", Path: entry.RelativePath, Source: entry.SourceName, Detail: "a hooks file holds one source's hooks at a time, and the ones from " + other.SourceName + " stay"})
				continue
			case !entry.Personal && !entry.Protected && !hooks:
				steps = append(steps, planStep{Action: "keep", Path: entry.RelativePath, Source: other.SourceName, Detail: "your personal file stays; the one from " + entry.SourceName + " is what the lock describes"})
				continue
			}
			layered = !hooks
		}
		if entry.MergeHooks {
			if entry.Content != "" {
				steps = append(steps, planStep{Action: "merge", Path: entry.RelativePath, Source: entry.SourceName, Detail: "hooks, beside any the file already has"})
			}
			continue
		}
		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return nil, nil, nil, err
		}
		if _, statErr := os.Lstat(targetPath); os.IsNotExist(statErr) {
			steps = append(steps, planStep{Action: "add", Path: entry.RelativePath, Source: entry.SourceName})
			continue
		}
		same := mount.SameAsEntry(targetPath, entry)
		prior, recorded := mounted[relPath]
		switch {
		case !recorded && same:
			steps = append(steps, planStep{Action: "keep", Path: entry.RelativePath, Source: entry.SourceName, Detail: "already holds this content"})
		case !recorded:
			ask(entry, "the project has a file of its own there")
		case same && !inTheWay[relPath]:
			steps = append(steps, planStep{Action: "keep", Path: entry.RelativePath, Source: entry.SourceName, Detail: "already mounted and up to date"})
		case inTheWay[relPath] && !aside[relPath]:
			ask(entry, "something csaw did not put there is at the path")
		case layered:
			detail := "over the one mounted from " + prior.SourceName + ", which the lock goes on describing"
			if !entry.Personal {
				detail = "in place of your personal file from " + prior.SourceName + ": " + entry.SourceName + " protects this path"
			}
			if !mountedEntryIntact(lm, targetPath, prior) {
				detail += "; what is there now is kept in " + runtime.StashDirName
			}
			steps = append(steps, planStep{Action: "replace", Path: entry.RelativePath, Source: entry.SourceName, Detail: detail})
		case !mountedEntryIntact(lm, targetPath, prior):
			ask(entry, "what is mounted there has been replaced by something else")
		case prior.SourceName != entry.SourceName && !options.replace:
			ask(entry, "it is mounted from "+prior.SourceName)
		case prior.SourceName != entry.SourceName:
			steps = append(steps, planStep{Action: "replace", Path: entry.RelativePath, Source: entry.SourceName, Detail: "in place of the one mounted from " + prior.SourceName})
		default:
			steps = append(steps, planStep{Action: "update", Path: entry.RelativePath, Source: entry.SourceName, Detail: "a copy you edited is kept in " + runtime.StashDirName + "/" + workspace.ModifiedDirName})
			if prior.IsCopy() {
				if hash, hashErr := workspace.FileSHA256(targetPath); hashErr == nil && hash == prior.ContentSHA256 {
					steps[len(steps)-1].Detail = "the source has a newer version"
				}
			} else {
				steps[len(steps)-1].Detail = "the source has a newer version"
			}
		}
	}
	if options.replace {
		var gone []string
		for relPath := range mounted {
			if !wanted[relPath] {
				gone = append(gone, relPath)
			}
		}
		sort.Strings(gone)
		for _, relPath := range gone {
			step := planStep{Action: "remove", Path: mounted[relPath].RelativePath, Source: mounted[relPath].SourceName}
			if aside[relPath] {
				step.Detail = "the project's own file comes back"
			}
			steps = append(steps, step)
		}
	}
	sort.Strings(blocked)
	return steps, shadows, blocked, nil
}

// showMountPlan ends the dry run of a mount: it prints the plan, and fails
// as the mount itself would where it would have to ask and nobody is there.
func showMountPlan(cmd *cobra.Command, projectRoot string, entries []mount.SourceEntry, options mountPlanOptions, skippable bool) error {
	steps, shadows, blocked, err := planMount(projectRoot, entries, options)
	if err != nil {
		return err
	}
	showPlan(cmd, steps, map[string]any{"shadowed": shadowDocs(shadows)})
	for _, note := range shadowNotes(shadows) {
		fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", note)
	}
	if len(blocked) > 0 && !isInteractive() {
		return mountConflict(inTheWayError(blocked, true), blocked, skippable)
	}
	return nil
}
