// Package export turns a csaw source (or one of its profiles) into a plugin
// that the supported tools' own distribution channels understand: a Claude
// Code plugin (with a marketplace to list several), or an Agent Plugins 1.0
// directory for Codex and ChatGPT. csaw keeps composing and auditing; the
// vendors' channels do the installing.
package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/NicholasCullenCooper/csaw/internal/hooks"
	"github.com/NicholasCullenCooper/csaw/internal/mcpmerge"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/skills"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

type Format string

const (
	FormatClaudeCode   Format = "claude-code"
	FormatAgentPlugins Format = "agent-plugins"

	agentPluginsSchema    = "https://agent-plugins.org/schemas/1.0.0/plugin.schema.json"
	agentPluginsMCPSchema = "https://agent-plugins.org/schemas/1.0.0/mcp.schema.json"
)

// ParseFormat maps user input to a Format.
func ParseFormat(value string) (Format, error) {
	switch Format(value) {
	case FormatClaudeCode, FormatAgentPlugins:
		return Format(value), nil
	case "":
		return FormatClaudeCode, nil
	}
	return "", fmt.Errorf("unknown export format %q (valid: claude-code, agent-plugins)", value)
}

// Input is what a plugin is built from: registry-relative entries of one
// source (optionally narrowed to a profile) and the manifest metadata.
type Input struct {
	Name        string
	Version     string
	Description string
	// Author is who publishes the plugin. Claude Code's validator asks
	// for one; it is written to Claude Code manifests only.
	Author  string
	Entries []mount.SourceEntry
}

// Result lists what was written and what the format could not carry.
type Result struct {
	Written []string
	Omitted []string
}

// executableMatters is false where a file has no executable bit to compare.
var executableMatters = goruntime.GOOS != "windows"

var agentPluginName = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)

// ValidateName checks a plugin name against the target format's rules.
func ValidateName(format Format, name string) error {
	if name == "" {
		return errors.New("plugin name is empty")
	}
	switch format {
	case FormatAgentPlugins:
		if len(name) > 64 || !agentPluginName.MatchString(name) || strings.Contains(name, "--") || strings.Contains(name, "..") {
			return fmt.Errorf("plugin name %q: Agent Plugins names are 1-64 lowercase letters, digits, hyphens, or periods, start and end alphanumeric, with no -- or ..", name)
		}
	default:
		if strings.ContainsAny(name, " @:/\\\t\n") {
			return fmt.Errorf("plugin name %q: Claude Code names cannot contain spaces, @, :, or path separators", name)
		}
	}
	return nil
}

// Plugin writes a plugin directory at out. out must not exist or must be an
// empty directory unless force is set, in which case an earlier export
// there is replaced. A .git in out is never removed, and counts for
// nothing when asking whether out is empty: a plugin may be kept in a
// repository of its own.
func Plugin(format Format, in Input, out string, force bool) (Result, error) {
	return PluginWith(format, in, out, force, Options{})
}

// PluginWith is Plugin with options. The plugin is worked out in full
// before out is touched, so an export that cannot be made leaves an
// earlier one there as it was.
func PluginWith(format Format, in Input, out string, force bool, options Options) (Result, error) {
	built, err := Build(format, in, options)
	if err != nil {
		return Result{}, err
	}
	if err := prepareOut(out, force); err != nil {
		return Result{}, err
	}
	result := Result{Omitted: built.Omitted}
	for _, file := range built.Files {
		full, err := workspace.OutputPath(out, file.Path)
		if err != nil {
			return result, err
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return result, err
		}
		if err := runtime.ReplaceFileAtomic(full, file.Content, file.Perm); err != nil {
			return result, err
		}
		result.Written = append(result.Written, file.Path)
	}
	return result, nil
}

// File is one file of a plugin: its path in the plugin's folder, what it
// holds, and its permission bits.
type File struct {
	Path    string
	Content []byte
	Perm    os.FileMode
}

// Options change what a plugin carries.
type Options struct {
	// NoMCP leaves the source's MCP servers out of the plugin, for an
	// organization that hands MCP servers out some other way and wants
	// none arriving inside a plugin.
	NoMCP bool
}

