package main

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// profileAdditions lists the paths the mounted profiles would place now
// that the mount does not have, where the file is new in its source since
// the mount was made. csaw update refreshes what is mounted and adds
// nothing, so without this a file a teammate added to the profile never
// arrives and nothing says so.
//
// The mount record keeps the profiles and the tools, not the rest of what
// was asked for (--exclude, --kind, paths, files skipped as conflicts, a
// file unmounted by name). A file that was already in the source at the
// commit the mount came from, and is not mounted, was left out by one of
// those and is not listed. A source with no commit on record cannot be
// asked, and none of its files are listed. Nothing is fetched, and any
// failure lists nothing: this is advice, and the command goes on without
// it.
func profileAdditions(manager sources.Manager, paths runtime.Paths, state workspace.MountState) []string {
	if len(state.Profiles) == 0 || len(state.Entries) == 0 || len(state.Tools) == 0 {
		return nil
	}
	tools, err := mount.ToolsByName(state.Tools)
	if err != nil {
		return nil
	}
	var entries []mount.SourceEntry
	for _, profile := range state.Profiles {
		found, err := collectEntries(manager, paths, mount.Selection{Profile: profile}, true)
		if err != nil {
			continue
		}
		entries = append(entries, found...)
	}
	entries = mount.ExpandToolTargets(entries, tools)

	mounted := make(map[string]bool, len(state.Entries))
	for _, entry := range state.Entries {
		mounted[filepath.ToSlash(entry.RelativePath)] = true
	}
	ctx := context.Background()
	known := map[string]bool{} // source name: its recorded commit is in the checkout
	seen := map[string]bool{}
	var added []string
	for _, entry := range entries {
		path := filepath.ToSlash(entry.RelativePath)
		if entry.Generated || entry.MergeHooks || entry.FullPath == "" || mounted[path] || seen[path] {
			continue
		}
		recorded, ok := state.Source(entry.SourceName)
		if !ok || recorded.RefResolved == "" {
			continue
		}
		dir := filepath.Dir(entry.FullPath)
		has, asked := known[entry.SourceName]
		if !asked {
			_, err := manager.Git.Run(ctx, dir, "cat-file", "-e", recorded.RefResolved+"^{commit}")
			has = err == nil
			known[entry.SourceName] = has
		}
		if !has {
			continue
		}
		// "./name" is read from the directory git runs in.
		if _, err := manager.Git.Run(ctx, dir, "cat-file", "-e", recorded.RefResolved+":./"+filepath.Base(entry.FullPath)); err == nil {
			continue
		}
		seen[path] = true
		added = append(added, path)
	}
	sort.Strings(added)
	return added
}

// profileAdditionsNote says what profileAdditions found and which command
// brings it in.
func profileAdditionsNote(profiles []string, added []string) string {
	return additionsNote(profiles, added, "csaw update refreshes what is mounted and adds nothing")
}

// additionsNote is profileAdditionsNote for any command that leaves the
// set of mounted files as it is; did says so in that command's words.
func additionsNote(profiles []string, added []string, did string) string {
	if len(added) == 0 || len(profiles) == 0 {
		return ""
	}
	covered := "profile " + profiles[0] + " covers"
	if len(profiles) > 1 {
		covered = "the mounted profiles cover"
	}
	return fmt.Sprintf("%d new %s in the source that %s and this mount does not have: %s. %s; %s mounts the %s as %s now",
		len(added), pluralize("file", len(added)), covered, summarizePaths(added), did, mountAgain(profiles),
		pluralize("profile", len(profiles)), itOrThey(len(profiles)))
}

// mountAgain is the command that mounts the recorded profiles as their
// sources have them now.
func mountAgain(profiles []string) string {
	if len(profiles) == 0 {
		return "csaw use <profile>"
	}
	parts := []string{"csaw use " + profiles[0]}
	for _, profile := range profiles[1:] {
		parts = append(parts, "csaw use "+profile+" --keep")
	}
	return strings.Join(parts, ", then ")
}

func itOrThey(count int) string {
	if count == 1 {
		return "it is"
	}
	return "they are"
}

func itOrThem(count int) string {
	if count > 1 {
		return "them"
	}
	return "it"
}
