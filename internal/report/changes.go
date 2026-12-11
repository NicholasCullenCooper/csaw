package report

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// The section on what changed in the lock shows what csaw lock diff reports.
// The command hands the page that comparison already made (LockDiff): the
// page compares no locks itself, and the line it writes for each change is
// the one lock.Changes.Words gives the terminal.

// LockDiff is what csaw lock diff works out about two locks.
type LockDiff struct {
	// From and To name the two locks as csaw lock diff names them: a
	// revision or a lock file, and "the working tree".
	From string
	To   string
	// Default is true when no revision was named, so the comparison is
	// with the last commit.
	Default bool
	// FromFile is true when From is the path of a lock file, not a revision.
	FromFile bool
	// NoGit is true when the project is not a git repository, and NoCommit
	// when it is one with nothing committed yet. Both are looked at only
	// where the comparison found no lock to start from.
	NoGit    bool
	NoCommit bool
	// Unreadable says why the lock to compare with could not be read. It is
	// set only for the comparison nobody asked for by name; a revision that
	// was named and cannot be read stops the command.
	Unreadable string
	// BeforeFound and AfterFound say whether each side has a lock at all.
	BeforeFound bool
	AfterFound  bool
	// Changes is lock.Compare of the two.
	Changes lock.Changes
	// DigestBefore and DigestAfter are the digests of the two locks, and
	// BudgetBefore and BudgetAfter their context; empty and nil for a side
	// with no lock.
	DigestBefore string
	DigestAfter  string
	BudgetBefore *budget.Report
	BudgetAfter  *budget.Report
	// BudgetWords is the line csaw lock diff prints about the context.
	BudgetWords string
	// Files and Sources count what the lock in the working tree holds.
	Files   int
	Sources int
}

// Kinds of change, as lock.Changes names them. Each has an icon and a word.
var changeWords = map[string]string{
	lock.ChangeAdded:   "Added",
	lock.ChangeRemoved: "Removed",
	lock.ChangeChanged: "Changed",
}

// Changes is what changed in the lock.
type Changes struct {
	// From and To name the two locks. FromIsRevision is true when From is a
	// git revision, which the page writes as code.
	From           string
	To             string
	FromIsRevision bool
	// Default is true when the comparison is with the last commit.
	Default bool
	// Notice is what the section says first when the comparison needs a
	// word: nothing changed, there is no lock to compare with, the project
	// is not in git. Nil when there are only changes to list.
	Notice *Notice
	// Listed is true when there are changes to list.
	Listed bool
	// Count is how many changes there are, and Ways the same in words.
	Count int
	Ways  string
	Stats []ChangeStat
	// Budget is how the context moved.
	Budget ChangeBudget
	// Sources, Files and Tools are the changes, one row for each line
	// csaw lock diff prints, in its order.
	Sources []ChangeRow
	Files   []ChangeRow
	Tools   []ChangeRow
	// FilesLabel counts the file rows in words. FilesOpen is false for a
	// long list, and for one where every file is new: it starts folded.
	FilesLabel string
	FilesOpen  bool
	// DigestBefore and DigestAfter are the two digests; empty for a side
	// with no lock.
	DigestBefore string
	DigestAfter  string
	// Command is csaw lock diff as it was run for the page. Empty when what
	// it was given cannot be written as a command that is safe to paste.
	Command string
	Fixes   []Fix
	// Hint says how to compare with another revision, where that is the
	// next thing a reader would want.
	Hint bool
}

// Notice is a message at the head of a section: an icon, a line, and a
// sentence or two under it.
type Notice struct {
	Tone     string
	Headline string
	Detail   string
}

// ChangeStat is one number at the head of the changes: how many files were
// added, how many sources changed.
type ChangeStat struct {
	Change string
	Value  string
	Label  string
	// None is true for a count of nothing, which is shown quietly.
	None bool
}

// ChangeRow is one change: a source, a file or a tool.
type ChangeRow struct {
	// Change is added, removed or changed, and Word the same for a reader.
	Change string
	Word   string
	// Before, Name and After are the line csaw lock diff prints, split so
	// the page can set the name apart: joined, they are that line.
	Before string
	Name   string
	After  string
	// Kind and KindClass name and color a file's kind; empty for a source
	// or a tool.
	Kind      string
	KindClass string
	// Tokens is how the file's size moved, where the locks record it.
	Tokens string
	// Steps are what a source moved between: its commits, its ref.
	Steps []Step
}