// Built is a plugin worked out and not written anywhere: the same input
// always gives the same files, byte for byte, so a pipeline can compare
// them with what is committed.
type Built struct {
	Files   []File
	Omitted []string
}

// Build works out the files of a plugin without writing them.
func Build(format Format, in Input, options Options) (Built, error) {
	if err := ValidateName(format, in.Name); err != nil {
		return Built{}, err
	}

	var result Built
	write := func(rel string, content []byte, perm os.FileMode) error {
		result.Files = append(result.Files, File{Path: rel, Content: content, Perm: perm})
		return nil
	}
	copyFile := func(rel string, entry mount.SourceEntry) error {
		// An export is meant to be handed on, so a link in the source
		// must not carry a file from elsewhere on this machine into it.
		if err := mount.CheckSourceFile(entry.QualifiedPath, entry.FullPath, entry.SourceRel); err != nil {
			return err
		}
		content, err := os.ReadFile(entry.FullPath)
		if err != nil {
			return err
		}
		info, err := os.Stat(entry.FullPath)
		if err != nil {
			return err
		}
		// With the source file's executable bits, so a skill's script
		// stays runnable.
		result.Files = append(result.Files, File{Path: rel, Content: content, Perm: info.Mode().Perm() | 0o600})
		return nil
	}
	omit := func(format string, args ...any) {
		result.Omitted = append(result.Omitted, fmt.Sprintf(format, args...))
	}

	var (
		hooksConfig  *mount.SourceEntry
		mcpJSON      *mount.SourceEntry
		mcpTOML      *mount.SourceEntry
		skippedSkill = map[string]bool{}
		omittedKinds = map[string]int{}
	)
	for i := range in.Entries {
		entry := in.Entries[i]
		rel := entry.RelativePath
		if name, rest, ok := mount.SkillParts(rel); ok {
			if skippedSkill[name] {
				continue
			}
			if rest == "SKILL.md" {
				if err := skills.Validate(name, entry.FullPath); err != nil {
					skippedSkill[name] = true
					omit("skill %s skipped: %v", name, err)
					continue
				}
			}
			if err := copyFile(path.Join("skills", name, rest), entry); err != nil {
				return result, err
			}
			continue
		}
		switch kind := mount.KindOf(entry); {
		case rel == "hooks/hooks.json", rel == "mcp/claude-code.json", rel == "mcp/codex.toml":
			// These are read and rewritten into the export.
			if err := mount.CheckSourceFile(entry.QualifiedPath, entry.FullPath, entry.SourceRel); err != nil {
				return result, err
			}
			switch rel {
			case "hooks/hooks.json":
				hooksConfig = &in.Entries[i]
			case "mcp/claude-code.json":
				mcpJSON = &in.Entries[i]
			default:
				mcpTOML = &in.Entries[i]
			}
		case strings.HasPrefix(rel, "hooks/"):
			if format != FormatClaudeCode {
				omittedKinds["hooks"]++
				continue
			}
			target := strings.TrimPrefix(rel, "hooks/")
			if !strings.HasPrefix(target, "scripts/") {
				target = "scripts/" + target
			}
			if err := copyFile(target, entry); err != nil {
				return result, err
			}
		case kind == mount.KindAgent:
			if format != FormatClaudeCode {
				omittedKinds["agents"]++
				continue
			}
			// The folders below agents/ are kept, as a mount keeps them.
			// Placed by file name alone, two agents of one name in two
			// folders became one file and the other was lost unsaid.
			// Claude Code names a plugin's agent by its folders too.
			if err := copyFile(rel, entry); err != nil {
				return result, err
			}
		case kind == mount.KindRule:
			omittedKinds["rules"]++
		case kind == mount.KindInstruction:
			omittedKinds["instructions"]++
		case kind == mount.KindIgnore:
			omittedKinds["ignore files"]++
		case kind == mount.KindMCP:
			omittedKinds["other MCP files"]++
		default:
			omittedKinds["other files"]++
		}
	}

	if hooksConfig != nil {
		if format == FormatClaudeCode {
			cfg, err := hooks.Load(hooksConfig.FullPath)
			if err != nil {
				return result, err
			}
			owned, notes := hooks.Plan(cfg, hooks.ClaudePluginTarget)
			result.Omitted = append(result.Omitted, notes...)
			content, err := json.MarshalIndent(map[string]any{"hooks": owned.Hooks}, "", "  ")
			if err != nil {
				return result, err
			}
			if err := write("hooks/hooks.json", append(content, '\n'), 0o644); err != nil {
				return result, err
			}
		} else {
			omittedKinds["hooks"]++
		}
	}

	if options.NoMCP && (mcpJSON != nil || mcpTOML != nil) {
		omit("MCP servers left out, as --no-mcp asks: a plugin made this way starts none")
		mcpJSON, mcpTOML = nil, nil
	}
	switch format {
	case FormatClaudeCode:
		if mcpJSON != nil {
			content, err := os.ReadFile(mcpJSON.FullPath)
			if err != nil {
				return result, err
			}
			if err := validateMCPJSON(content); err != nil {
				return result, err
			}
			if err := write(".mcp.json", content, 0o644); err != nil {
				return result, err
			}
		}
		if mcpTOML != nil {
			omit("mcp/codex.toml is Codex-specific and not carried by a Claude Code plugin")
		}
		manifest := map[string]any{"name": in.Name}
		if in.Version != "" {
			manifest["version"] = in.Version
		}
		if in.Description != "" {
			manifest["description"] = in.Description
		}
		if in.Author != "" {
			manifest["author"] = map[string]any{"name": in.Author}
		}
		if err := write(".claude-plugin/plugin.json", marshal(manifest), 0o644); err != nil {
			return result, err
		}
	case FormatAgentPlugins:
		var servers map[string]any
		var notes []string
		var err error
		switch {
		case mcpTOML != nil:
			servers, notes, err = serversFromTOML(mcpTOML.FullPath)
		case mcpJSON != nil:
			servers, notes, err = serversFromJSON(mcpJSON.FullPath)
		}
		if err != nil {
			return result, err
		}
		result.Omitted = append(result.Omitted, notes...)
		if len(servers) > 0 {
			content := marshal(map[string]any{"$schema": agentPluginsMCPSchema, "mcpServers": servers})
			if err := write("mcp.json", content, 0o644); err != nil {
				return result, err
			}
		}
		manifest := map[string]any{"$schema": agentPluginsSchema, "name": in.Name}
		if in.Version != "" {
			manifest["version"] = in.Version
		}
		if in.Description != "" {
			manifest["description"] = in.Description
		}
		if err := write("plugin.json", marshal(manifest), 0o644); err != nil {
			return result, err
		}
	}

	for _, kind := range sortedKeys(omittedKinds) {
		reason := "not a plugin component; keep mounting them with csaw"
		if format == FormatAgentPlugins && (kind == "agents" || kind == "hooks") {
			reason = "outside the Agent Plugins 1.0 format (skills and MCP only)"
		}
		omit("%d %s omitted: %s", omittedKinds[kind], kind, reason)
	}
	sort.Slice(result.Files, func(i, j int) bool { return result.Files[i].Path < result.Files[j].Path })
	return result, nil
}

