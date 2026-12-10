package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/vendor"
)

// newVendorCommand wires up `csaw vendor ...` subcommands. The vendor
// feature is csaw's safe-consumer primitive for external agent-context
// catalogs (skills.sh, APM packages, awesome-copilot, internal bundles).
// Vendored content lives under <registry>/vendor/<name>/ with full
// provenance and hashes; nothing under vendor/ ever projects to a
// mounted project until explicitly promoted via `csaw vendor promote`.
//
// See docs/planning/vendors-design.md for the design rationale.
func newVendorCommand() *cobra.Command {
	root := &cobra.Command{
		Use:   "vendor",
		Short: "Bring third-party context into a source for review before any of it mounts",
		Long: `csaw vendor is the safe-consumer primitive for external agent-context
catalogs (skills.sh, APM packages, awesome-copilot, internal bundle
manifests, any git repo).

Workflow:
  1. Declare a vendor in your source's csaw.yml (csaw vendor add ...)
  2. Fetch it into <source>/vendor/<name>/ with hashes locked
     (csaw vendor sync)
  3. Review content findings and drift between the vendored copy,
     upstream, and promoted files
     (csaw vendor audit)
  4. Copy reviewed files into your real csaw kind directories
     (csaw vendor promote <vendor>/<path> --into <dest>)

Vendored content NEVER projects to a mounted project. Only files copied
into real kind directories (skills/, agents/, rules/, etc.) via promote
or by hand authoring will mount.

Run csaw vendor <subcommand> --help for details.`,
	}
	root.AddCommand(newVendorAddCommand())
	root.AddCommand(newVendorListCommand())
	root.AddCommand(newVendorSyncCommand())
	root.AddCommand(newVendorAuditCommand())
	root.AddCommand(newVendorPromoteCommand())
	root.AddCommand(newVendorRemoveCommand())
	return root
}

// vendorRegistryRoot resolves the working directory as a csaw source
// registry root. Returns the absolute path. Today this defers to the
// current working directory; in the future it could resolve via a source
// catalog lookup.
func vendorRegistryRoot() (string, error) {
	wd, err := filepath.Abs(".")
	if err != nil {
		return "", err
	}
	return wd, nil
}

// requireVendorSource refuses a folder that is plainly not a source: one
// with no csaw.yml that is not registered as a source either. csaw vendor
// acts on the folder it is run from, and run from a project it would write
// a csaw.yml, a vendor/ folder, and a lockfile among the project's files.
func requireVendorSource(root string) error {
	if _, err := os.Lstat(filepath.Join(root, vendor.ManifestFileName)); err == nil {
		return nil
	}
	if manager, err := newSourcesManager(); err == nil {
		if cfg, err := manager.Load(); err == nil {
			for _, source := range cfg.Sources {
				if sameFolder(root, source.CheckoutPath(manager.Paths)) {
					return nil
				}
			}
		}
	}
	return fmt.Errorf("this folder is not a csaw source: it has no csaw.yml and is not registered as one. csaw vendor works on the source it is run from, so change to that source's folder first (csaw init <dir> makes a new one)")
}

func vendorCacheRoot(paths runtime.Paths) string {
	return filepath.Join(paths.State, "vendor-cache")
}

// --- subcommands ---

