package sources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

var ErrNothingToPush = errors.New("nothing to push")

type CatalogSource struct {
	Name     string
	Kind     string
	Root     string
	Priority int
}

func (m Manager) Catalog() ([]CatalogSource, error) {
	cfg, err := m.Load()
	if err != nil {
		return nil, err
	}

	catalog := make([]CatalogSource, 0, len(cfg.Sources))
	for _, source := range cfg.Sources {
		catalog = append(catalog, CatalogSource{
			Name:     source.Name,
			Kind:     source.Kind,
			Root:     source.CheckoutPath(m.Paths),
			Priority: source.Priority,
		})
	}

	sort.Slice(catalog, func(i, j int) bool { return catalog[i].Name < catalog[j].Name })
	return catalog, nil
}

func (m Manager) Push(ctx context.Context, name string, message string) error {
	source, err := m.Get(name)
	if err != nil {
		return err
	}

	root := source.CheckoutPath(m.Paths)
	if message == "" {
		message = "csaw: update " + name
	}

	gitDir := filepath.Join(root, ".git")
	if _, err := os.Stat(gitDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("source %q is not a git repository: %s", name, root)
		}
		return err
	}

	ignoreWorktreesIfPresent(root)
	status, err := m.Git.Run(ctx, root, "status", "--porcelain")
	if err != nil {
		return err
	}
	if strings.TrimSpace(status) == "" {
		return ErrNothingToPush
	}

	if _, err := m.Git.Run(ctx, root, "add", "-A"); err != nil {
		return err
	}
	if _, err := m.Git.Run(ctx, root, "commit", "-m", message); err != nil {
		return err
	}
	_, err = m.Git.Run(ctx, root, "push")
	return err
}

// WorktreeCheckout creates or updates a git worktree for a pinned source ref.
// It returns the worktree path which should be used as the source root.
func (m Manager) WorktreeCheckout(ctx context.Context, source Source, ref string, projectRoot string) (string, error) {
	if err := ValidRef(ref); err != nil {
		return "", err
	}
	mainCheckout := source.CheckoutPath(m.Paths)
	worktreePath := m.WorktreePath(source, projectRoot)

	checkoutRef := ref
	if _, err := m.Git.Run(ctx, mainCheckout, "fetch", "origin", ref); err == nil {
		if resolved, err := m.Git.Run(ctx, mainCheckout, "rev-parse", "FETCH_HEAD"); err == nil {
			if resolved = strings.TrimSpace(resolved); resolved != "" {
				checkoutRef = resolved
			}
		}
	}

	if _, err := os.Stat(worktreePath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
			return "", err
		}
		if err := ignoreWorktreesDir(mainCheckout); err != nil {
			return "", err
		}
		if _, err := m.Git.Run(ctx, mainCheckout, "worktree", "add", "--detach", worktreePath, checkoutRef); err != nil {
			return "", fmt.Errorf("failed to create worktree for %s@%s: %w", source.Name, ref, err)
		}
	} else {
		if _, err := m.Git.Run(ctx, worktreePath, "checkout", "--detach", checkoutRef); err != nil {
			return "", fmt.Errorf("failed to checkout %s in worktree: %w", ref, err)
		}
	}

	return worktreePath, nil
}

// WorktreesDirName is the directory inside a managed checkout that holds
// its per-project pin worktrees.
const WorktreesDirName = ".worktrees"

func (m Manager) WorktreePath(source Source, projectRoot string) string {
	mainCheckout := source.CheckoutPath(m.Paths)
	sum := sha256.Sum256([]byte(projectRoot))
	projectID := hex.EncodeToString(sum[:])[:12]
	return filepath.Join(mainCheckout, WorktreesDirName, projectID)
}