// Difference is how a folder differs from the plugin that would be written
// there. Paths are relative to the folder.
type Difference struct {
	// Missing: the plugin has the file and the folder does not.
	Missing []string
	// Changed: both have it, and it is not the same file.
	Changed []string
	// Extra: the folder has it and the plugin does not; an export with
	// --force would remove it.
	Extra []string
}

// Any reports whether the folder differs at all.
func (d Difference) Any() bool {
	return len(d.Missing)+len(d.Changed)+len(d.Extra) > 0
}

// Compare says how the folder at out differs from files. A folder that is
// not there differs by every file. A .git at the top of out is the
// repository's and is not looked into.
func Compare(files []File, out string) (Difference, error) {
	var diff Difference
	want := make(map[string]File, len(files))
	for _, file := range files {
		want[file.Path] = file
	}
	seen := map[string]bool{}
	err := filepath.WalkDir(out, func(full string, entry os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) && full == out {
				return filepath.SkipAll
			}
			return err
		}
		rel, relErr := filepath.Rel(out, full)
		if relErr != nil || rel == "." {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if rel == ".git" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		file, wanted := want[rel]
		if !wanted {
			diff.Extra = append(diff.Extra, rel)
			return nil
		}
		seen[rel] = true
		// A link where a file belongs is not the file, whatever it
		// points at.
		have, readErr := runtime.ReadFileNoLink(full)
		if readErr != nil || string(have) != string(file.Content) {
			diff.Changed = append(diff.Changed, rel)
			return nil
		}
		if info, statErr := entry.Info(); statErr == nil && executableMatters && (info.Mode().Perm()&0o100 != 0) != (file.Perm&0o100 != 0) {
			diff.Changed = append(diff.Changed, rel)
		}
		return nil
	})
	if err != nil {
		return Difference{}, err
	}
	for _, file := range files {
		if !seen[file.Path] {
			diff.Missing = append(diff.Missing, file.Path)
		}
	}
	sort.Strings(diff.Missing)
	sort.Strings(diff.Changed)
	sort.Strings(diff.Extra)
	return diff, nil
}

