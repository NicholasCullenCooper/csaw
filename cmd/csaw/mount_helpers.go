package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/hooks"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/profiles"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/tui"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type promptConflictResolver struct {
	cmd      *cobra.Command
	forceAll bool
	skipAll  bool
	// setAside holds the paths whose originals the mount being replaced
	// had already moved aside. The user settled those when they were first
	// mounted over, so replacing the mount does not ask again.
	setAside map[string]bool
	// projectRoot is where the mount goes, for asking git which of the
	// files in the way it tracks.
	projectRoot string
	// noSkip is set by a command that has no --skip-conflicts to offer.
	noSkip bool
}

func (r promptConflictResolver) Resolve(conflict mount.Conflict) (mount.ConflictAction, error) {
	if r.forceAll {
		return mount.ConflictOverwrite, nil
	}
	if r.skipAll {
		return mount.ConflictSkip, nil
	}
	if r.setAside[runtime.NormalizeRegistryPath(conflict.RelativePath)] {
		return mount.ConflictOverwrite, nil
	}

	// Only for a file of the project's own: one csaw mounted, or the
	// user's edit of one, is not git's to show as the project's change.
	tracked := ""
	if conflict.MountedFrom == "" && !conflict.KeptAsEdit {
		tracked = gitTrackedNote(r.projectRoot, []string{conflict.RelativePath})
	}
	if !isInteractive() {
		return "", mountConflict(withNote(conflictError(conflict), tracked), []string{conflict.RelativePath}, !r.noSkip)
	}

	what, overwrite := describeConflict(conflict)
	reader := stdinLines()
	for {
		fmt.Fprint(r.cmd.OutOrStdout(), conflictQuestion(what, tracked, overwrite))
		answer, err := reader.ReadString('\n')
		if err != nil {
			return "", err
		}
		answer = strings.TrimSpace(strings.ToLower(answer))
		switch answer {
		case "o", "overwrite":
			return mount.ConflictOverwrite, nil
		case "s", "skip":
			return mount.ConflictSkip, nil
		case "d", "diff":
			diffCmd := exec.Command("git", "diff", "--no-index", "--", conflict.TargetPath, conflict.SourcePath)
			diffCmd.Stdout = r.cmd.OutOrStdout()
			diffCmd.Stderr = r.cmd.ErrOrStderr()
			if err := diffCmd.Run(); err != nil {
				var exitErr *exec.ExitError
				if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
					return "", err
				}
			}
		default:
			fmt.Fprintln(r.cmd.OutOrStdout(), "answer with overwrite, skip, or diff")
		}
	}
}

var (
	promptInput    *os.File
	promptInputBuf *bufio.Reader
)

// stdinLines returns one buffered reader over standard input for the whole
// run. A reader made per question reads ahead, and takes with it answers
// typed or pasted for the questions that follow.
func stdinLines() *bufio.Reader {
	if promptInputBuf == nil || promptInput != os.Stdin {
		promptInput, promptInputBuf = os.Stdin, bufio.NewReader(os.Stdin)
	}
	return promptInputBuf
}

// describeConflict says what is in the way and what mounting over it does
// with it. The three cases end differently, so they are worded differently:
// the project's own file comes back on unmount, another source's file is
// simply replaced, and a changed file is kept but does not come back.
func describeConflict(conflict mount.Conflict) (what string, overwrite string) {
	keptEdits := runtime.StashDirName + "/" + workspace.ModifiedDirName
	switch {
	case conflict.MountedFrom != "":
		return fmt.Sprintf("%s is already mounted from %s.", conflict.RelativePath, conflict.MountedFrom),
			fmt.Sprintf("the one from %s replaces it", conflict.SourceName)
	case conflict.KeptAsEdit:
		return fmt.Sprintf("%s holds something other than what csaw mounted there.", conflict.RelativePath),
			fmt.Sprintf("what is there is kept in %s", keptEdits)
	default:
		return fmt.Sprintf("%s is already here and csaw did not put it there.", conflict.RelativePath),
			fmt.Sprintf("yours is kept in %s and comes back on csaw unmount", runtime.StashDirName)
	}
}

// conflictError is what a mount with nobody to ask says about one file in
// the way.
func conflictError(conflict mount.Conflict) error {
	if conflict.MountedFrom == "" && !conflict.KeptAsEdit {
		return inTheWayError([]string{conflict.RelativePath}, false)
	}
	what, overwrite := describeConflict(conflict)
	return fmt.Errorf("%s Rerun with --force to mount over it (%s), or with --skip-conflicts to leave it as it is and mount the rest", what, overwrite)
}

// conflictQuestion is what an attended mount asks about one file in the way.
func conflictQuestion(what string, tracked string, overwrite string) string {
	if tracked != "" {
		what += " " + tracked + "."
	}
	return fmt.Sprintf("%s\n  [o]verwrite (%s)  [s]kip  [d]iff > ", what, overwrite)
}

// gitTrackedNote says which of the files in the way git tracks, and what
// mounting over one of those means. csaw hides what it mounts through git's
// exclude file, which does nothing for a tracked path. Someone choosing
// between mounting over a file and leaving it should hear that before they
// choose, most of all in a repository that is not theirs, where the change
// git then shows is one a careless commit would take with it. It returns
// nothing when git tracks none of them.
func gitTrackedNote(projectRoot string, paths []string) string {
	if projectRoot == "" {
		return ""
	}
	tracked := workspace.GitTracked(projectRoot, paths)
	if len(tracked) == 0 {
		return ""
	}
	if len(tracked) == 1 {
		return fmt.Sprintf("Git tracks %s, so csaw cannot hide a copy mounted over it: git status shows it as changed for as long as it is mounted", tracked[0])
	}
	return fmt.Sprintf("Git tracks %s, so csaw cannot hide copies mounted over them: git status shows them as changed for as long as they are mounted", summarizePaths(tracked))
}

// withNote adds a sentence to an error's message.
func withNote(err error, note string) error {
	if err == nil || note == "" {
		return err
	}
	return fmt.Errorf("%w. %s", err, note)
}

// reportNotRestored says which originals an unmount had to leave in the
// stash because their paths were taken.
func reportNotRestored(projectRoot string, result mount.Result) {
	for _, warning := range notRestoredWarnings(projectRoot, result) {
		output.Warnf("%s", warning)
	}
}

