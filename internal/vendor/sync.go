package vendor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bmatcuk/doublestar/v4"
	"gopkg.in/yaml.v3"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/scan"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// vendorMetaFileName is written inside each vendor/<name>/ directory
// alongside the vendored content so provenance is discoverable without
// opening the lockfile. Prefixed with a dot so it sorts cleanly and
// doesn't get mistaken for content.
const vendorMetaFileName = ".csaw-vendor-meta.yaml"

// SyncResult describes what a sync did, for caller display.
type SyncResult struct {
	Name        string
	URL         string
	RefResolved string
	FilesAdded  int
	FilesUpdate int
	FilesGone   int  // present in last lockfile, no longer in upstream
	Skipped     bool // upstream had no changes since last sync
	// SkippedLinks are upstream paths that were not vendored because they
	// are links leading out of the upstream repository, or to a folder.
	SkippedLinks []string
	// Findings from the built-in content checks; ScannerStatus and
	// ScannerLog from the configured external scanner, when any.
	Findings      []scan.Finding
	ScannerStatus string
	ScannerLog    string
}

// Sync fetches an upstream vendor and copies filtered content into
// <registryRoot>/vendor/<name>/. Updates the lockfile with per-file SHAs
// and writes a small VendorMeta file inside the vendor dir.
//
// cacheRoot is csaw's vendor cache directory (typically <paths.State>/vendor-cache).
// Multiple registries vendoring the same URL share the cache.
//
// Refuses to overwrite if vendor-local drift is detected (a vendored file's
// current SHA differs from the lockfile entry) unless force is true.
func Sync(ctx context.Context, g git.Git, decl Declaration, registryRoot, cacheRoot string, force bool) (SyncResult, error) {
	return SyncWithOptions(ctx, g, decl, registryRoot, cacheRoot, SyncOptions{Force: force})
}

// SyncOptions tunes a sync.
type SyncOptions struct {
	// Force overwrites vendor-local edits.
	Force bool
	// Scanner is an external command to run over the vendored directory
	// after copying (see scan.RunExternal). Empty runs built-in checks only.
	Scanner string
}