// Step is one thing that moved from a value to another, drawn as the two
// with an arrow between.
type Step struct {
	Label string
	// Was and Now are what the page has room for, and WasFull and NowFull
	// the whole values.
	Was     string
	Now     string
	WasFull string
	NowFull string
}

// ChangeBudget is how the context moved between the two locks.
type ChangeBudget struct {
	// Words is the line csaw lock diff prints.
	Words string
	// Compared is true when both sides record their sizes, so there are
	// two bars to draw.
	Compared bool
	// Delta is the change in tokens with its sign, and Grows whether it is
	// up or down: "grows", "shrinks" or "same".
	Delta string
	Grows string
	Bars  []ChangeBar
	// Kinds are the kinds of file whose tokens moved.
	Kinds []KindDelta
}

// ChangeBar is the context of one of the two locks, drawn by kind on the
// scale the two share.
type ChangeBar struct {
	Label    string
	Where    string
	Tokens   string
	Title    string
	Segments []Segment
}

// KindDelta is how one kind's tokens moved.
type KindDelta struct {
	Class string
	Label string
	Delta string
}

// signed writes a change in tokens with its sign.
func signed(delta int64) string {
	switch {
	case delta > 0:
		return "+" + budget.Thousands(delta)
	case delta < 0:
		return "−" + budget.Thousands(-delta)
	}
	return "±0"
}

// splitLine sets the name in a line of words apart from what is written
// before and after it. A line that does not start as expected is kept
// whole.
func splitLine(line string, before string, name string) (string, string, string) {
	if name != "" && strings.HasPrefix(line, before+name) {
		return before, name, line[len(before)+len(name):]
	}
	return line, "", ""
}

func orDefaultBranch(ref string) string {
	if ref == "" {
		return "the default branch"
	}
	return ref
}

// lockShape says what a lock holds, for a case that lists none of it.
func lockShape(files int, sources int) string {
	return count(files, "file") + " from " + count(sources, "source")
}