func notRestoredWarnings(projectRoot string, result mount.Result) []string {
	var warnings []string
	for _, path := range result.NotRestored {
		// An original that was a link is on record, not copied: there is
		// no file in the stash to point at.
		kept := "What was there before the mount was a link, and csaw has it on record"
		stashed := filepath.Join(workspace.StashDir(projectRoot), filepath.FromSlash(path))
		if info, err := os.Lstat(stashed); err == nil && info.Mode().IsRegular() {
			kept = "Your file is kept at " + runtime.StashDirName + "/" + path
		}
		warnings = append(warnings, fmt.Sprintf("could not put %s back: something csaw did not place is at that path now. %s. Move what is there, then run csaw unmount", path, kept))
	}
	return warnings
}

// partWayError adds, to the error of a mount that stopped after the mount
// before it had been removed to make room, that the earlier mount is gone.
// The engine's own error already says how many of the new files were
// placed; nothing said what had become of the old ones.
func partWayError(err error, result mount.Result, replacedEarlier bool) error {
	if err == nil || !replacedEarlier {
		return err
	}
	now := ""
	if result.Linked+result.AlreadyLinked == 0 {
		now = ", so nothing is mounted now"
	}
	return fmt.Errorf("%w\nThe mount that was here before had already been removed to make room for this one%s. Fix what stopped it and run the same command again", err, now)
}

// reportMountNotes says what a mount did that nobody was asked about: the
// files it left as they were, and the hooks it took out for another
// source's.
func reportMountNotes(result mount.Result) {
	for _, note := range mountNotes(result) {
		output.Warnf("%s", note)
	}
	// Not a fault, so not a warning: two sources had a file for one path
	// and priority settled it, as it is meant to. Said so that the file
	// that was left out is not a surprise later.
	for _, note := range shadowNotes(result.Shadowed) {
		output.Infof("%s", note)
	}
}

func mountNotes(result mount.Result) []string {
	var notes []string
	if len(result.SkippedPaths) > 0 {
		subject, them := "these paths were left as they are", "them"
		if len(result.SkippedPaths) == 1 {
			subject, them = "this path was left as it is", "it"
		}
		notes = append(notes, fmt.Sprintf("%s, because something else is there: %s. Run again with --force to mount over %s", subject, summarizePaths(result.SkippedPaths), them))
	}
	for _, bridge := range result.NotBridged {
		notes = append(notes, fmt.Sprintf("%s was not written: all it does is load %s, and the %s here is not the one from %s",
			bridge.RelativePath, bridge.Loads, bridge.Loads, bridge.SourceName))
	}
	for _, replaced := range result.ReplacedHooks {
		notes = append(notes, fmt.Sprintf("the hooks from %s in %s were taken out, and the hooks from %s put in. A hooks file holds one source's hooks at a time; to run both, keep them in one source's hooks/hooks.json",
			replaced.From, replaced.RelativePath, replaced.By))
	}
	return notes
}

// codexHooksNow returns the hooks Codex's file in the project holds. A
// command reads it before it changes anything and hands it to
// reportHookNotes, which says something only when they are different
// afterwards: mounting again takes csaw's hooks out and puts them back, and
// that is no change to anyone reading the file.
func codexHooksNow(projectRoot string) string {
	path, err := workspace.ProjectPath(projectRoot, hooks.Targets["codex"].Path)
	if err != nil {
		return ""
	}
	return hooks.Declared(path)
}

// reportHookNotes says what a tool does with hooks csaw has just put in its
// file that csaw cannot do for the user. before is codexHooksNow from
// before the command changed anything.
func reportHookNotes(projectRoot string, result mount.Result, before string) {
	for _, note := range codexHookNotes(projectRoot, result.MergedHooks, before) {
		output.Warnf("%s", note)
	}
}

// codexHookNotes is what to know when hooks went into Codex's file and the
// file now holds different hooks than it did. Codex runs a hook only once
// its user has trusted that hook as it now reads and where it now stands,
// and in a linked worktree it takes hook declarations from the main
// checkout. Both are read from Codex's source at rust-v0.174.0.
func codexHookNotes(projectRoot string, merged []string, before string) []string {
	file := hooks.Targets["codex"].Path
	found := false
	for _, path := range merged {
		if path == file {
			found = true
		}
	}
	if !found || codexHooksNow(projectRoot) == before {
		return nil
	}
	notes := []string{fmt.Sprintf("Codex runs a hook only after you trust it. The next time it starts here it asks you to review the hooks in %s that are new or changed", file)}
	if main, ok := workspace.MainWorktree(projectRoot); ok {
		notes = append(notes, fmt.Sprintf("this is a linked worktree, and Codex takes a worktree's hooks from the main checkout, %s, not from here. Mount there as well for Codex to run them", main))
	}
	return notes
}

// reportLinkedSkills says when the mount now in the project holds skills
// where Codex looks that Codex will not load: it passes over a skill whose
// SKILL.md is a link, and symlink mode makes links.
func reportLinkedSkills(projectRoot string) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return
	}
	if note := linkedSkillsNote(mount.SkillsCodexSkips(projectRoot, state)); note != "" {
		output.Warnf("%s", note)
	}
}

// recordedSourceRoots returns the directories a project's mount record may
// name a source file in: where each source registered on this machine is
// checked out (a pinned project's worktree is inside its source's), and
// where csaw sync keeps a checkout while it runs. The record travels with
// the project folder, so a command that reads a file the record names asks
// mount.CheckRecordedSource with these first.
func recordedSourceRoots(manager sources.Manager) ([]string, error) {
	cfg, err := manager.Load()
	if err != nil {
		return nil, err
	}
	roots := make([]string, 0, len(cfg.Sources)+1)
	for _, source := range cfg.Sources {
		roots = append(roots, source.CheckoutPath(manager.Paths))
	}
	// A sync reads a locked commit from a temporary checkout, and a sync
	// from a bundle reads the files the bundle was unpacked to.
	return append(roots, filepath.Join(manager.Paths.State, "sync"), bundlesDir(manager.Paths)), nil
}

// refuseForeignCheckouts stops a command that is about to read the named
// sources and write a lock from them when csaw's checkout of one is a clone
// of another repository than the source is registered as. The lock gives a
// source's registered URL beside the commit its checkout is at, and with
// such a checkout the two would describe different repositories.
func refuseForeignCheckouts(manager sources.Manager, names []string) error {
	for _, name := range names {
		source, err := manager.Get(name)
		if err != nil {
			continue
		}
		if foreign := manager.ForeignCheckout(context.Background(), source); foreign != nil {
			return foreign
		}
	}
	return nil
}

