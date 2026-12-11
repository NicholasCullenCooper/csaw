package vendor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// PromoteResult is the outcome of a successful promotion.
type PromoteResult struct {
	Vendor      string
	VendorPath  string
	PromotedTo  string
	BytesCopied int64
	Replaced    bool // destination already existed and was overwritten
	// Accepted lists the content findings on the file that were waived
	// with AcceptFindings.
	Accepted []string
}

// PromoteOptions are the two things a promotion refuses unless told
// otherwise. They are separate: replacing a file that is already there
// says nothing about having read what the checks flagged.
type PromoteOptions struct {
	// Overwrite replaces a file already at the destination.
	Overwrite bool
	// AcceptFindings promotes a file the last sync flagged, or a file of
	// a vendor the configured scanner failed.
	AcceptFindings bool
	// CheckOnly runs every check a promotion makes and writes nothing.
	CheckOnly bool
}

// Promote copies a vendored file from <registryRoot>/vendor/<vendor>/<vendorPath>
// to <registryRoot>/<promotedTo>, records the lineage in the lockfile, and
// returns a Result for caller display.
//
// Refuses to overwrite an existing file at promotedTo unless force is true;
// force does not waive content findings (see PromoteWithOptions).
// Refuses if the vendor path doesn't exist in vendor/<vendor>/.
// Refuses if the vendor isn't tracked in the lockfile (must `csaw vendor sync`
// before promoting — guarantees we have a SHA to anchor lineage to).
//
// The vendored file STAYS in vendor/<vendor>/ — promotion is a copy, not a
// move. This preserves the vendor area as the immutable upstream record;
// the promoted copy lives in the regular kind dirs (skills/, agents/, etc.)
// and projects normally.
func Promote(registryRoot, vendor, vendorPath, promotedTo string, force bool) (PromoteResult, error) {
	return PromoteWithOptions(registryRoot, vendor, vendorPath, promotedTo, PromoteOptions{Overwrite: force})
}

