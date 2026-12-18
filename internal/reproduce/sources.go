package reproduce

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// Unfetchable says the lock uses sources that have no URL and are not
// registered on this machine, so there is nowhere to get them from.
type Unfetchable struct {
	Sources []lock.SourceLock
}

func (e *Unfetchable) Error() string {
	names := make([]string, 0, len(e.Sources))
	for _, source := range e.Sources {
		names = append(names, source.Name)
	}
	return fmt.Sprintf("the lock uses %s %s, which has no URL: it was a directory on the machine that wrote the lock. Register your own copy under the same name (csaw source add %s <path-or-url>) and run csaw sync again",
		plural("source", len(names)), strings.Join(names, ", "), names[0])
}

// Declined says sources the lock needs were not registered because nobody
// agreed to it.
type Declined struct {
	Sources []lock.SourceLock
}

func (e *Declined) Error() string {
	lines := make([]string, 0, len(e.Sources))
	for _, source := range e.Sources {
		lines = append(lines, fmt.Sprintf("csaw source add %s %s", source.Name, source.URL))
	}
	return fmt.Sprintf("the lock uses %d %s not registered on this machine. To register by hand:\n  %s\nor run csaw sync --yes to register and clone from the lock",
		len(e.Sources), plural("source", len(e.Sources)), strings.Join(lines, "\n  "))
}

// SourceConflict says a source name the lock uses is registered on this
// machine for a different repository.
type SourceConflict struct {
	Name       string
	Registered string
	Locked     string
}

func (e *SourceConflict) Error() string {
	return fmt.Sprintf("source %q is registered on this machine as %s, but the lock takes it from %s. Remove yours (csaw source remove %s) or register it under another name, then run csaw sync again",
		e.Name, e.Registered, e.Locked, e.Name)
}

// Resolved says where each locked source's files are read from here.
type Resolved struct {
	// Roots are the directories each locked source is read from.
	Roots []sources.CatalogSource
	// Stable maps a temporary checkout to the lasting one that the mount
	// state should name once the files are in place.
	Stable map[string]string
	// Pins are the project pins the lock implies, by source name. A locked
	// remote source absent from Pins is to be left unpinned.
	Pins map[string]string
	// Registered names the sources registered on this machine by Resolve.
	Registered []string
	// Exact marks sources whose files are read at exactly the locked
	// commit. A mismatch in one of those means the lock is wrong, not
	// this machine.
	Exact map[string]bool
	// Dirty marks sources read from a directory that has uncommitted
	// changes on this machine.
	Dirty map[string]bool
	// Notes are things worth telling the user.
	Notes []string

	cleanups []func()
}

// Close removes every temporary checkout.
func (r *Resolved) Close() {
	for index := len(r.cleanups) - 1; index >= 0; index-- {
		r.cleanups[index]()
	}
	r.cleanups = nil
}

// Resolver finds, and where needed fetches, the sources a lock names.
type Resolver struct {
	Manager     sources.Manager
	ProjectRoot string
	// Symlink says the lock is in symlink mode. Links have to point into a
	// checkout that stays put, so temporary checkouts cannot be used.
	Symlink bool
	// Confirm is asked before sources this machine does not have are
	// registered from the lock. Mounting a source means trusting it: its
	// instructions steer the agent and its hooks run commands.
	Confirm func(missing []lock.SourceLock) (bool, error)
}