// SyncWithOptions is Sync with options. After copying it runs the built-in
// content checks and, when configured, the external scanner, and records
// both in the lockfile so promote can refuse flagged files.
func SyncWithOptions(ctx context.Context, g git.Git, decl Declaration, registryRoot, cacheRoot string, options SyncOptions) (SyncResult, error) {
	res := SyncResult{Name: decl.Name, URL: decl.URL}
	force := options.Force

	// The declaration comes from the source's csaw.yml. Its name decides
	// which directory is emptied below, and its URL and ref go to git.
	if err := decl.Validate(); err != nil {
		return res, err
	}
	vendorDir, err := Dir(registryRoot, decl.Name)
	if err != nil {
		return res, err
	}

	// 1. Pre-flight: check for vendor-local drift before destructive ops.
	if !force {
		drifted, err := detectVendorLocalDrift(decl.Name, registryRoot)
		if err != nil {
			return res, fmt.Errorf("preflight drift check for %s: %w", decl.Name, err)
		}
		if len(drifted) > 0 {
			return res, fmt.Errorf("vendor %q has local edits in: %v — run `csaw vendor audit` to inspect, or re-run with --force to overwrite", decl.Name, drifted)
		}
	}

	// 2. Ensure cache for this vendor URL exists.
	cachePath, err := ensureCache(ctx, g, decl.URL, cacheRoot)
	if err != nil {
		return res, err
	}

	// 3. Resolve the requested ref to a SHA.
	ref := decl.Ref
	if ref == "" {
		// Use the cached repo's current default-branch HEAD.
		head, err := g.Run(ctx, cachePath, "rev-parse", "HEAD")
		if err != nil {
			return res, fmt.Errorf("resolve default HEAD in cache: %w", err)
		}
		res.RefResolved = strings.TrimSpace(head)
	} else {
		// Try as branch/tag/commit. Fetch first so newly-pushed refs resolve.
		if _, err := g.Run(ctx, cachePath, "fetch", "--", "origin", ref); err != nil {
			// Non-fatal: ref might be a local SHA already in the cache.
		}
		resolved, err := g.Run(ctx, cachePath, "rev-parse", ref)
		if err != nil {
			return res, fmt.Errorf("resolve ref %q in %s: %w", ref, decl.URL, err)
		}
		res.RefResolved = strings.TrimSpace(resolved)
	}

	// 4. Checkout the resolved SHA in the cache (detached HEAD is fine; the
	// cache is a vendoring workspace, not a working tree the user touches).
	if _, err := g.Run(ctx, cachePath, "checkout", "--detach", res.RefResolved); err != nil {
		return res, fmt.Errorf("checkout %s in cache: %w", res.RefResolved, err)
	}

	// 5. Walk files matching include/exclude, copy + hash.
	files, skipped, err := collectAndCopy(cachePath, vendorDir, decl.Include, decl.Exclude)
	if err != nil {
		return res, fmt.Errorf("collect+copy vendor files: %w", err)
	}
	res.FilesAdded = len(files)
	res.SkippedLinks = skipped

	// 6. Write the per-vendor meta file (small provenance pointer).
	meta := VendorMeta{
		URL:         decl.URL,
		RefResolved: res.RefResolved,
		SyncedAt:    time.Now().UTC(),
	}
	metaBytes, _ := yaml.Marshal(meta)
	metaPath := filepath.Join(vendorDir, vendorMetaFileName)
	if err := runtime.WriteFileAtomic(metaPath, metaBytes, 0o644); err != nil {
		return res, fmt.Errorf("write vendor meta: %w", err)
	}

	// 7. Content checks: built-in, then the configured scanner if any.
	findings, err := scan.Dir(vendorDir)
	if err != nil {
		return res, fmt.Errorf("scan vendor dir: %w", err)
	}
	res.Findings = findings
	if options.Scanner != "" {
		logPath := filepath.Join(cacheRoot, "scan-logs", decl.Name+".log")
		status, err := scan.RunExternal(options.Scanner, vendorDir, logPath)
		if err != nil {
			return res, err
		}
		res.ScannerStatus = status
		res.ScannerLog = logPath
	}

	// 8. Update the lockfile.
	lf, err := LoadLockfile(registryRoot)
	if err != nil {
		return res, err
	}
	lf.Vendors[decl.Name] = VendorState{
		URL:           decl.URL,
		RefRequested:  decl.Ref,
		RefResolved:   res.RefResolved,
		SyncedAt:      meta.SyncedAt,
		Files:         files,
		Findings:      findings,
		ScannerStatus: res.ScannerStatus,
		ScannerLog:    res.ScannerLog,
	}
	if err := SaveLockfile(registryRoot, lf); err != nil {
		return res, err
	}

	return res, nil
}

// detectVendorLocalDrift returns the list of vendor-paths whose current
// on-disk SHA differs from the lockfile's recorded SHA. Returns empty if
// no drift (including when the lockfile or vendor dir doesn't exist).
func detectVendorLocalDrift(name, registryRoot string) ([]string, error) {
	lf, err := LoadLockfile(registryRoot)
	if err != nil {
		return nil, err
	}
	state, ok := lf.Vendors[name]
	if !ok {
		return nil, nil // never synced; nothing to drift from
	}

	var drifted []string
	vendorDir, err := existingDir(registryRoot, name)
	if err != nil {
		return nil, err
	}
	for relPath, rec := range state.Files {
		full := filepath.Join(vendorDir, relPath)
		current, err := hashFile(full)
		if err != nil {
			if os.IsNotExist(err) {
				drifted = append(drifted, relPath+" (missing)")
				continue
			}
			return nil, err
		}
		if current != rec.SHA256 {
			drifted = append(drifted, relPath)
		}
	}
	sort.Strings(drifted)
	return drifted, nil
}

