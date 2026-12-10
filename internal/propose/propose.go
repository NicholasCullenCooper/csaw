// Package propose turns edits made to mounted copies into a branch on the
// source they came from.
//
// A mounted copy is the project's own file, so an edit to it goes nowhere.
// The edit is still the most useful thing an agent can produce about a
// skill or a rule: it was made while using it. Branch takes the edited
// files, puts them on a new branch of the source at the commit the copies
// came from, and commits them. The diff of that branch is exactly the
// edit, ready for whoever owns the source to review.
//
// The source's own checkout is never changed: the branch is made in a
// temporary worktree beside it, which is removed again.
package propose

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

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// BranchPrefix starts the name of a branch csaw makes when none is given.
const BranchPrefix = "csaw/propose-"

// File is one edited copy to propose.
type File struct {
	// ProjectPath is where the copy is in the project, and SourcePath
	// where the file is in its source.
	ProjectPath string
	SourcePath  string
	// Content is the copy as it is now.
	Content    []byte
	Executable bool
	// MountedSHA256 is the hash of what csaw mounted: the file the edit
	// was made to.
	MountedSHA256 string
}

// Request asks for a branch.
type Request struct {
	Git git.Git
	// Checkout is the source's repository on this machine.
	Checkout string
	// Base is the commit the copies were mounted from. Empty means the
	// commit the checkout is at.
	Base string
	// Branch names the branch; empty means a name made from the edit.
	Branch  string
	Message string
	Files   []File
	// Scratch is a folder to make the temporary worktree in.
	Scratch string
}

// Result is the branch that was made.
type Result struct {
	Branch string
	Commit string
	Base   string
	// Existed is true when the branch was already there holding exactly
	// this edit, and nothing was committed.
	Existed bool
}

// BaseMoved is the error for a copy that was not mounted from the commit
// its source records: the edit cannot be told from that difference.
type BaseMoved struct {
	Files []File
	Base  string
}

func (e *BaseMoved) Error() string {
	paths := make([]string, 0, len(e.Files))
	for _, file := range e.Files {
		paths = append(paths, file.ProjectPath)
	}
	return fmt.Sprintf("%s %s not mounted from the file commit %.12s of the source holds, so csaw cannot tell your edit from that difference. csaw update brings the mount in line with its source; an edited copy is kept, so make the edit again on the fresh copy, then propose it",
		strings.Join(paths, ", "), wasWere(len(paths)), e.Base)
}

// BranchTaken is the error for a branch name that already holds something
// other than this edit.
type BranchTaken struct {
	Branch string
}

func (e *BranchTaken) Error() string {
	return fmt.Sprintf("the source already has a branch named %s, and it does not hold this edit. Give another name with --branch", e.Branch)
}

func wasWere(count int) string {
	if count == 1 {
		return "was"
	}
	return "were"
}

// DefaultBranch names a branch after the edit itself: the same edit to the
// same files from the same commit always gets the same name, so proposing
// it twice makes one branch.
func DefaultBranch(base string, files []File) string {
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].SourcePath < sorted[j].SourcePath })
	hash := sha256.New()
	hash.Write([]byte(base))
	for _, file := range sorted {
		sum := sha256.Sum256(file.Content)
		hash.Write([]byte("\x00" + file.SourcePath + "\x00"))
		hash.Write(sum[:])
	}
	return BranchPrefix + hex.EncodeToString(hash.Sum(nil))[:10]
}

// DefaultMessage is the commit message when none is given. It names the
// source's files and nothing about the project the edit was made in.
func DefaultMessage(files []File) string {
	paths := make([]string, 0, len(files))
	for _, file := range files {
		paths = append(paths, file.SourcePath)
	}
	sort.Strings(paths)
	subject := "Propose an edit to " + paths[0]
	if len(paths) > 1 {
		subject = fmt.Sprintf("Propose edits to %d files", len(paths))
	}
	return subject + "\n\nEdited in a mounted copy and sent with csaw propose:\n\n- " + strings.Join(paths, "\n- ") + "\n"
}

