package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/verify"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func newLockCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lock",
		Short: "Read the project's lock: its digest, and what a change to it does",
		Long: `Read .csaw/lock.yml without changing it or anything else.

  csaw lock digest   one value that stands for everything the lock commits
                     the project to
  csaw lock diff     what a change to the lock does, in words`,
	}
	cmd.AddCommand(newLockDigestCommand())
	cmd.AddCommand(newLockDiffCommand())
	return cmd
}

// lockDigestReport is csaw lock digest --json.
type lockDigestReport struct {
	Digest string `json:"digest"`
	// Lock is the file the digest is of.
	Lock    string `json:"lock"`
	Files   int    `json:"files"`
	Sources int    `json:"sources"`
	// WrittenBy is the csaw that wrote the lock, when the lock says.
	WrittenBy string `json:"written_by,omitempty"`
}

func newLockDigestCommand() *cobra.Command {
	var file string
	cmd := &cobra.Command{
		Use:   "digest",
		Short: "Print one value that stands for everything the lock commits the project to",
		Long: `Print the digest of .csaw/lock.yml: sha256: and 64 hex digits.

The digest covers the tools, each source with its URL, ref and commit, and
each file with its source, mode and content hash. Two locks with the same
digest mount the same files from the same commits. The time the lock was
written, the csaw that wrote it, the profile names and the file sizes are
left out, so the digest changes only when what is mounted changes.

Keep the digest somewhere a pull request cannot write, such as a CI variable
or an approval record, and hold the project to it:

  csaw audit --lock --expect-digest "$APPROVED_DIGEST"
  csaw sync --expect-digest "$APPROVED_DIGEST"

A pull request can change the lock and the policy together. It cannot change
the digest you kept.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			locked, path, err := lockToRead(file)
			if err != nil {
				return err
			}
			digest := lock.Digest(locked)
			if wantsJSON(cmd) {
				report := lockDigestReport{Digest: digest, Lock: path, Files: len(locked.Entries), Sources: len(locked.Sources)}
				if locked.WrittenBy != nil {
					report.WrittenBy = locked.WrittenBy.Csaw
				}
				return emitJSON(cmd, report)
			}
			fmt.Fprintln(cmd.OutOrStdout(), digest)
			return nil
		},
	}
	cmd.Flags().StringVar(&file, "file", "", "read this lock file in place of the project's .csaw/lock.yml")
	return cmd
}

// lockToRead returns the lock a reading command was pointed at: the file
// named, or else the project's own.
func lockToRead(file string) (lock.File, string, error) {
	if file != "" {
		content, err := os.ReadFile(file)
		if err != nil {
			return lock.File{}, "", err
		}
		locked, err := lock.Parse(content)
		if err != nil {
			return lock.File{}, "", fmt.Errorf("%s: %w", file, err)
		}
		return locked, file, nil
	}
	projectRoot, err := targetProjectRoot()
	if err != nil {
		return lock.File{}, "", err
	}
	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return lock.File{}, "", err
	}
	if !found {
		return lock.File{}, "", coded("lock.missing", fmt.Errorf("this project has no %s. csaw use writes one when it mounts a profile", lock.RelPath))
	}
	return locked, lock.RelPath, nil
}

// lockDiffReport is csaw lock diff --json.
type lockDiffReport struct {
	// From and To say which two locks were compared.
	From string `json:"from"`
	To   string `json:"to"`
	// Same is true when the two describe the same mount.
	Same         bool   `json:"same"`
	DigestBefore string `json:"digest_before,omitempty"`
	DigestAfter  string `json:"digest_after,omitempty"`
	// Words says each change as a line; Changes is the same as data.
	Words        []string       `json:"words"`
	Changes      lock.Changes   `json:"changes"`
	BudgetBefore *budget.Report `json:"budget_before,omitempty"`
	BudgetAfter  *budget.Report `json:"budget_after,omitempty"`
}

func newLockDiffCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "diff [<from> [<to>]]",
		Short: "Say in words what a change to the lock does",
		Long: `Compare two versions of .csaw/lock.yml and say what moving from one to the
other does to the project: which sources move to which commits, which files
come, go or change, and how much the context grows or shrinks.

<from> and <to> are git revisions (a branch, a tag, a commit), or the paths
of lock files. With none, the lock in the working tree is compared with the
one last committed. With one, the working tree's is compared with that
revision's.

  csaw lock diff                    # what my uncommitted change does
  csaw lock diff origin/main        # what this branch does, for a review
  csaw lock diff v1.2.0 v1.3.0      # what changed between two releases

A revision that has no lock is read as an empty one, so everything shows as
added.`,
		Args: cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}
			from, to := "HEAD", ""
			if len(args) >= 1 {
				from = args[0]
			}
			if len(args) == 2 {
				to = args[1]
			}

			report, before, after, err := compareLocks(projectRoot, from, to, len(args) == 0)
			if err != nil {
				return err
			}
			fromLabel, toLabel, changes := report.From, report.To, report.Changes
			if wantsJSON(cmd) {
				return emitJSON(cmd, report)
			}

			out := cmd.OutOrStdout()
			for _, side := range []struct {
				at    lockSide
				label string
			}{{before, fromLabel}, {after, toLabel}} {
				if !side.at.found {
					fmt.Fprintf(out, "%s there is no %s in %s; it is read as an empty lock\n", output.SymbolWarn, lock.RelPath, side.label)
				}
			}
			if changes.Empty() {
				fmt.Fprintf(out, "%s the lock is the same in %s and %s: nothing that is mounted changes\n", output.SymbolOK, fromLabel, toLabel)
				return nil
			}
			fmt.Fprintf(out, "From %s to %s, the lock changes in %d %s:\n", fromLabel, toLabel, len(report.Words), pluralize("way", len(report.Words)))
			for _, line := range report.Words {
				fmt.Fprintf(out, "  - %s\n", line)
			}
			if line := budgetChange(report.BudgetBefore, report.BudgetAfter); line != "" {
				fmt.Fprintln(out, line)
			}
			if report.DigestAfter != "" {
				was := ""
				if report.DigestBefore != "" {
					was = output.Faint(" (was " + report.DigestBefore + ")")
				}
				fmt.Fprintf(out, "Digest: %s%s\n", report.DigestAfter, was)
			}
			return nil
		},
	}
	return cmd
}

// compareLocks works out what csaw lock diff reports: what moving a project
// from the lock named by from to the lock named by to does. Each name is a
// git revision, the path of a lock file, or empty for the working tree. It
// is the one comparison csaw has, and csaw report shows its result on the
// page. quiet is for the comparison with HEAD that nobody asked for by
// name: a project with no commit, or none git can read, has an empty lock
// there and that is not an error.
func compareLocks(projectRoot string, from string, to string, quiet bool) (lockDiffReport, lockSide, lockSide, error) {
	before, fromLabel, err := lockAt(projectRoot, from, quiet)
	if err != nil {
		return lockDiffReport{}, lockSide{}, lockSide{}, err
	}
	after, toLabel, err := lockAt(projectRoot, to, false)
	if err != nil {
		return lockDiffReport{}, lockSide{}, lockSide{}, err
	}

	changes := lock.Compare(before.file, after.file)
	report := lockDiffReport{From: fromLabel, To: toLabel, Same: changes.Empty(), Words: changes.Words(), Changes: changes}
	if report.Words == nil {
		report.Words = []string{}
	}
	if before.found {
		report.DigestBefore = lock.Digest(before.file)
		context := budget.Of(before.file)
		report.BudgetBefore = &context
	}
	if after.found {
		report.DigestAfter = lock.Digest(after.file)
		context := budget.Of(after.file)
		report.BudgetAfter = &context
	}
	return report, before, after, nil
}

// budgetChange says how the context grows or shrinks between two locks.
func budgetChange(before *budget.Report, after *budget.Report) string {
	if after == nil {
		return ""
	}
	if !after.Known() || (before != nil && !before.Known()) {
		return "The context cannot be compared: one of the two locks does not record file sizes."
	}
	var was, wasAlways int64
	if before != nil {
		was, wasAlways = before.Tokens, before.AlwaysTokens
	}
	always := fmt.Sprintf("read at the start of every session: %s, was %s", budget.Thousands(after.AlwaysTokens), budget.Thousands(wasAlways))
	switch delta := after.Tokens - was; {
	case delta > 0:
		return fmt.Sprintf("The context grows by about %s tokens, to %s (%s).", budget.Thousands(delta), budget.Thousands(after.Tokens), always)
	case delta < 0:
		return fmt.Sprintf("The context shrinks by about %s tokens, to %s (%s).", budget.Thousands(-delta), budget.Thousands(after.Tokens), always)
	}
	return fmt.Sprintf("The context stays at about %s tokens (%s).", budget.Thousands(after.Tokens), always)
}

type lockSide struct {
	file  lock.File
	found bool
	// isFile is true when the lock was read from a file named on the
	// command line, not from git or the working tree.
	isFile bool
}

// lockAt reads the lock at a git revision, from a file, or (for an empty
// name) from the working tree. A revision with no lock gives an empty one.
// quiet makes a project with no commit at all an empty lock too, for the
// default comparison with HEAD.
func lockAt(projectRoot string, name string, quiet bool) (lockSide, string, error) {
	if name == "" {
		locked, found, err := lock.Read(projectRoot)
		return lockSide{file: locked, found: found}, "the working tree", err
	}
	if info, err := os.Stat(name); err == nil && info.Mode().IsRegular() {
		content, err := os.ReadFile(name)
		if err != nil {
			return lockSide{}, "", err
		}
		locked, err := lock.Parse(content)
		if err != nil {
			return lockSide{}, "", fmt.Errorf("%s: %w", name, err)
		}
		return lockSide{file: locked, found: true, isFile: true}, name, nil
	}
	// A name that starts with a dash would be read by git as an option.
	if strings.HasPrefix(name, "-") {
		return lockSide{}, "", usageError(fmt.Errorf("%q is not a git revision or a lock file", name))
	}
	ctx := context.Background()
	g := git.ExecGit{}
	if _, err := g.Run(ctx, projectRoot, "rev-parse", "--verify", "--quiet", name+"^{commit}"); err != nil {
		if quiet {
			return lockSide{}, name, nil
		}
		return lockSide{}, "", usageError(fmt.Errorf("%q is not a revision git knows here, and not a lock file", name))
	}
	spec := name + ":" + filepath.ToSlash(lock.RelPath)
	if _, err := g.Run(ctx, projectRoot, "cat-file", "-e", spec); err != nil {
		return lockSide{}, name, nil
	}
	content, err := g.Run(ctx, projectRoot, "show", spec)
	if err != nil {
		return lockSide{}, "", err
	}
	locked, err := lock.Parse([]byte(content))
	if err != nil {
		return lockSide{}, "", fmt.Errorf("%s at %s: %w", lock.RelPath, name, err)
	}
	return lockSide{file: locked, found: true}, name, nil
}

// verifyReport is csaw verify --json.
type verifyReport struct {
	Lock   string `json:"lock"`
	Digest string `json:"digest"`
	// ExpectedDigest is the digest given with --expect-digest, and
	// DigestMatches whether the lock has it.
	ExpectedDigest string `json:"expected_digest,omitempty"`
	DigestMatches  *bool  `json:"digest_matches,omitempty"`
	// Bundle is the bundle that was checked, with --bundle.
	Bundle string `json:"bundle,omitempty"`
	OK     bool   `json:"ok"`
	verify.Report
}

func newVerifyCommand() *cobra.Command {
	var expectDigest string
	var bundlePath string
	var strict bool
	cmd := &cobra.Command{
		Use:   "verify",
		Short: "Check the mounted files against the lock by hash, with no source and no network",
		Long: `Check that every file .csaw/lock.yml lists is in the project and holds
exactly what the lock says, by content hash.

It reads the lock and the project's files and nothing else: no source has to
be registered, nothing is fetched, and nothing is changed. That makes it the
check for a place that has the files and not the sources, such as a build
machine or an image the context was copied into.

  csaw verify
  csaw verify --expect-digest "$APPROVED_DIGEST"   # and the lock is the approved one
  csaw verify --bundle context.csawbundle          # check a bundle, not the project

With --bundle it checks a file csaw bundle wrote instead: that the bundle
holds every source file its lock needs, each with the content the lock
records.

Hooks that csaw merged into a tool's own hooks file are recorded in the lock
by a hash of the hooks, not of the file, so only the machine that merged
them can check them. Elsewhere they are listed as unchecked; --strict makes
that a failure.

Exit status is 4 when a file is missing, changed or replaced, or the digest
is not the expected one.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			expected := ""
			if expectDigest != "" {
				parsed, err := lock.ParseDigest(expectDigest)
				if err != nil {
					return usageError(err)
				}
				expected = parsed
			}

			var report verifyReport
			if bundlePath != "" {
				bundled, checked, err := verifyBundle(bundlePath)
				if err != nil {
					return err
				}
				report = verifyReport{Lock: lock.RelPath + " in the bundle", Digest: lock.Digest(bundled), Bundle: bundlePath, Report: checked}
			} else {
				projectRoot, err := targetProjectRoot()
				if err != nil {
					return err
				}
				locked, found, err := lock.Read(projectRoot)
				if err != nil {
					return err
				}
				if !found {
					return coded("lock.missing", fmt.Errorf("this project has no %s, so there is nothing to check the files against", lock.RelPath))
				}
				// The machine's own record, where there is one, lets merged
				// hooks be checked too. A project that has none is still
				// checked: that is the case verify is for.
				state, err := workspace.ReadMountState(projectRoot)
				if err != nil {
					state = workspace.MountState{}
				}
				report = verifyReport{Lock: lock.RelPath, Digest: lock.Digest(locked), Report: verify.Project(projectRoot, locked, state)}
			}

			report.OK = report.Report.OK(strict)
			if expected != "" {
				matches := report.Digest == expected
				report.ExpectedDigest = expected
				report.DigestMatches = &matches
				report.OK = report.OK && matches
			}

			if wantsJSON(cmd) {
				if err := emitJSON(cmd, report); err != nil {
					return err
				}
			} else {
				out := cmd.OutOrStdout()
				for _, problem := range report.Problems {
					line := fmt.Sprintf("%s %s is %s", output.SymbolErr, problem.Path, problem.Problem)
					if problem.Detail != "" {
						line += output.Faint(" (" + problem.Detail + ")")
					}
					fmt.Fprintln(out, line)
				}
				for _, problem := range report.Unchecked {
					fmt.Fprintf(out, "%s %s was not checked%s\n", output.SymbolWarn, problem.Path, output.Faint(" ("+problem.Detail+")"))
				}
				what := "in the project"
				if bundlePath != "" {
					what = "in " + bundlePath
				}
				if len(report.Problems) == 0 {
					fmt.Fprintf(out, "%s %d of %d %s %s hold what the lock says\n", output.SymbolOK, report.Verified, report.Files, pluralize("file", report.Files), what)
				}
				fmt.Fprintf(out, "  %s %s\n", output.Faint("digest:"), report.Digest)
			}

			if report.DigestMatches != nil && !*report.DigestMatches {
				return findingsError("lock.digest_mismatch", fmt.Errorf("the lock's digest is %s, and %s was expected: this is not the lock that was approved. csaw lock diff says what a change to the lock does", report.Digest, expected))
			}
			if len(report.Problems) > 0 {
				paths := make([]string, 0, len(report.Problems))
				under := map[string]bool{}
				for _, problem := range report.Problems {
					paths = append(paths, problem.Path)
					if problem.Personal != "" {
						under[problem.Personal] = true
					}
				}
				fix := "csaw sync puts back what the lock describes"
				if len(under) > 0 {
					// A sync leaves a personal file where it is.
					names := make([]string, 0, len(under))
					for name := range under {
						names = append(names, "'"+name+"/**'")
					}
					sort.Strings(names)
					fix += fmt.Sprintf(", except under a personal file of yours: csaw unmount %s takes yours out and brings the locked %s back", strings.Join(names, " "), pluralize("file", len(names)))
				}
				if bundlePath != "" {
					fix = "the bundle is damaged or was changed; make it again with csaw bundle"
				}
				return findingsError("verify.failed", fmt.Errorf("%d of %d %s %s not what the lock says: %s. %s", len(paths), report.Files, pluralize("file", report.Files), isAre(len(paths)), summarizePaths(paths), fix))
			}
			if strict && len(report.Unchecked) > 0 {
				return findingsError("verify.unchecked", fmt.Errorf("%d of the lock's entries could not be checked from the lock alone, and --strict asks for every one", len(report.Unchecked)))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&expectDigest, "expect-digest", "", "also fail unless the lock has this digest (csaw lock digest prints it)")
	cmd.Flags().StringVar(&bundlePath, "bundle", "", "check a bundle csaw bundle wrote, in place of the project")
	cmd.Flags().BoolVar(&strict, "strict", false, "fail when an entry could not be checked from the lock alone")
	return cmd
}

func isAre(count int) string {
	if count == 1 {
		return "is"
	}
	return "are"
}
