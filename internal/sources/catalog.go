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
	// Personal is true for a source the configuration marks personal.
	Personal bool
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
			Personal: source.Personal,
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
		// Nothing to commit is not nothing to push. A commit made here
		// whose push was refused, or one made with git, is still waiting,
		// and the push after a rebase onto the remote is exactly this.
		if m.unpushedCommits(ctx, root) == 0 {
			return ErrNothingToPush
		}
	} else {
		if _, err := m.Git.Run(ctx, root, "add", "-A"); err != nil {
			return err
		}
		if _, err := m.Git.Run(ctx, root, "commit", "-m", message); err != nil {
			return err
		}
	}
	if _, err := m.Git.Run(ctx, root, "push"); err != nil {
		return &PushFailedError{Source: name, Path: root, Err: explainSignIn(err, source.URL)}
	}
	return nil
}

// PushFailedError is a push git refused or could not make. By then the
// change is a commit in the checkout, so the message says where it is and
// that it has gone nowhere.
type PushFailedError struct {
	Source string
	Path   string
	Err    error
}

func (e *PushFailedError) Error() string {
	return fmt.Sprintf("%v\nthe change is committed in %s and has not been pushed. If the remote has commits this checkout does not, csaw pull %s says how to bring the two together; csaw push %s then sends it", e.Err, e.Path, e.Source, e.Source)
}

func (e *PushFailedError) Unwrap() error { return e.Err }

// unpushedCommits counts the commits on the checked-out branch that its
// upstream does not have. A branch with no upstream, or a checkout on no
// branch, counts as none: there is nowhere csaw knows to push it.
func (m Manager) unpushedCommits(ctx context.Context, checkout string) int {
	out, err := m.Git.Run(ctx, checkout, "rev-list", "--count", "@{u}..HEAD")
	if err != nil {
		return 0
	}
	return parseCount(out)
}

// CommitsWaiting counts the commits already made in a source's checkout
// that its upstream does not have: what csaw push sends besides any change
// it commits itself.
func (m Manager) CommitsWaiting(ctx context.Context, name string) int {
	source, err := m.Get(name)
	if err != nil {
		return 0
	}
	root := source.CheckoutPath(m.Paths)
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return 0
	}
	return m.unpushedCommits(ctx, root)
}

// HasWorkToPush reports whether csaw push would send anything from a
// source: files changed in its checkout, or commits its upstream lacks.
func (m Manager) HasWorkToPush(ctx context.Context, source Source) bool {
	root := source.CheckoutPath(m.Paths)
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return false
	}
	ignoreWorktreesIfPresent(root)
	status, err := m.Git.Run(ctx, root, "status", "--porcelain")
	if err != nil {
		return false
	}
	return strings.TrimSpace(status) != "" || m.unpushedCommits(ctx, root) > 0
}

// Unshared counts what a checkout holds that exists nowhere else.
type Unshared struct {
	Uncommitted int // files changed or added and not committed
	Unpushed    int // commits no branch of a remote has
	Stashed     int
	// Places are the folders the work is in: the checkout, and the
	// worktree of each pin that holds some.
	Places []string
}

func (u Unshared) Any() bool {
	return u.Uncommitted > 0 || u.Unpushed > 0 || u.Stashed > 0
}

func (u Unshared) String() string {
	var parts []string
	if u.Unpushed > 0 {
		parts = append(parts, fmt.Sprintf("%d commit(s) not pushed", u.Unpushed))
	}
	if u.Uncommitted > 0 {
		parts = append(parts, fmt.Sprintf("%d file(s) not committed", u.Uncommitted))
	}
	if u.Stashed > 0 {
		parts = append(parts, fmt.Sprintf("%d stash(es)", u.Stashed))
	}
	return strings.Join(parts, ", ")
}