func buildChanges(in Inputs, scrub scrubber) Changes {
	diff := in.LockChanges
	out := Changes{
		From:           scrub.clean(diff.From),
		To:             scrub.clean(diff.To),
		FromIsRevision: !diff.FromFile,
		Default:        diff.Default,
		DigestBefore:   diff.DigestBefore,
		DigestAfter:    diff.DigestAfter,
	}
	if diff.FromFile {
		// A lock file is named by its own name, never by where it is.
		out.From = "the lock file " + filepath.Base(diff.From)
	}
	if out.To == "" {
		out.To = "the working tree"
	}
	held := lockShape(diff.Files, diff.Sources)

	switch {
	case diff.Unreadable != "":
		out.Notice = &Notice{
			Tone:     toneWarn,
			Headline: "The lock to compare with could not be read",
			Detail:   "csaw lock diff compares the lock in the working tree with the one last committed, and that one cannot be read: " + scrub.clean(diff.Unreadable) + ".",
		}
		out.DigestBefore = ""
		return out
	case !diff.BeforeFound && !diff.AfterFound:
		out.Notice = &Notice{
			Tone:     toneQuiet,
			Headline: "This project has no lock",
			Detail:   "There is no .csaw/lock.yml to compare, in the working tree or in what it would be compared with. csaw use writes one when it mounts a profile.",
		}
		return out
	case diff.Default && diff.NoGit:
		out.Notice = &Notice{
			Tone:     toneQuiet,
			Headline: "The project is not a git repository",
			Detail:   "A change to the lock is counted from a lock that git holds, and git holds nothing here. The lock in this folder describes " + held + ". Once the project is in git and the lock is committed, this part says what each change to it does.",
		}
		return out
	case diff.Changes.Empty() && diff.BeforeFound && diff.AfterFound:
		out.Notice = &Notice{
			Tone:     toneGood,
			Headline: "Nothing changed in the lock",
			Detail:   fmt.Sprintf("The lock is the same in %s and %s: nothing that is mounted changes.", out.From, out.To),
		}
		out.Command, _ = lockDiffCommand(diff)
		out.Hint = diff.Default
		return out
	case !diff.BeforeFound:
		switch {
		case diff.Default && diff.NoCommit:
			out.Notice = &Notice{
				Tone:     toneInfo,
				Headline: "No lock is committed yet",
				Detail:   "Nothing is committed in this repository yet, so everything in the working tree's lock is new: " + held + ". Until the lock is committed it is private to this machine.",
			}
			out.Fixes = one("git add -f "+lock.RelPath, "stages the lock, ready to commit")
		case diff.Default:
			out.Notice = &Notice{
				Tone:     toneInfo,
				Headline: "No lock is committed yet",
				Detail:   "The last commit has no .csaw/lock.yml, so everything in the working tree's lock is new: " + held + ". Until the lock is committed it is private to this machine.",
			}
			out.Fixes = one("git add -f "+lock.RelPath, "stages the lock, ready to commit")
		default:
			out.Notice = &Notice{
				Tone:     toneInfo,
				Headline: "There is no lock to compare with there",
				Detail:   fmt.Sprintf("There is no .csaw/lock.yml in %s. It is read as an empty lock, as csaw lock diff reads it, so everything in the working tree's lock is new: %s.", out.From, held),
			}
		}
	case !diff.AfterFound:
		out.Notice = &Notice{
			Tone:     toneWarn,
			Headline: "The working tree has no lock",
			Detail:   fmt.Sprintf("There is a lock in %s, so against it everything that lock holds is removed. csaw sync mounts what a committed lock describes, once the file is back.", out.From),
		}
	}

	out.Listed = true
	words := diff.Changes.Words()
	next := 0
	line := func() string {
		if next >= len(words) {
			return ""
		}
		next++
		return words[next-1]
	}
	counts := map[string]int{}

	for _, source := range diff.Changes.Sources {
		row := ChangeRow{Change: source.Change, Word: changeWords[source.Change]}
		// A URL is shown as a lock records one, without credentials.
		said := line()
		for _, url := range []string{source.URL, source.URLBefore} {
			if url != "" {
				said = strings.ReplaceAll(said, url, sources.ShareableURL(url))
			}
		}
		row.Before, row.Name, row.After = splitLine(said, "source ", source.Name)
		row.Before, row.Name, row.After = scrub.clean(row.Before), scrub.clean(row.Name), scrub.clean(row.After)
		if source.Change == lock.ChangeChanged {
			if source.CommitBefore != source.Commit {
				row.Steps = append(row.Steps, Step{
					Label: "commit",
					Was:   orNone(short(source.CommitBefore, 12)), WasFull: source.CommitBefore,
					Now: orNone(short(source.Commit, 12)), NowFull: source.Commit,
				})
			}
			if source.RefBefore != source.Ref {
				was, now := scrub.clean(orDefaultBranch(source.RefBefore)), scrub.clean(orDefaultBranch(source.Ref))
				row.Steps = append(row.Steps, Step{Label: "follows", Was: was, WasFull: was, Now: now, NowFull: now})
			}
		}
		out.Sources = append(out.Sources, row)
	}

	for _, file := range diff.Changes.Files {
		info := kindOf(string(mount.KindOfProjectPath(file.Path)))
		row := ChangeRow{Change: file.Change, Word: changeWords[file.Change], Kind: info.label, KindClass: info.class}
		row.Before, row.Name, row.After = splitLine(line(), "", file.Path)
		row.Before, row.Name, row.After = scrub.clean(row.Before), scrub.clean(row.Name), scrub.clean(row.After)
		switch {
		case file.Change == lock.ChangeAdded && file.Bytes > 0:
			row.Tokens = signed(budget.Tokens(file.Bytes))
		case file.Change == lock.ChangeRemoved && file.BytesBefore > 0:
			row.Tokens = signed(-budget.Tokens(file.BytesBefore))
		case file.Change == lock.ChangeChanged && file.Bytes > 0 && file.BytesBefore > 0:
			row.Tokens = signed(budget.Tokens(file.Bytes) - budget.Tokens(file.BytesBefore))
		}
		counts[file.Change]++
		out.Files = append(out.Files, row)
	}

	tool := func(name string, change string) {
		row := ChangeRow{Change: change, Word: changeWords[change]}
		row.Before, row.Name, row.After = splitLine(line(), "tool ", name)
		row.Before, row.Name, row.After = scrub.clean(row.Before), scrub.clean(row.Name), scrub.clean(row.After)
		out.Tools = append(out.Tools, row)
	}
	for _, name := range diff.Changes.ToolsAdded {
		tool(name, lock.ChangeAdded)
	}
	for _, name := range diff.Changes.ToolsRemoved {
		tool(name, lock.ChangeRemoved)
	}

	out.Count = len(words)
	out.Ways = count(out.Count, "way")
	stat := func(change string, number int, value string, label string) ChangeStat {
		return ChangeStat{Change: change, Value: value, Label: label, None: number == 0}
	}
	added, removed, changed := counts[lock.ChangeAdded], counts[lock.ChangeRemoved], counts[lock.ChangeChanged]
	plus, minus := "+"+budget.Thousands(int64(added)), "−"+budget.Thousands(int64(removed))
	if added == 0 {
		plus = "0"
	}
	if removed == 0 {
		minus = "0"
	}
	out.Stats = []ChangeStat{
		stat(lock.ChangeChanged, len(out.Sources), budget.Thousands(int64(len(out.Sources))), plural("source", len(out.Sources))+" changed"),
		stat(lock.ChangeAdded, added, plus, plural("file", added)+" added"),
		stat(lock.ChangeRemoved, removed, minus, plural("file", removed)+" removed"),
		stat(lock.ChangeChanged, changed, budget.Thousands(int64(changed)), plural("file", changed)+" changed"),
	}
	if n := len(diff.Changes.ToolsAdded); n > 0 {
		out.Stats = append(out.Stats, stat(lock.ChangeAdded, n, "+"+budget.Thousands(int64(n)), plural("tool", n)+" added"))
	}
	if n := len(diff.Changes.ToolsRemoved); n > 0 {
		out.Stats = append(out.Stats, stat(lock.ChangeRemoved, n, "−"+budget.Thousands(int64(n)), plural("tool", n)+" removed"))
	}
	out.FilesLabel = count(len(out.Files), "file")
	// A list that is all new files says little a reader has not been told,
	// and a very long one pushes the rest of the page away.
	out.FilesOpen = diff.BeforeFound && len(out.Files) <= 40

	out.Budget = buildChangeBudget(diff, out.From, out.To)
	out.Command, _ = lockDiffCommand(diff)
	return out
}

