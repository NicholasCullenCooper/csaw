// Package budget works out how much context a mount asks an agent to read.
//
// The measure is fixed and simple on purpose: a token for every four bytes,
// rounded up for each file. It is not what any model's tokenizer would
// count, and it does not change when the model does. That is what makes it
// fit to write into a lock and to hold a project to: the same files give
// the same number on every machine, in every release.
package budget

import (
	"fmt"
	"sort"
	"strconv"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// Estimate names the rule, as the lock records it.
const Estimate = lock.TokenEstimateName

// emptySHA256 is the hash of no bytes at all: an entry with it and no size
// is an empty file, not one whose size was never recorded.
const emptySHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// Tokens is the estimate for one file of the given size.
func Tokens(bytes int64) int64 {
	if bytes <= 0 {
		return 0
	}
	return (bytes + 3) / 4
}

// KindCount is the part of a budget that one kind of file makes up.
type KindCount struct {
	Kind   string `json:"kind"`
	Files  int    `json:"files"`
	Bytes  int64  `json:"bytes"`
	Tokens int64  `json:"tokens"`
}

// Report is the context budget of one mount.
type Report struct {
	// Estimate names the rule the tokens are worked out by.
	Estimate string `json:"estimate"`
	// Files counts the source files the mount takes. A file mounted for
	// two tools is one file: each tool reads its own copy once.
	Files  int   `json:"files"`
	Bytes  int64 `json:"bytes"`
	Tokens int64 `json:"tokens"`
	// AlwaysTokens is the part a tool reads at the start of every
	// session: instructions and rules. Skills and agents are read when
	// they are used.
	AlwaysTokens int64       `json:"always_tokens"`
	ByKind       []KindCount `json:"by_kind"`
	// Unsized counts the files whose size the lock does not record, so
	// that they are in none of the numbers above. A lock written by a
	// csaw before sizes were recorded has only such files.
	Unsized int `json:"unsized"`
}

// Known reports whether every file has a size, so the total is the whole
// budget and not a part of it.
func (r Report) Known() bool {
	return r.Unsized == 0
}

// alwaysRead says whether a tool reads every file of the kind when a
// session starts.
func alwaysRead(kind mount.Kind) bool {
	return kind == mount.KindInstruction || kind == mount.KindRule
}

// Of works out the budget of what a lock describes.
func Of(file lock.File) Report {
	report := Report{Estimate: Estimate, ByKind: []KindCount{}}
	byKind := map[mount.Kind]*KindCount{}
	seen := map[string]bool{}
	for _, entry := range file.Entries {
		// The same source file mounted for two tools is counted once. A
		// file csaw writes itself has no path in a source, and is its own.
		key := entry.Source + "\x00" + entry.SourcePath
		if entry.SourcePath == "" {
			key = "\x00" + entry.Path
		}
		if seen[key] {
			continue
		}
		seen[key] = true

		if !Sized(entry) {
			report.Unsized++
			continue
		}
		kind := mount.KindOfProjectPath(entry.Path)
		count := byKind[kind]
		if count == nil {
			count = &KindCount{Kind: string(kind)}
			byKind[kind] = count
		}
		tokens := Tokens(entry.Bytes)
		count.Files++
		count.Bytes += entry.Bytes
		count.Tokens += tokens
		report.Files++
		report.Bytes += entry.Bytes
		report.Tokens += tokens
		if alwaysRead(kind) {
			report.AlwaysTokens += tokens
		}
	}
	for _, count := range byKind {
		report.ByKind = append(report.ByKind, *count)
	}
	sort.Slice(report.ByKind, func(i, j int) bool { return report.ByKind[i].Kind < report.ByKind[j].Kind })
	return report
}

// OfMount is Of for what is mounted in a project. A copy recorded before
// csaw kept sizes has none; where the project's file is still the one that
// was mounted, its size is read from there.
func OfMount(projectRoot string, file lock.File) Report {
	return Of(WithSizes(projectRoot, file))
}

// WithSizes returns file with the size filled in for every entry that has
// none and whose file in the project still holds the content the entry
// records. It is what OfMount counts, for a command that shows the size of
// each file beside the total.
func WithSizes(projectRoot string, file lock.File) lock.File {
	sized := file
	sized.Entries = append([]lock.EntryLock(nil), file.Entries...)
	for i, entry := range sized.Entries {
		if entry.Bytes != 0 || entry.ContentSHA256 == "" || entry.ContentSHA256 == emptySHA256 {
			continue
		}
		full, err := workspace.ProjectPath(projectRoot, entry.Path)
		if err != nil {
			continue
		}
		content, err := runtime.ReadFileNoLink(full)
		if err != nil || workspace.ContentSHA256(content) != entry.ContentSHA256 {
			continue
		}
		sized.Entries[i].Bytes = int64(len(content))
	}
	return sized
}

// Sized reports whether an entry's size is known: it records one, or it is
// an empty file. Of leaves an entry that is not out of every total and
// counts it as unsized.
func Sized(entry lock.EntryLock) bool {
	return entry.Bytes != 0 || entry.ContentSHA256 == emptySHA256
}

// Describe says a budget in a line: "about 1,240 tokens in 9 files (310
// read at the start of every session)".
func Describe(report Report) string {
	if report.Files == 0 && report.Unsized > 0 {
		return fmt.Sprintf("not known: the size of %d %s is not recorded (csaw update records them)", report.Unsized, plural("file", report.Unsized))
	}
	line := fmt.Sprintf("about %s tokens in %d %s (%s read at the start of every session)",
		Thousands(report.Tokens), report.Files, plural("file", report.Files), Thousands(report.AlwaysTokens))
	if report.Unsized > 0 {
		line += fmt.Sprintf(", and %d more %s whose size is not recorded", report.Unsized, plural("file", report.Unsized))
	}
	return line
}

// Thousands writes a count with commas: 12,340.
func Thousands(value int64) string {
	sign := ""
	if value < 0 {
		sign, value = "-", -value
	}
	digits := strconv.FormatInt(value, 10)
	var out []byte
	for i, digit := range []byte(digits) {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out = append(out, ',')
		}
		out = append(out, digit)
	}
	return sign + string(out)
}

func plural(word string, count int) string {
	if count == 1 {
		return word
	}
	return word + "s"
}
