package registry

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type InitResult struct {
	Path string
	Name string
	// Committed reports whether init made the first commit. Init commits
	// only when it created the git repository itself; in an existing
	// repository the user's history is left alone.
	Committed bool
	// CommitErr is set when init created the repository but the first
	// commit failed (for example, git has no user identity). The scaffold
	// is still written; the user can commit it by hand.
	CommitErr error
	// Written are the files init wrote, relative to Path with forward
	// slashes. A file that was already there is not among them.
	Written []string
	// NotCommitted counts the files and folders that were in the
	// directory besides, when init made the first commit: it commits what
	// it wrote and nothing else.
	NotCommitted int
}

// initialCommitMessage is the message for the commit init makes in a
// repository it created.
const initialCommitMessage = "Initialize csaw source"

var starterProfile = `default:
  description: Default instructions, rules, agents, and skills
  include:
    - AGENTS.md
    - rules/**
    - skills/**
    - agents/**
`

var starterIgnore = `# Patterns listed here are excluded from mounting by default.
# Use --include-ignored to mount them anyway.
#
# Note: Files under any "experimental/" path segment are hidden by csaw's
# built-in convention (no need to list them here). Use --include-experimental
# to mount those.
#
# Example patterns (uncomment to use):
# drafts/**
# archived/**
`

var starterAgents = `# Agent Instructions

## Code Style
- Write clear, readable code with meaningful names
- Keep functions focused and small
- Add comments only where the logic isn't self-evident

## Workflow
- Run tests before committing
- Write descriptive commit messages
- Keep PRs focused on a single concern

## Preferences
- Prefer simple solutions over clever ones
- Fix the root cause, not the symptom
- Leave code cleaner than you found it
`

// The starter skills are kept as files so they read as what they are, and
// each passes csaw lint with --strict: a source made by csaw init starts
// with skills written the way lint asks.

//go:embed starters/code-review.md
var starterSkillCodeReview string

//go:embed starters/commit-message.md
var starterSkillCommitMsg string

//go:embed starters/debug-strategy.md
var starterSkillDebugStrategy string

// starterSkillFindSkills is the skill that lets an agent look through the
// sources for a skill the project has not mounted, read it, and use it.
//
//go:embed starters/find-skills.md
var starterSkillFindSkills string

// Init scaffolds a new csaw registry directory. If preset is empty, writes
// the default (solo-style) starter set. If preset names a registered preset
// (see presets.go), writes that preset's file set instead. Returns an error
// if a non-empty preset name doesn't match any built-in.
//
// Existing files in the target directory are never overwritten — Init only
// creates files that don't already exist. Safe to run on a populated dir.
//
// When Init creates the git repository, it also commits the scaffold so the
// new source starts clean.
func Init(ctx context.Context, g git.Git, dir string, name string, preset string) (InitResult, error) {
	files := defaultStarterFiles()
	if preset != "" {
		p, ok := GetPreset(preset)
		if !ok {
			return InitResult{}, fmt.Errorf("unknown preset %q (run `csaw init --list-presets` to see options)", preset)
		}
		files = p.Files
	}
	result, created, err := scaffold(ctx, g, dir, name, files)
	if err != nil {
		return InitResult{}, err
	}
	if created {
		commitScaffold(ctx, g, &result)
	}
	return result, nil
}