// Resolve makes every source the lock names readable at the locked commit.
// The caller must Close the result.
func (r Resolver) Resolve(ctx context.Context, locked lock.File) (*Resolved, error) {
	cfg, err := r.Manager.Load()
	if err != nil {
		return nil, err
	}
	registered := make(map[string]sources.Source, len(cfg.Sources))
	for _, source := range cfg.Sources {
		registered[source.Name] = source
	}

	var missing, unfetchable []lock.SourceLock
	for _, want := range locked.Sources {
		have, ok := registered[want.Name]
		switch {
		case !ok && want.URL == "":
			unfetchable = append(unfetchable, want)
		case !ok:
			missing = append(missing, want)
		case want.URL != "":
			// A local directory with no remote is taken on trust here and
			// checked file by file when the mount is planned.
			if haveURL := r.Manager.RemoteURL(ctx, have); haveURL != "" && !sources.SameRepo(haveURL, want.URL) {
				// Shown without credentials: a config or a clone's
				// origin may hold a password.
				return nil, &SourceConflict{Name: want.Name, Registered: sources.ShareableURL(haveURL), Locked: want.URL}
			}
		}
	}
	if len(unfetchable) > 0 {
		return nil, &Unfetchable{Sources: unfetchable}
	}

	resolved := &Resolved{
		Stable: make(map[string]string),
		Pins:   make(map[string]string),
		Exact:  make(map[string]bool),
		Dirty:  make(map[string]bool),
	}
	if len(missing) > 0 {
		agreed := false
		if r.Confirm != nil {
			if agreed, err = r.Confirm(missing); err != nil {
				return nil, err
			}
		}
		if !agreed {
			return nil, &Declined{Sources: missing}
		}
		for _, want := range missing {
			if err := r.Manager.Add(sources.Source{Name: want.Name, Kind: sources.KindRemote, URL: want.URL}); err != nil {
				return nil, err
			}
			if err := r.Manager.Pull(ctx, want.Name, false); err != nil {
				// Leave no half-registered source behind.
				_ = r.Manager.Remove(want.Name)
				return nil, fmt.Errorf("could not clone source %s from %s: %w", want.Name, want.URL, err)
			}
			resolved.Registered = append(resolved.Registered, want.Name)
		}
	}

	for _, want := range locked.Sources {
		source, err := r.Manager.Get(want.Name)
		if err != nil {
			resolved.Close()
			return nil, err
		}
		root, err := r.rootFor(ctx, resolved, source, want)
		if err != nil {
			resolved.Close()
			return nil, err
		}
		resolved.Roots = append(resolved.Roots, sources.CatalogSource{
			Name:     source.Name,
			Kind:     source.Kind,
			Root:     root,
			Priority: source.Priority,
		})
	}
	sort.Slice(resolved.Roots, func(i, j int) bool { return resolved.Roots[i].Name < resolved.Roots[j].Name })
	return resolved, nil
}

// rootFor returns the directory to read one locked source from.
func (r Resolver) rootFor(ctx context.Context, resolved *Resolved, source sources.Source, want lock.SourceLock) (string, error) {
	checkout := source.CheckoutPath(r.Manager.Paths)
	commit := want.RefResolved

	// A local source is the user's own directory. csaw reads it as it is
	// and never moves it; the plan then checks every file against the lock.
	if source.Kind == sources.KindLocal {
		head := r.Manager.Head(ctx, checkout)
		switch {
		case commit == "" || head == commit:
			// Uncommitted edits make the directory something other than
			// the locked commit, even with that commit checked out.
			resolved.Dirty[source.Name] = r.Manager.HasLocalChanges(ctx, checkout)
			resolved.Exact[source.Name] = commit != "" && !resolved.Dirty[source.Name]
		case head != "":
			resolved.Notes = append(resolved.Notes, fmt.Sprintf("source %s is your own directory, at commit %s; the lock was written at %s", source.Name, short(head), short(commit)))
		}
		return checkout, nil
	}

	// The lock's URL was compared with the one the source is registered
	// as. The checkout is what the files are read from, and it can be a
	// clone of something else: a URL changed by hand, a folder left by
	// another source of the name.
	if foreign := r.Manager.ForeignCheckout(ctx, source); foreign != nil {
		return "", foreign
	}
	if _, err := os.Stat(checkout); errors.Is(err, os.ErrNotExist) {
		if err := r.Manager.Pull(ctx, source.Name, false); err != nil {
			return "", fmt.Errorf("could not clone source %s: %w", source.Name, err)
		}
	}
	if commit != "" {
		if err := r.Manager.EnsureCommit(ctx, checkout, commit); err != nil {
			var unavailable *sources.CommitUnavailable
			if errors.As(err, &unavailable) && unavailable.FetchErr == nil {
				return "", fmt.Errorf("source %s: %w. Whoever committed the lock should push the source (csaw push %s), then run csaw update and commit the lock again. Nothing was mounted", source.Name, err, source.Name)
			}
			return "", fmt.Errorf("source %s: %w. Nothing was mounted", source.Name, err)
		}
	}

	// The lock follows a ref other than the one this machine's source
	// tracks. That is a project pin: it holds for this project only.
	if want.RefRequested != "" && want.RefRequested != source.Ref {
		resolved.Pins[source.Name] = want.RefRequested
		if commit == "" {
			return r.Manager.WorktreeCheckout(ctx, source, want.RefRequested, r.ProjectRoot)
		}
		resolved.Exact[source.Name] = true
		return r.Manager.WorktreeAt(ctx, source, commit, r.ProjectRoot)
	}

	head := r.Manager.Head(ctx, checkout)
	if commit == "" {
		return checkout, nil
	}
	resolved.Exact[source.Name] = true
	if head == commit {
		if !r.Manager.HasLocalChanges(ctx, checkout) {
			return checkout, nil
		}
		// The right commit is checked out, but with edits on top. Those
		// are this machine's, not the lock's.
		if r.Symlink {
			resolved.Exact[source.Name] = false
			resolved.Dirty[source.Name] = true
			resolved.Notes = append(resolved.Notes, fmt.Sprintf("source %s has uncommitted changes on this machine; a symlink-mode lock links into that checkout as it is", source.Name))
			return checkout, nil
		}
		temp, err := r.temporaryCheckout(ctx, resolved, checkout, commit)
		if err != nil {
			return "", fmt.Errorf("source %s: %w", source.Name, err)
		}
		resolved.Stable[temp] = checkout
		resolved.Notes = append(resolved.Notes, fmt.Sprintf("source %s has uncommitted changes on this machine; mounted the locked commit %s without them", source.Name, short(commit)))
		return temp, nil
	}
	// A checkout that is merely behind on the branch it tracks is brought
	// up to the locked commit. Leaving it behind would make the mounted
	// files look newer than their source, and `csaw update` would then
	// take them backwards. A checkout this machine keeps on another ref
	// (the lock follows the default branch, this source is set to a tag)
	// is not moved: every other project reads it where it is.
	if want.RefRequested == source.Ref && r.Manager.FastForwardTo(ctx, checkout, commit) {
		resolved.Notes = append(resolved.Notes, fmt.Sprintf("moved source %s forward from %s to the locked commit %s", source.Name, short(head), short(commit)))
		return checkout, nil
	}
	if r.Symlink {
		return "", fmt.Errorf("source %s is at commit %s on this machine and the lock is at %s. This lock is in symlink mode, which links into the source checkout, so the checkout itself has to be at the locked commit. Mount in copy mode and commit that lock, or pin the source to a tag (csaw pin %s@<tag>) so every machine links to the same commit",
			source.Name, short(head), short(commit), source.Name)
	}
	// The checkout is ahead of the lock, has diverged, has local changes,
	// or follows another ref. It is shared with other projects, so it
	// stays where it is and the locked commit is read from a temporary
	// checkout.
	temp, err := r.temporaryCheckout(ctx, resolved, checkout, commit)
	if err != nil {
		return "", fmt.Errorf("source %s: %w", source.Name, err)
	}
	resolved.Stable[temp] = checkout
	resolved.Notes = append(resolved.Notes, fmt.Sprintf("source %s is at %s on this machine; mounted the locked commit %s. csaw update moves this project forward", source.Name, short(head), short(commit)))
	return temp, nil
}