// lockDiffCommand writes csaw lock diff as it was run for the page. A
// revision that is not safe to paste, and a lock file, whose path is this
// machine's, give no command.
func lockDiffCommand(diff LockDiff) (string, bool) {
	switch {
	case diff.Default:
		return "csaw lock diff", true
	case diff.FromFile:
		return "", false
	}
	return command("csaw lock diff", diff.From)
}

func orNone(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

// buildChangeBudget draws the context of the two locks on one scale.
func buildChangeBudget(diff LockDiff, from string, to string) ChangeBudget {
	out := ChangeBudget{Words: diff.BudgetWords}
	after := diff.BudgetAfter
	before := diff.BudgetBefore
	if before == nil {
		// No lock is an empty one, as csaw lock diff reads it.
		before = &budget.Report{}
	}
	if after == nil {
		after = &budget.Report{}
	}
	if !after.Known() || !before.Known() {
		return out
	}
	domain := float64(max(before.Tokens, after.Tokens))
	if domain <= 0 {
		return out
	}
	out.Compared = true
	delta := after.Tokens - before.Tokens
	out.Delta = signed(delta)
	switch {
	case delta > 0:
		out.Grows = "grows"
	case delta < 0:
		out.Grows = "shrinks"
	default:
		out.Grows = "same"
	}

	bar := func(label string, where string, report *budget.Report) ChangeBar {
		drawn := ChangeBar{
			Label: label, Where: where, Tokens: tokens(report.Tokens),
			Title: fmt.Sprintf("%s, in %s: about %s tokens, %s of them read at the start of every session", label, where, tokens(report.Tokens), tokens(report.AlwaysTokens)),
		}
		byKind := map[string]budget.KindCount{}
		for _, kind := range report.ByKind {
			byKind[kind.Kind] = kind
		}
		x := 0.0
		for _, info := range kinds {
			kind, ok := byKind[string(info.kind)]
			if !ok || kind.Tokens <= 0 {
				continue
			}
			width := float64(kind.Tokens)
			drawn.Segments = append(drawn.Segments, Segment{
				Class: info.class, X: percent(x, domain), W: percent(width, domain),
				Title: fmt.Sprintf("%s %s: about %s tokens in %s", info.plural, strings.ToLower(label), tokens(kind.Tokens), count(kind.Files, "file")),
			})
			x += width
		}
		return drawn
	}
	out.Bars = []ChangeBar{bar("Before", from, before), bar("After", to, after)}

	was := map[string]int64{}
	for _, kind := range before.ByKind {
		was[kind.Kind] = kind.Tokens
	}
	now := map[string]int64{}
	for _, kind := range after.ByKind {
		now[kind.Kind] = kind.Tokens
	}
	for _, info := range kinds {
		if moved := now[string(info.kind)] - was[string(info.kind)]; moved != 0 {
			out.Kinds = append(out.Kinds, KindDelta{Class: info.class, Label: info.plural, Delta: signed(moved)})
		}
	}
	return out
}