func newVendorAddCommand() *cobra.Command {
	var (
		ref     string
		include []string
		exclude []string
	)
	cmd := &cobra.Command{
		Use:   "add <name> <url-or-shorthand>",
		Short: "Declare a vendor in the current source's csaw.yml (does not sync)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			registryRoot, err := vendorRegistryRoot()
			if err != nil {
				return err
			}
			if err := requireVendorSource(registryRoot); err != nil {
				return err
			}
			name, raw := args[0], args[1]

			// Normalize shorthand here too so the user sees the canonical
			// URL stored in csaw.yml, not the shorthand.
			url := raw
			extractedRef := ""
			if sources.IsShorthand(raw) {
				parsed, err := sources.ParseShorthand(raw)
				if err != nil {
					return err
				}
				url = parsed.URL
				extractedRef = parsed.Ref
			}
			if ref == "" {
				ref = extractedRef
			}

			decl := vendor.Declaration{
				Name: name, URL: url, Ref: ref,
				Include: include, Exclude: exclude,
			}
			// Printed as a URL is printed everywhere else: without what
			// signs in to it.
			described := map[string]any{"name": name, "url": sources.ShareableURL(url), "ref": ref}
			if isDryRun(cmd) {
				if err := decl.Validate(); err != nil {
					return err
				}
				if existing, err := vendor.LoadDeclarations(registryRoot); err == nil {
					for _, other := range existing {
						if other.Name == name {
							return fmt.Errorf("vendor %q is already declared in csaw.yml", name)
						}
					}
				}
				showPlan(cmd, []planStep{{Action: "declare", Path: "csaw.yml", Detail: "vendor " + name + " from " + sources.ShareableURL(url) + "; nothing is fetched until csaw vendor sync " + name}}, described)
				return nil
			}
			if err := vendor.AddDeclaration(registryRoot, decl); err != nil {
				return err
			}
			setResult(described)
			output.Successf("declared vendor %q (%s)", name, sources.ShareableURL(url))
			fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", output.Faint("Next: csaw vendor sync "+name))
			return nil
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "git ref (branch/tag/commit) to track")
	cmd.Flags().StringArrayVar(&include, "include", nil, "glob pattern to include (repeatable; default: all)")
	cmd.Flags().StringArrayVar(&exclude, "exclude", nil, "glob pattern to exclude after include (repeatable)")
	return cmd
}

// vendorDoc is one declared vendor, as --json describes it.
type vendorDoc struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Ref  string `json:"ref,omitempty"`
	// Synced is false until csaw vendor sync has fetched the vendor.
	Synced   bool   `json:"synced"`
	Files    int    `json:"files"`
	Commit   string `json:"commit,omitempty"`
	SyncedAt string `json:"synced_at,omitempty"`
	// Findings counts what the built-in content checks flagged on the
	// last sync; Scanner is the configured scanner's verdict, if one ran.
	Findings int    `json:"findings"`
	Scanner  string `json:"scanner,omitempty"`
}

type vendorListReport struct {
	Vendors []vendorDoc `json:"vendors"`
}

// vendorFinding is one line of csaw vendor audit --json. Which fields are
// set depends on the list it is in.
type vendorFinding struct {
	Vendor     string `json:"vendor"`
	Path       string `json:"path,omitempty"`
	Check      string `json:"check,omitempty"`
	Detail     string `json:"detail,omitempty"`
	Ref        string `json:"ref,omitempty"`
	Commit     string `json:"commit,omitempty"`
	Upstream   string `json:"upstream,omitempty"`
	PromotedTo string `json:"promoted_to,omitempty"`
}

type vendorAuditReport struct {
	Content        []vendorFinding `json:"content"`
	LocalDrift     []vendorFinding `json:"local_drift"`
	UpstreamDrift  []vendorFinding `json:"upstream_drift"`
	PromotionDrift []vendorFinding `json:"promotion_drift"`
}

func newVendorListCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List declared vendors and their sync state",
		RunE: func(cmd *cobra.Command, args []string) error {
			registryRoot, err := vendorRegistryRoot()
			if err != nil {
				return err
			}
			if err := requireVendorSource(registryRoot); err != nil {
				return err
			}
			decls, err := vendor.LoadDeclarations(registryRoot)
			if err != nil {
				return err
			}
			lf, err := vendor.LoadLockfile(registryRoot)
			if err != nil {
				return err
			}

			if wantsJSON(cmd) {
				report := vendorListReport{Vendors: []vendorDoc{}}
				for _, d := range decls {
					doc := vendorDoc{Name: d.Name, URL: sources.ShareableURL(d.URL), Ref: d.Ref}
					if state, synced := lf.Vendors[d.Name]; synced {
						doc.Synced = true
						doc.Files = len(state.Files)
						doc.Commit = state.RefResolved
						doc.SyncedAt = state.SyncedAt.UTC().Format(time.RFC3339)
						doc.Findings = len(state.Findings)
						doc.Scanner = state.ScannerStatus
					}
					report.Vendors = append(report.Vendors, doc)
				}
				return emitJSON(cmd, report)
			}

			if len(decls) == 0 {
				output.Muted("no vendors declared in csaw.yml")
				fmt.Fprintf(cmd.OutOrStdout(), "\n  %s\n",
					output.Faint("Declare one: csaw vendor add <name> <git-url-or-gh:org/repo>"))
				return nil
			}

			output.Header("vendors")
			fmt.Fprintln(cmd.OutOrStdout())
			for _, d := range decls {
				refLabel := d.Ref
				if refLabel == "" {
					refLabel = "(default branch)"
				}
				fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", d.Name)
				fmt.Fprintf(cmd.OutOrStdout(), "    %s %s @ %s\n", output.Faint("url:"), d.URL, refLabel)
				state, synced := lf.Vendors[d.Name]
				if !synced {
					fmt.Fprintf(cmd.OutOrStdout(), "    %s %s\n", output.Faint("status:"), "not yet synced")
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "    %s %d file(s), last sync %s, locked at %s\n",
						output.Faint("status:"),
						len(state.Files),
						timeSince(state.SyncedAt),
						state.RefResolved[:min(12, len(state.RefResolved))])
					if len(state.Findings) > 0 || strings.HasPrefix(state.ScannerStatus, "failed") {
						verdict := fmt.Sprintf("%d content finding(s)", len(state.Findings))
						if strings.HasPrefix(state.ScannerStatus, "failed") {
							verdict += "; scanner " + state.ScannerStatus
						}
						fmt.Fprintf(cmd.OutOrStdout(), "    %s %s\n", output.Faint("review:"), output.Warn(verdict))
					}
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			return nil
		},
	}
}

func newVendorSyncCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "sync [<name>]",
		Short: "Fetch one or all declared vendors into <source>/vendor/<name>/",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			registryRoot, err := vendorRegistryRoot()
			if err != nil {
				return err
			}
			if err := requireVendorSource(registryRoot); err != nil {
				return err
			}
			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}
			cacheRoot := vendorCacheRoot(paths)

			decls, err := vendor.LoadDeclarations(registryRoot)
			if err != nil {
				return err
			}
			if len(decls) == 0 {
				return fmt.Errorf("no vendors declared in csaw.yml")
			}

			var targets []vendor.Declaration
			if len(args) == 1 {
				name := args[0]
				for _, d := range decls {
					if d.Name == name {
						targets = []vendor.Declaration{d}
						break
					}
				}
				if len(targets) == 0 {
					return fmt.Errorf("vendor %q not declared in csaw.yml", name)
				}
			} else {
				targets = decls
			}
			if isDryRun(cmd) {
				steps := make([]planStep, 0, len(targets))
				names := make([]string, 0, len(targets))
				for _, target := range targets {
					ref := target.Ref
					if ref == "" {
						ref = "its default branch"
					}
					names = append(names, target.Name)
					steps = append(steps, planStep{Action: "sync", Path: "vendor/" + target.Name, Detail: "to what " + ref + " names at " + sources.ShareableURL(target.URL) + " now; upstream is not asked until the real run"})
				}
				showPlan(cmd, steps, map[string]any{"vendors": names})
				return nil
			}
			synced := []string{}
			keepResultOnFailure()
			defer func() { setResult(map[string]any{"vendors": synced}) }()

			scanner := ""
			if manager, err := newSourcesManager(); err == nil {
				if cfg, err := manager.Load(); err == nil {
					scanner = cfg.Scanner
				}
			}

			ctx := context.Background()
			var failed []string
			for _, d := range targets {
				fmt.Fprintf(cmd.OutOrStdout(), "  %s syncing %s...\n", output.Faint("→"), d.Name)
				res, err := vendor.SyncWithOptions(ctx, git.ExecGit{}, d, registryRoot, cacheRoot, vendor.SyncOptions{Force: force, Scanner: scanner})
				if err != nil {
					if len(targets) == 1 {
						return err
					}
					// One vendor that cannot be synced does not hold up
					// the others: each has its own folder and lock entry.
					output.Errorf("%s: %v", d.Name, err)
					failed = append(failed, d.Name)
					continue
				}
				moved := ""
				if res.Previous != "" && res.Previous != res.RefResolved {
					moved = fmt.Sprintf(" (was %s)", res.Previous[:min(12, len(res.Previous))])
				}
				synced = append(synced, res.Name)
				output.Successf("%s · %d file(s) @ %s%s", res.Name, res.FilesAdded, res.RefResolved[:min(12, len(res.RefResolved))], moved)
				if len(res.SkippedLinks) > 0 {
					output.Warnf("%d link(s) in %s were not vendored because they lead out of its repository or to a folder: %s", len(res.SkippedLinks), res.Name, summarizePaths(res.SkippedLinks))
				}
				if len(res.Findings) > 0 {
					output.Warnf("%d content finding(s) in %s; run csaw vendor audit to review (promote needs --accept-findings for a flagged file)", len(res.Findings), res.Name)
				}
				if res.ScannerStatus != "" {
					if strings.HasPrefix(res.ScannerStatus, "failed") {
						output.Warnf("scanner %s for %s; log: %s", res.ScannerStatus, res.Name, res.ScannerLog)
					} else {
						output.Infof("scanner %s for %s", res.ScannerStatus, res.Name)
					}
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("%d of %d vendors were not synced: %s", len(failed), len(targets), strings.Join(failed, ", "))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "overwrite edits to vendored files, and delete files added beside them")
	return cmd
}

