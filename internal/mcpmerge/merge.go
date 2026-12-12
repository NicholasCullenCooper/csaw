package mcpmerge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// Plan describes the result of a dry-run merge against a target file.
// Renders cleanly for the CLI dry-run output.
type Plan struct {
	Target            MergeTarget
	TargetPath        string // absolute path
	TargetExists      bool   // does the target file currently exist on disk?
	HasManagedSection bool   // is there already a csaw-managed section to replace?
	// SectionEdited reports that the section there was changed by hand
	// since csaw wrote it. Apply replaces it only with Force.
	SectionEdited bool
	// Force lets Apply replace a section that was edited by hand.
	Force            bool
	UserOwnedServers []string // mcp_servers.* names found OUTSIDE the managed section
	Fragment         Fragment
	Conflicts        []Conflict  // entries to skip because the user already has same name
	WillApply        []MCPServer // entries that will actually be merged
}

// Conflict describes a server entry csaw will NOT write because the user
// already has an entry of the same name outside the managed section.
type Conflict struct {
	ServerName string
	Reason     string
}

// Result is returned by Apply / Remove for caller display.
type Result struct {
	TargetPath  string
	BytesBefore int
	BytesAfter  int
	Added       []string
	Removed     []string
	Skipped     []Conflict
	// Edited reports that the section Remove took out had been edited by
	// hand, which it does only when forced.
	Edited bool
	// Created reports that Apply wrote a file that was not there before.
	Created bool
	// FileRemoved reports that Remove took the whole file away: with the
	// section out there was nothing left in it.
	FileRemoved bool
}

// PlanMerge dry-runs the merge: reads the target file (if it exists),
// detects any existing managed section + the user's pre-existing
// mcp_servers entries, and identifies which fragment servers would apply
// vs. which conflict with user entries.
//
// Does NOT write anything.
// readTarget reads the tool's config file csaw merges into. A link is
// refused: the merged file is written back as a real file in the project,
// and would carry the content of whatever the link pointed at (the user's
// own Codex config, say, with its tokens).
func readTarget(path string) ([]byte, error) {
	content, err := runtime.ReadFileNoLink(path)
	if errors.Is(err, runtime.ErrNotPlainFile) {
		return nil, fmt.Errorf("%w. csaw merges MCP servers only into a real file: replace the link with the file it points at, or remove it", err)
	}
	return content, err
}

func PlanMerge(target MergeTarget, projectRoot string, fragment Fragment) (Plan, error) {
	targetPath, err := workspace.ProjectPath(projectRoot, filepath.ToSlash(target.ProjectPath))
	if err != nil {
		return Plan{Target: target, Fragment: fragment}, err
	}
	plan := Plan{
		Target:     target,
		TargetPath: targetPath,
		Fragment:   fragment,
	}

	content, err := readTarget(targetPath)
	switch {
	case err == nil:
		plan.TargetExists = true
	case os.IsNotExist(err):
		// fine — fresh file
	default:
		return plan, fmt.Errorf("read %s: %w", targetPath, err)
	}

	var userContent []byte
	if plan.TargetExists {
		// Find existing managed section so we can exclude it from the
		// "user's existing servers" check.
		section, err := InspectSection(content, target)
		if err != nil {
			return plan, err
		}
		plan.HasManagedSection = section.Found
		plan.SectionEdited = section.Edited
		if section.Found {
			userContent = append([]byte{}, content[:section.Start]...)
			userContent = append(userContent, content[section.End:]...)
		} else {
			userContent = content
		}

		// Parse the user-content portion to discover existing mcp_servers
		// names that csaw would conflict with.
		if target.Format == FormatTOML {
			var parsed map[string]interface{}
			if err := toml.Unmarshal(userContent, &parsed); err != nil {
				return plan, fmt.Errorf("parse user portion of %s: %w (file may be syntactically invalid)", targetPath, err)
			}
			if mcpsRaw, ok := parsed["mcp_servers"]; ok {
				if mcps, ok := mcpsRaw.(map[string]interface{}); ok {
					for name := range mcps {
						plan.UserOwnedServers = append(plan.UserOwnedServers, name)
					}
				}
			}
		}
	}

	// Decide apply vs. skip per fragment server.
	userOwned := stringSet(plan.UserOwnedServers)
	for _, s := range fragment.Servers {
		if userOwned[s.Name] {
			plan.Conflicts = append(plan.Conflicts, Conflict{
				ServerName: s.Name,
				Reason:     "user already defines this server outside the csaw-managed section",
			})
			continue
		}
		plan.WillApply = append(plan.WillApply, s)
	}

	return plan, nil
}