// temporaryCheckout checks commit out beside the managed checkout, to be
// removed by Close.
func (r Resolver) temporaryCheckout(ctx context.Context, resolved *Resolved, checkout string, commit string) (string, error) {
	base := filepath.Join(r.Manager.Paths.State, "sync")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(base, "checkout-*")
	if err != nil {
		return "", err
	}
	target := filepath.Join(dir, "source")
	if _, err := r.Manager.Git.Run(ctx, checkout, "worktree", "add", "--detach", target, commit); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("could not check out %s: %w", short(commit), err)
	}
	resolved.cleanups = append(resolved.cleanups, func() {
		// Not the caller's context: cleanup must run even if that one
		// was cancelled.
		background := context.Background()
		_, _ = r.Manager.Git.Run(background, checkout, "worktree", "remove", "--force", target)
		_ = os.RemoveAll(dir)
		_, _ = r.Manager.Git.Run(background, checkout, "worktree", "prune")
	})
	return target, nil
}

// Settle finishes a mount state written by a sync: entries read from a
// temporary checkout are re-pointed at the lasting checkout, and each
// source is stamped with the provenance the lock records, which is where
// the mounted bytes came from.
func Settle(state workspace.MountState, locked lock.File, stable map[string]string) workspace.MountState {
	repoint := func(entry *workspace.MountedStateEntry) {
		for temp, lasting := range stable {
			if !runtime.PathStartsWith(entry.SourcePath, temp) {
				continue
			}
			if rel, err := filepath.Rel(temp, entry.SourcePath); err == nil {
				entry.SourcePath = filepath.Join(lasting, rel)
			}
			break
		}
	}
	for index := range state.Entries {
		repoint(&state.Entries[index])
	}
	// A locked file that a personal one covers was read from the same
	// temporary checkout, and its record outlives it too.
	for index := range state.Covered {
		repoint(&state.Covered[index])
	}
	for _, source := range locked.Sources {
		state = workspace.SetMountedSource(state, workspace.MountedSource{
			Name:         source.Name,
			Kind:         source.Kind,
			URL:          source.URL,
			RefRequested: source.RefRequested,
			RefResolved:  source.RefResolved,
		})
	}
	return workspace.PruneSources(state)
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	if commit == "" {
		return "(no commit)"
	}
	return commit
}

func plural(word string, count int) string {
	if count == 1 {
		return word
	}
	return word + "s"
}