func newVendorAuditCommand() *cobra.Command {
	var skipNetwork bool
	cmd := &cobra.Command{
		Use:   "audit",
		Short: "Report content findings and vendor-local, upstream, and promotion drift",
		RunE: func(cmd *cobra.Command, args []string) error {
			registryRoot, err := vendorRegistryRoot()
			if err != nil {
				return err
			}
			if err := requireVendorSource(registryRoot); err != nil {
				return err
			}
			paths, err := runtime.ResolvePaths()
			if err != nil {
				return err
			}
			cacheRoot := vendorCacheRoot(paths)

			var g git.Git = git.ExecGit{}
			if skipNetwork {
				g = nil
			}
			findings, err := vendor.Audit(context.Background(), g, registryRoot, cacheRoot)
			if err != nil {
				return err
			}
			if wantsJSON(cmd) {
				report := vendorAuditReport{Content: []vendorFinding{}, LocalDrift: []vendorFinding{}, UpstreamDrift: []vendorFinding{}, PromotionDrift: []vendorFinding{}}
				for _, f := range findings.Content {
					report.Content = append(report.Content, vendorFinding{Vendor: f.Vendor, Path: f.Path, Check: f.Check, Detail: f.Detail})
				}
				for _, f := range findings.LocalDrift {
					report.LocalDrift = append(report.LocalDrift, vendorFinding{Vendor: f.Vendor, Path: f.VendorPath, Detail: f.Reason})
				}
				for _, f := range findings.UpstreamDrift {
					report.UpstreamDrift = append(report.UpstreamDrift, vendorFinding{Vendor: f.Vendor, Ref: f.RefRequested, Commit: f.LocalSHA, Upstream: f.UpstreamSHA})
				}
				for _, f := range findings.PromotionDrift {
					report.PromotionDrift = append(report.PromotionDrift, vendorFinding{Vendor: f.Vendor, Path: f.VendorPath, PromotedTo: f.PromotedTo, Detail: f.Detail})
				}
				return emitJSON(cmd, report)
			}

			if !findings.HasAny() {
				output.Successf("no vendor drift or content findings")
				return nil
			}

			if len(findings.Content) > 0 {
				output.Header("content findings (review before promoting)")
				fmt.Fprintln(cmd.OutOrStdout())
				for _, f := range findings.Content {
					where := f.Vendor
					if f.Path != "" {
						where += "/" + f.Path
					}
					fmt.Fprintf(cmd.OutOrStdout(), "  %s %s — %s: %s\n", output.Faint("•"), where, f.Check, f.Detail)
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}

			if len(findings.LocalDrift) > 0 {
				output.Header("vendor-local drift")
				fmt.Fprintln(cmd.OutOrStdout())
				for _, f := range findings.LocalDrift {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s %s/%s — %s\n",
						output.Faint("•"), f.Vendor, f.VendorPath, f.Reason)
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			if len(findings.UpstreamDrift) > 0 {
				output.Header("upstream drift")
				fmt.Fprintln(cmd.OutOrStdout())
				for _, f := range findings.UpstreamDrift {
					refLabel := f.RefRequested
					if refLabel == "" {
						refLabel = "(default branch)"
					}
					fmt.Fprintf(cmd.OutOrStdout(), "  %s %s @ %s\n", output.Faint("•"), f.Vendor, refLabel)
					if len(f.LocalSHA) >= 12 {
						fmt.Fprintf(cmd.OutOrStdout(), "      local:    %s\n", f.LocalSHA[:12])
					}
					if len(f.UpstreamSHA) >= 12 && !strings.HasPrefix(f.UpstreamSHA, "(") {
						fmt.Fprintf(cmd.OutOrStdout(), "      upstream: %s\n", f.UpstreamSHA[:12])
					} else {
						fmt.Fprintf(cmd.OutOrStdout(), "      upstream: %s\n", f.UpstreamSHA)
					}
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			if len(findings.PromotionDrift) > 0 {
				output.Header("promotion drift")
				fmt.Fprintln(cmd.OutOrStdout())
				for _, f := range findings.PromotionDrift {
					fmt.Fprintf(cmd.OutOrStdout(), "  %s %s (from %s/%s)\n", output.Faint("•"), f.PromotedTo, f.Vendor, f.VendorPath)
					fmt.Fprintf(cmd.OutOrStdout(), "      %s\n", f.Detail)
				}
				fmt.Fprintln(cmd.OutOrStdout())
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&skipNetwork, "no-network", false, "skip upstream-drift check (no git ls-remote calls)")
	return cmd
}

func newVendorPromoteCommand() *cobra.Command {
	var (
		dest           string
		force          bool
		acceptFindings bool
	)
	cmd := &cobra.Command{
		Use:   "promote <vendor>/<vendor-path>",
		Short: "Copy a vendored file into a real csaw kind directory and record lineage",
		Long: `Promote copies <source>/vendor/<vendor>/<vendor-path> to
<source>/<dest>, recording the lineage in vendor.lock.yaml.

The vendored copy stays in place — promotion is a copy, not a move.
This preserves the vendor area as the immutable upstream record while
the promoted copy enters active csaw projection through the normal
mount/profile flow.

Examples:
  csaw vendor promote awesome-copilot/agents/code-reviewer.md --into agents/code-reviewer.md
  csaw vendor promote skills-sh-foo/SKILL.md --into skills/foo-skill/SKILL.md`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			registryRoot, err := vendorRegistryRoot()
			if err != nil {
				return err
			}
			if err := requireVendorSource(registryRoot); err != nil {
				return err
			}
			if dest == "" {
				return usageError(fmt.Errorf("--into <dest-path> is required"))
			}

			vendorName, vendorPath, ok := strings.Cut(args[0], "/")
			if !ok || vendorName == "" || vendorPath == "" {
				return usageError(fmt.Errorf("argument must be of the form <vendor>/<vendor-path>"))
			}

			dry := isDryRun(cmd)
			res, err := vendor.PromoteWithOptions(registryRoot, vendorName, vendorPath, dest, vendor.PromoteOptions{Overwrite: force, AcceptFindings: acceptFindings, CheckOnly: dry})
			if err != nil {
				return err
			}
			described := map[string]any{"vendor": res.Vendor, "vendor_path": res.VendorPath, "into": res.PromotedTo, "bytes": res.BytesCopied, "replaced": res.Replaced, "accepted_findings": append([]string{}, res.Accepted...)}
			if dry {
				action := "copy"
				if res.Replaced {
					action = "replace"
				}
				showPlan(cmd, []planStep{
					{Action: action, Path: res.PromotedTo, Detail: fmt.Sprintf("from vendor/%s/%s (%d bytes)", res.Vendor, res.VendorPath, res.BytesCopied)},
					{Action: "record", Path: "vendor.lock.yaml", Detail: "where the promoted file came from"},
				}, described)
				return nil
			}
			setResult(described)
			verb := "promoted"
			if res.Replaced {
				verb = "promoted (overwrote existing)"
			}
			output.Successf("%s vendor/%s/%s → %s (%d bytes)", verb, res.Vendor, res.VendorPath, res.PromotedTo, res.BytesCopied)
			if len(res.Accepted) > 0 {
				output.Warnf("promoted with %d content finding(s) accepted: %s", len(res.Accepted), strings.Join(res.Accepted, "; "))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dest, "into", "", "destination path within the source (required)")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing file at the destination (does not accept content findings)")
	cmd.Flags().BoolVar(&acceptFindings, "accept-findings", false, "promote a file the last sync flagged, once you have read what csaw vendor audit says about it")
	return cmd
}

func newVendorRemoveCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a vendor from csaw.yml and delete its vendor/<name>/ directory",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			registryRoot, err := vendorRegistryRoot()
			if err != nil {
				return err
			}
			if err := requireVendorSource(registryRoot); err != nil {
				return err
			}
			name := args[0]

			// The folder is deleted whole. What a sync did not put there,
			// and an edit to what it did, exist nowhere else: sync stops
			// for the same, and so does this. A name csaw will not make a
			// folder of has no folder to look in, and its declaration
			// still goes.
			if !force {
				if _, err := vendor.Dir(registryRoot, name); err == nil {
					edited, err := vendor.LocalEdits(registryRoot, name)
					if err != nil {
						return err
					}
					kept := edited[:0:0]
					for _, path := range edited {
						if !strings.HasSuffix(path, " (missing)") {
							kept = append(kept, path)
						}
					}
					strays, err := vendor.StrayFiles(registryRoot, name)
					if err != nil {
						return err
					}
					if len(kept)+len(strays) > 0 {
						var what []string
						if len(kept) > 0 {
							what = append(what, fmt.Sprintf("%d vendored file(s) edited since the last sync (%s)", len(kept), summarizePaths(kept)))
						}
						if len(strays) > 0 {
							what = append(what, fmt.Sprintf("%d file(s) csaw vendor sync did not put there (%s)", len(strays), summarizePaths(strays)))
						}
						return fmt.Errorf("vendor/%s holds %s, and removing the vendor deletes that folder. Move out what you want to keep, or re-run with --force. Nothing was changed", name, strings.Join(what, " and "))
					}
				}
			}

			if isDryRun(cmd) {
				declared := false
				if existing, err := vendor.LoadDeclarations(registryRoot); err == nil {
					for _, other := range existing {
						declared = declared || other.Name == name
					}
				}
				if !declared {
					return fmt.Errorf("vendor %q not declared in csaw.yml", name)
				}
				steps := []planStep{{Action: "undeclare", Path: "csaw.yml", Detail: "vendor " + name}}
				if dir, err := vendor.Dir(registryRoot, name); err == nil {
					if _, statErr := os.Stat(dir); statErr == nil {
						steps = append(steps, planStep{Action: "delete", Path: "vendor/" + name, Detail: "the vendored copies; files promoted from them stay"})
					}
				}
				showPlan(cmd, steps, map[string]any{"name": name})
				return nil
			}
			if err := vendor.RemoveDeclaration(registryRoot, name); err != nil {
				return err
			}
			setResult(map[string]any{"name": name, "removed": true})

			lf, err := vendor.LoadLockfile(registryRoot)
			if err == nil {
				delete(lf.Vendors, name)
				_ = vendor.SaveLockfile(registryRoot, lf)
			}

			// The declaration goes whatever its name is, so a bad one can
			// be removed. The folder is deleted only when the name is one
			// folder under this source's vendor/ directory.
			vendorDir, err := vendor.Dir(registryRoot, name)
			if err != nil {
				output.Warnf("removed the declaration, but deleted no folder: %v", err)
			} else if err := os.RemoveAll(vendorDir); err != nil {
				// Best-effort cleanup; do not fail if it's already gone.
				output.Warnf("removed declaration but could not delete %s: %v", vendorDir, err)
			}

			output.Successf("removed vendor %q", name)
			fmt.Fprintf(cmd.OutOrStdout(), "  %s\n", output.Faint("Note: any promoted files remain in place (now hand-authored content)"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "delete the folder even when it holds edits or files csaw did not put there")
	return cmd
}

func timeSince(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