// Apply writes the plan to disk: produces the new target-file content,
// writes it atomically (temp + rename), and persists a state manifest so
// Remove can detect drift later. Returns a Result describing what changed.
//
// The caller is responsible for any user confirmation — Apply assumes the
// user has already opted in by passing --apply at the CLI.
func Apply(plan Plan, stateDir string) (Result, error) {
	res := Result{TargetPath: plan.TargetPath}
	// The section is csaw's to rewrite, and nothing keeps what it held:
	// an edit made inside it would be gone without a word.
	if plan.SectionEdited && !plan.Force {
		return res, fmt.Errorf("the csaw-managed section in %s was edited by hand since csaw wrote it, and --apply replaces it with the source's servers. Move what you want to keep outside the section (a server of your own goes above it), or re-run with --force to replace it as it is. Nothing was changed", plan.Target.ProjectPath)
	}

	// Read existing content (may not exist).
	var existing []byte
	if plan.TargetExists {
		var err error
		existing, err = readTarget(plan.TargetPath)
		if err != nil {
			return res, fmt.Errorf("read %s: %w", plan.TargetPath, err)
		}
		res.BytesBefore = len(existing)
	}

	// Build the new content: original content minus any existing managed
	// section, plus the new managed section appended.
	newContent, err := composeNewContent(existing, plan)
	if err != nil {
		return res, err
	}
	res.BytesAfter = len(newContent)

	// The user's part parsed and so did the source's servers; the two
	// together may still not. A file that writes mcp_servers as one inline
	// table cannot have a [mcp_servers.<name>] table added below it, and
	// written anyway it is a config the tool cannot load at all.
	if plan.Target.Format == FormatTOML {
		var parsed map[string]interface{}
		if err := toml.Unmarshal(newContent, &parsed); err != nil {
			return res, fmt.Errorf("%s would not parse with the source's servers added below your own (%v). csaw adds each server as a [mcp_servers.<name>] table; if the file writes mcp_servers as one inline table (mcp_servers = { ... }), write each of your servers as its own [mcp_servers.<name>] table and run this again. Nothing was changed", plan.Target.ProjectPath, err)
		}
	}

	// Write atomically.
	if err := os.MkdirAll(filepath.Dir(plan.TargetPath), 0o755); err != nil {
		return res, fmt.Errorf("ensure target dir: %w", err)
	}
	if err := atomicWrite(plan.TargetPath, newContent); err != nil {
		return res, err
	}
	res.Created = !plan.TargetExists

	// The section says what csaw wrote. An earlier csaw kept that in its
	// home instead, one record for every project: drop one that is about
	// this file, which the new section has outdated.
	dropLegacyManifest(stateDir, plan.Target, plan.TargetPath)

	for _, s := range plan.WillApply {
		res.Added = append(res.Added, s.Name)
	}
	res.Skipped = plan.Conflicts
	return res, nil
}

// RemoveOptions says how far Remove may go.
type RemoveOptions struct {
	// Force removes a section that was edited by hand since csaw wrote it.
	Force bool
}

// Remove undoes a previous Apply: locates the bounded section, checks that
// it is still what csaw wrote, and rewrites the target file without it. A
// section that was edited inside its bounds is left alone.
func Remove(target MergeTarget, projectRoot string, stateDir string) (Result, error) {
	return RemoveWithOptions(target, projectRoot, stateDir, RemoveOptions{})
}

