package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newPinCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pin <source>@<ref>",
		Short: "Pin a source to a branch or tag for this project",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			parts := strings.SplitN(args[0], "@", 2)
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				return usageError(fmt.Errorf("usage: csaw pin <source>@<ref>"))
			}
			sourceName, ref := parts[0], parts[1]

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			source, err := manager.Get(sourceName)
			if err != nil {
				return err
			}

			if source.Kind != sources.KindRemote {
				return fmt.Errorf("pinning is only supported for remote sources (use git directly for local sources)")
			}

			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil {
				return err
			}

			if isDryRun(cmd) {
				if err := refuseLockToLeaveAlone(projectRoot); err != nil {
					return err
				}
				showPlan(cmd, []planStep{
					{Action: "fetch", Source: sourceName, Detail: "the ref " + ref + ", checked out beside the source's own checkout for this project only"},
					{Action: "pin", Source: sourceName, Detail: "to " + ref + "; the next mount reads the source there"},
				}, map[string]any{"source": sourceName, "ref": ref})
				return nil
			}

			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()
			if err := refuseLockToLeaveAlone(projectRoot); err != nil {
				return err
			}

			if _, err := manager.WorktreeCheckout(context.Background(), source, ref, projectRoot); err != nil {
				return err
			}

			state, err := pinning.Read(projectRoot)
			if err != nil {
				return err
			}
			state = pinning.Set(state, sourceName, ref)
			if err := pinning.Write(projectRoot, state); err != nil {
				return err
			}

			output.Successf("pinned %s to %s", sourceName, ref)
			setResult(map[string]any{"source": sourceName, "ref": ref})
			// A pin says where the next mount reads from. What is mounted
			// already was taken from another checkout and stays as it
			// is, which the reader would otherwise have to find out.
			if mounted, err := workspace.ReadMountState(projectRoot); err == nil {
				if count := mountedOutsidePin(mounted, sourceName, manager.WorktreePath(source, projectRoot)); count > 0 {
					output.Infof("%d %s mounted here from %s %s taken before the pin and %s as %s; %s mounts %s at %s",
						count, pluralize("file", count), sourceName, wasOrWere(count), staysOrStay(count), itIsOrTheyAre(count), mountAgain(mounted.Profiles), sourceName, ref)
				}
			}
			return nil
		},
	}
	addDryRunFlag(cmd)
	return cmd
}

func newUnpinCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "unpin <source>",
		Short: "Unpin a source, returning to the default branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sourceName := args[0]

			manager, err := newSourcesManager()
			if err != nil {
				return err
			}

			source, err := manager.Get(sourceName)
			if err != nil {
				return err
			}

			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil {
				return err
			}

			if isDryRun(cmd) {
				if err := refuseLockToLeaveAlone(projectRoot); err != nil {
					return err
				}
				pins, err := pinning.Read(projectRoot)
				if err != nil {
					return err
				}
				ref, pinned := pinning.Get(pins, sourceName)
				if !pinned {
					showPlan(cmd, nil, map[string]any{"source": sourceName, "pinned": false})
					return nil
				}
				steps := []planStep{{Action: "unpin", Source: sourceName, Detail: "from " + ref + "; the next mount reads the source's own checkout"}}
				if mounted, err := workspace.ReadMountState(projectRoot); err == nil {
					moving := 0
					for _, entry := range mounted.Entries {
						if entry.SourceName == sourceName && runtime.PathStartsWith(entry.SourcePath, manager.WorktreePath(source, projectRoot)) {
							moving++
						}
					}
					if moving > 0 {
						steps = append(steps, planStep{Action: "move", Source: sourceName, Detail: fmt.Sprintf("%d mounted %s to what the source's own checkout holds, and the lock with %s", moving, pluralize("file", moving), pronounFor(make([]string, moving)))})
					}
				}
				showPlan(cmd, steps, map[string]any{"source": sourceName, "pinned": true, "ref": ref})
				return nil
			}

			release, err := holdMounts(cmd, projectRoot)
			if err != nil {
				return err
			}
			defer release()
			if err := refuseLockToLeaveAlone(projectRoot); err != nil {
				return err
			}

			state, err := pinning.Read(projectRoot)
			if err != nil {
				return err
			}

			if _, ok := pinning.Get(state, sourceName); !ok {
				output.Infof("%s is not pinned", sourceName)
				setResult(map[string]any{"source": sourceName, "unpinned": false})
				return nil
			}

			roots, err := recordedSourceRoots(manager)
			if err != nil {
				return err
			}
			// Read before anything moves: the commit on record for the
			// source is the pinned one, which is what a file new in the
			// default checkout is measured against once the pin is gone.
			mountedBefore, _ := workspace.ReadMountState(projectRoot)
			codexHooksBefore := codexHooksNow(projectRoot)
			remapped, movedHooks, remapErr := remapPinnedMountsToDefault(projectRoot, manager.Paths, source, manager.WorktreePath(source, projectRoot))
			// Merged hooks are made from the checkout's hooks file, so
			// the ones whose record just moved are made again from the
			// default checkout's, as each copy above was taken again
			// from it. Hooks that were never mounted from the pin are
			// not this command's to change. This is done even when a
			// later file stopped the move: a record that has moved is
			// not moved again, so the next run would pass its hooks by.
			hooksResult, err := mount.RepairHooks(projectRoot, movedHooks, roots)
			for _, note := range hooksResult.Notes {
				output.Warnf("%s", note)
			}
			// Said before any error: hooks already changed stay changed.
			reportHookNotes(projectRoot, hooksResult, codexHooksBefore)
			if remapErr != nil {
				return remapErr
			}
			if err != nil {
				return err
			}

			if err := manager.WorktreeRemove(context.Background(), source, projectRoot); err != nil {
				output.Warnf("could not remove worktree: %v", err)
			}

			state = pinning.Remove(state, sourceName)
			if err := pinning.Write(projectRoot, state); err != nil {
				return err
			}

			output.Successf("unpinned %s", sourceName)
			setResult(map[string]any{"source": sourceName, "unpinned": true, "moved": remapped})
			if remapped > 0 {
				output.Infof("updated %d mounted file(s) to the default checkout", remapped)
			}
			// An unpin that was stopped while it brought hooks over has
			// moved their record already, so this run found nothing of
			// theirs to move and left them out. Said, not mended: hooks
			// this run did not move are for csaw update.
			for _, file := range hooksNotInPlace(projectRoot, sourceName) {
				output.Warnf("the hooks from %s are not in %s. Run csaw update to put them in", sourceName, file)
			}
			if remapped > 0 {
				// The source's files now come from the default checkout.
				if state, err := recordProvenance(manager, manager.Paths, projectRoot, []string{sourceName}); err == nil {
					writeLock(manager, manager.Paths, projectRoot, state)
				} else {
					output.Warnf("could not update the lock: %v", err)
				}
			}
			// What was mounted now comes from the default checkout. A
			// file that checkout has and the pinned version did not is
			// not mounted, and csaw update would not call it new: the
			// commit on record is the default checkout's from here on.
			if note := additionsNote(mountedBefore.Profiles, profileAdditions(manager, manager.Paths, mountedBefore), "csaw unpin moves what was mounted and adds nothing"); note != "" {
				output.Infof("%s", note)
			}
			return nil
		},
	}
	addDryRunFlag(cmd)
	return cmd
}

// mountedOutsidePin counts what is mounted here from a source and was not
// taken from the checkout its pin holds: it was mounted before the pin, and
// stays as it is until the profile is mounted again.
func mountedOutsidePin(state workspace.MountState, sourceName string, worktreePath string) int {
	count := 0
	for _, entry := range state.Entries {
		if entry.SourceName == sourceName && !runtime.PathStartsWith(entry.SourcePath, worktreePath) {
			count++
		}
	}
	return count
}