// ignoreWorktreesDir hides the checkout's .worktrees directory from git in
// that checkout. Without this a pinned source looks like it has uncommitted
// changes: `csaw pull` refuses to update it and `csaw push` would commit
// the worktree. The entry goes in .git/info/exclude, which is never pushed.
func ignoreWorktreesDir(checkout string) error {
	excludePath := filepath.Join(checkout, ".git", "info", "exclude")
	content, err := os.ReadFile(excludePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	entry := "/" + WorktreesDirName + "/"
	for _, line := range strings.Split(string(content), "\n") {
		if strings.TrimSpace(line) == entry {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		return err
	}
	updated := string(content)
	if updated != "" && !strings.HasSuffix(updated, "\n") {
		updated += "\n"
	}
	updated += entry + "\n"
	return runtime.WriteFileAtomic(excludePath, []byte(updated), 0o644)
}

// ignoreWorktreesIfPresent applies ignoreWorktreesDir to a checkout that
// already has pin worktrees, which is how a checkout pinned by an earlier
// csaw gets fixed.
func ignoreWorktreesIfPresent(checkout string) {
	if _, err := os.Stat(filepath.Join(checkout, WorktreesDirName)); err == nil {
		_ = ignoreWorktreesDir(checkout)
	}
}

// WorktreeAt puts the project's pin worktree for source at an exact commit,
// which must already be in the checkout. WorktreeCheckout follows a ref to
// wherever it points now; this reproduces a recorded commit.
func (m Manager) WorktreeAt(ctx context.Context, source Source, commit string, projectRoot string) (string, error) {
	if !IsCommitID(commit) {
		return "", fmt.Errorf("%q is not a commit id", commit)
	}
	mainCheckout := source.CheckoutPath(m.Paths)
	worktreePath := m.WorktreePath(source, projectRoot)

	if _, err := os.Stat(worktreePath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(worktreePath), 0o755); err != nil {
			return "", err
		}
		if err := ignoreWorktreesDir(mainCheckout); err != nil {
			return "", err
		}
		// A worktree whose directory was deleted by hand is still listed.
		_, _ = m.Git.Run(ctx, mainCheckout, "worktree", "prune")
		if _, err := m.Git.Run(ctx, mainCheckout, "worktree", "add", "--detach", worktreePath, commit); err != nil {
			return "", fmt.Errorf("failed to create worktree for %s at %s: %w", source.Name, commit, err)
		}
		return worktreePath, nil
	}
	if _, err := m.Git.Run(ctx, worktreePath, "checkout", "--detach", commit); err != nil {
		return "", fmt.Errorf("failed to checkout %s in worktree: %w", commit, err)
	}
	return worktreePath, nil
}

// Head returns the commit checked out in dir, or "" when dir is not a git
// checkout with a commit.
func (m Manager) Head(ctx context.Context, dir string) string {
	out, err := m.Git.Run(ctx, dir, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// EnsureCommit makes sure a commit is in the checkout, fetching if it is
// not. It fetches everything the remote advertises first, then asks for the
// commit by name, which hosts allow for commits no branch or tag points at.
func (m Manager) EnsureCommit(ctx context.Context, checkout string, commit string) error {
	if !IsCommitID(commit) {
		return fmt.Errorf("%q is not a commit id", commit)
	}
	has := func() bool {
		_, err := m.Git.Run(ctx, checkout, "cat-file", "-e", commit+"^{commit}")
		return err == nil
	}
	if has() {
		return nil
	}
	// A failure here need not mean the remote is out of reach: a tag that
	// moved on the remote also makes this fetch exit non-zero. Asking for
	// the commit by name is the real test.
	_, fetchErr := m.Git.Run(ctx, checkout, "fetch", "--tags", "origin")
	if has() {
		return nil
	}
	_, _ = m.Git.Run(ctx, checkout, "fetch", "origin", commit)
	if has() {
		return nil
	}
	return &CommitUnavailable{Commit: commit, FetchErr: fetchErr}
}

// CommitUnavailable says a commit is neither in a checkout nor obtainable
// from its remote. FetchErr is set when the remote could not be fetched at
// all; when it is nil the remote answered and does not have the commit.
type CommitUnavailable struct {
	Commit   string
	FetchErr error
}

func (e *CommitUnavailable) Error() string {
	if e.FetchErr != nil {
		return fmt.Sprintf("commit %s is not in the checkout, and fetching from the remote failed: %v", e.Commit, e.FetchErr)
	}
	return fmt.Sprintf("commit %s is not on the remote: it was never pushed, or the remote's history was rewritten since", e.Commit)
}

func (e *CommitUnavailable) Unwrap() error { return e.FetchErr }

// WorktreeRemove cleans up a worktree for a previously pinned source.
func (m Manager) WorktreeRemove(ctx context.Context, source Source, projectRoot string) error {
	mainCheckout := source.CheckoutPath(m.Paths)
	worktreePath := m.WorktreePath(source, projectRoot)

	if _, err := os.Stat(worktreePath); os.IsNotExist(err) {
		return nil
	}

	_, err := m.Git.Run(ctx, mainCheckout, "worktree", "remove", worktreePath)
	return err
}

func (m Manager) ExistingCatalog() ([]CatalogSource, error) {
	catalog, err := m.Catalog()
	if err != nil {
		return nil, err
	}

	filtered := catalog[:0]
	for _, source := range catalog {
		info, err := os.Stat(source.Root)
		if err != nil || !info.IsDir() {
			continue
		}
		filtered = append(filtered, source)
	}

	return filtered, nil
}

// FastForwardTo moves a clean checkout forward to commit when the checkout
// is strictly behind it on the branch it tracks, and reports whether the
// checkout is at commit afterwards. It is the move `git pull` would make,
// stopped at commit. It never moves a checkout that has local changes, is
// ahead, has diverged, is detached (at a tag, say), or whose upstream
// branch does not contain commit: any of those would leave the checkout
// somewhere a pull could not have put it.
func (m Manager) FastForwardTo(ctx context.Context, checkout string, commit string) bool {
	if !IsCommitID(commit) {
		return false
	}
	head := m.Head(ctx, checkout)
	if head == "" {
		return false
	}
	if head == commit {
		return true
	}
	if _, err := m.Git.Run(ctx, checkout, "merge-base", "--is-ancestor", head, commit); err != nil {
		return false
	}
	if _, err := m.Git.Run(ctx, checkout, "merge-base", "--is-ancestor", commit, "@{upstream}"); err != nil {
		return false
	}
	ignoreWorktreesIfPresent(checkout)
	if status, err := m.Git.Run(ctx, checkout, "status", "--porcelain"); err != nil || strings.TrimSpace(status) != "" {
		return false
	}
	if _, err := m.Git.Run(ctx, checkout, "merge", "--ff-only", commit); err != nil {
		return false
	}
	return m.Head(ctx, checkout) == commit
}

// RemoteURL returns the repository a source's files can be fetched from:
// the URL of a remote source, or the origin of a local one that is a git
// clone. It is empty for a plain directory.
func (m Manager) RemoteURL(ctx context.Context, source Source) string {
	if source.Kind != KindLocal {
		return source.URL
	}
	checkout := source.CheckoutPath(m.Paths)
	if !m.IsRepoRoot(ctx, checkout) {
		return ""
	}
	out, err := m.Git.Run(ctx, checkout, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// IsRepoRoot reports whether dir is the top of a git work tree. A source
// that is a folder inside a larger repository is not: that repository's
// origin and commits describe the larger repository, at paths the source
// does not use, so they must not be recorded as the source's own.
func (m Manager) IsRepoRoot(ctx context.Context, dir string) bool {
	out, err := m.Git.Run(ctx, dir, "rev-parse", "--show-prefix")
	return err == nil && strings.TrimSpace(out) == ""
}

// HasLocalChanges reports whether a checkout has uncommitted changes or
// untracked files. It is false when git cannot say.
func (m Manager) HasLocalChanges(ctx context.Context, checkout string) bool {
	ignoreWorktreesIfPresent(checkout)
	status, err := m.Git.Run(ctx, checkout, "status", "--porcelain")
	return err == nil && strings.TrimSpace(status) != ""
}

// CommitPublished reports whether a commit in dir is known to be on a
// remote: some remote-tracking branch or some tag contains it. A commit
// that is only local cannot be fetched by anyone else.
func (m Manager) CommitPublished(ctx context.Context, dir string, commit string) bool {
	if out, err := m.Git.Run(ctx, dir, "branch", "-r", "--contains", commit); err == nil && strings.TrimSpace(out) != "" {
		return true
	}
	out, err := m.Git.Run(ctx, dir, "tag", "--contains", commit)
	return err == nil && strings.TrimSpace(out) != ""
}