// RemoveWithOptions is Remove, taking the section out even when it was
// edited if options.Force is set.
func RemoveWithOptions(target MergeTarget, projectRoot string, stateDir string, options RemoveOptions) (Result, error) {
	targetPath, err := workspace.ProjectPath(projectRoot, filepath.ToSlash(target.ProjectPath))
	if err != nil {
		return Result{}, err
	}
	res := Result{TargetPath: targetPath}

	content, err := readTarget(targetPath)
	if err != nil {
		if os.IsNotExist(err) {
			return res, fmt.Errorf("target %s does not exist — nothing to remove", targetPath)
		}
		return res, err
	}
	res.BytesBefore = len(content)

	section, err := InspectSection(content, target)
	if err != nil {
		return res, err
	}
	if !section.Found {
		return res, fmt.Errorf("no csaw-managed section found in %s — nothing to remove", targetPath)
	}
	start, end := section.Start, section.End

	// A section csaw writes now carries its own checksum. One from an
	// earlier csaw does not: that csaw kept the checksum in its home, in
	// one record for all projects, so the record counts only when it is
	// about this file. Without either there is nothing to compare with,
	// and the section is taken out.
	edited := section.Edited
	if !section.Checked {
		if manifest, err := readManifest(stateDir, target); err == nil && runtime.PathsEqual(manifest.TargetPath, targetPath) {
			actualHash := sha256.Sum256(content[start:end])
			edited = hex.EncodeToString(actualHash[:]) != manifest.SectionSHA256
		}
	}
	if edited && !options.Force {
		return res, fmt.Errorf("the csaw-managed section in %s was edited by hand since csaw wrote it, and removing it would lose the edit. Move what you want to keep outside the section, or re-run with --force to remove it as it is. Nothing was changed", target.ProjectPath)
	}
	res.Edited = edited
	res.Removed = section.Servers

	// Strip preceding separator whitespace that Apply added. If start-2..start
	// is "\n\n", that's the blank-line separator we inserted between user
	// content and our section — remove it. After Apply, base was
	// TrimRight'd then `\n\n` was appended, so the round-trip restore is:
	// drop both inserted newlines and re-emit a single trailing newline.
	before := content[:start]
	if len(before) >= 2 && before[len(before)-1] == '\n' && before[len(before)-2] == '\n' {
		before = before[:len(before)-2]
		// Restore a single trailing newline to keep the file tidy
		// (and to match the typical original-file convention).
		if len(before) > 0 {
			before = append(before, '\n')
		}
	}

	newContent := append([]byte{}, before...)
	newContent = append(newContent, content[end:]...)
	res.BytesAfter = len(newContent)

	// With nothing left, the file was csaw's section and no more: Apply
	// made it, or filled one that was empty. Left behind it is an empty
	// settings file, and a folder for it, that the project never had. A
	// file git tracks is the project's however little it holds, and stays.
	if leavesNothing(newContent) && len(workspace.GitTracked(projectRoot, []string{target.ProjectPath})) == 0 {
		if err := os.Remove(targetPath); err != nil {
			return res, fmt.Errorf("remove %s: %w", targetPath, err)
		}
		res.BytesAfter = 0
		res.FileRemoved = true
		// The folder goes only when it is empty, and never the project.
		if dir := filepath.Dir(targetPath); !runtime.PathsEqual(dir, projectRoot) {
			_ = os.Remove(dir)
		}
	} else if err := atomicWrite(targetPath, newContent); err != nil {
		return res, err
	}

	dropLegacyManifest(stateDir, target, targetPath)

	return res, nil
}

func leavesNothing(content []byte) bool {
	return len(bytes.TrimSpace(content)) == 0
}

// HoldsOnlySection reports whether the target file in a project holds
// csaw's section and nothing else, so that Remove would take the file
// away with it. It is false for a file git tracks.
func HoldsOnlySection(target MergeTarget, projectRoot string) bool {
	targetPath, err := workspace.ProjectPath(projectRoot, filepath.ToSlash(target.ProjectPath))
	if err != nil {
		return false
	}
	content, err := readTarget(targetPath)
	if err != nil {
		return false
	}
	section, err := InspectSection(content, target)
	if err != nil || !section.Found {
		return false
	}
	rest := append(append([]byte{}, content[:section.Start]...), content[section.End:]...)
	return leavesNothing(rest) && len(workspace.GitTracked(projectRoot, []string{target.ProjectPath})) == 0
}