// refuseCheckoutBehindMount stops an update that would take the project's
// files backwards. An update copies from each source's checkout and writes
// the lock from where that checkout stands, which moves the project forward
// only when the checkout holds the commit the files came from. It may not:
// csaw sync mounts a locked commit without moving a checkout that has
// commits of its own, and what such a checkout has for a file can be the
// older version. A pinned source is left out, since the project chose its
// ref, and so is a mounted commit that is on no remote.
func refuseCheckoutBehindMount(manager sources.Manager, projectRoot string) error {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil || len(state.Entries) == 0 {
		return nil
	}
	ctx := context.Background()
	infos, err := lock.SourceInfos(ctx, manager.Git, manager.Paths, projectRoot)
	if err != nil {
		return err
	}
	pinState, err := pinning.Read(projectRoot)
	if err != nil {
		return err
	}
	for _, name := range state.UsedSources() {
		recorded, mounted := state.Source(name)
		info, known := infos[name]
		if !mounted || !known || info.Root == "" || recorded.RefResolved == "" || info.RefResolved == "" || recorded.RefResolved == info.RefResolved {
			continue
		}
		if _, pinned := pinning.Get(pinState, name); pinned {
			continue
		}
		if manager.LacksPublishedCommit(ctx, info.Root, recorded.RefResolved) {
			return &sources.BehindMountError{Source: name, Mounted: recorded.RefResolved, Checkout: info.RefResolved, Remount: mountAgain(state.Profiles)}
		}
	}
	return nil
}

// withWhatThisMachineHas finishes "all mounted files are already up to
// date" for a mount that follows a source on a remote. csaw update reads a
// source's checkout and fetches nothing, so up to date means up to date
// with that checkout: someone who has not run csaw pull is told so, in
// place of being left to think the remote has nothing new. A source that
// is a folder of the user's own has nothing to fetch, and a pinned one
// stays at its ref, so neither is spoken for.
func withWhatThisMachineHas(manager sources.Manager, projectRoot string) string {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return ""
	}
	infos, err := lock.SourceInfos(context.Background(), manager.Git, manager.Paths, projectRoot)
	if err != nil {
		return ""
	}
	pinState, err := pinning.Read(projectRoot)
	if err != nil {
		return ""
	}
	for _, name := range state.UsedSources() {
		if _, pinned := pinning.Get(pinState, name); pinned {
			continue
		}
		if infos[name].URL != "" {
			return " with their sources as this machine has them; csaw pull fetches newer versions"
		}
	}
	return ""
}

// refuseForeignRecord is mount.CheckRecordedSource for one record, for a
// command that reads the file the record names and has nothing else to ask
// the sources for. A file that is not there is not read, and is left for
// the command to report.
func refuseForeignRecord(entry workspace.MountedStateEntry) error {
	if entry.SourcePath == "" {
		return nil
	}
	if _, err := os.Lstat(entry.SourcePath); err != nil {
		return nil
	}
	manager, err := newSourcesManager()
	if err != nil {
		return err
	}
	roots, err := recordedSourceRoots(manager)
	if err != nil {
		return err
	}
	return mount.CheckRecordedSource(roots, entry.RelativePath, entry.SourcePath)
}

// reportDeepSkills says when the mount now in the project holds skills
// where Claude Code looks that Claude Code will not load: it takes a skill
// from the top of a folder in .claude/skills, and a source that sorts its
// skills into folders puts them one further down.
func reportDeepSkills(projectRoot string) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return
	}
	if note := deepSkillsNote(mount.SkillsClaudeSkips(projectRoot, state)); note != "" {
		output.Warnf("%s", note)
	}
}

// deepSkillsNote is the note for the skill folders named, or "" for none.
func deepSkillsNote(folders []string) string {
	if len(folders) == 0 {
		return ""
	}
	subject, they := fmt.Sprintf("these %d skills", len(folders)), "these sit"
	if len(folders) == 1 {
		subject, they = "this skill", "this one sits"
	}
	return fmt.Sprintf("Claude Code will not load %s: %s. It takes a skill only from .claude/skills/<name>/SKILL.md, and %s further down. In the source, give each skill its own folder directly under skills/",
		subject, summarizePaths(folders), they)
}

// linkedSkillsNote is the note for the skills named, or "" for none.
func linkedSkillsNote(names []string) string {
	if len(names) == 0 {
		return ""
	}
	subject := fmt.Sprintf("these %d skills", len(names))
	if len(names) == 1 {
		subject = "this skill"
	}
	return fmt.Sprintf("Codex will not load %s: %s. It passes over a skill whose SKILL.md is a link, which is what symlink mode places. For Codex, mount again with --mode copy, which places real files",
		subject, summarizePaths(names))
}

// nothingNewLine is what a mount says when it placed no file. It returns
// "" when files were placed.
func nothingNewLine(result mount.Result) string {
	switch {
	case result.Linked > 0:
		return ""
	case result.Skipped > 0 && result.AlreadyLinked > 0:
		return fmt.Sprintf("nothing new was mounted: %d %s left as %s, and the rest were already mounted",
			result.Skipped, pluralize("file", result.Skipped)+wasWere(result.Skipped), itIsTheyAre(result.Skipped))
	case result.Skipped > 0:
		return fmt.Sprintf("nothing was mounted: %d %s left as %s",
			result.Skipped, pluralize("file", result.Skipped)+wasWere(result.Skipped), itIsTheyAre(result.Skipped))
	case result.AlreadyLinked > 0:
		return "all requested files were already mounted"
	}
	return ""
}

func wasWere(count int) string {
	if count == 1 {
		return " was"
	}
	return " were"
}

func itIsTheyAre(count int) string {
	if count == 1 {
		return "it is"
	}
	return "they are"
}

// reportUnrecordedStash says so when the stash folder holds files csaw has
// no record of. csaw neither restores nor deletes such a file, so without
// this nobody would know it was there.
func reportUnrecordedStash(projectRoot string) {
	if warning := unrecordedStashWarning(projectRoot); warning != "" {
		output.Warnf("%s", warning)
	}
}