// PromoteWithOptions is Promote with each refusal waived on its own.
func PromoteWithOptions(registryRoot, vendor, vendorPath, promotedTo string, options PromoteOptions) (PromoteResult, error) {
	res := PromoteResult{Vendor: vendor, VendorPath: vendorPath, PromotedTo: promotedTo}

	if vendor == "" || vendorPath == "" || promotedTo == "" {
		return res, fmt.Errorf("vendor, vendorPath, and promotedTo are all required")
	}
	// Defense against escaping out of the registry via "..".
	if filepath.IsAbs(promotedTo) || filepath.IsAbs(vendorPath) {
		return res, fmt.Errorf("paths must be relative")
	}
	cleanPromoted := filepath.Clean(promotedTo)
	if cleanPromoted == "." || cleanPromoted == "" {
		return res, fmt.Errorf("promoted-to path %q is invalid", promotedTo)
	}
	if !workspace.InsideRel(filepath.ToSlash(promotedTo)) || !workspace.InsideRel(filepath.ToSlash(vendorPath)) {
		return res, fmt.Errorf("paths must not contain '..' segments")
	}
	// Disallow promoting INTO the vendor area — that would defeat the purpose.
	if first, _, _ := strings.Cut(filepath.ToSlash(cleanPromoted), "/"); first == "vendor" {
		return res, fmt.Errorf("refusing to promote into vendor/ — promote into a real kind directory (skills/, agents/, rules/, etc.)")
	}

	// The vendor folder and the folder being promoted into are both in the
	// source, where a link can have been committed. Neither the read nor
	// the write may leave the source through one.
	vendorDir, err := existingDir(registryRoot, vendor)
	if err != nil {
		return res, err
	}
	srcAbs := filepath.Join(vendorDir, filepath.FromSlash(filepath.ToSlash(vendorPath)))
	dstAbs, err := workspace.SourcePath(registryRoot, filepath.ToSlash(cleanPromoted))
	if err != nil {
		return res, err
	}

	// Verify source exists and is a regular file of this vendor.
	srcInfo, err := os.Stat(srcAbs)
	if err != nil {
		if os.IsNotExist(err) {
			return res, fmt.Errorf("vendor file not found: vendor/%s/%s — has the vendor been synced?", vendor, vendorPath)
		}
		return res, fmt.Errorf("stat vendor file: %w", err)
	}
	if srcInfo.IsDir() {
		return res, fmt.Errorf("vendor path is a directory; specify a file path")
	}
	if _, inside, err := workspace.RegularFileInside(vendorDir, srcAbs); err != nil || !inside {
		return res, fmt.Errorf("vendor/%s/%s is a link that leads out of the vendor's folder; csaw does not promote it", vendor, vendorPath)
	}

	// Require the vendor to be tracked in the lockfile so we have a SHA
	// anchor to record on the promotion.
	lf, err := LoadLockfile(registryRoot)
	if err != nil {
		return res, err
	}
	state, locked := lf.Vendors[vendor]
	if !locked {
		return res, fmt.Errorf("vendor %q is not in the lockfile — run `csaw vendor sync %s` first", vendor, vendor)
	}
	fileRec, hasRec := state.Files[vendorPath]
	if !hasRec {
		return res, fmt.Errorf("vendor file vendor/%s/%s is not tracked in the lockfile — re-sync the vendor", vendor, vendorPath)
	}

	// Refuse flagged content unless the findings are accepted by name:
	// the checks exist so that a reviewer looks before a file becomes
	// active context. --force, which replaces a file already promoted,
	// does not accept them: the second promotion of a file, after
	// upstream changed it, is where a new finding matters most.
	var flagged []string
	for _, finding := range state.Findings {
		if finding.Path == vendorPath {
			flagged = append(flagged, finding.Check+": "+finding.Detail)
		}
	}
	if strings.HasPrefix(state.ScannerStatus, "failed") {
		flagged = append(flagged, fmt.Sprintf("scanner: %s on the last sync (log: %s)", state.ScannerStatus, state.ScannerLog))
	}
	if len(flagged) > 0 {
		if !options.AcceptFindings {
			return res, fmt.Errorf("vendor/%s/%s has content findings from the last sync; review them (csaw vendor audit) and re-run with --accept-findings to promote anyway:\n  - %s", vendor, vendorPath, strings.Join(flagged, "\n  - "))
		}
		res.Accepted = flagged
	}

	// Refuse to overwrite without --force.
	if _, err := os.Stat(dstAbs); err == nil {
		if !options.Overwrite {
			return res, fmt.Errorf("destination %s already exists; re-run with --force to overwrite", cleanPromoted)
		}
		res.Replaced = true
	} else if !os.IsNotExist(err) {
		return res, fmt.Errorf("stat destination: %w", err)
	}

	// The content must be what the last sync recorded. If not, the vendor
	// file has drifted since (detectable by Audit) and should not become
	// active context in that state. Checked before anything is written.
	sum, err := hashFile(srcAbs)
	if err != nil {
		return res, fmt.Errorf("read %s: %w", srcAbs, err)
	}
	if sum != fileRec.SHA256 {
		return res, fmt.Errorf("vendor file vendor/%s/%s has local drift (SHA %s vs lockfile %s) — run `csaw vendor audit` and re-sync before promoting", vendor, vendorPath, shortSHA(sum), shortSHA(fileRec.SHA256))
	}

	if options.CheckOnly {
		if info, err := os.Stat(srcAbs); err == nil {
			res.BytesCopied = info.Size()
		}
		return res, nil
	}
	if err := os.MkdirAll(filepath.Dir(dstAbs), 0o755); err != nil {
		return res, fmt.Errorf("create destination dir: %w", err)
	}
	_, n, err := copyAndHash(srcAbs, dstAbs)
	if err != nil {
		return res, fmt.Errorf("copy %s -> %s: %w", srcAbs, dstAbs, err)
	}
	res.BytesCopied = n

	// Record the promotion.
	lf.AppendPromotion(Promotion{
		Vendor:                vendor,
		VendorPath:            vendorPath,
		PromotedTo:            cleanPromoted,
		PromotedAt:            time.Now().UTC(),
		VendorSHA256AtPromote: fileRec.SHA256,
	})
	if err := SaveLockfile(registryRoot, lf); err != nil {
		return res, fmt.Errorf("update lockfile: %w", err)
	}

	return res, nil
}

func shortSHA(sum string) string {
	if len(sum) > 12 {
		return sum[:12]
	}
	return sum
}
