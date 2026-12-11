package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/catalog"
	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/report"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// reportsDirName is the folder under csaw's home that pages are written to
// when --out does not say where.
const reportsDirName = "reports"

// openReport opens a written page in the browser. It is a variable so the
// tests can put something else in its place: no test starts a browser.
var openReport = report.Open

// reportAtTerminal reports whether a person is at a terminal to look at
// the page. A variable for the same reason: a test has no terminal.
var reportAtTerminal = isInteractive

// reportResult is what csaw report --json gives as its result.
type reportResult struct {
	// Report is the file the page was written to.
	Report string `json:"report"`
	// Bytes is the size of the page.
	Bytes int `json:"bytes"`
	// Opened is true when csaw handed the page to the browser.
	Opened bool `json:"opened"`
	// ComparedWith is what the page counts the lock's changes from: the
	// revision --compare names, or HEAD.
	ComparedWith string `json:"compared_with"`
}

func newReportCommand() *cobra.Command {
	var outPath string
	var noOpen bool
	var compare string

	cmd := &cobra.Command{
		Use:   "report",
		Short: "Write one HTML page that shows this project's context, and open it",
		Long: `Write a page that shows this project's AI context, and open it in the
browser: whether the mount matches the lock, what changed in the lock, how
much context there is and of what kind, which source each file comes from
and which tool reads it, each rule of the policy and whether the project
meets it, what csaw audit found and the command that fixes it, every mounted
file, and what the sources hold that is not mounted here.

The page is one HTML file. It loads nothing from anywhere, so it reads the
same offline, attached to a CI run, or sent to someone, and it does not say
where the project is on this machine: it is shown by its folder's name.

csaw report reads the project and changes nothing in it. By default the page
goes under csaw's home, one file a project, written over on each run:

  csaw report                       # write the page and open it
  csaw report --out context.html    # write it where you say
  csaw report --no-open             # write it and leave the browser alone

What changed in the lock is what csaw lock diff says: by default the lock in
the working tree against the one last committed. --compare counts from
another revision, so a reviewer sees what a pull request does:

  csaw report --compare origin/main # what this branch changes, against main

The browser is opened only for a person at a terminal: never with --json,
in CI, or when csaw's input is not a terminal.

The page is for reading. A script should read csaw status --json and
csaw audit --json, whose fields are stable; what is inside the page is not.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}
			manager, err := newSourcesManager()
			if err != nil {
				return err
			}
			projectRoot, err := targetProjectRoot()
			if err != nil {
				return err
			}

			target, err := reportPath(paths, projectRoot, outPath)
			if err != nil {
				return err
			}
			inputs, err := reportInputs(context.Background(), projectRoot, paths, manager, compare)
			if err != nil {
				return err
			}
			page, err := report.Render(report.Build(inputs))
			if err != nil {
				return err
			}

			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			// Through a temporary file and a rename: a link standing at
			// the path is replaced, never written through.
			if err := runtime.WriteFileAtomic(target, page, 0o644); err != nil {
				return err
			}

			result := reportResult{Report: target, Bytes: len(page), ComparedWith: comparedWith(compare)}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s wrote %s (%d bytes)\n", output.SymbolOK, target, len(page))
			switch {
			case noOpen, wantsJSON(cmd):
				// Asked not to, or run by a program: the page is written
				// and that is all.
			case !reportAtTerminal():
				fmt.Fprintf(out, "  %s\n", output.Faint("not opened: csaw opens the browser only for a person at a terminal"))
			default:
				if err := openReport(target); err != nil {
					output.Warnf("could not open the page: %v. Open the file yourself.", err)
				} else {
					result.Opened = true
				}
			}
			setResult(result)
			return nil
		},
	}

	cmd.Flags().StringVarP(&outPath, "out", "o", "", "the file to write (default: one file for this project under csaw's home)")
	cmd.Flags().BoolVar(&noOpen, "no-open", false, "write the page and do not open it in the browser")
	cmd.Flags().StringVar(&compare, "compare", "", "count the lock's changes from this revision: a branch, a tag or a commit (default: the last commit)")
	return cmd
}

// comparedWith names what a page counts the lock's changes from: the
// revision --compare gave, or the last commit.
func comparedWith(compare string) string {
	if compare == "" {
		return "HEAD"
	}
	return compare
}

// reportLockChanges asks csaw lock diff's own comparison what the lock in
// the working tree changes against the lock at compare, or against the one
// last committed when compare is empty. A revision that was named and that
// git does not know is the caller's mistake, as it is for csaw lock diff.
// The comparison with the last commit was not asked for by name, so there
// a lock that cannot be read becomes something the page says, not a
// reason to write no page.
func reportLockChanges(ctx context.Context, projectRoot string, compare string) (report.LockDiff, error) {
	changes := report.LockDiff{From: comparedWith(compare), To: "the working tree", Default: compare == ""}
	diff, before, after, err := compareLocks(projectRoot, changes.From, "", changes.Default)
	if err != nil {
		if !changes.Default {
			return changes, err
		}
		changes.Unreadable = err.Error()
		return changes, nil
	}
	changes.From, changes.To = diff.From, diff.To
	changes.FromFile = before.isFile
	changes.BeforeFound, changes.AfterFound = before.found, after.found
	changes.Changes = diff.Changes
	changes.DigestBefore, changes.DigestAfter = diff.DigestBefore, diff.DigestAfter
	changes.BudgetBefore, changes.BudgetAfter = diff.BudgetBefore, diff.BudgetAfter
	changes.BudgetWords = budgetChange(diff.BudgetBefore, diff.BudgetAfter)
	changes.Files, changes.Sources = len(after.file.Entries), len(after.file.Sources)

	// With no lock to start from and no revision named, say why: the
	// project is not in git, or nothing is committed in it yet.
	if changes.Default && !before.found {
		g := git.ExecGit{}
		if _, err := g.Run(ctx, projectRoot, "rev-parse", "--git-dir"); err != nil {
			changes.NoGit = true
		} else if _, err := g.Run(ctx, projectRoot, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
			changes.NoCommit = true
		}
	}
	return changes, nil
}

// reportPath is the file a page is written to: the one --out names, or the
// project's own file under csaw's home. It is absolute either way, so what
// csaw prints can be opened from anywhere.
func reportPath(paths runtime.Paths, projectRoot string, outPath string) (string, error) {
	if outPath == "" {
		return filepath.Join(paths.Root, reportsDirName, reportFileName(projectRoot)), nil
	}
	target, err := filepath.Abs(outPath)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		return "", usageError(fmt.Errorf("--out %s is a folder: give the file to write, such as %s", outPath, filepath.Join(outPath, "context.html")))
	}
	return target, nil
}

// reportFileName names a project's page under csaw's home: the project
// folder's name, so a person can find it, and part of a hash of the
// project's path, so two projects whose folders share a name do not write
// over each other's.
func reportFileName(projectRoot string) string {
	sum := sha256.Sum256([]byte(runtime.NormalizeFSPath(projectRoot)))
	var name strings.Builder
	for _, char := range filepath.Base(filepath.Clean(projectRoot)) {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9', char == '-', char == '_', char == '.':
			name.WriteRune(char)
		default:
			name.WriteRune('-')
		}
		if name.Len() >= 48 {
			break
		}
	}
	folder := strings.Trim(name.String(), ".-")
	if folder == "" {
		folder = "project"
	}
	return folder + "-" + hex.EncodeToString(sum[:])[:12] + ".html"
}

// reportInputs gathers what a page is built from, by calling what csaw
// status, csaw audit and csaw find call. It reads and changes nothing.
func reportInputs(ctx context.Context, projectRoot string, paths runtime.Paths, manager sources.Manager, compare string) (report.Inputs, error) {
	inputs := report.Inputs{
		ProjectRoot: projectRoot,
		CsawHome:    paths.Root,
		Version:     version,
		Now:         time.Now(),
	}
	if home, err := os.UserHomeDir(); err == nil {
		inputs.HomeDir = home
	}

	var err error
	if inputs.Status, err = inspect.BuildReport(ctx, projectRoot, paths, manager); err != nil {
		return inputs, err
	}
	if inputs.Audit, err = audit.RunWith(projectRoot, paths, audit.Options{}); err != nil {
		return inputs, err
	}
	if inputs.Limits, err = audit.LimitsFor(projectRoot); err != nil {
		return inputs, err
	}
	if inputs.Policy, _, _, err = audit.LoadPolicy(projectRoot); err != nil {
		return inputs, err
	}
	if inputs.OrgPolicies, err = audit.OrgPolicies(); err != nil {
		return inputs, err
	}
	if inputs.LockChanges, err = reportLockChanges(ctx, projectRoot, compare); err != nil {
		return inputs, err
	}

	// What is mounted, with each file's size, or the lock when nothing is.
	mounted, from, err := mountedAsLock(projectRoot)
	switch {
	case err == nil && from == "lock":
		inputs.Mounted, inputs.FromLock = mounted, true
	case err == nil:
		inputs.Mounted = budget.WithSizes(projectRoot, mounted)
	case classify(err).Code == "which.not_mounted":
		inputs.Mounted = lock.File{}
	default:
		return inputs, err
	}

	// What the sources hold, as csaw find lists it when given no words.
	roots, err := standingCatalog(manager)
	if err != nil {
		return inputs, err
	}
	items, err := catalog.List(roots)
	if err != nil {
		return inputs, err
	}
	inputs.Offered = catalog.Search(items, catalog.Query{})
	inputs.OfferedSources = len(roots)

	// Every local path the page must not show: where each source is on
	// this machine, and a source's address when that is a path.
	config, err := manager.Load()
	if err != nil {
		return inputs, err
	}
	local := func(path string) {
		if path != "" {
			inputs.LocalPaths = append(inputs.LocalPaths, path)
		}
	}
	for _, source := range config.Sources {
		local(source.Path)
		local(source.CheckoutPath(paths))
		if sources.IsLocalURL(source.URL) {
			local(source.URL)
		}
	}
	for _, root := range roots {
		local(root.Root)
	}
	for _, source := range inputs.Mounted.Sources {
		if sources.IsLocalURL(source.URL) {
			local(source.URL)
		}
	}
	for _, source := range inputs.Status.Sources {
		if sources.IsLocalURL(source.URL) {
			local(source.URL)
		}
	}
	// The lock that was compared with can name a source by a path that no
	// lock or source here names any more.
	for _, source := range inputs.LockChanges.Changes.Sources {
		for _, url := range []string{source.URL, source.URLBefore} {
			if sources.IsLocalURL(url) {
				local(url)
			}
		}
	}
	// A lock file that was compared with is somewhere on this machine.
	if inputs.LockChanges.FromFile {
		local(inputs.LockChanges.From)
		if full, err := filepath.Abs(inputs.LockChanges.From); err == nil {
			local(full)
		}
	}
	return inputs, nil
}