// reportKeptEdits says, once an unmount has left nothing mounted, which
// edited files csaw set aside earlier are still in the project. They are
// all it leaves behind, and no other line of unmount's mentions them. The
// ones this unmount kept have just been named, so they are not said twice.
func reportKeptEdits(projectRoot string, result mount.Result) {
	if note := keptEditsNote(projectRoot, result); note != "" {
		output.Warnf("%s", note)
	}
}

func keptEditsNote(projectRoot string, result mount.Result) string {
	if state, err := workspace.ReadMountState(projectRoot); err != nil || len(state.Entries) > 0 {
		return ""
	}
	kept, err := workspace.KeptEdits(projectRoot)
	if err != nil || len(kept) <= len(result.KeptModified) {
		return ""
	}
	they, them := "They stay", "them"
	if len(kept) == 1 {
		they, them = "It stays", "it"
	}
	return fmt.Sprintf("%s/%s still holds %d edited %s csaw kept for you (%s). %s until you move or delete %s",
		runtime.StashDirName, workspace.ModifiedDirName, len(kept), pluralize("file", len(kept)), summarizePaths(kept), they, them)
}

func unrecordedStashWarning(projectRoot string) string {
	unrecorded, err := workspace.UnrecordedStashFiles(workspace.FileStateStore{}, projectRoot)
	if err != nil || len(unrecorded) == 0 {
		return ""
	}
	it, is := "them", "any is"
	if len(unrecorded) == 1 {
		it, is = "it", "it is"
	}
	return fmt.Sprintf("%s holds %d %s csaw has no record of (%s). csaw did not put %s back and will not delete %s. If %s a file of yours, move it back by hand",
		runtime.StashDirName, len(unrecorded), pluralize("file", len(unrecorded)), summarizePaths(unrecorded), it, it, is)
}

func preflightAutoUnmountConflicts(projectRoot string, entries []mount.SourceEntry, currentState workspace.MountState, forceAll bool, skipAll bool) error {
	if forceAll || skipAll || isInteractive() {
		return nil
	}
	conflicts, err := unattendedConflicts(projectRoot, entries, currentState)
	if err != nil || len(conflicts) == 0 {
		return err
	}
	return mountConflict(withNote(inTheWayError(conflicts, true), gitTrackedNote(projectRoot, conflicts)), conflicts, true)
}

// noteGitTrackedMounts says so when git tracks files csaw has just mounted
// over. csaw hides what it mounts through git's exclude file, which does
// nothing for a tracked path, so without this the first the user hears of
// it is a change in git status they did not make. Hook merges are left
// out: those go into a file that is the user's own to track.
func noteGitTrackedMounts(cmd *cobra.Command, projectRoot string, state workspace.MountState) {
	var placed []string
	for _, entry := range state.Entries {
		if entry.IsMerge() || entry.RelativePath == "" {
			continue
		}
		placed = append(placed, entry.RelativePath)
	}
	tracked := workspace.GitTracked(projectRoot, placed)
	if len(tracked) == 0 {
		return
	}
	it, copyWord := "them", "a mounted copy"
	if len(tracked) == 1 {
		it, copyWord = "it", "the mounted copy"
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s git tracks %d %s csaw mounted over (%s). csaw can't hide a tracked file, so git shows a change whenever %s differs from the commit. If this project now takes %s from the source, stop tracking %s: git rm --cached <path>, then commit\n",
		output.SymbolWarn, len(tracked), pluralize("file", len(tracked)), summarizePaths(tracked), copyWord, it, it)
}

// inTheWayError is what an unattended mount says when it would have to ask
// about files it did not place. untouched is true when the check ran before
// anything was written.
func inTheWayError(paths []string, untouched bool) error {
	subject, over, kept, left := "these paths hold", "them", "the originals are kept in %s and come back", "them as they are"
	if len(paths) == 1 {
		subject, over, kept, left = "this path holds", "it", "the original is kept in %s and comes back", "it as it is"
	}
	nothing := ""
	if untouched {
		nothing = " Nothing was changed."
	}
	return fmt.Errorf("%s something csaw did not put there: %s.%s Rerun with --force to mount over %s ("+kept+" on csaw unmount), or with --skip-conflicts to leave %s and mount the rest",
		subject, strings.Join(paths, ", "), nothing, over, runtime.StashDirName, left)
}

// setAsidePaths lists the mounted paths whose originals csaw has already
// moved aside in this project. Replacing the mount keeps them aside: the
// original goes back only when the path is no longer mounted.
func setAsidePaths(projectRoot string, state workspace.MountState) (map[string]bool, error) {
	manifest, err := workspace.FileStateStore{}.ReadManifest(projectRoot)
	if err != nil {
		return nil, err
	}
	paths := map[string]bool{}
	for _, entry := range state.Entries {
		rel := runtime.NormalizeRegistryPath(entry.RelativePath)
		if _, ok := manifest[rel]; ok {
			paths[rel] = true
		} else if _, ok := manifest[entry.RelativePath]; ok {
			paths[rel] = true
		}
	}
	return paths, nil
}