// composeNewContent builds the result file: original content with any
// existing csaw-managed section excised, followed by the freshly-rendered
// managed section.
func composeNewContent(existing []byte, plan Plan) ([]byte, error) {
	// Excise existing managed section if any.
	var base []byte
	if plan.HasManagedSection {
		start, end, found, err := FindManagedSection(existing, plan.Target)
		if err != nil {
			return nil, err
		}
		if !found {
			// HasManagedSection was set from a prior call; defensively re-derive.
			base = existing
		} else {
			base = append([]byte{}, existing[:start]...)
			base = append(base, existing[end:]...)
		}
	} else {
		base = existing
	}

	// Normalize trailing whitespace, then place the managed section after
	// a blank-line separator if there's existing content (visual spacing).
	// The separator bytes live OUTSIDE the managed section so Remove can
	// strip the section without worrying about preceding whitespace.
	base = bytes.TrimRight(base, " \t\n")
	rendered := RenderManagedSection(plan.WillApply, plan.Target, plan.Fragment.SourceName)
	if len(base) > 0 {
		base = append(base, '\n', '\n')
	}
	return append(base, rendered...), nil
}

// atomicWrite replaces the file at path. A link there, or at any temporary
// name beside it, is not written through.
func atomicWrite(path string, content []byte) error {
	if err := runtime.WriteFileAtomic(path, content, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// --- state manifest ---

// Manifest is the record an earlier csaw kept, in its home, of what it
// wrote into a target file. There was one per tool, not per project, so
// the second project to get a section took the record over and the first
// could no longer have its section removed. csaw no longer writes it: the
// section carries its own checksum. It is still read for a section that
// has none.
type Manifest struct {
	TargetName    string    `json:"target_name"`
	TargetPath    string    `json:"target_path"`
	SourceName    string    `json:"source_name"`
	Servers       []string  `json:"servers"`
	SectionSHA256 string    `json:"section_sha256"`
	WrittenAt     time.Time `json:"written_at"`
}

func manifestPath(stateDir string, target MergeTarget) string {
	return filepath.Join(stateDir, "mcpmerge-"+target.Name+".json")
}

// dropLegacyManifest removes an earlier csaw's record when it is about
// targetPath. One about another project's file is that project's.
func dropLegacyManifest(stateDir string, target MergeTarget, targetPath string) {
	if manifest, err := readManifest(stateDir, target); err == nil && runtime.PathsEqual(manifest.TargetPath, targetPath) {
		_ = os.Remove(manifestPath(stateDir, target))
	}
}

func readManifest(stateDir string, target MergeTarget) (Manifest, error) {
	data, err := os.ReadFile(manifestPath(stateDir, target))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func stringSet(items []string) map[string]bool {
	set := make(map[string]bool, len(items))
	for _, it := range items {
		set[it] = true
	}
	return set
}

// Merged is the csaw-managed section found in one tool's file in a project.
type Merged struct {
	Target  MergeTarget
	Section Section
	// Err is set when the file has the start of a section and no end, so
	// what the section holds cannot be told.
	Err error
}

// FindMerged looks in a project for the sections csaw mcp sync wrote. They
// are not mounted files: no mount record or lock lists them, so a command
// that reports what a project takes from its sources asks here. A target
// file that is missing, or is a link, holds no section of csaw's.
func FindMerged(projectRoot string) []Merged {
	var merged []Merged
	for _, target := range KnownMergeTargets {
		targetPath, err := workspace.ProjectPath(projectRoot, filepath.ToSlash(target.ProjectPath))
		if err != nil {
			continue
		}
		content, err := runtime.ReadFileNoLink(targetPath)
		if err != nil {
			continue
		}
		section, err := InspectSection(content, target)
		if err != nil {
			merged = append(merged, Merged{Target: target, Err: err})
			continue
		}
		if section.Found {
			merged = append(merged, Merged{Target: target, Section: section})
		}
	}
	return merged
}

// Summary says what a section holds in a few words: "2 servers from team".
func (m Merged) Summary() string {
	if m.Err != nil {
		return "a csaw-managed section with no end marker"
	}
	servers := "servers"
	if len(m.Section.Servers) == 1 {
		servers = "server"
	}
	from := ""
	if m.Section.Source != "" {
		from = " from " + m.Section.Source
	}
	return fmt.Sprintf("%d %s%s", len(m.Section.Servers), servers, from)
}