// Branch makes the branch and commits the edit to it.
func Branch(ctx context.Context, request Request) (Result, error) {
	if len(request.Files) == 0 {
		return Result{}, errors.New("there is no edit to propose")
	}
	run := func(dir string, args ...string) (string, error) { return request.Git.Run(ctx, dir, args...) }
	for _, file := range request.Files {
		if !workspace.InsideRel(file.SourcePath) || file.SourcePath == "" || workspace.TouchesGitDir(file.SourcePath) {
			return Result{}, fmt.Errorf("the source path %q does not name a file inside the source", file.SourcePath)
		}
	}

	base := request.Base
	if base == "" {
		head, err := run(request.Checkout, "rev-parse", "HEAD")
		if err != nil {
			return Result{}, fmt.Errorf("the source has no commit to branch from: %w", err)
		}
		base = strings.TrimSpace(head)
	}
	branch := request.Branch
	if branch == "" {
		branch = DefaultBranch(base, request.Files)
	}
	if err := sources.ValidRef(branch); err != nil || strings.HasPrefix(branch, "-") || branch == "HEAD" {
		return Result{}, fmt.Errorf("%q is not a name a branch can have", branch)
	}
	if _, err := run(request.Checkout, "check-ref-format", "--branch", branch); err != nil {
		return Result{}, fmt.Errorf("%q is not a name a branch can have", branch)
	}
	message := request.Message
	if strings.TrimSpace(message) == "" {
		message = DefaultMessage(request.Files)
	}

	exists := false
	if _, err := run(request.Checkout, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
		exists = true
	}

	if err := os.MkdirAll(request.Scratch, 0o755); err != nil {
		return Result{}, err
	}
	dir, err := os.MkdirTemp(request.Scratch, "propose-*")
	if err != nil {
		return Result{}, err
	}
	tree := filepath.Join(dir, "source")
	defer func() {
		// Not the caller's context: this has to run even if that one was
		// cancelled.
		background := context.Background()
		_, _ = request.Git.Run(background, request.Checkout, "worktree", "remove", "--force", tree)
		_ = os.RemoveAll(dir)
		_, _ = request.Git.Run(background, request.Checkout, "worktree", "prune")
	}()

	at := base
	if exists {
		at = "refs/heads/" + branch
	}
	if _, err := run(request.Checkout, "worktree", "add", "--detach", tree, at); err != nil {
		return Result{}, fmt.Errorf("could not check out %.12s of the source: %w", at, err)
	}

	if exists {
		// The branch is this edit already, or it is something else.
		for _, file := range request.Files {
			held, err := os.ReadFile(filepath.Join(tree, filepath.FromSlash(file.SourcePath)))
			if err != nil || sha256.Sum256(held) != sha256.Sum256(file.Content) {
				return Result{}, &BranchTaken{Branch: branch}
			}
		}
		commit, err := run(request.Checkout, "rev-parse", "refs/heads/"+branch)
		if err != nil {
			return Result{}, err
		}
		return Result{Branch: branch, Commit: strings.TrimSpace(commit), Base: base, Existed: true}, nil
	}

	// Each copy has to be an edit of the file this commit holds.
	var moved []File
	for _, file := range request.Files {
		if file.MountedSHA256 == "" {
			continue
		}
		hash, err := workspace.FileSHA256(filepath.Join(tree, filepath.FromSlash(file.SourcePath)))
		if err != nil || hash != file.MountedSHA256 {
			moved = append(moved, file)
		}
	}
	if len(moved) > 0 {
		return Result{}, &BaseMoved{Files: moved, Base: base}
	}

	if _, err := run(tree, "checkout", "-b", branch); err != nil {
		return Result{}, err
	}
	var paths []string
	for _, file := range request.Files {
		target := filepath.Join(tree, filepath.FromSlash(file.SourcePath))
		perm := os.FileMode(0o644)
		if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() {
			perm = info.Mode().Perm()
		}
		if file.Executable {
			perm |= 0o111
		}
		// Replaced, not written through: a link at this path in the
		// source would otherwise send the edit somewhere else.
		if err := runtime.ReplaceFileAtomic(target, file.Content, perm); err != nil {
			return Result{}, err
		}
		paths = append(paths, file.SourcePath)
	}
	sort.Strings(paths)
	if _, err := run(tree, append([]string{"add", "--"}, paths...)...); err != nil {
		return Result{}, err
	}
	if status, err := run(tree, "status", "--porcelain", "--untracked-files=no"); err == nil && strings.TrimSpace(status) == "" {
		_, _ = run(tree, "checkout", "--detach")
		_, _ = run(request.Checkout, "branch", "-D", branch)
		return Result{}, errors.New("the copies hold what the source already has at that commit, so there is no edit to propose")
	}
	if _, err := run(tree, "commit", "-m", message); err != nil {
		_, _ = run(tree, "checkout", "--detach")
		_, _ = run(request.Checkout, "branch", "-D", branch)
		return Result{}, fmt.Errorf("git could not commit the edit: %w", err)
	}
	commit, err := run(tree, "rev-parse", "HEAD")
	if err != nil {
		return Result{}, err
	}
	return Result{Branch: branch, Commit: strings.TrimSpace(commit), Base: base}, nil
}