// unattendedConflicts lists the project paths where replacing the current
// mount with entries would need a decision from the user: a file csaw did
// not put there, or a mounted path that now holds something else. Two
// things need no decision. A file that already holds exactly what would be
// mounted is set aside and comes back on unmount. And an original the
// current mount already moved aside stays aside while its path is still
// mounted: the user settled that the first time.
func unattendedConflicts(projectRoot string, entries []mount.SourceEntry, currentState workspace.MountState) ([]string, error) {

	mounted := make(map[string]workspace.MountedStateEntry, len(currentState.Entries))
	for _, entry := range currentState.Entries {
		mounted[runtime.NormalizeRegistryPath(entry.RelativePath)] = entry
	}

	aside, err := setAsidePaths(projectRoot, currentState)
	if err != nil {
		return nil, err
	}

	lm := linkmode.Detect()
	conflicts := map[string]bool{}
	for _, entry := range entries {
		if entry.MergeHooks || entry.RelativePath == "" {
			continue // merges and note-only entries never conflict with files
		}
		relPath := runtime.NormalizeRegistryPath(entry.RelativePath)
		if _, ok := mounted[relPath]; !ok {
			// The file at this path may be a mounted one under another
			// spelling. Removing the old mount takes csaw's copy away;
			// if an original was set aside there it comes back under
			// the old name and is in the way of the new one.
			if other, ok := sameFileOtherSpelling(projectRoot, relPath, mounted); ok {
				if aside[other] {
					conflicts[relPath] = true
				}
				continue
			}
		}
		if mountedEntry, ok := mounted[relPath]; ok {
			targetPath := filepath.Join(projectRoot, filepath.FromSlash(relPath))
			if _, err := os.Lstat(targetPath); err == nil {
				if !mountedEntryIntact(lm, targetPath, mountedEntry) {
					conflicts[relPath] = true
					continue
				}
			} else if !os.IsNotExist(err) {
				return nil, err
			}
			continue
		}

		targetPath := filepath.Join(projectRoot, filepath.FromSlash(relPath))
		if _, err := os.Lstat(targetPath); err == nil {
			if !mount.SameAsEntry(targetPath, entry) {
				conflicts[relPath] = true
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}

	paths := make([]string, 0, len(conflicts))
	for path := range conflicts {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths, nil
}

// mountedEntryIntact reports whether a previously mounted path still holds
// what csaw put there: the expected link, or for generated files the same
// bytes. A generated file the user edited is preserved by unmount rather
// than treated as a conflict.
func mountedEntryIntact(lm linkmode.Mode, targetPath string, entry workspace.MountedStateEntry) bool {
	if entry.IsMerge() {
		return true // user groups may coexist; Apply re-merges what is missing
	}
	if !entry.IsCopy() && mount.IsMountedLink(lm, targetPath, entry.SourcePath) {
		return true
	}
	// A plain file is csaw's copy, edited or not, or what an editor left
	// when it saved over csaw's link. Unmount keeps it if it changed.
	info, err := os.Lstat(targetPath)
	return err == nil && info.Mode().IsRegular()
}

// sameFileOtherSpelling returns the mounted path that names the same file
// on disk as relPath while being spelled differently, which happens on a
// disk that ignores case when a source renames rules/R1.md to rules/r1.md.
func sameFileOtherSpelling(projectRoot string, relPath string, mounted map[string]workspace.MountedStateEntry) (string, bool) {
	info, err := os.Lstat(filepath.Join(projectRoot, filepath.FromSlash(relPath)))
	if err != nil {
		return "", false
	}
	for other := range mounted {
		if other == relPath || !strings.EqualFold(other, relPath) {
			continue
		}
		otherInfo, err := os.Lstat(filepath.Join(projectRoot, filepath.FromSlash(other)))
		if err == nil && os.SameFile(info, otherInfo) {
			return other, true
		}
	}
	return "", false
}

func collectMountEntries(manager sources.Manager, paths runtime.Paths, selection mount.Selection) ([]mount.SourceEntry, error) {
	return collectEntries(manager, paths, selection, false)
}

// collectEntries lists the source files a selection covers. A mount checks
// each pinned source out at its pin first, which fetches. With asTheyStand
// nothing is fetched, moved, or printed: a pinned source is read from the
// worktree it already has, and one with no worktree is left out. That is
// for a command that only wants to know what a mount would cover now.
func collectEntries(manager sources.Manager, paths runtime.Paths, selection mount.Selection, asTheyStand bool) ([]mount.SourceEntry, error) {
	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return nil, err
	}

	// A mount is the start of a lock, and the lock gives each source's URL
	// beside its commit. A checkout cloned from somewhere else (a URL
	// changed by hand in the configuration, a folder left by another
	// source of the name) would make that pair false.
	if !asTheyStand {
		names := make([]string, 0, len(catalog))
		for _, entry := range catalog {
			names = append(names, entry.Name)
		}
		if err := refuseForeignCheckouts(manager, names); err != nil {
			return nil, err
		}
	}

	// Resolve pinned sources to worktree paths
	projectRoot, _ := runtime.FindRepoRoot(".")
	if projectRoot != "" {
		// A pin is the project's word on which version it wants. If the
		// pins cannot be read, mounting the default branch in its place
		// would give other content without saying so.
		pinState, err := pinning.Read(projectRoot)
		if err != nil {
			return nil, err
		}
		standing := catalog[:0:0]
		for i, entry := range catalog {
			ref, ok := pinning.Get(pinState, entry.Name)
			if !ok || entry.Kind != sources.KindRemote {
				standing = append(standing, entry)
				continue
			}
			source, err := manager.Get(entry.Name)
			if err != nil {
				standing = append(standing, entry)
				continue
			}
			if asTheyStand {
				worktreePath := manager.WorktreePath(source, projectRoot)
				if _, err := os.Stat(worktreePath); err == nil {
					entry.Root = worktreePath
					standing = append(standing, entry)
				}
				continue
			}
			worktreePath, err := manager.WorktreeCheckout(context.Background(), source, ref, projectRoot)
			if err != nil {
				return nil, fmt.Errorf("pin %s@%s: %w", entry.Name, ref, err)
			}
			catalog[i].Root = worktreePath
		}
		if asTheyStand {
			catalog = standing
		}
	}

	// Always build resolver so we can read policies (protected paths)
	resolver, err := profiles.NewCatalogResolver(paths, catalog)
	if err != nil {
		return nil, err
	}
	if !asTheyStand {
		warnAboutProfiles(resolver)
	}
	protectedPaths := resolver.ProtectedPaths()

	if selection.Profile != "" {
		profile, err := resolver.Resolve(selection.Profile)
		if err != nil {
			return nil, unknownBecauseUnreadable(manager, selection.Profile, err)
		}
		selection.IncludePatterns = append(append([]string(nil), profile.Include...), selection.IncludePatterns...)
		selection.ExcludePatterns = append(append([]string(nil), profile.Exclude...), selection.ExcludePatterns...)
		selection.IncludeIgnored = selection.IncludeIgnored || profile.IncludeIgnored
		selection.IncludeExperimental = selection.IncludeExperimental || profile.IncludeExperimental
	}

	var entries []mount.SourceEntry
	for _, source := range catalog {
		sourceEntries, err := mount.EnumerateSourceEntries(source)
		if err != nil {
			return nil, err
		}
		if !selection.IncludeIgnored {
			patterns, err := mount.ReadIgnorePatterns(source.Root)
			if err != nil {
				return nil, err
			}
			sourceEntries, err = mount.ApplyIgnore(sourceEntries, patterns)
			if err != nil {
				return nil, err
			}
		}
		if !selection.IncludeExperimental {
			sourceEntries, _ = mount.FilterExperimental(sourceEntries)
		}
		// Mark protected entries
		for i := range sourceEntries {
			if protectedPaths[sourceEntries[i].QualifiedPath] {
				sourceEntries[i].Protected = true
			}
		}
		entries = append(entries, sourceEntries...)
	}

	return mount.FilterSourceEntries(entries, selection)
}

func findNamedSource(manager sources.Manager, name string) (sources.Source, error) {
	return manager.Get(name)
}

func targetProjectRoot() (string, error) {
	projectRoot, err := runtime.FindRepoRoot(".")
	if err == nil {
		return projectRoot, nil
	}
	return os.Getwd()
}

// holdMounts makes this the only csaw command changing mounts in the
// project's repository, in this checkout and its other worktrees, until
// the returned function is called. Every command that writes the mount
// state, the pins, the lock, or git's exclude file calls it first and
// keeps it to the end; a command that only reads does not. One that finds
// another at work waits for it and says so.
func holdMounts(cmd *cobra.Command, projectRoot string) (func(), error) {
	release, err := workspace.HoldRepository(projectRoot, func() {
		fmt.Fprintln(cmd.ErrOrStderr(), "waiting for another csaw command in this repository to finish")
	})
	if err != nil {
		return release, err
	}

	// First thing under the hold: entries an earlier release wrote as a
	// bare name, which git reads as that name in every folder. Done before
	// the command's own work so it is said once, whatever the command goes
	// on to rewrite.
	if anchored, err := workspace.AnchorExclusions(projectRoot); err == nil {
		// csaw's own stash folder is only ever at the root; its line is
		// rewritten with the rest and not worth a word.
		var files []string
		for _, name := range anchored {
			if name != runtime.StashDirName {
				files = append(files, name)
			}
		}
		if len(files) > 0 {
			output.Infof("git's exclude file hid %s in every folder, where csaw meant the %s at the project root; it now hides only %s. A file of the same name in a subfolder shows in git status again",
				strings.Join(files, ", "), pluralFiles(len(files)), pluralThose(len(files)))
		}
	}

	return func() {
		// Last thing under the hold: entries that a worktree left behind
		// when it was removed with files mounted.
		if dropped, err := workspace.DropUnusedExclusions(projectRoot); err == nil && len(dropped) > 0 {
			shown := dropped
			more := ""
			if len(shown) > 3 {
				more = fmt.Sprintf(", and %d more", len(shown)-3)
				shown = shown[:3]
			}
			output.Infof("cleared %d %s from git's exclude file that no checkout of this repository uses any longer (%s%s)",
				len(dropped), pluralEntries(len(dropped)), strings.Join(shown, ", "), more)
		}
		release()
	}, nil
}

func pluralFiles(count int) string {
	if count == 1 {
		return "one"
	}
	return "ones"
}

func pluralThose(count int) string {
	if count == 1 {
		return "that one"
	}
	return "those"
}

func pluralEntries(count int) string {
	if count == 1 {
		return "entry"
	}
	return "entries"
}

var (
	saidMu sync.Mutex
	said   = map[string]bool{}
)

// warnAboutProfiles says what the sources' csaw.yml files hold that csaw
// does not read: a misspelled field is ignored like one a later csaw
// added, and only the first is what its author meant. A command can build
// more than one resolver, so each warning is printed once.
func warnAboutProfiles(resolver *profiles.CatalogResolver) {
	for _, warning := range resolver.Warnings() {
		saidMu.Lock()
		seen := said[warning]
		said[warning] = true
		saidMu.Unlock()
		if !seen {
			output.Warnf("%s", warning)
		}
	}
}

// refuseLockToLeaveAlone stops a command that would change the mount, and
// with it the lock, in a project whose lock csaw must not write over: one
// a newer csaw wrote, or one git left with both sides of a merge in it.
// This csaw cannot tell what such a lock asks for, so it neither mounts
// beside it nor writes over it. csaw unmount does not call this: taking a
// mount out must always work, and it leaves such a lock as it is.
//
// A lock that cannot be read for any other reason (edited into something
// that is not a lock, replaced by a link) is not refused here: csaw use is
// how such a lock is written again, and writeLock says when it does that.
func refuseLockToLeaveAlone(projectRoot string) error {
	if _, _, err := lock.Read(projectRoot); lock.IsNewer(err) || lock.IsConflict(err) {
		return err
	}
	return nil
}

// requirePins stops a command that would change the mount before it changes
// anything, when the project has a pins file that cannot be read. What it
// would write next (the files, the mount record, the lock) depends on the
// pins, and finding that out half-way leaves the three out of step. csaw
// unmount does not call this: taking a mount out must always work.
func requirePins(projectRoot string) error {
	_, err := pinning.Read(projectRoot)
	return err
}

// guardProjectState runs before every command that could act on the
// project in the current directory.
func guardProjectState(cmd *cobra.Command) error {
	switch cmd.Name() {
	case "version", "help", "completion", cobra.ShellCompRequestCmd, cobra.ShellCompNoDescRequestCmd:
		return nil
	}
	projectRoot, err := runtime.FindRepoRoot(".")
	if err != nil {
		return nil
	}
	return refuseTrackedLocalState(projectRoot)
}

// refuseTrackedLocalState stops csaw acting on a .csaw-stash directory that
// git tracks. That directory is csaw's record of what it did on one
// machine: which files it placed, what it moved aside, where the sources
// are. csaw removes, rewrites, and restores files by it, so a copy that
// arrived with a checkout (someone ran git add -f, by mistake or not) must
// not be obeyed. csaw hides the directory from git; only a deliberate add
// gets it tracked.
//
// What counts is the directory csaw would open, not the name git has for
// it. A filesystem that ignores case opens ".CSAW-STASH" as .csaw-stash,
// and one that folds Unicode opens ".cſaw-stash" (with a long s) as it
// too. So a tracked name is refused when it matches without regard to
// case, and also when what it names on this disk is the stash directory
// itself, whatever it is called.
func refuseTrackedLocalState(projectRoot string) error {
	out, err := git.ExecGit{}.Run(context.Background(), projectRoot, "ls-files", "-z")
	if err != nil {
		return nil // not a git checkout, or no git: nothing arrived through git
	}

	stashPath := filepath.Join(projectRoot, runtime.StashDirName)
	stashItself, itselfErr := os.Lstat(stashPath)
	stashTarget, targetErr := os.Stat(stashPath)
	isStash := func(name string) bool {
		if strings.EqualFold(name, runtime.StashDirName) {
			return true
		}
		path := filepath.Join(projectRoot, name)
		if info, err := os.Lstat(path); err == nil && itselfErr == nil && os.SameFile(info, stashItself) {
			return true
		}
		// The same directory reached another way: the stash is a link
		// to a tracked directory, or the other way round.
		info, err := os.Stat(path)
		return err == nil && targetErr == nil && os.SameFile(info, stashTarget)
	}

	var tracked []string
	trackedAs := runtime.StashDirName
	checked := map[string]bool{}
	for _, path := range strings.Split(out, "\x00") {
		if path == "" {
			continue
		}
		top, _, _ := strings.Cut(path, "/")
		match, seen := checked[top]
		if !seen {
			match = isStash(top)
			checked[top] = match
		}
		if match {
			tracked = append(tracked, path)
			trackedAs = top
		}
	}
	if len(tracked) == 0 {
		return nil
	}

	named := runtime.StashDirName
	if trackedAs != runtime.StashDirName {
		named = fmt.Sprintf("%s under the name %s", runtime.StashDirName, trackedAs)
	}
	return fmt.Errorf("git tracks %s in this project (%s). It is csaw's record of one machine's mount, and csaw does not act on one that came with the checkout. If you committed it by mistake, untrack it: git rm -r --cached %s. If it came from someone else's branch, delete the directory, then mount again",
		named, summarizePaths(tracked), trackedAs)
}

// recordProvenance stamps the mount state with where each named source
// stands now, and returns the updated state. Call it right after csaw wrote
// or refreshed files from those sources, while "now" still describes the
// bytes in the project. Sources not named keep what was recorded for them;
// a source with no record yet gets one either way.
func recordProvenance(manager sources.Manager, paths runtime.Paths, projectRoot string, names []string) (workspace.MountState, error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil || len(state.Entries) == 0 {
		return state, err
	}
	infos, err := lock.SourceInfos(context.Background(), manager.Git, paths, projectRoot)
	if err != nil {
		return state, err
	}
	refresh := make(map[string]bool, len(names))
	for _, name := range names {
		refresh[name] = true
	}
	for _, name := range state.UsedSources() {
		if _, recorded := state.Source(name); recorded && !refresh[name] {
			continue
		}
		state = workspace.SetMountedSource(state, lock.Provenance(name, infos[name]))
	}
	state = workspace.PruneSources(state)
	return state, workspace.WriteMountState(projectRoot, state)
}

// committedLockTools returns the tools named by the project's lock when git
// tracks that lock. An uncommitted lock is private to this machine and says
// nothing about what the project wants.
func committedLockTools(manager sources.Manager, projectRoot string) ([]mount.ToolSpec, bool) {
	locked, found, err := lock.Read(projectRoot)
	if err != nil || !found || len(locked.Tools) == 0 {
		return nil, false
	}
	if tracked, err := lock.Tracked(context.Background(), manager.Git, projectRoot); err != nil || !tracked {
		return nil, false
	}
	tools, err := mount.ToolsByName(locked.Tools)
	if err != nil {
		return nil, false
	}
	return tools, true
}

func sameTools(left []mount.ToolSpec, right []mount.ToolSpec) bool {
	return strings.Join(mount.ToolNames(left), ",") == strings.Join(mount.ToolNames(right), ",")
}

func pickProfile(manager sources.Manager, paths runtime.Paths) (string, error) {
	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return "", err
	}

	resolver, err := profiles.NewCatalogResolver(paths, catalog)
	if err != nil {
		return "", err
	}
	if !isInteractive() {
		// Nobody to ask, so the question goes back as data: every profile
		// there is to choose from, as the argument that chooses it.
		asked := decision{Question: "Which profile should be mounted?"}
		if all, err := resolver.All(); err == nil {
			for _, name := range profiles.SortedNames(all) {
				does := "mounts " + name
				if all[name].Description != "" {
					does += ": " + all[name].Description
				}
				asked.Options = append(asked.Options, decisionOption{Flag: name, Does: does})
			}
		}
		return "", needsDecision("mount.profile_needed", errors.New("no profile specified; name one (csaw profile list shows them) or run interactively"), asked)
	}

	allProfiles, err := resolver.All()
	if err != nil {
		return "", err
	}

	if len(allProfiles) == 0 {
		return "", errors.New("no profiles found in any configured source")
	}

	items := make([]tui.PickerItem, 0, len(allProfiles))
	for _, name := range profiles.SortedNames(allProfiles) {
		p := allProfiles[name]
		detail := fmt.Sprintf("%d includes", len(p.Include))
		if len(p.Exclude) > 0 {
			detail += fmt.Sprintf(", %d excludes", len(p.Exclude))
		}
		items = append(items, tui.PickerItem{
			Name:        name,
			Description: p.Description,
			Detail:      detail,
		})
	}

	result, err := tui.RunPicker(items, "Select a profile")
	if err != nil {
		return "", err
	}

	if result.Aborted {
		output.Muted("cancelled")
		return "", nil
	}

	return result.Selected, nil
}

// buildLock describes the given mount state as a lock file, resolving each
// source's checkout commit.
func buildLock(manager sources.Manager, paths runtime.Paths, projectRoot string, state workspace.MountState) (lock.File, error) {
	infos, err := lock.SourceInfos(context.Background(), manager.Git, paths, projectRoot)
	if err != nil {
		return lock.File{}, err
	}
	return lock.FromState(state, infos)
}

// writeLock records the current mount in .csaw/lock.yml, hidden from git
// unless the project already tracks it. A failure to write the lock is
// reported but does not undo a mount that already succeeded.
func writeLock(manager sources.Manager, paths runtime.Paths, projectRoot string, state workspace.MountState) {
	if len(state.Entries) == 0 {
		return
	}
	// Nothing but personal files is mounted, and a lock says nothing about
	// those. One the project has committed stays as its team wrote it. One
	// it has not describes a mount that is gone, and goes with it.
	if len(state.LockView().Entries) == 0 {
		if _, err := lock.RemoveUntracked(context.Background(), manager.Git, projectRoot); err != nil {
			output.Warnf("could not remove %s: %v", lock.RelPath, err)
		}
		return
	}
	// A lock that is there and cannot be read is written again from this
	// mount. Whatever it said is gone with that, the tools the team chose
	// included, so the person is told rather than left to find out from a
	// teammate.
	_, _, unreadable := lock.Read(projectRoot)
	file, err := buildLock(manager, paths, projectRoot, state)
	if err == nil {
		file = keepLockedProfiles(projectRoot, state, file)
		err = lock.Save(context.Background(), manager.Git, projectRoot, file)
	}
	if err != nil {
		output.Warnf("could not write %s: %v", filepath.ToSlash(filepath.Join(lock.DirName, lock.FileName)), err)
		return
	}
	if unreadable != nil {
		output.Warnf("%s could not be read, so it was written again from this mount (for %s): %v. If the lock is committed, compare it with the last good one before committing: git diff %s", lock.RelPath, strings.Join(file.Tools, ", "), unreadable, lock.RelPath)
	}
	for _, warning := range sharedLockWarnings(manager, projectRoot, file) {
		output.Warnf("%s", warning)
	}
}

// keepLockedProfiles leaves the profiles a lock names as they are when the
// mount was made through a personal profile and holds, of the other
// sources' files, exactly what the lock describes. A personal profile that
// builds on the team's is not named in the lock, and it cannot say which of
// the team's it stands for; without this, mounting it would take the
// team's profile names out of a lock nothing else in it had changed.
func keepLockedProfiles(projectRoot string, state workspace.MountState, file lock.File) lock.File {
	if len(state.PersonalProfiles) == 0 {
		return file
	}
	existing, found, err := lock.Read(projectRoot)
	if err != nil || !found {
		return file
	}
	same := file
	same.Profiles = existing.Profiles
	if lock.Equivalent(existing, same) {
		return same
	}
	return file
}

// personalProfile reports whether name is a profile of a source this
// machine marks personal: one given with its source ("me/extras"), or the
// short form of the only profile of that name.
func personalProfile(manager sources.Manager, paths runtime.Paths, name string) bool {
	cfg, err := manager.Load()
	if err != nil || name == "" {
		return false
	}
	personal := map[string]bool{}
	for _, source := range cfg.Sources {
		if source.Personal {
			personal[source.Name] = true
		}
	}
	if len(personal) == 0 {
		return false
	}
	if source, _, qualified := strings.Cut(name, "/"); qualified {
		return personal[source]
	}
	catalog, err := manager.ExistingCatalog()
	if err != nil {
		return false
	}
	resolver, err := profiles.NewCatalogResolver(paths, catalog)
	if err != nil {
		return false
	}
	all, err := resolver.All()
	if err != nil {
		return false
	}
	if _, own := all[name]; own {
		return false // a profile in csaw's own home, which has no source
	}
	owner, matches := "", 0
	for candidate := range all {
		if strings.HasSuffix(candidate, "/"+name) {
			owner, _, _ = strings.Cut(candidate, "/")
			matches++
		}
	}
	return matches == 1 && personal[owner]
}

// sharedLockWarnings says what would stop a teammate reproducing a lock
// the project has committed: a source nobody else can fetch, source files
// that were never committed, or a commit that was never pushed. An
// uncommitted lock is private, and none of this matters for it.
func sharedLockWarnings(manager sources.Manager, projectRoot string, file lock.File) []string {
	ctx := context.Background()
	if tracked, err := lock.Tracked(ctx, manager.Git, projectRoot); err != nil || !tracked {
		return nil
	}
	used := make(map[string][]string, len(file.Sources))
	for _, entry := range file.Entries {
		if entry.SourcePath != "" {
			used[entry.Source] = append(used[entry.Source], entry.SourcePath)
		}
	}
	var warnings []string
	for _, locked := range file.Sources {
		source, err := manager.Get(locked.Name)
		if err != nil {
			continue
		}
		if locked.URL == "" {
			warnings = append(warnings, fmt.Sprintf("the committed lock uses source %s, which has no remote URL, so teammates cannot fetch it", locked.Name))
			continue
		}
		checkout := source.CheckoutPath(manager.Paths)
		if converted := manager.ConvertedLineEndings(ctx, checkout, used[locked.Name]); len(converted) > 0 {
			warnings = append(warnings, fmt.Sprintf("source %s is checked out with Windows line endings (%s), so the committed lock records content other machines will not get from the same commit. Turn the conversion off in that checkout (git config core.autocrlf false) and check its files out again, or register the source by URL so csaw makes its own clone; then csaw update and commit the lock", locked.Name, summarizePaths(converted)))
			continue
		}
		if dirty, err := manager.DirtyFiles(ctx, locked.Name); err == nil && len(dirty) > 0 {
			warnings = append(warnings, fmt.Sprintf("source %s has uncommitted changes, so the committed lock records content its commit does not have; run csaw push %s, then csaw update, before committing the lock", locked.Name, locked.Name))
			continue
		}
		if locked.RefResolved != "" && !manager.CommitPublished(ctx, checkout, locked.RefResolved) {
			warnings = append(warnings, fmt.Sprintf("commit %.12s of source %s is not on its remote, so teammates cannot sync to the committed lock; push it (csaw push %s)", locked.RefResolved, locked.Name, locked.Name))
		}
	}
	return warnings
}

// checkFrozen refuses a mount whose planned result differs from the
// committed lock. adding is true for a mount that keeps what is there.
func checkFrozen(manager sources.Manager, paths runtime.Paths, projectRoot string, entries []mount.SourceEntry, mode mount.MountMode, adding bool) error {
	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("--frozen needs %s; mount once without --frozen to create it", filepath.ToSlash(filepath.Join(lock.DirName, lock.FileName)))
	}
	planned, err := mount.PlannedState(entries, mode)
	if err != nil {
		return err
	}
	// Personal files added to a mount change nothing a lock describes:
	// where one goes over a locked file, that file stays on record.
	if adding && len(planned.Entries) > 0 && len(planned.LockView().Entries) == 0 {
		return nil
	}
	current, err := buildLock(manager, paths, projectRoot, planned)
	if err != nil {
		return err
	}
	if diffs := lock.Diff(locked, current); len(diffs) > 0 {
		return fmt.Errorf("mount differs from %s:\n  - %s\nMount without --frozen to accept the change and rewrite the lock",
			filepath.ToSlash(filepath.Join(lock.DirName, lock.FileName)), strings.Join(diffs, "\n  - "))
	}
	return nil
}

// summarizePaths names up to three paths and counts the rest.
func summarizePaths(paths []string) string {
	if len(paths) <= 3 {
		return strings.Join(paths, ", ")
	}
	return fmt.Sprintf("%s, and %d more", strings.Join(paths[:3], ", "), len(paths)-3)
}