func wasOrWere(count int) string {
	if count == 1 {
		return "was"
	}
	return "were"
}

func staysOrStay(count int) string {
	if count == 1 {
		return "stays"
	}
	return "stay"
}

func itIsOrTheyAre(count int) string {
	if count == 1 {
		return "it is"
	}
	return "they are"
}

// hooksNotInPlace returns the hooks files that are missing hooks csaw has
// on record for a source.
func hooksNotInPlace(projectRoot string, sourceName string) []string {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return nil
	}
	var files []string
	for _, status := range drift.InspectMountState(projectRoot, state, linkmode.Detect()) {
		if status.Merge && status.SourceName == sourceName && status.Issue == drift.IssueHooksMissing {
			files = append(files, status.RelativePath)
		}
	}
	return files
}

// remapPinnedMountsToDefault moves what is mounted from a source's pinned
// checkout to its default one. It returns how many records it moved, and
// which of them are hooks files: their hooks are still the pinned
// checkout's, for mount.RepairHooks to bring over.
func remapPinnedMountsToDefault(projectRoot string, paths runtime.Paths, source sources.Source, worktreePath string) (updated int, movedHooks []string, err error) {
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return 0, nil, err
	}
	if len(state.Entries) == 0 {
		return 0, nil, nil
	}

	lm := linkmode.Detect()
	defaultRoot := source.CheckoutPath(paths)
	// Looked at before anything moves: a file the default checkout does
	// not have cannot be moved to it, and stopping there half way would
	// leave some of the mount on each checkout and the pin in place.
	var absent []string
	seen := make(map[string]bool)
	for _, entry := range state.Entries {
		if entry.SourceName != source.Name || !runtime.PathStartsWith(entry.SourcePath, worktreePath) {
			continue
		}
		sourceRel, err := filepath.Rel(worktreePath, entry.SourcePath)
		if err != nil {
			return 0, nil, err
		}
		newSourcePath := filepath.Join(defaultRoot, sourceRel)
		if _, err := os.Stat(newSourcePath); err != nil {
			if !os.IsNotExist(err) {
				return 0, nil, fmt.Errorf("cannot unpin %s: %w", source.Name, err)
			}
			if name := filepath.ToSlash(sourceRel); !seen[name] {
				seen[name] = true
				absent = append(absent, name)
			}
			continue
		}
		if entry.Generated {
			continue
		}
		// The path under the pinned checkout is the record's word, and
		// the record is a file in the project. What stands at the same
		// path in the default checkout is about to be copied, linked,
		// or merged from, so it is held to what a mount holds a source
		// file to: a plain file of the source's own, not git's, and
		// not a link that leads out. The default branch can hold such
		// a link where the pinned tag held a file.
		if err := mount.CheckSourceFile(entry.SourceName+"/"+filepath.ToSlash(sourceRel), newSourcePath, filepath.ToSlash(sourceRel)); err != nil {
			return 0, nil, fmt.Errorf("cannot unpin %s: %w. Nothing was changed", source.Name, err)
		}
	}
	if len(absent) > 0 {
		sort.Strings(absent)
		return 0, nil, fmt.Errorf("cannot unpin %s: the default checkout does not have %s, mounted here from the pinned one. Nothing was changed. Run csaw unmount, then csaw unpin %s, then %s to mount what the default checkout has",
			source.Name, summarizePaths(absent), source.Name, mountAgain(state.Profiles))
	}
	// When a file cannot be replaced, the ones already moved to the
	// default checkout are recorded as moved. Left with the pinned
	// version's hash on record, a copy written here would look like the
	// user's edit to the next run.
	defer func() {
		if err != nil && updated > 0 {
			_ = workspace.WriteMountState(projectRoot, state)
		}
	}()

	for index := range state.Entries {
		entry := &state.Entries[index]
		if entry.SourceName != source.Name || !runtime.PathStartsWith(entry.SourcePath, worktreePath) {
			continue
		}

		sourceRel, err := filepath.Rel(worktreePath, entry.SourcePath)
		if err != nil {
			return updated, movedHooks, err
		}
		newSourcePath := filepath.Join(defaultRoot, sourceRel)
		if _, err := os.Stat(newSourcePath); err != nil {
			return updated, movedHooks, fmt.Errorf("cannot update %s after unpin: %w", entry.RelativePath, err)
		}

		targetPath, err := workspace.ProjectPath(projectRoot, entry.RelativePath)
		if err != nil {
			return updated, movedHooks, err
		}
		switch {
		case entry.Generated:
			// Generated content does not depend on the checkout; only the
			// provenance path moves.
			entry.SourcePath = newSourcePath
		case entry.IsMerge():
			// The record moves here. The hooks themselves are brought to
			// what the default checkout's file gives by mount.RepairHooks,
			// once every record is saved.
			entry.SourcePath = newSourcePath
			movedHooks = append(movedHooks, entry.RelativePath)
		case entry.IsCopy():
			// Copies follow the default checkout only if the user has not
			// edited them; an edited copy is left alone and reported by check.
			if info, err := os.Lstat(targetPath); err == nil && info.Mode().IsRegular() {
				actualHash, err := workspace.FileSHA256(targetPath)
				if err != nil {
					return updated, movedHooks, err
				}
				if actualHash == entry.ContentSHA256 {
					if err := mount.CheckSourceFile(entry.SourceName+"/"+filepath.ToSlash(sourceRel), newSourcePath, filepath.ToSlash(sourceRel)); err != nil {
						return updated, movedHooks, err
					}
					if err := os.Remove(targetPath); err != nil {
						return updated, movedHooks, err
					}
					hash, err := workspace.CopyFile(newSourcePath, targetPath)
					if err != nil {
						return updated, movedHooks, err
					}
					entry.ContentSHA256 = hash
					entry.SourceSHA256 = hash
					entry.ContentBytes = workspace.FileSize(targetPath)
				}
			} else if err != nil && !os.IsNotExist(err) {
				return updated, movedHooks, err
			}
			entry.SourcePath = newSourcePath
		default:
			if _, err := os.Lstat(targetPath); err == nil {
				if !mount.IsMountedLink(lm, targetPath, entry.SourcePath) {
					return updated, movedHooks, fmt.Errorf("cannot update %s after unpin: target is no longer the expected csaw link", entry.RelativePath)
				}
				if err := os.Remove(targetPath); err != nil {
					return updated, movedHooks, err
				}
			} else if !os.IsNotExist(err) {
				return updated, movedHooks, err
			}

			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return updated, movedHooks, err
			}
			if err := mount.CheckSourceFile(entry.SourceName+"/"+filepath.ToSlash(sourceRel), newSourcePath, filepath.ToSlash(sourceRel)); err != nil {
				return updated, movedHooks, err
			}
			if err := linkmode.Create(lm, newSourcePath, targetPath); err != nil {
				return updated, movedHooks, err
			}

			entry.SourcePath = newSourcePath
			if entry.Protected {
				hash, err := workspace.FileSHA256(newSourcePath)
				if err != nil {
					return updated, movedHooks, err
				}
				entry.SourceSHA256 = hash
			}
		}
		updated++
	}

	if updated == 0 {
		return 0, nil, nil
	}

	sort.Slice(state.Entries, func(i, j int) bool {
		return state.Entries[i].RelativePath < state.Entries[j].RelativePath
	})
	if err := workspace.WriteMountState(projectRoot, state); err != nil {
		return updated, movedHooks, err
	}
	if err := workspace.WriteRestoreState(paths, projectRoot, state); err != nil {
		return updated, movedHooks, err
	}
	return updated, movedHooks, nil
}
