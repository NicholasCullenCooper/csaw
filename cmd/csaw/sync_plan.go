package main

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// unregisteredSources lists the sources a lock names that this machine has
// not registered, by what the lock records about each.
func unregisteredSources(manager sources.Manager, locked lock.File) ([]lock.SourceLock, error) {
	cfg, err := manager.Load()
	if err != nil {
		return nil, err
	}
	registered := make(map[string]bool, len(cfg.Sources))
	for _, source := range cfg.Sources {
		registered[source.Name] = true
	}
	var missing []lock.SourceLock
	for _, source := range locked.Sources {
		if !registered[source.Name] {
			missing = append(missing, source)
		}
	}
	return missing, nil
}

// planSync lists what csaw sync would do, without fetching, cloning or
// writing anything. It needs no source: the lock says what each path should
// hold, so the project's files are compared with that. needsYes names the
// sources a sync would have to register, and blocked the paths it would
// have to ask about.
func planSync(ctx context.Context, manager sources.Manager, projectRoot string, locked lock.File, state workspace.MountState, force bool, fromBundle string) (steps []planStep, needsYes []string, blocked []string, err error) {
	var missing []lock.SourceLock
	if fromBundle != "" {
		// The bundle supplies every file, so no source is needed. It is
		// read and checked here as the sync would check it; that changes
		// nothing.
		if _, err := bundleFor(fromBundle, locked); err != nil {
			return nil, nil, nil, err
		}
		steps = append(steps, planStep{Action: "read", Path: fromBundle, Detail: fmt.Sprintf("%s from the bundle; no source is read or fetched", countLabel(len(bundledPaths(locked)), "source file"))})
	} else if missing, err = unregisteredSources(manager, locked); err != nil {
		return nil, nil, nil, err
	}
	unregistered := map[string]bool{}
	for _, source := range missing {
		unregistered[source.Name] = true
		if source.URL == "" {
			steps = append(steps, planStep{Action: "stop", Source: source.Name, Detail: "the lock names no URL for it and it is not registered here, so its files cannot be fetched"})
			continue
		}
		needsYes = append(needsYes, source.Name)
		steps = append(steps, planStep{Action: "register", Source: source.Name, Detail: "clone " + source.URL + "; asked first, or --yes"})
	}
	for _, want := range locked.Sources {
		if unregistered[want.Name] || fromBundle != "" {
			continue
		}
		source, err := manager.Get(want.Name)
		if err != nil || source.Kind != sources.KindRemote || want.RefResolved == "" {
			continue
		}
		checkout := source.CheckoutPath(manager.Paths)
		if _, statErr := os.Stat(checkout); os.IsNotExist(statErr) {
			steps = append(steps, planStep{Action: "clone", Source: want.Name, Detail: "it is registered and not on this machine yet"})
			continue
		}
		if _, gitErr := manager.Git.Run(ctx, checkout, "cat-file", "-e", want.RefResolved+"^{commit}"); gitErr != nil {
			steps = append(steps, planStep{Action: "fetch", Source: want.Name, Detail: fmt.Sprintf("the locked commit %.12s is not on this machine yet", want.RefResolved)})
		}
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
	lm := linkmode.Detect()
	wanted := map[string]bool{}
	for _, entry := range locked.Entries {
		relPath := runtime.NormalizeRegistryPath(entry.Path)
		wanted[relPath] = true
		if entry.Mode == workspace.ModeMergeHooks {
			steps = append(steps, planStep{Action: "merge", Path: entry.Path, Source: entry.Source, Detail: "hooks, beside any the file already has"})
			continue
		}
		targetPath, err := workspace.ProjectPath(projectRoot, entry.Path)
		if err != nil {
			return nil, nil, nil, err
		}
		if over, ok := mounted[relPath]; ok && over.Personal {
			steps = append(steps, planStep{Action: "keep", Path: entry.Path, Source: over.SourceName, Detail: "your personal file stays, with the lock's file from " + entry.Source + " recorded under it; one that " + entry.Source + " protects would take its place"})
			continue
		}
		info, statErr := os.Lstat(targetPath)
		if os.IsNotExist(statErr) {
			steps = append(steps, planStep{Action: "add", Path: entry.Path, Source: entry.Source})
			continue
		}
		same := false
		if statErr == nil && !info.IsDir() {
			if hash, hashErr := workspace.FileSHA256(targetPath); hashErr == nil {
				same = hash == entry.ContentSHA256
			}
		}
		prior, recorded := mounted[relPath]
		switch {
		case same:
			steps = append(steps, planStep{Action: "keep", Path: entry.Path, Source: entry.Source, Detail: "already holds what the lock describes"})
		case recorded && mountedEntryIntact(lm, targetPath, prior):
			steps = append(steps, planStep{Action: "update", Path: entry.Path, Source: entry.Source, Detail: "to the locked version"})
		case aside[relPath]:
			steps = append(steps, planStep{Action: "update", Path: entry.Path, Source: entry.Source, Detail: "to the locked version; the project's own file stays set aside"})
		case force:
			steps = append(steps, planStep{Action: "replace", Path: entry.Path, Source: entry.Source, Detail: "something csaw did not put there; it is kept and comes back on csaw unmount"})
		default:
			blocked = append(blocked, entry.Path)
			steps = append(steps, planStep{Action: "ask", Path: entry.Path, Source: entry.Source, Detail: "something csaw did not put there is at the path; --force mounts over it"})
		}
	}
	var gone []string
	for relPath, entry := range mounted {
		// A personal file is not the lock's to take out.
		if !wanted[relPath] && !entry.Personal {
			gone = append(gone, relPath)
		}
	}
	sort.Strings(gone)
	for _, relPath := range gone {
		step := planStep{Action: "remove", Path: mounted[relPath].RelativePath, Source: mounted[relPath].SourceName, Detail: "not in the lock"}
		if aside[relPath] {
			step.Detail += "; the project's own file comes back"
		}
		steps = append(steps, step)
	}
	sort.Strings(blocked)
	return steps, needsYes, blocked, nil
}

// showSyncPlan ends the dry run of a sync. It fails as the sync would
// where the sync would have to ask and there is nobody to ask.
func showSyncPlan(cmd *cobra.Command, manager sources.Manager, projectRoot string, locked lock.File, state workspace.MountState, options syncOptions) error {
	steps, needsYes, blocked, err := planSync(context.Background(), manager, projectRoot, locked, state, options.force, options.from)
	if err != nil {
		return err
	}
	showPlan(cmd, steps, map[string]any{"lock": lockDoc{Path: lock.RelPath, Present: true, Digest: lock.Digest(locked)}})
	if isInteractive() {
		return nil
	}
	if len(needsYes) > 0 && !options.yes {
		return needsDecision("sync.sources_unregistered",
			fmt.Errorf("this project's lock names %d %s not registered on this machine: %s. Mounting a source means trusting it. Run csaw sync --yes to register and clone %s",
				len(needsYes), pluralize("source", len(needsYes)), summarizePaths(needsYes), pronounFor(needsYes)),
			decision{
				Question: "Register and clone the sources this project's lock names?",
				Sources:  needsYes,
				Options:  []decisionOption{{Flag: "--yes", Does: "registers and clones them, then mounts what the lock describes"}},
			})
	}
	if len(blocked) > 0 {
		return mountConflict(fmt.Errorf("these paths hold something csaw did not put there: %s. Nothing was changed. Run csaw sync --force to mount over them; the originals are kept in %s and come back on csaw unmount",
			summarizePaths(blocked), runtime.StashDirName), blocked, false)
	}
	return nil
}