// ensureCache clones (if missing) or fetches (if present) the upstream
// repo into cacheRoot/<key>/. Returns the cache path.
func ensureCache(ctx context.Context, g git.Git, url, cacheRoot string) (string, error) {
	if err := os.MkdirAll(cacheRoot, 0o755); err != nil {
		return "", fmt.Errorf("mkdir %s: %w", cacheRoot, err)
	}
	sum := sha256.Sum256([]byte(url))
	key := hex.EncodeToString(sum[:])[:16]
	cachePath := filepath.Join(cacheRoot, key)

	if _, err := os.Stat(cachePath); os.IsNotExist(err) {
		if _, err := g.Run(ctx, cacheRoot, git.CloneArgs(url, key)...); err != nil {
			return "", fmt.Errorf("clone %s: %w", url, err)
		}
		return cachePath, nil
	} else if err != nil {
		return "", err
	}

	// Cache exists; fetch latest refs.
	if _, err := g.Run(ctx, cachePath, "fetch", "--all", "--tags", "--prune"); err != nil {
		return "", fmt.Errorf("fetch in cache %s: %w", cachePath, err)
	}
	return cachePath, nil
}

// collectAndCopy walks the cache, applies include/exclude filters, copies
// matching files into vendorDir, and returns a map of vendor-relative
// path → FileRecord (SHA + size), plus the paths it left out because they
// are links that do not lead to a file of the same repository.
//
// The vendor dir is wiped before copying (after pre-flight drift check)
// so removed-upstream files don't linger. The .csaw-vendor-meta.yaml file
// is preserved across this wipe by being re-written immediately after.
//
// The upstream is a stranger's repository, and a repository can hold a
// link to anywhere. The cache sits at a known depth under the user's home,
// so "../../../../.ssh/id_ed25519" finds a key without knowing the user's
// name. A link is vendored as the file it points at only when that file is
// in the same checkout; anything else is skipped and reported.
func collectAndCopy(cachePath, vendorDir string, include, exclude []string) (map[string]FileRecord, []string, error) {
	// Remove old vendor content. If the dir doesn't exist, that's fine.
	if err := os.RemoveAll(vendorDir); err != nil {
		return nil, nil, fmt.Errorf("clean vendor dir %s: %w", vendorDir, err)
	}
	if err := os.MkdirAll(vendorDir, 0o755); err != nil {
		return nil, nil, fmt.Errorf("mkdir vendor dir %s: %w", vendorDir, err)
	}

	files := make(map[string]FileRecord)
	var skipped []string

	err := filepath.WalkDir(cachePath, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		// Skip the .git directory entirely.
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		// Compute path relative to cache root.
		rel, err := filepath.Rel(cachePath, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)

		// Apply include filter (if any); then exclude filter.
		if !matchesAny(relSlash, include, true) {
			return nil
		}
		if matchesAny(relSlash, exclude, false) {
			return nil
		}

		if !d.Type().IsRegular() {
			if _, inside, err := workspace.RegularFileInside(cachePath, path); err != nil || !inside {
				skipped = append(skipped, relSlash)
				return nil
			}
		}

		// Copy file + hash.
		destPath := filepath.Join(vendorDir, rel)
		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return err
		}
		sum, size, err := copyAndHash(path, destPath)
		if err != nil {
			return err
		}
		files[relSlash] = FileRecord{SHA256: sum, Size: size}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(skipped)
	return files, skipped, nil
}

// matchesAny returns true if path matches any of the glob patterns.
// If patterns is empty, returns defaultWhenEmpty (semantics: empty
// include = include everything; empty exclude = exclude nothing).
func matchesAny(path string, patterns []string, defaultWhenEmpty bool) bool {
	if len(patterns) == 0 {
		return defaultWhenEmpty
	}
	for _, p := range patterns {
		ok, err := doublestar.Match(p, path)
		if err == nil && ok {
			return true
		}
	}
	return false
}

// copyAndHash copies src → dst and returns the SHA-256 hex digest and
// size of the content. dst is replaced, never written through: a link
// sitting there stays pointing at whatever it pointed at.
func copyAndHash(src, dst string) (string, int64, error) {
	content, err := os.ReadFile(src)
	if err != nil {
		return "", 0, err
	}
	if err := runtime.ReplaceFileAtomic(dst, content, 0o644); err != nil {
		return "", 0, err
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]), int64(len(content)), nil
}

// hashFile returns the SHA-256 hex digest of a file's contents.
func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