// MarketplaceEntry is one plugin listed by a Claude Code marketplace.
type MarketplaceEntry struct {
	Name        string
	Source      string // relative path from the marketplace root, e.g. "./plugins/x"
	Description string
}

// MarketplaceFile is where a marketplace's list of plugins is kept, relative
// to the marketplace's folder.
const MarketplaceFile = ".claude-plugin/marketplace.json"

// Marketplace writes .claude-plugin/marketplace.json at out for entries.
// description says what the marketplace offers and may be empty.
func Marketplace(name string, owner string, description string, entries []MarketplaceEntry, out string) error {
	content, err := MarketplaceDoc(name, owner, description, entries)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	full, err := workspace.OutputPath(out, MarketplaceFile)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return err
	}
	return runtime.WriteFileAtomic(full, content, 0o644)
}

// MarketplaceDoc is the content of a marketplace's list of plugins, without
// writing it.
func MarketplaceDoc(name string, owner string, description string, entries []MarketplaceEntry) ([]byte, error) {
	if name == "" || strings.ContainsAny(name, " \t\n") {
		return nil, fmt.Errorf("marketplace name %q must be non-empty and contain no spaces", name)
	}
	for _, r := range name {
		if r > 127 {
			return nil, fmt.Errorf("marketplace name %q must be ASCII", name)
		}
	}
	if owner == "" {
		owner = "csaw"
	}
	plugins := make([]map[string]any, 0, len(entries))
	for _, entry := range entries {
		if strings.Contains(entry.Source, "..") {
			return nil, fmt.Errorf("marketplace source %q must not contain ..", entry.Source)
		}
		item := map[string]any{"name": entry.Name, "source": entry.Source}
		if entry.Description != "" {
			item["description"] = entry.Description
		}
		plugins = append(plugins, item)
	}
	doc := map[string]any{
		"name":    name,
		"owner":   map[string]any{"name": owner},
		"plugins": plugins,
	}
	if description != "" {
		doc["metadata"] = map[string]any{"description": description}
	}
	return marshal(doc), nil
}

// marketplaceFolders are the folders at the top of a marketplace that an
// export writes into. Everything in them is the export's. Anything else at
// the top (a README, a licence, the repository's own .git) is the
// repository's, and an export neither reads nor removes it.
var marketplaceFolders = []string{".claude-plugin", "plugins"}