// scaffold writes files, the starter set for a new source, and runs
// `git init` if needed. It reports whether it created the repository.
func scaffold(ctx context.Context, g git.Git, dir string, name string, files map[string]string) (InitResult, bool, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return InitResult{}, false, err
	}

	if name == "" {
		name = filepath.Base(absDir)
	}

	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return InitResult{}, false, err
	}

	// The directory may be one someone else filled: a clone the user was
	// asked to turn into a source. A folder in it that is a link (skills,
	// rules) would carry the starter files out of it, so every path is
	// checked before anything is written.
	conventionDirs := []string{"rules", "agents", "skills"}
	targets := make(map[string]string, len(files))
	for path := range files {
		fullPath, err := workspace.SourcePath(absDir, path)
		if err != nil {
			return InitResult{}, false, fmt.Errorf("cannot set up a source in %s: %w", absDir, err)
		}
		targets[path] = fullPath
	}
	for _, sub := range conventionDirs {
		if _, err := workspace.SourcePath(absDir, sub+"/.keep"); err != nil {
			return InitResult{}, false, fmt.Errorf("cannot set up a source in %s: %w", absDir, err)
		}
	}
	// git init follows a .git that is a link, and would create the
	// repository wherever a link to nothing points.
	gitDir := filepath.Join(absDir, ".git")
	if info, err := os.Lstat(gitDir); err == nil && info.Mode()&os.ModeSymlink != 0 {
		if _, err := os.Stat(gitDir); err != nil {
			return InitResult{}, false, fmt.Errorf("cannot set up a source in %s: .git there is a link to something that does not exist, and git init would create a repository wherever it points. Remove the link first", absDir)
		}
	}

	var written []string
	for path, content := range files {
		fullPath := targets[path]
		if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
			return InitResult{}, false, err
		}
		// Lstat, not Stat: a link that points nowhere is something that
		// is already there, not a name free to write through.
		if _, err := os.Lstat(fullPath); os.IsNotExist(err) {
			if err := runtime.WriteFileAtomic(fullPath, []byte(content), 0o644); err != nil {
				return InitResult{}, false, err
			}
			written = append(written, path)
		}
	}
	sort.Strings(written)

	// Always ensure the historical convention dirs exist even if the preset
	// didn't seed files in them — keeps `csaw inspect` and `--kind` filters
	// behaving as users expect on a freshly-created source.
	for _, sub := range conventionDirs {
		if err := os.MkdirAll(filepath.Join(absDir, sub), 0o755); err != nil {
			return InitResult{}, false, err
		}
	}

	created := false
	if _, err := os.Stat(gitDir); os.IsNotExist(err) {
		if _, err := g.Run(ctx, absDir, "init"); err != nil {
			return InitResult{}, false, err
		}
		created = true
	}

	return InitResult{Path: absDir, Name: name, Written: written}, created, nil
}

// commitScaffold stages what init wrote in a repository it just created
// and makes the first commit. It stages those files and no others: the
// directory may have held files before init ran, a folder of notes or a
// whole home folder, and git add -A would put every one of them into the
// source's history. A failure is recorded on the result rather than
// returned, because the scaffold itself succeeded.
func commitScaffold(ctx context.Context, g git.Git, result *InitResult) {
	if len(result.Written) == 0 {
		return
	}
	if _, err := g.Run(ctx, result.Path, append([]string{"add", "--"}, result.Written...)...); err != nil {
		result.CommitErr = err
		return
	}
	if _, err := g.Run(ctx, result.Path, "commit", "-q", "-m", initialCommitMessage); err != nil {
		result.CommitErr = err
		return
	}
	result.Committed = true
	if status, err := g.Run(ctx, result.Path, "status", "--porcelain"); err == nil {
		for _, line := range strings.Split(status, "\n") {
			if strings.TrimSpace(line) != "" {
				result.NotCommitted++
			}
		}
	}
}

// adoptStarterFiles is what `csaw init --adopt` writes besides the files it
// adopts: the two files every source has. The sample instructions and
// skills are left out, because the project's own files are the content and
// samples would sit in the new source as skills nobody there wrote.
func adoptStarterFiles() map[string]string {
	return map[string]string{
		"csaw.yml":    starterProfile,
		".csawignore": starterIgnore,
	}
}

// defaultStarterFiles is the file set used when `csaw init` is run with no
// `--preset` flag. Preserves the historical scaffold (csaw.yml, .csawignore,
// AGENTS.md, code-review + commit-message skills) and adds find-skills.
func defaultStarterFiles() map[string]string {
	return map[string]string{
		"csaw.yml":                       starterProfile,
		".csawignore":                    starterIgnore,
		"AGENTS.md":                      starterAgents,
		"skills/code-review/SKILL.md":    starterSkillCodeReview,
		"skills/commit-message/SKILL.md": starterSkillCommitMsg,
		"skills/find-skills/SKILL.md":    starterSkillFindSkills,
	}
}