// UnsharedWork looks through csaw's checkout of a source, and the pin
// worktrees under it, for work that exists nowhere else: files changed and
// not committed, commits no branch of a remote has, and stashes. A command
// that removes the checkout asks this first. A checkout that is not there
// holds nothing.
func (m Manager) UnsharedWork(ctx context.Context, source Source) (Unshared, error) {
	root := source.CheckoutPath(m.Paths)
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Unshared{}, nil
		}
		return Unshared{}, err
	}
	ignoreWorktreesIfPresent(root)

	var found Unshared
	status, err := m.Git.Run(ctx, root, "status", "--porcelain")
	if err != nil {
		return Unshared{}, err
	}
	found.Uncommitted = countLines(status)

	// Every local branch counts, not only the one checked out, and so does
	// a commit made on no branch. A repository with no commit yet has no
	// HEAD to ask about.
	revs := []string{"rev-list", "--count"}
	if _, err := m.Git.Run(ctx, root, "rev-parse", "--quiet", "--verify", "HEAD"); err == nil {
		revs = append(revs, "HEAD")
	}
	commits, err := m.Git.Run(ctx, root, append(revs, "--branches", "--not", "--remotes")...)
	if err != nil {
		return Unshared{}, err
	}
	found.Unpushed = parseCount(commits)

	stashes, err := m.Git.Run(ctx, root, "stash", "list")
	if err != nil {
		return Unshared{}, err
	}
	found.Stashed = countLines(stashes)
	if found.Any() {
		found.Places = append(found.Places, root)
	}

	// A project pinned to this source mounts from a worktree under the
	// checkout, and in symlink mode an edit made in the project lands there.
	worktrees, err := os.ReadDir(filepath.Join(root, WorktreesDirName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Unshared{}, err
	}
	for _, entry := range worktrees {
		if !entry.IsDir() {
			continue
		}
		worktree := filepath.Join(root, WorktreesDirName, entry.Name())
		status, err := m.Git.Run(ctx, worktree, "status", "--porcelain")
		if err != nil {
			// What is left of a worktree git no longer knows is not a
			// checkout, and holds nothing git could tell us about.
			continue
		}
		changed := countLines(status)
		made := 0
		if commits, err := m.Git.Run(ctx, worktree, "rev-list", "--count", "HEAD", "--not", "--remotes", "--branches"); err == nil {
			made = parseCount(commits)
		}
		if changed > 0 || made > 0 {
			found.Uncommitted += changed
			found.Unpushed += made
			found.Places = append(found.Places, worktree)
		}
	}
	return found, nil
}

// PinWorktrees counts the pin worktrees under csaw's checkout of a source:
// one for each project that pins it.
func (m Manager) PinWorktrees(source Source) int {
	entries, err := os.ReadDir(filepath.Join(source.CheckoutPath(m.Paths), WorktreesDirName))
	if err != nil {
		return 0
	}
	count := 0
	for _, entry := range entries {
		if entry.IsDir() {
			count++
		}
	}
	return count
}

func countLines(text string) int {
	count := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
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
		// A worktree whose folder was deleted by hand is still on git's
		// list, and git refuses to add it again until it is pruned.
		_, _ = m.Git.Run(ctx, mainCheckout, "worktree", "prune")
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

// LacksPublishedCommit reports whether the checkout in dir is missing a
// commit its remote has: commit is on a remote-tracking branch or under a
// tag there, and is not in the history of what is checked out. Such a
// checkout is behind that commit or has gone another way from it, so its
// files are not a newer version of the commit's files.
//
// It is false for a commit the checkout holds, and for one that is on no
// remote: a commit its author amended or rebased away is gone on purpose,
// and what the checkout holds now is the newer one.
func (m Manager) LacksPublishedCommit(ctx context.Context, dir string, commit string) bool {
	if !IsCommitID(commit) {
		return false
	}
	if _, err := m.Git.Run(ctx, dir, "merge-base", "--is-ancestor", commit, "HEAD"); err == nil {
		return false
	}
	return m.CommitPublished(ctx, dir, commit)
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

// BranchPushFailedError is a push of one branch that git refused or could
// not make. The branch is in the source's repository on this machine by
// then, so the message says where it is and that it has gone nowhere.
type BranchPushFailedError struct {
	Source string
	Branch string
	Path   string
	Err    error
}

func (e *BranchPushFailedError) Error() string {
	return fmt.Sprintf("%v\nthe branch %s is in %s and has not been pushed. Once the cause is fixed, the same csaw propose sends it: it finds the branch and does not make it again", e.Err, e.Branch, e.Path)
}

func (e *BranchPushFailedError) Unwrap() error { return e.Err }

// PushBranch sends one branch of a source's repository to its remote,
// under the same name. It reports false, and does nothing, when the
// repository has no remote named origin to send it to.
func (m Manager) PushBranch(ctx context.Context, source Source, branch string) (bool, error) {
	root := source.CheckoutPath(m.Paths)
	url, err := m.Git.Run(ctx, root, "remote", "get-url", "origin")
	if err != nil || strings.TrimSpace(url) == "" {
		return false, nil
	}
	ref := "refs/heads/" + branch
	if _, err := m.Git.Run(ctx, root, "push", "origin", ref+":"+ref); err != nil {
		return false, &BranchPushFailedError{Source: source.Name, Branch: branch, Path: root, Err: explainSignIn(err, strings.TrimSpace(url))}
	}
	return true, nil
}