// MarketplaceExtras lists what the marketplace at out holds, in the
// folders an export writes into, that an export of plugins would not have
// put there: the folder of a plugin the source no longer has, a stray file
// beside the plugins, a file beside marketplace.json. Paths are relative
// to out, with slashes. What is inside the folder of a plugin that is
// exported is left to Compare.
func MarketplaceExtras(out string, plugins []string) ([]string, error) {
	exported := make(map[string]bool, len(plugins))
	for _, name := range plugins {
		exported[name] = true
	}
	var extras []string
	for _, folder := range marketplaceFolders {
		root := filepath.Join(out, folder)
		info, err := os.Lstat(root)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			// A link or a file where the folder belongs.
			extras = append(extras, folder)
			continue
		}
		err = filepath.WalkDir(root, func(full string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, relErr := filepath.Rel(out, full)
			if relErr != nil {
				return relErr
			}
			rel = filepath.ToSlash(rel)
			if rel == folder {
				return nil
			}
			if entry.IsDir() {
				if folder == "plugins" && exported[strings.TrimPrefix(rel, "plugins/")] {
					return filepath.SkipDir
				}
				return nil
			}
			if rel != MarketplaceFile {
				extras = append(extras, rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(extras)
	return extras, nil
}

// StalePlugins names the folders under plugins/ in the marketplace at out
// that hold an earlier export of a plugin not among plugins: a profile the
// source had and no longer has. A folder there that is not an export (it
// has no plugin manifest) is not named, and neither is a link: --force
// removes only what it can tell csaw wrote.
func StalePlugins(out string, plugins []string) ([]string, error) {
	exported := make(map[string]bool, len(plugins))
	for _, name := range plugins {
		exported[name] = true
	}
	root := filepath.Join(out, "plugins")
	if info, err := os.Lstat(root); err != nil || !info.IsDir() {
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var stale []string
	for _, entry := range entries {
		if !entry.IsDir() || exported[entry.Name()] {
			continue
		}
		if holdsAnExport(filepath.Join(root, entry.Name())) {
			stale = append(stale, entry.Name())
		}
	}
	sort.Strings(stale)
	return stale, nil
}

// RemoveStalePlugins removes the folders StalePlugins names and returns
// their names.
func RemoveStalePlugins(out string, plugins []string) ([]string, error) {
	stale, err := StalePlugins(out, plugins)
	if err != nil {
		return nil, err
	}
	var removed []string
	for _, name := range stale {
		dir, err := workspace.OutputPath(out, "plugins/"+name)
		if err != nil {
			return removed, err
		}
		if err := os.RemoveAll(dir); err != nil {
			return removed, err
		}
		removed = append(removed, name)
	}
	return removed, nil
}

// PluginDir returns the folder a marketplace keeps one plugin in:
// plugins/<name> under the marketplace's output folder. A marketplace is
// often written into a folder that already exists, and Plugin empties and
// fills what it is given, so neither plugins/ nor the plugin's own folder
// may be a link to somewhere else.
func PluginDir(marketplaceOut string, name string) (string, error) {
	if err := os.MkdirAll(marketplaceOut, 0o755); err != nil {
		return "", err
	}
	dir, err := workspace.OutputPath(marketplaceOut, "plugins/"+name)
	if err != nil {
		return "", err
	}
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		return "", fmt.Errorf("plugins/%s in %s is a link or a file, not a folder; csaw will not empty or fill what it points at. Remove it and export again", name, marketplaceOut)
	}
	return dir, nil
}

func prepareOut(out string, force bool) error {
	holds, err := CheckOut(out, force)
	if err != nil {
		return err
	}
	if holds == nil {
		return os.MkdirAll(out, 0o755)
	}
	for _, name := range holds {
		if err := os.RemoveAll(filepath.Join(out, name)); err != nil {
			return err
		}
	}
	return nil
}

// CheckOut answers whether a plugin may be written at out, changing
// nothing: the error Plugin would stop with, or what it would remove
// first, by name. The list is nil when out does not exist yet.
func CheckOut(out string, force bool) ([]string, error) {
	entries, err := os.ReadDir(out)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	// A plugin kept in a repository of its own has a .git beside it. That
	// is the repository's, not the export's: it does not make the folder
	// one with something in it, and it is never removed.
	holds := []string{}
	for _, entry := range entries {
		if entry.Name() != ".git" {
			holds = append(holds, entry.Name())
		}
	}
	if len(holds) == 0 {
		return holds, nil
	}
	if !force {
		return nil, fmt.Errorf("%s is not empty; pass --force to replace an earlier export there", out)
	}
	// --force empties the folder, so the folder has to be what it is for:
	// an earlier export. Pointed at anything else by mistake (--out . in a
	// project, a home folder) it would delete all of it.
	if !holdsAnExport(out) {
		return nil, fmt.Errorf("%s is not empty and is not a plugin csaw exported (it has no .claude-plugin/plugin.json and no plugin.json), so --force will not empty it. Name a new or empty folder, or the folder of an earlier export", out)
	}
	return holds, nil
}

// holdsAnExport reports whether dir has the manifest csaw export writes at
// the top of a plugin, in either format, as a plain file.
func holdsAnExport(dir string) bool {
	for _, manifest := range []string{filepath.Join(".claude-plugin", "plugin.json"), "plugin.json"} {
		if info, err := os.Lstat(filepath.Join(dir, manifest)); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func marshal(doc map[string]any) []byte {
	content, _ := json.MarshalIndent(doc, "", "  ")
	return append(content, '\n')
}

func validateMCPJSON(content []byte) error {
	var doc struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		return fmt.Errorf("mcp/claude-code.json: %w", err)
	}
	for name, body := range doc.Servers {
		if err := mcpmerge.ValidateNoLiteralSecrets(name, body); err != nil {
			return fmt.Errorf("mcp/claude-code.json: %w", err)
		}
	}
	return nil
}

// serversFromJSON normalizes a Claude Code .mcp.json into Agent Plugins
// server entries.
func serversFromJSON(path string) (map[string]any, []string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var doc struct {
		Servers map[string]map[string]any `json:"mcpServers"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		return nil, nil, fmt.Errorf("mcp/claude-code.json: %w", err)
	}
	return normalizeServers(doc.Servers, "mcp/claude-code.json")
}

// serversFromTOML normalizes a Codex config fragment ([mcp_servers.*]) into
// Agent Plugins server entries.
func serversFromTOML(path string) (map[string]any, []string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var doc struct {
		Servers map[string]map[string]any `toml:"mcp_servers"`
	}
	if err := toml.Unmarshal(content, &doc); err != nil {
		return nil, nil, fmt.Errorf("mcp/codex.toml: %w", err)
	}
	return normalizeServers(doc.Servers, "mcp/codex.toml")
}

func normalizeServers(servers map[string]map[string]any, origin string) (map[string]any, []string, error) {
	out := map[string]any{}
	var notes []string
	for _, name := range sortedServerNames(servers) {
		body := servers[name]
		if err := mcpmerge.ValidateNoLiteralSecrets(name, body); err != nil {
			return nil, nil, fmt.Errorf("%s: %w", origin, err)
		}
		entry := map[string]any{}
		if url, ok := body["url"].(string); ok && url != "" {
			entry["type"] = "streamable-http"
			if kind, ok := body["type"].(string); ok && kind == "sse" {
				entry["type"] = "sse"
			}
			entry["url"] = url
			for _, key := range []string{"headers", "http_headers"} {
				if headers, ok := body[key].(map[string]any); ok && len(headers) > 0 {
					entry["headers"] = headers
				}
			}
		} else {
			command, ok := body["command"].(string)
			if !ok || command == "" {
				notes = append(notes, fmt.Sprintf("%s: server %s has neither url nor command; skipped", origin, name))
				continue
			}
			entry["type"] = "stdio"
			entry["command"] = command
			if args, ok := body["args"].([]any); ok && len(args) > 0 {
				entry["args"] = args
			}
			if env, ok := body["env"].(map[string]any); ok && len(env) > 0 {
				entry["env"] = env
			}
			if cwd, ok := body["cwd"].(string); ok && cwd != "" {
				entry["cwd"] = cwd
			}
		}
		if names, ok := body["env_vars"].([]any); ok && len(names) > 0 {
			notes = append(notes, fmt.Sprintf("%s: server %s forwards %d env var(s) via env_vars, which Agent Plugins cannot express; set them in the client instead", origin, name, len(names)))
		}
		out[name] = entry
	}
	return out, notes, nil
}

func sortedServerNames(servers map[string]map[string]any) []string {
	names := make([]string, 0, len(servers))
	for name := range servers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func sortedKeys(counts map[string]int) []string {
	keys := make([]string, 0, len(counts))
	for key := range counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