// AdoptResult extends InitResult with the list of files adopted from a project.
type AdoptResult struct {
	InitResult
	AdoptedFiles []string // registry-relative paths of adopted files
	// SkippedLinks are project paths left out because they are links to
	// something outside the project. A registry is meant to be shared, so
	// it takes the project's own files and nothing a link there points at.
	SkippedLinks []string
	// AlreadyThere are project paths left out because the directory
	// already holds a file at the place theirs would go. Init never
	// overwrites a file.
	AlreadyThere []string
	// PassedOver are project paths left out because another copy of the
	// same file, under another tool's folder, was adopted instead and the
	// two differ. Each is "left-out (adopted: the-one-taken)".
	PassedOver []string
	// ProfileKept is true when the directory already had a csaw.yml. Init
	// never overwrites a file, so the adopted files were not added to a
	// profile and the user has to list them in one.
	ProfileKept bool
}

// InitWithAdopt scaffolds a registry and adopts AI config files from a project.
// It scans the project for skills, agent instructions, MCP configs, and root
// instruction files, copies them into the registry, and generates a profile.
func InitWithAdopt(ctx context.Context, g git.Git, dir string, name string, projectRoot string) (AdoptResult, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return AdoptResult{}, err
	}

	// Settle what will be adopted before anything is written: a file the
	// directory already holds is kept, and a link out of the project is
	// left out and reported.
	var toAdopt []mount.AdoptableFile
	var skippedLinks []string
	var alreadyThere []string
	var passedOver []string
	for _, file := range mount.ScanAdoptableFiles(projectRoot) {
		for _, other := range file.Differing {
			passedOver = append(passedOver, fmt.Sprintf("%s (adopted: %s)", other, file.ProjectPath))
		}
		destPath := filepath.Join(absDir, filepath.FromSlash(file.RegistryPath))
		// Lstat: a link to nothing is still something that is already
		// there, and writing the file would replace it.
		if _, err := os.Lstat(destPath); err == nil {
			alreadyThere = append(alreadyThere, file.ProjectPath)
			continue
		} else if !os.IsNotExist(err) {
			return AdoptResult{}, err
		}
		srcPath := filepath.Join(projectRoot, filepath.FromSlash(file.ProjectPath))
		if _, inside, err := workspace.RegularFileInside(projectRoot, srcPath); err != nil || !inside {
			skippedLinks = append(skippedLinks, file.ProjectPath)
			continue
		}
		toAdopt = append(toAdopt, file)
	}

	// Lstat: a csaw.yml that is a link to nothing is still something that
	// is already there, and scaffold will leave it alone too.
	_, statErr := os.Lstat(filepath.Join(absDir, "csaw.yml"))
	hadProfile := statErr == nil

	// The sample files are for a project with nothing to give. One whose
	// files are adopted now, or already sit in the directory, gets only
	// what a source needs.
	files := defaultStarterFiles()
	if len(toAdopt) > 0 || len(alreadyThere) > 0 {
		files = adoptStarterFiles()
	}
	initResult, created, err := scaffold(ctx, g, dir, name, files)
	if err != nil {
		return AdoptResult{}, err
	}

	var adopted []string
	for _, file := range toAdopt {
		// Inside the new source even if the folder it was made in already
		// held a link.
		destPath, err := workspace.SourcePath(initResult.Path, file.RegistryPath)
		if err != nil {
			return AdoptResult{}, err
		}
		srcPath := filepath.Join(projectRoot, filepath.FromSlash(file.ProjectPath))

		if err := os.MkdirAll(filepath.Dir(destPath), 0o755); err != nil {
			return AdoptResult{}, err
		}
		content, err := os.ReadFile(srcPath)
		if err != nil {
			return AdoptResult{}, err
		}
		// With the file's own permission bits: a skill's script has to
		// stay runnable in the source, and so in every project that
		// mounts it.
		perm := os.FileMode(0o644)
		if info, err := os.Stat(srcPath); err == nil {
			perm = info.Mode().Perm() | 0o600
		}
		if err := runtime.WriteFileAtomic(destPath, content, perm); err != nil {
			return AdoptResult{}, err
		}

		adopted = append(adopted, file.RegistryPath)
	}

	// Write a profile covering the adopted files in place of the starter
	// one scaffold just wrote. A csaw.yml that was there before is the
	// user's and is left as it is.
	profileKept := hadProfile && len(adopted) > 0
	if len(adopted) > 0 && !hadProfile {
		profileContent := generateAdoptProfile(adopted)
		profilePath, err := workspace.SourcePath(initResult.Path, "csaw.yml")
		if err != nil {
			return AdoptResult{}, err
		}
		if err := runtime.WriteFileAtomic(profilePath, []byte(profileContent), 0o644); err != nil {
			return AdoptResult{}, err
		}
	}

	// The adopted files are init's own writing too, and so is the profile
	// written over the starter one, which scaffold already counted.
	initResult.Written = append(initResult.Written, adopted...)
	sort.Strings(initResult.Written)
	if created {
		commitScaffold(ctx, g, &initResult)
	}
	return AdoptResult{InitResult: initResult, AdoptedFiles: adopted, SkippedLinks: skippedLinks, AlreadyThere: alreadyThere, PassedOver: passedOver, ProfileKept: profileKept}, nil
}

