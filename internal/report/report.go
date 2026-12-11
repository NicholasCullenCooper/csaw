// Package report builds the page csaw report writes: one HTML file that
// shows what context a project has mounted, where it comes from, how much
// of it there is, and what needs a look.
//
// The page is made from the reports csaw status, csaw audit and csaw find
// are made from, and adds nothing of its own to what they know. What it
// shows comes from files other people can change (a lock, a source's file
// names, a skill's description), so every piece of text is escaped where it
// is written into the page, and the page's own script and style are the
// only ones its Content-Security-Policy lets run. See render.go.
package report

import (
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/catalog"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/hooks"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// Inputs is everything a page is built from. The command gathers it by
// calling what csaw status, csaw audit and csaw find call.
type Inputs struct {
	// ProjectRoot, CsawHome and HomeDir are used to name the project and to
	// keep this machine's paths out of the page. LocalPaths lists every
	// other local path the command knows of: the folder of each local
	// source, and a source URL that is a path.
	ProjectRoot string
	CsawHome    string
	HomeDir     string
	LocalPaths  []string
	// Version is this csaw's, and Now when the page is written.
	Version string
	Now     time.Time

	// Status is csaw status --json, and Audit csaw audit --json.
	Status inspect.Report
	Audit  audit.Report
	// Limits is the context the project's policies allow, and Policy the
	// project's own policy.
	Limits audit.BudgetLimits
	Policy audit.Policy

	// Mounted is what is mounted, in the shape of a lock and with the size
	// of each file. When nothing is mounted and the project has a lock, it
	// is that lock, and FromLock is true: what csaw sync would mount.
	Mounted  lock.File
	FromLock bool

	// Offered is what the registered sources hold, as csaw find lists it
	// with no words, and OfferedSources how many sources were read.
	Offered        []catalog.Match
	OfferedSources int

	// LockChanges is what csaw lock diff works out: what moving from the
	// lock last committed, or the one at a revision that was named, to the
	// lock in the working tree does.
	LockChanges LockDiff
	// OrgPolicies are the organization policies the audit held the project
	// to as well, in the audit's order.
	OrgPolicies []audit.OrgPolicy
}

// Tones a part of the page can take. Each has a color, an icon and a word,
// so none is told by color alone.
const (
	toneGood  = "good"
	toneInfo  = "info"
	toneWarn  = "warn"
	toneBad   = "bad"
	toneQuiet = "quiet"
)

// Page is the page's content, ready to be written out: every number is
// already text, and every path has had this machine's folders taken out.
type Page struct {
	Project   string
	Generated string
	Version   string

	Verdict   Verdict
	Changes   Changes
	Budget    Budget
	Flow      Flow
	Sources   []SourceRow
	Rules     Rules
	Findings  Findings
	Files     Files
	Available Available
}

// Verdict is the first thing the page says: how the mount relates to the
// lock, and the numbers that go with it.
type Verdict struct {
	Tone     string
	Headline string
	Detail   string
	// Attention lists what needs a look beside the lock: files, findings.
	Attention []string
	Fixes     []Fix
	// Differences are the ways the mount differs from the lock, and More
	// how many of them are not listed.
	Differences []string
	More        int
	Tiles       []Tile
	Facts       []Fact
}

// Tile is one headline number.
type Tile struct {
	Label string
	Value string
	Tone  string
	Note  string
	// State is the state of the files the tile counts, and Link true when
	// there are any: then the tile leads to them in the list of files.
	State string
	Link  bool
}

// Fact is one line of the verdict's details. Copy, when set, is the text a
// button beside it copies.
type Fact struct {
	Label string
	Value string
	Mono  bool
	Copy  string
}

// Budget is how much context the mount asks an agent to read.
type Budget struct {
	// Present is false when nothing is mounted and there is no lock.
	Present bool
	// FromLock is true when the numbers are of what csaw sync would mount.
	FromLock bool
	// Unknown is true when no file's size is recorded.
	Unknown bool
	Tokens  string
	Always  string
	Rest    string
	Files   string
	// Unsized says how many files have no recorded size, in words; empty
	// when every file has one.
	Unsized  string
	Estimate string

	Segments []Segment
	// FillW is how much of the bar's width the context takes, and AlwaysW
	// the part read at the start of every session. Both are percentages.
	FillW   string
	AlwaysW string
	// HasTrack is true when a limit is larger than the context, so the bar
	// has room to show under it.
	HasTrack bool
	// TotalTick and AlwaysTick are where the limits stand on the bar, as
	// percentages; empty with no limit.
	TotalTick  string
	AlwaysTick string
	// TotalOver and AlwaysOver are the parts of the context past a limit;
	// nil when it is within the limit.
	TotalOver  *Span
	AlwaysOver *Span
	Rows       []KindRow
	Limits     []Limit
	// NoLimit says why no limit is shown.
	NoLimit string
}

// Span is a stretch of the budget bar, as percentages of its width.
type Span struct {
	X, W string
}

// Segment is one kind's part of the budget bar.
type Segment struct {
	Class string
	X, W  string
	// LabelX is where the share is written inside the segment.
	LabelX string
	Share  string
	// ShowShare is false for a segment too narrow to hold its share.
	ShowShare bool
	Title     string
}

// KindRow is one line of the table under the bar.
type KindRow struct {
	Class  string
	Label  string
	Files  string
	Tokens string
	Share  string
	// Always is true for a kind a tool reads at the start of every session.
	Always bool
}

// Limit is one of the policy's limits and how the context stands to it.
type Limit struct {
	Tone string
	Word string
	Text string
}

// SourceRow is one source in the table under the flow drawing.
type SourceRow struct {
	Name string
	// Where says where the source is fetched from.
	Where string
	Ref   string
	// Commit is the commit the mounted files came from, and CommitShort
	// its first characters, which is what the table has room for.
	Commit      string
	CommitShort string
	Files       string
	Tokens      string
	Notes       []string
	// Used is false for a source nothing is mounted from.
	Used bool
}

// Findings is the audit.
type Findings struct {
	Tone     string
	Summary  string
	Errors   int
	Warnings int
	// Open are the errors and then the warnings; Passed the checks that
	// found nothing wrong.
	Open   []Finding
	Passed []Finding
	// PassedLabel counts them in words.
	PassedLabel string
}

// Finding is one audit finding.
type Finding struct {
	// Anchor is the finding's id on the page, which a rule in the policy
	// section links to.
	Anchor   string
	ID       string
	Tone     string
	Severity string
	Message  string
	Detail   string
	Path     string
	Source   string
	Kind     string
	// Org is true for a finding that comes from an organization policy.
	Org   bool
	Fixes []Fix
}

// Files is the list of mounted files.
type Files struct {
	Rows []File
	// Count says how many there are, in words.
	Count string
	// FromLock is true when nothing is mounted and the rows are the lock's.
	FromLock bool
	// Twice is how many of the rows are a second copy of a file already
	// listed, mounted where another tool reads it.
	Twice   int
	Kinds   []Option
	Sources []string
	States  []Option
}

// Option is one choice in a filter.
type Option struct {
	Key   string
	Label string
}

// File is one mounted file.
type File struct {
	Path      string
	Source    string
	Kind      string
	KindClass string
	Tokens    string
	// TokenCount is the number, for sorting; -1 when the size is unknown.
	TokenCount int64
	State      string
	StateLabel string
	Tone       string
	// Why says in words what a file that is not fine needs.
	Why        string
	Hash       string
	SourcePath string
	Commit     string
	Ref        string
	Mode       string
	ReadBy     string
	// Tracked is true when git tracks the path in the project.
	Tracked bool
	// Search is what the search box looks in, in lower case.
	Search string
}

// Available is what the registered sources hold that is not mounted here.
type Available struct {
	Groups []OfferGroup
	Total  int
	// Count says how many there are, in words.
	Count string
	// Sources is how many sources were read.
	Sources int
}

// OfferGroup is the items of one kind.
type OfferGroup struct {
	Label string
	Class string
	Count int
	Open  bool
	Items []Offer
}

// Offer is one thing a source holds that this project does not mount.
type Offer struct {
	Name        string
	Source      string
	Description string
	Tokens      string
	Files       string
	// Command mounts it; empty when its path cannot be written safely, in
	// which case Pattern is shown as text.
	Command string
	Pattern string
}

// kindInfo is how the page names and colors a kind of file.
type kindInfo struct {
	kind   mount.Kind
	label  string
	plural string
	class  string
}

// kinds is every kind, in the order the page lists them: first the two a
// tool reads at the start of every session.
var kinds = []kindInfo{
	{mount.KindInstruction, "instruction", "Instructions", "k-instruction"},
	{mount.KindRule, "rule", "Rules", "k-rule"},
	{mount.KindSkill, "skill", "Skills", "k-skill"},
	{mount.KindAgent, "agent", "Agents", "k-agent"},
	{mount.KindHook, "hook", "Hooks", "k-hook"},
	{mount.KindMCP, "mcp", "MCP", "k-mcp"},
	{mount.KindIgnore, "ignore", "Ignore files", "k-ignore"},
	{mount.KindOther, "other", "Other files", "k-other"},
}

// offerOrder is the order of the kinds in the list of what is not mounted.
var offerOrder = []mount.Kind{mount.KindSkill, mount.KindAgent, mount.KindRule, mount.KindInstruction, mount.KindHook, mount.KindMCP}

func kindOf(kind string) kindInfo {
	for _, info := range kinds {
		if string(info.kind) == kind {
			return info
		}
	}
	return kinds[len(kinds)-1]
}

func alwaysRead(kind string) bool {
	return kind == string(mount.KindInstruction) || kind == string(mount.KindRule)
}

func count(number int, word string) string {
	if number == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%s %ss", budget.Thousands(int64(number)), word)
}

func tokens(number int64) string {
	return budget.Thousands(number)
}

func percent(part float64, whole float64) string {
	if whole <= 0 {
		return "0%"
	}
	return fmt.Sprintf("%.3f%%", part*100/whole)
}

func short(hash string, length int) string {
	if len(hash) > length {
		return hash[:length]
	}
	return hash
}

// cut shortens a label that would run into the next column.
func cut(label string, length int) string {
	runes := []rune(label)
	if len(runes) <= length {
		return label
	}
	return string(runes[:length-1]) + "…"
}

// toolName is the name the page gives a tool.
func toolName(key string) string {
	if spec, ok := mount.ToolRegistry[key]; ok {
		name, _, _ := strings.Cut(spec.DisplayName, " (")
		return name
	}
	if key == mount.StandardFallback.Name {
		return "Tools that read .agents/"
	}
	return key
}

// readers lists which of the tools a mount was written for read the file at
// a project path. bridged holds the tools whose own instruction file csaw
// wrote to load AGENTS.md.
func readers(rel string, tools []string, bridged map[string]bool) []string {
	var out []string
	kind := mount.KindOfProjectPath(rel)
	for _, name := range tools {
		spec, ok := mount.ToolRegistry[name]
		if !ok {
			if name != mount.StandardFallback.Name {
				continue
			}
			spec = mount.StandardFallback
		}
		reads := rel == spec.InstructionFile || (rel == mount.BridgedFile && bridged[name])
		for _, dir := range spec.Reads[kind] {
			reads = reads || strings.HasPrefix(rel, dir+"/")
		}
		if target, ok := hooks.Targets[spec.HooksMerge]; ok && target.Path == rel {
			reads = true
		}
		// Claude Code reads the project's .mcp.json; Codex keeps its
		// servers in its own settings, which csaw mcp sync merges into.
		if name == "claude" && rel == ".mcp.json" {
			reads = true
		}
		if reads {
			out = append(out, name)
		}
	}
	return out
}

// Build makes a page from what the command gathered.
func Build(in Inputs) Page {
	scrub := newScrubber(in.ProjectRoot, in.CsawHome, in.HomeDir, in.Audit.OrgPolicies, in.LocalPaths)
	page := Page{
		Project:   filepath.Base(filepath.Clean(in.ProjectRoot)),
		Generated: in.Now.UTC().Format("2006-01-02 15:04") + " UTC",
		Version:   in.Version,
	}

	mounted := in.Mounted
	commits := map[string]lock.SourceLock{}
	for _, source := range mounted.Sources {
		commits[source.Name] = source
	}
	tools := append([]string(nil), in.Status.Tools...)
	if in.FromLock {
		tools = append([]string(nil), mounted.Tools...)
	}
	sort.Strings(tools)
	// A tool whose instruction file csaw wrote itself reads AGENTS.md
	// through it.
	bridged := map[string]bool{}
	for _, entry := range mounted.Entries {
		if entry.Mode != "generated" {
			continue
		}
		for _, name := range tools {
			if spec, ok := mount.ToolRegistry[name]; ok && spec.BridgeImport != "" && spec.InstructionFile == entry.Path {
				bridged[name] = true
			}
		}
	}

	page.Files = buildFiles(in, mounted, commits, tools, bridged, scrub)
	page.Budget = buildBudget(in)
	page.Flow, page.Sources = buildFlow(in, mounted, commits, tools, bridged, scrub)
	page.Findings = buildFindings(in, scrub)
	page.Changes = buildChanges(in, scrub)
	page.Rules = buildRules(in, scrub)
	page.Available = buildAvailable(in, mounted, scrub)
	page.Verdict = buildVerdict(in, page, tools, scrub)
	// Each part cleans what it takes from the project. This goes over the
	// whole page once more, so nothing local gets out through a field that
	// was added without it.
	scrub.cleanEvery(reflect.ValueOf(&page))
	return page
}

// stateWords says what a file that is not fine needs, from the mount state
// csaw status gives it.
func stateWords(detail string) string {
	switch detail {
	case "":
		return ""
	case drift.IssueStale:
		return "Its source has a newer version. csaw update takes it."
	case drift.IssueMissingSource:
		return "Its file is no longer in the source. The copy here is intact."
	case drift.IssueModifiedLocally:
		return "It was edited in the project. csaw never overwrites the edit."
	case drift.IssueStaleAndModified:
		return "It was edited in the project, and its source changed as well."
	case drift.IssueMissingFile:
		return "The file is gone from the project. csaw update puts it back."
	case drift.IssueMissingLink:
		return "The link is gone from the project. csaw update puts it back."
	case drift.IssueDriftedLink:
		return "The link points somewhere else now. csaw update puts it back."
	case drift.IssueReplacedLink, drift.IssueReplacedFile:
		return "Something else is at this path now: not the file csaw placed."
	case drift.IssueHooksMissing:
		return "Some of the hooks csaw merged are no longer in the tool's file. csaw update merges them again."
	case drift.IssueUnreadable, drift.IssueProtectedHashUnreadable:
		return "The file could not be read."
	case drift.IssueProtectedContentDrift:
		return "It no longer holds what its source holds."
	}
	return detail
}

func modeWords(mode string) string {
	switch mode {
	case "copy":
		return "a copy"
	case "symlink", "":
		return "a link to the source's file"
	case "generated":
		return "written by csaw"
	case "merge-hooks":
		return "hooks merged into the tool's own file"
	}
	return mode
}

var stateLabels = map[string]struct {
	label string
	tone  string
}{
	inspect.FileOK:         {"Fine", toneGood},
	inspect.FileBehind:     {"Behind", toneInfo},
	inspect.FileEdited:     {"Edited", toneWarn},
	inspect.FileRepairable: {"Missing", toneWarn},
	inspect.FileBroken:     {"Broken", toneBad},
	stateUnmounted:         {"Not mounted", toneQuiet},
}

// stateUnmounted is the state of a file the lock lists and this machine has
// not mounted. It is the page's own: csaw status has no such file to report.
const stateUnmounted = "unmounted"

func buildFiles(in Inputs, mounted lock.File, commits map[string]lock.SourceLock, tools []string, bridged map[string]bool, scrub scrubber) Files {
	entries := map[string]lock.EntryLock{}
	for _, entry := range mounted.Entries {
		entries[entry.Path] = entry
	}

	// What csaw status lists, or with nothing mounted what the lock lists.
	listed := in.Status.Files
	if in.FromLock {
		listed = nil
		for _, entry := range mounted.Entries {
			listed = append(listed, inspect.FileReport{
				Path: entry.Path, Source: entry.Source,
				Kind: string(mount.KindOfProjectPath(entry.Path)), Needs: stateUnmounted,
			})
		}
	}

	files := Files{FromLock: in.FromLock}
	seenFile := map[string]bool{}
	seenKind := map[string]bool{}
	seenSource := map[string]bool{}
	seenState := map[string]bool{}
	for _, listedFile := range listed {
		info := kindOf(listedFile.Kind)
		state, known := stateLabels[listedFile.Needs]
		if !known {
			state.label, state.tone = listedFile.Needs, toneWarn
		}
		// A file that is only behind is worth a warning until a committed
		// lock that the mount matches says which version is wanted.
		if listedFile.Needs == inspect.FileBehind && !in.Status.Settled() {
			state.tone = toneWarn
		}
		file := File{
			Path:       scrub.clean(listedFile.Path),
			Source:     scrub.clean(listedFile.Source),
			Kind:       info.label,
			KindClass:  info.class,
			Tokens:     "–",
			TokenCount: -1,
			State:      listedFile.Needs,
			StateLabel: state.label,
			Tone:       state.tone,
			Why:        stateWords(listedFile.Detail),
			Tracked:    listedFile.TrackedByGit,
		}
		if entry, ok := entries[listedFile.Path]; ok {
			if budget.Sized(entry) {
				file.TokenCount = budget.Tokens(entry.Bytes)
				file.Tokens = tokens(file.TokenCount)
			}
			file.Hash = entry.ContentSHA256
			file.SourcePath = scrub.clean(entry.SourcePath)
			file.Mode = modeWords(entry.Mode)
			key := entry.Source + "\x00" + entry.SourcePath
			if entry.SourcePath != "" {
				if seenFile[key] {
					files.Twice++
				}
				seenFile[key] = true
			}
		}
		if source, ok := commits[listedFile.Source]; ok {
			file.Commit = source.RefResolved
			file.Ref = scrub.clean(source.RefRequested)
		}
		var names []string
		for _, name := range readers(listedFile.Path, tools, bridged) {
			names = append(names, toolName(name))
		}
		file.ReadBy = strings.Join(names, ", ")
		file.Search = strings.ToLower(strings.Join([]string{file.Path, file.Source, file.Kind, file.StateLabel, file.SourcePath}, " "))
		files.Rows = append(files.Rows, file)

		seenKind[info.label] = true
		if file.Source != "" && !seenSource[file.Source] {
			seenSource[file.Source] = true
			files.Sources = append(files.Sources, file.Source)
		}
		seenState[listedFile.Needs] = true
	}
	sort.Strings(files.Sources)
	for _, info := range kinds {
		if seenKind[info.label] {
			files.Kinds = append(files.Kinds, Option{Key: info.label, Label: info.plural})
		}
	}
	for _, key := range []string{inspect.FileOK, inspect.FileBehind, inspect.FileEdited, inspect.FileRepairable, inspect.FileBroken, stateUnmounted} {
		if seenState[key] {
			files.States = append(files.States, Option{Key: key, Label: stateLabels[key].label})
		}
	}
	files.Count = count(len(files.Rows), "file")
	return files
}

func buildBudget(in Inputs) Budget {
	report := in.Status.Budget
	if report == nil || report.Files+report.Unsized == 0 {
		return Budget{}
	}
	out := Budget{
		Present:  true,
		FromLock: in.FromLock,
		Unknown:  report.Files == 0,
		Tokens:   tokens(report.Tokens),
		Always:   tokens(report.AlwaysTokens),
		Rest:     tokens(report.Tokens - report.AlwaysTokens),
		Files:    count(report.Files, "file"),
		Estimate: report.Estimate,
	}
	if report.Unsized > 0 {
		out.Unsized = count(report.Unsized, "file")
	}

	// The bar is as wide as the context, or as the limit when that is
	// larger: then what is left of it is room under the limit.
	domain := float64(report.Tokens)
	if limit := float64(in.Limits.MaxContextTokens); limit > domain {
		domain = limit
		out.HasTrack = true
	}
	byKind := map[string]budget.KindCount{}
	for _, kind := range report.ByKind {
		byKind[kind.Kind] = kind
	}
	x := 0.0
	for _, info := range kinds {
		kind, ok := byKind[string(info.kind)]
		if !ok {
			continue
		}
		share := "0%"
		if report.Tokens > 0 {
			share = fmt.Sprintf("%.0f%%", float64(kind.Tokens)*100/float64(report.Tokens))
			if kind.Tokens > 0 && share == "0%" {
				share = "<1%"
			}
		}
		out.Rows = append(out.Rows, KindRow{
			Class: info.class, Label: info.plural, Files: budget.Thousands(int64(kind.Files)),
			Tokens: tokens(kind.Tokens), Share: share, Always: alwaysRead(kind.Kind),
		})
		if kind.Tokens <= 0 || domain <= 0 {
			continue
		}
		width := float64(kind.Tokens)
		out.Segments = append(out.Segments, Segment{
			Class: info.class, X: percent(x, domain), W: percent(width, domain),
			LabelX:    percent(x+width/2, domain),
			Share:     share,
			ShowShare: width*100/domain >= 9,
			Title:     fmt.Sprintf("%s: about %s tokens in %s, %s of the context", info.plural, tokens(kind.Tokens), count(kind.Files, "file"), share),
		})
		x += width
	}
	out.FillW = percent(float64(report.Tokens), domain)
	out.AlwaysW = percent(float64(report.AlwaysTokens), domain)

	whose := func(fromOrg bool) string {
		if fromOrg {
			return "an organization policy"
		}
		return "the project's policy"
	}
	limit := func(have int64, most int64, fromOrg bool, what string) Limit {
		if have > most {
			return Limit{Tone: toneBad, Word: "Over", Text: fmt.Sprintf("%s is about %s tokens: %s over the %s that %s allows.", what, tokens(have), tokens(have-most), tokens(most), whose(fromOrg))}
		}
		return Limit{Tone: toneGood, Word: "Within", Text: fmt.Sprintf("%s is about %s of the %s tokens that %s allows.", what, tokens(have), tokens(most), whose(fromOrg))}
	}
	switch {
	case !report.Known():
		if in.Limits.MaxContextTokens > 0 || in.Limits.MaxAlwaysTokens > 0 {
			out.Limits = append(out.Limits, Limit{Tone: toneBad, Word: "Not checked", Text: "A policy limits the context, and the limit cannot be checked while a file's size is not recorded."})
		}
	default:
		if most := in.Limits.MaxContextTokens; most > 0 {
			out.Limits = append(out.Limits, limit(report.Tokens, most, in.Limits.ContextFromOrg, "All the mounted context"))
			if domain > 0 {
				out.TotalTick = percent(float64(most), domain)
				if report.Tokens > most {
					out.TotalOver = &Span{X: out.TotalTick, W: percent(float64(report.Tokens-most), domain)}
				}
			}
		}
		if most := in.Limits.MaxAlwaysTokens; most > 0 {
			out.Limits = append(out.Limits, limit(report.AlwaysTokens, most, in.Limits.AlwaysFromOrg, "The context read at the start of every session"))
			// A limit past the end of the bar has no place on it.
			if domain > 0 && float64(most) <= domain {
				out.AlwaysTick = percent(float64(most), domain)
				if report.AlwaysTokens > most {
					out.AlwaysOver = &Span{X: out.AlwaysTick, W: percent(float64(report.AlwaysTokens-most), domain)}
				}
			}
		}
	}
	if in.Limits.MaxContextTokens == 0 && in.Limits.MaxAlwaysTokens == 0 {
		out.NoLimit = "No policy limits how much context this project may mount."
		if in.Audit.PolicyFound {
			out.NoLimit = "The project's policy sets no limit on how much context may be mounted."
		}
	}
	return out
}

// flowFile is one source file of the mount, counted once however many
// tools it is mounted for.
type flowFile struct {
	source string
	kind   string
	weight int64
	sized  bool
	tools  map[string]bool
}

func buildFlow(in Inputs, mounted lock.File, commits map[string]lock.SourceLock, tools []string, bridged map[string]bool, scrub scrubber) (Flow, []SourceRow) {
	// The same source file mounted for two tools is one file, as the
	// budget counts it; the tools that read it are both kept.
	files := map[string]*flowFile{}
	var order []string
	var known int64
	for _, entry := range mounted.Entries {
		key := entry.Source + "\x00" + entry.SourcePath
		if entry.SourcePath == "" {
			key = "\x00" + entry.Path
		}
		file := files[key]
		if file == nil {
			file = &flowFile{source: entry.Source, kind: string(mount.KindOfProjectPath(entry.Path)), tools: map[string]bool{}}
			if budget.Sized(entry) {
				file.sized = true
				file.weight = budget.Tokens(entry.Bytes)
				known += file.weight
			}
			files[key] = file
			order = append(order, key)
		}
		for _, name := range readers(entry.Path, tools, bridged) {
			file.tools[name] = true
		}
	}

	// With no size known anywhere, a band is as thick as its files.
	byFiles := known == 0
	unit := "token"
	if byFiles {
		unit = "file"
	}

	type sourceTotal struct {
		files  int
		weight int64
		tokens int64
	}
	sourceTotals := map[string]*sourceTotal{}
	kindTotals := map[string]int64{}
	toolTotals := map[string]int64{}
	leftWeights := map[[2]string]int64{}
	rightWeights := map[[2]string]int64{}
	const noTool = "\x00none"
	for _, key := range order {
		file := files[key]
		weight := file.weight
		if byFiles {
			weight = 1
		}
		total := sourceTotals[file.source]
		if total == nil {
			total = &sourceTotal{}
			sourceTotals[file.source] = total
		}
		total.files++
		total.tokens += file.weight
		total.weight += weight
		if weight == 0 {
			continue
		}
		kindTotals[file.kind] += weight
		leftWeights[[2]string{file.source, file.kind}] += weight
		if len(file.tools) == 0 {
			toolTotals[noTool] += weight
			rightWeights[[2]string{file.kind, noTool}] += weight
		}
		for name := range file.tools {
			toolTotals[name] += weight
			rightWeights[[2]string{file.kind, name}] += weight
		}
	}

	amount := func(weight int64) string {
		return count(int(weight), unit)
	}

	// Sources, the largest first.
	var sourceNames []string
	for name, total := range sourceTotals {
		if total.weight > 0 {
			sourceNames = append(sourceNames, name)
		}
	}
	sort.Slice(sourceNames, func(i, j int) bool {
		a, b := sourceTotals[sourceNames[i]], sourceTotals[sourceNames[j]]
		if a.weight != b.weight {
			return a.weight > b.weight
		}
		return sourceNames[i] < sourceNames[j]
	})
	var sourceNodes, kindNodes, toolNodes []FlowNode
	sourceAt := map[string]int{}
	for index, name := range sourceNames {
		shown := scrub.clean(name)
		sourceAt[name] = index
		sourceNodes = append(sourceNodes, FlowNode{
			Key: fmt.Sprintf("s%d", index), Label: cut(shown, 22), Full: shown,
			Sub: amount(sourceTotals[name].weight), Commit: short(commits[name].RefResolved, 7),
			weight: sourceTotals[name].weight,
		})
	}
	kindAt := map[string]int{}
	for _, info := range kinds {
		weight := kindTotals[string(info.kind)]
		if weight == 0 {
			continue
		}
		kindAt[string(info.kind)] = len(kindNodes)
		kindNodes = append(kindNodes, FlowNode{Key: info.class, Label: info.plural, Full: info.plural, Sub: amount(weight), Class: info.class, Filter: info.label, weight: weight})
	}
	toolAt := map[string]int{}
	toolOrder := append([]string(nil), tools...)
	toolOrder = append(toolOrder, noTool)
	for _, name := range toolOrder {
		weight := toolTotals[name]
		if weight == 0 {
			continue
		}
		label := toolName(name)
		if name == noTool {
			label = "No tool csaw mounts for"
		}
		label = scrub.clean(label)
		toolAt[name] = len(toolNodes)
		toolNodes = append(toolNodes, FlowNode{Key: fmt.Sprintf("t%d", len(toolNodes)), Label: cut(label, 26), Full: label, Sub: amount(weight), weight: weight})
	}

	var left, right []flowLink
	for _, name := range sourceNames {
		for _, info := range kinds {
			weight := leftWeights[[2]string{name, string(info.kind)}]
			if weight == 0 {
				continue
			}
			left = append(left, flowLink{
				from: sourceAt[name], to: kindAt[string(info.kind)], weight: weight, class: info.class,
				title: fmt.Sprintf("%s gives %s of %s", scrub.clean(name), amount(weight), strings.ToLower(info.plural)),
			})
		}
	}
	for _, info := range kinds {
		for _, name := range toolOrder {
			weight := rightWeights[[2]string{string(info.kind), name}]
			if weight == 0 {
				continue
			}
			reader := toolNodes[toolAt[name]].Full
			title := fmt.Sprintf("%s reads %s of %s", reader, amount(weight), strings.ToLower(info.plural))
			if name == noTool {
				title = fmt.Sprintf("%s of %s are in the project, where no tool csaw mounts for reads them by itself", amount(weight), strings.ToLower(info.plural))
			}
			right = append(right, flowLink{from: kindAt[string(info.kind)], to: toolAt[name], weight: weight, class: info.class, title: title})
		}
	}

	flow := layoutFlow(sourceNodes, kindNodes, toolNodes, left, right)
	flow.ByFiles = flow.Present && byFiles

	// The table under the drawing: every source csaw status lists.
	var rows []SourceRow
	for _, source := range in.Status.Sources {
		row := SourceRow{Name: scrub.clean(source.Name), Files: "0", Tokens: "–"}
		if total := sourceTotals[source.Name]; total != nil {
			row.Used = true
			row.Files = budget.Thousands(int64(total.files))
			if !byFiles {
				row.Tokens = tokens(total.tokens)
			}
		}
		recorded := commits[source.Name]
		url := source.URL
		if recorded.URL != "" {
			url = recorded.URL
		}
		switch {
		case url == "":
			row.Where = "a folder on this machine"
		case sources.IsLocalURL(url):
			row.Where = "a repository on this machine"
		default:
			row.Where = scrub.clean(sources.ShareableURL(url))
		}
		row.Ref = scrub.clean(recorded.RefRequested)
		if row.Ref == "" && source.Pin != "" && !source.PinIgnored {
			row.Ref = scrub.clean(source.Pin)
		}
		row.Commit = recorded.RefResolved
		if row.Commit == "" {
			row.Commit = source.MountedCommit
		}
		if !source.Registered {
			row.Notes = append(row.Notes, "No longer registered on this machine.")
		}
		if source.Unreadable != "" {
			row.Notes = append(row.Notes, "Cannot be read here: "+scrub.clean(source.Unreadable)+".")
		}
		if row.Used && row.Commit != "" && source.Commit != "" && source.Commit != row.Commit {
			row.Notes = append(row.Notes, fmt.Sprintf("Its checkout has moved on to %s.", short(source.Commit, 7)))
		}
		if source.Uncommitted > 0 {
			row.Notes = append(row.Notes, fmt.Sprintf("Its checkout has %s with uncommitted changes.", count(source.Uncommitted, "file")))
		}
		if source.PinIgnored {
			row.Notes = append(row.Notes, fmt.Sprintf("Pinned to %s here, and the pin is not in force: a local folder is mounted as it stands.", scrub.clean(source.Pin)))
		}
		if source.ForeignOrigin != "" {
			row.Notes = append(row.Notes, "Its checkout is a clone of another repository than the one the source is registered at.")
		}
		rows = append(rows, row)
	}
	// With nothing mounted, csaw status knows only the registered sources;
	// the lock may name others.
	if in.FromLock {
		listed := map[string]bool{}
		for _, source := range in.Status.Sources {
			listed[source.Name] = true
		}
		for _, source := range mounted.Sources {
			if listed[source.Name] {
				continue
			}
			row := SourceRow{Name: scrub.clean(source.Name), Used: true, Files: "0", Tokens: "–", Commit: source.RefResolved, Ref: scrub.clean(source.RefRequested)}
			if total := sourceTotals[source.Name]; total != nil {
				row.Files = budget.Thousands(int64(total.files))
				if !byFiles {
					row.Tokens = tokens(total.tokens)
				}
			}
			switch {
			case source.URL == "":
				row.Where = "a folder on the machine that wrote the lock"
			case sources.IsLocalURL(source.URL):
				row.Where = "a repository on the machine that wrote the lock"
			default:
				row.Where = scrub.clean(sources.ShareableURL(source.URL))
			}
			row.Notes = append(row.Notes, "Not registered on this machine. csaw sync offers to register it.")
			rows = append(rows, row)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Used != rows[j].Used {
			return rows[i].Used
		}
		return rows[i].Name < rows[j].Name
	})
	for index := range rows {
		rows[index].CommitShort = short(rows[index].Commit, 12)
	}
	return flow, rows
}

func buildFindings(in Inputs, scrub scrubber) Findings {
	ctx := fixContext{
		profiles:     in.Status.Profiles,
		lockPresent:  in.Status.Lock.Present,
		files:        in.Status.Files,
		requiredRefs: map[string]string{},
	}
	for _, source := range in.Status.Sources {
		if source.Registered {
			ctx.registered++
		}
	}
	for _, required := range in.Policy.RequiredSources {
		if required.Ref != "" {
			ctx.requiredRefs[required.Name] = required.Ref
		}
	}

	var out Findings
	var errors, warnings []Finding
	for index, found := range in.Audit.Findings {
		detail := scrub.clean(found.Detail)
		if words := stateWords(found.Detail); words != found.Detail {
			detail = words + " (" + found.Detail + ")"
		}
		finding := Finding{
			Anchor:  findingAnchor(index),
			ID:      found.ID,
			Message: scrub.clean(found.Message),
			Detail:  detail,
			Path:    scrub.clean(found.Path),
			Source:  scrub.clean(found.Source),
			Kind:    found.Kind,
			Org:     found.Policy == audit.PolicyOrg,
			Fixes:   fixesFor(found, ctx),
		}
		switch found.Severity {
		case audit.SeverityError:
			finding.Tone, finding.Severity = toneBad, "Error"
			errors = append(errors, finding)
		case audit.SeverityWarn:
			finding.Tone, finding.Severity = toneWarn, "Warning"
			warnings = append(warnings, finding)
		default:
			finding.Tone, finding.Severity = toneGood, "Passed"
			out.Passed = append(out.Passed, finding)
		}
	}
	out.Errors, out.Warnings = len(errors), len(warnings)
	out.Open = append(errors, warnings...)
	out.PassedLabel = count(len(out.Passed), "check") + " passed"
	switch {
	case out.Errors > 0:
		out.Tone = toneBad
	case out.Warnings > 0:
		out.Tone = toneWarn
	default:
		out.Tone = toneGood
	}
	parts := []string{count(out.Errors, "error"), count(out.Warnings, "warning"), out.PassedLabel}
	out.Summary = strings.Join(parts, " · ")
	return out
}

func buildAvailable(in Inputs, mounted lock.File, scrub scrubber) Available {
	// What is mounted, by the file it came from.
	have := map[string]bool{}
	var dirs []string
	for _, entry := range mounted.Entries {
		if entry.SourcePath == "" {
			continue
		}
		have[entry.Source+"\x00"+entry.SourcePath] = true
		dirs = append(dirs, entry.Source+"\x00"+entry.SourcePath)
	}
	isMounted := func(item catalog.Item) bool {
		if item.Kind != string(mount.KindSkill) {
			return have[item.Source+"\x00"+item.Path]
		}
		// A skill is a folder: any file of it mounted makes it mounted.
		prefix := item.Source + "\x00" + strings.TrimSuffix(item.Path, "SKILL.md")
		for _, dir := range dirs {
			if strings.HasPrefix(dir, prefix) {
				return true
			}
		}
		return false
	}

	groups := map[string]*OfferGroup{}
	out := Available{Sources: in.OfferedSources}
	for _, match := range in.Offered {
		item := match.Item
		if isMounted(item) {
			continue
		}
		info := kindOf(item.Kind)
		group := groups[item.Kind]
		if group == nil {
			group = &OfferGroup{Label: info.plural, Class: info.class}
			groups[item.Kind] = group
		}
		offer := Offer{
			Name:        scrub.clean(item.Name),
			Source:      scrub.clean(item.Source),
			Description: scrub.clean(item.Description),
			Tokens:      tokens(item.Tokens),
			Pattern:     scrub.clean(item.Mount),
		}
		if item.Files > 1 {
			offer.Files = count(item.Files, "file")
		}
		if written, ok := command("csaw mount paths", item.Mount); ok {
			offer.Command = written + " --keep"
		}
		group.Items = append(group.Items, offer)
		group.Count++
		out.Total++
	}
	for _, kind := range offerOrder {
		group := groups[string(kind)]
		if group == nil {
			continue
		}
		sort.SliceStable(group.Items, func(i, j int) bool {
			if group.Items[i].Name != group.Items[j].Name {
				return group.Items[i].Name < group.Items[j].Name
			}
			return group.Items[i].Source < group.Items[j].Source
		})
		// A short list is shown whole; a long one opens at its first kind.
		group.Open = out.Total <= 24 || len(out.Groups) == 0
		out.Groups = append(out.Groups, *group)
	}
	out.Count = count(out.Total, "item")
	return out
}

func buildVerdict(in Inputs, page Page, tools []string, scrub scrubber) Verdict {
	status := in.Status
	summary := status.Summary
	registered := 0
	for _, source := range status.Sources {
		if source.Registered {
			registered++
		}
	}
	committed := "The lock is not committed, so it is private to this machine."
	if status.Lock.Committed {
		committed = "The lock is committed, so a teammate's csaw sync mounts the same files."
	}

	var verdict Verdict
	switch {
	case summary.Mounted == 0 && status.Lock.State == inspect.LockUnmounted:
		verdict.Tone = toneWarn
		verdict.Headline = "The lock is not mounted on this machine"
		verdict.Detail = fmt.Sprintf("The project has a lock that describes %s from %s, and none of it is mounted here. What follows is what the lock describes.",
			count(len(in.Mounted.Entries), "file"), count(len(in.Mounted.Sources), "source"))
		verdict.Fixes = one("csaw sync", "mounts what the lock describes")
	case summary.Mounted == 0:
		verdict.Tone = toneQuiet
		verdict.Headline = "Nothing is mounted in this project"
		if registered == 0 {
			verdict.Detail = "csaw mounts context from sources, and no source is registered on this machine yet. csaw init <dir> creates one, and csaw source add <name> <url> registers one that exists."
		} else {
			verdict.Detail = fmt.Sprintf("%s registered on this machine. Mounting a profile from one gives this project its context.", count(registered, "source")+" "+isAre(registered))
			verdict.Fixes = one("csaw profile list", "shows what can be mounted here")
		}
	case status.Lock.State == inspect.LockDiffers:
		verdict.Tone = toneBad
		verdict.Headline = fmt.Sprintf("The mount differs from the lock in %s", count(len(status.Lock.Differences), "way"))
		verdict.Detail = "What is mounted here is not what .csaw/lock.yml records. " + committed
		verdict.Fixes = []Fix{
			{Command: "csaw sync", Does: "puts back what the lock describes"},
			{Command: "csaw update", Does: "moves the lock to what the sources hold now"},
		}
		const shown = 8
		for index, difference := range status.Lock.Differences {
			if index == shown {
				verdict.More = len(status.Lock.Differences) - shown
				break
			}
			verdict.Differences = append(verdict.Differences, scrub.clean(difference))
		}
	case status.Lock.State == inspect.LockNone:
		verdict.Tone = toneWarn
		verdict.Headline = "Mounted, with no lock to hold it to"
		verdict.Detail = fmt.Sprintf("%s mounted, and the project has no .csaw/lock.yml that records them.", count(summary.Mounted, "file")+" "+isAre(summary.Mounted))
		verdict.Fixes = useAgain(status.Profiles, "mounts the profile again and writes the lock")
	default:
		verdict.Tone = toneGood
		verdict.Headline = "The mount matches the lock"
		verdict.Detail = fmt.Sprintf("Every one of the %s is recorded in .csaw/lock.yml as it is mounted. %s", count(summary.Mounted, "mounted file"), committed)
		if summary.Mounted == 1 {
			verdict.Detail = "The one mounted file is recorded in .csaw/lock.yml as it is mounted. " + committed
		}
	}

	// What needs a look beside the lock.
	attention := 0
	var files, behind, audited string
	if summary.Mounted > 0 {
		if attention = status.NeedsAttention(); attention > 0 {
			files = count(attention, "file") + " " + needNeeds(attention) + " a look"
		}
		if status.Settled() && summary.Behind > 0 {
			behind = count(summary.Behind, "file") + " " + hasHave(summary.Behind) + " a newer version in " + itsTheir(summary.Behind) + " source"
		}
	}
	if page.Findings.Errors > 0 {
		audited = "the audit found " + count(page.Findings.Errors, "error")
	}
	// A mount that matches its lock can still have files that were edited
	// or lost since, or break the policy. Then that is the first thing to
	// say, and the lock comes second.
	if verdict.Tone == toneGood {
		switch {
		case attention > 0:
			verdict.Tone = toneWarn
			if summary.Broken > 0 {
				verdict.Tone = toneBad
			}
			verdict.Headline = strings.ToUpper(files[:1]) + files[1:]
			verdict.Detail = "The mount is the one .csaw/lock.yml records, and since csaw made it some of its files were edited, lost or replaced. The list of files says which, and the findings give the command for each."
			verdict.Fixes = one("csaw check", "lists what each file needs")
			files = ""
		case page.Findings.Errors > 0:
			verdict.Tone = toneBad
			verdict.Headline = "The audit found " + count(page.Findings.Errors, "error")
			verdict.Detail = "The mount matches .csaw/lock.yml, and it does not pass the audit. The findings list each error and, where there is one, the command that fixes it."
			audited = ""
		}
	}
	for _, chip := range []string{files, behind, audited} {
		if chip != "" {
			verdict.Attention = append(verdict.Attention, chip)
		}
	}

	if summary.Mounted > 0 {
		behindTone := toneInfo
		if !status.Settled() {
			behindTone = toneWarn
		}
		tile := func(state string, number int, tone string, note string) Tile {
			if number == 0 {
				tone = toneQuiet
			}
			return Tile{Label: stateLabels[state].label, Value: budget.Thousands(int64(number)), Tone: tone, Note: note, State: state, Link: number > 0}
		}
		verdict.Tiles = []Tile{
			tile(inspect.FileOK, summary.OK, toneGood, "exactly what csaw mounted"),
			tile(inspect.FileBehind, summary.Behind, behindTone, "the source has moved on"),
			tile(inspect.FileEdited, summary.Edited, toneWarn, "changed in the project"),
			tile(inspect.FileRepairable, summary.Repairable, toneWarn, "gone, and csaw update puts it back"),
			tile(inspect.FileBroken, summary.Broken, toneBad, "replaced or unreadable"),
		}
	}

	lockLine := "none"
	switch {
	case status.Lock.Present && status.Lock.Committed:
		lockLine = "committed"
	case status.Lock.Present:
		lockLine = "not committed"
	}
	verdict.Facts = append(verdict.Facts, Fact{Label: "Lock", Value: lockLine})
	if status.Lock.Digest != "" {
		verdict.Facts = append(verdict.Facts, Fact{Label: "Lock digest", Value: status.Lock.Digest, Mono: true, Copy: status.Lock.Digest})
	}
	var toolNames []string
	for _, name := range tools {
		toolNames = append(toolNames, scrub.clean(toolName(name)))
	}
	if len(toolNames) > 0 {
		verdict.Facts = append(verdict.Facts, Fact{Label: plural("Tool", len(toolNames)), Value: strings.Join(toolNames, ", ")})
	}
	profiles := status.Profiles
	if in.FromLock {
		profiles = in.Mounted.Profiles
	}
	switch {
	case len(profiles) > 0:
		verdict.Facts = append(verdict.Facts, Fact{Label: plural("Profile", len(profiles)), Value: strings.Join(scrub.cleanAll(profiles), ", ")})
	case summary.Mounted > 0:
		verdict.Facts = append(verdict.Facts, Fact{Label: "Profile", Value: "none: mounted by path"})
	}
	var used []string
	for _, row := range page.Sources {
		if row.Used {
			used = append(used, row.Name)
		}
	}
	if len(used) > 0 {
		verdict.Facts = append(verdict.Facts, Fact{Label: plural("Source", len(used)), Value: strings.Join(used, ", ")})
	}
	return verdict
}

func plural(word string, number int) string {
	if number == 1 {
		return word
	}
	return word + "s"
}

func isAre(number int) string {
	if number == 1 {
		return "is"
	}
	return "are"
}

func needNeeds(number int) string {
	if number == 1 {
		return "needs"
	}
	return "need"
}

func hasHave(number int) string {
	if number == 1 {
		return "has"
	}
	return "have"
}

func itsTheir(number int) string {
	if number == 1 {
		return "its"
	}
	return "their"
}