func generateAdoptProfile(files []string) string {
	// Collect top-level directory patterns
	patterns := make(map[string]bool)
	for _, f := range files {
		parts := strings.SplitN(f, "/", 2)
		if len(parts) == 1 {
			// Root file like AGENTS.md
			patterns[f] = true
		} else {
			// Directory like skills/foo/SKILL.md → skills/**
			patterns[parts[0]+"/**"] = true
		}
	}

	var b strings.Builder
	b.WriteString("default:\n")
	b.WriteString("  description: Adopted from project\n")
	b.WriteString("  include:\n")

	sorted := make([]string, 0, len(patterns))
	for p := range patterns {
		sorted = append(sorted, p)
	}
	// Sort for deterministic output
	for i := 0; i < len(sorted); i++ {
		for j := i + 1; j < len(sorted); j++ {
			if sorted[i] > sorted[j] {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	for _, p := range sorted {
		fmt.Fprintf(&b, "    - %s\n", p)
	}

	return b.String()
}

// Planned is what Init, or InitWithAdopt, would do in a directory.
type Planned struct {
	Name string
	Path string
	// Write lists the starter files that would be written: the ones the
	// directory does not hold already.
	Write []string
	// Adopt lists the project's files that would be copied in, by their
	// path in the source.
	Adopt []string
	// CreateRepo is true when the directory is not a git repository yet,
	// so init would make it one and commit what it wrote.
	CreateRepo bool
}

// Plan works out what Init would do without doing any of it. adoptFrom,
// when set, is the project whose AI files InitWithAdopt would take.
func Plan(dir string, name string, preset string, adoptFrom string) (Planned, error) {
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return Planned{}, err
	}
	if name == "" {
		name = filepath.Base(absDir)
	}
	files := defaultStarterFiles()
	if preset != "" {
		p, ok := GetPreset(preset)
		if !ok {
			return Planned{}, fmt.Errorf("unknown preset %q (run `csaw init --list-presets` to see options)", preset)
		}
		files = p.Files
	}
	planned := Planned{Name: name, Path: absDir}
	if adoptFrom != "" {
		alreadyThere := 0
		for _, file := range mount.ScanAdoptableFiles(adoptFrom) {
			destPath := filepath.Join(absDir, filepath.FromSlash(file.RegistryPath))
			if _, err := os.Lstat(destPath); err == nil {
				alreadyThere++
				continue
			}
			srcPath := filepath.Join(adoptFrom, filepath.FromSlash(file.ProjectPath))
			if _, inside, err := workspace.RegularFileInside(adoptFrom, srcPath); err != nil || !inside {
				continue
			}
			planned.Adopt = append(planned.Adopt, file.RegistryPath)
		}
		if len(planned.Adopt) > 0 || alreadyThere > 0 {
			files = adoptStarterFiles()
		}
		sort.Strings(planned.Adopt)
	}
	for path := range files {
		if _, err := os.Lstat(filepath.Join(absDir, filepath.FromSlash(path))); os.IsNotExist(err) {
			planned.Write = append(planned.Write, path)
		}
	}
	sort.Strings(planned.Write)
	if _, err := os.Stat(filepath.Join(absDir, ".git")); os.IsNotExist(err) {
		planned.CreateRepo = true
	}
	return planned, nil
}
