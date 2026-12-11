package lock

import (
	"strings"
	"testing"
)

func digestLock() File {
	return File{
		Version:     Version,
		GeneratedAt: "2026-01-01T00:00:00Z",
		Tools:       []string{"codex", "claude"},
		Profiles:    []string{"team/backend"},
		Sources: []SourceLock{
			{Name: "team", Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: "1111111111111111111111111111111111111111"},
			{Name: "base", Kind: "remote", URL: "git@example.com:org/base.git", RefResolved: "2222222222222222222222222222222222222222"},
		},
		Entries: []EntryLock{
			{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "aa", Bytes: 10},
			{Path: ".claude/rules/go.md", Source: "base", SourcePath: "rules/go.md", Mode: "copy", ContentSHA256: "bb", Bytes: 20},
		},
	}
}

func TestDigestIgnoresWhatDoesNotChangeTheMount(t *testing.T) {
	base := digestLock()
	want := Digest(base)
	if !strings.HasPrefix(want, DigestPrefix) || len(want) != len(DigestPrefix)+64 {
		t.Fatalf("digest %q is not sha256: and 64 hex digits", want)
	}

	same := digestLock()
	same.GeneratedAt = "2027-06-06T06:06:06Z"
	same.WrittenBy = &Writer{Csaw: "9.9.9", ContentHash: "sha256", TokenEstimate: "bytes/4"}
	same.Profiles = []string{"another/name"}
	same.Tools = []string{"claude", "codex"}
	same.Sources[0], same.Sources[1] = same.Sources[1], same.Sources[0]
	same.Entries[0], same.Entries[1] = same.Entries[1], same.Entries[0]
	for index := range same.Entries {
		same.Entries[index].Bytes = 0
	}
	if got := Digest(same); got != want {
		t.Errorf("the timestamp, writer, profile names, sizes and order changed the digest:\n got %s\nwant %s", got, want)
	}
}

func TestDigestChangesWithAnythingThatChangesTheMount(t *testing.T) {
	want := Digest(digestLock())
	for name, change := range map[string]func(*File){
		"a tool":          func(f *File) { f.Tools = []string{"claude"} },
		"a source commit": func(f *File) { f.Sources[0].RefResolved = "3333333333333333333333333333333333333333" },
		"a source url":    func(f *File) { f.Sources[0].URL = "git@example.com:org/other.git" },
		"a requested ref": func(f *File) { f.Sources[0].RefRequested = "v2" },
		"a file's hash":   func(f *File) { f.Entries[0].ContentSHA256 = "cc" },
		"a file's source": func(f *File) { f.Entries[0].Source = "base" },
		"a file's mode":   func(f *File) { f.Entries[0].Mode = "symlink" },
		"a file's path":   func(f *File) { f.Entries[0].Path = "CLAUDE.md" },
		"one file fewer":  func(f *File) { f.Entries = f.Entries[:1] },
	} {
		changed := digestLock()
		change(&changed)
		if Digest(changed) == want {
			t.Errorf("changing %s left the digest as it was", name)
		}
	}
}

// Fields are hashed apart: moving a letter from one to the next is a change.
func TestDigestKeepsFieldsApart(t *testing.T) {
	left := File{Entries: []EntryLock{{Path: "ab", Source: "c"}}}
	right := File{Entries: []EntryLock{{Path: "a", Source: "bc"}}}
	if Digest(left) == Digest(right) {
		t.Fatal("two locks with different paths and sources have one digest")
	}
}

func TestParseDigest(t *testing.T) {
	digest := Digest(digestLock())
	hex := strings.TrimPrefix(digest, DigestPrefix)
	for _, given := range []string{digest, hex, "  " + strings.ToUpper(hex) + "\n", "SHA256:" + hex} {
		got, err := ParseDigest(given)
		if err != nil || got != digest {
			t.Errorf("ParseDigest(%q) = %q, %v; want %q", given, got, err, digest)
		}
	}
	for _, given := range []string{"", "sha256:", "sha256:abc", hex[:63] + "z", hex + "00"} {
		if _, err := ParseDigest(given); err == nil {
			t.Errorf("ParseDigest(%q) passed", given)
		}
	}
}

func TestCompareSaysWhatMovingBetweenTwoLocksChanges(t *testing.T) {
	before := digestLock()
	after := digestLock()
	after.Tools = []string{"claude"}
	after.Sources[0].RefResolved = "3333333333333333333333333333333333333333"
	// The same repository over HTTPS is not another repository. It is
	// still said, as that: the digest takes the URL as it is written.
	after.Sources[1].URL = "https://example.com/org/base.git"
	after.Sources = append(after.Sources, SourceLock{Name: "mine", Kind: "local"})
	after.Entries[0].ContentSHA256, after.Entries[0].Bytes = "cc", 30
	after.Entries = append(after.Entries[:1], EntryLock{Path: ".claude/skills/x/SKILL.md", Source: "mine", SourcePath: "skills/x/SKILL.md", Mode: "copy", ContentSHA256: "dd", Bytes: 40})

	changes := Compare(before, after)
	if len(changes.ToolsRemoved) != 1 || changes.ToolsRemoved[0] != "codex" || len(changes.ToolsAdded) != 0 {
		t.Errorf("tools: added %v removed %v", changes.ToolsAdded, changes.ToolsRemoved)
	}
	sourcesByName := map[string]SourceChange{}
	for _, change := range changes.Sources {
		sourcesByName[change.Name] = change
	}
	if len(sourcesByName) != 3 {
		t.Fatalf("sources changed: %+v, want team, base and mine", changes.Sources)
	}
	if got := sourcesByName["base"]; got.Change != ChangeChanged || !got.SameRepository || got.URLBefore != "git@example.com:org/base.git" {
		t.Errorf("base: %+v", got)
	}
	for _, line := range changes.Words() {
		if strings.HasPrefix(line, "source base ") && strings.Contains(line, "another repository") {
			t.Errorf("base is said to name another repository: %s", line)
		}
	}
	if got := sourcesByName["team"]; got.Change != ChangeChanged || got.CommitBefore == got.Commit || got.URLBefore != "" {
		t.Errorf("team: %+v", got)
	}
	if got := sourcesByName["mine"]; got.Change != ChangeAdded {
		t.Errorf("mine: %+v", got)
	}
	files := map[string]FileChange{}
	for _, change := range changes.Files {
		files[change.Path] = change
	}
	if got := files["AGENTS.md"]; got.Change != ChangeChanged || got.BytesBefore != 10 || got.Bytes != 30 {
		t.Errorf("AGENTS.md: %+v", got)
	}
	if got := files[".claude/rules/go.md"]; got.Change != ChangeRemoved || got.BytesBefore != 20 {
		t.Errorf("rules/go.md: %+v", got)
	}
	if got := files[".claude/skills/x/SKILL.md"]; got.Change != ChangeAdded || got.Bytes != 40 {
		t.Errorf("skill: %+v", got)
	}
	if !Compare(before, before).Empty() {
		t.Error("a lock compared with itself has changes")
	}
}

// A lock gains its sizes once, and a remount of the same context after
// that leaves it alone.
func TestEquivalentIgnoresWriterAndSizes(t *testing.T) {
	left := digestLock()
	right := digestLock()
	right.WrittenBy = &Writer{Csaw: "1.2.3"}
	for index := range right.Entries {
		right.Entries[index].Bytes = 0
	}
	if !Equivalent(left, right) {
		t.Fatal("two locks that differ in writer and sizes are not equivalent")
	}
	if !GainsSizes(right, left) {
		t.Error("a lock with no sizes does not gain them from one that has them")
	}
	if GainsSizes(left, right) || GainsSizes(left, left) {
		t.Error("a lock that has its sizes is said to gain them")
	}
}

func TestChangesAreSaidInWords(t *testing.T) {
	before := digestLock()
	after := digestLock()
	before.Tools = []string{"claude"}
	after.Sources[0].RefResolved = strings.Repeat("b", 40)
	after.Sources = append(after.Sources, SourceLock{Name: "personal", Kind: "remote", URL: "git@example.com:me/ai.git", RefRequested: "main", RefResolved: strings.Repeat("c", 40)})
	after.Entries[0].ContentSHA256 = strings.Repeat("9", 64)
	after.Entries[0].Bytes = 900
	before.Entries[0].Bytes = 400
	after.Entries = append(after.Entries, EntryLock{Path: ".claude/rules/new.md", Source: "personal", SourcePath: "rules/new.md", Mode: "copy", ContentSHA256: strings.Repeat("8", 64), Bytes: 40})

	words := strings.Join(Compare(before, after).Words(), "\n")
	for _, want := range []string{
		"source personal is added (git@example.com:me/ai.git, main at commit cccccccccccc)",
		"moves from commit ",
		" to bbbbbbbbbbbb",
		".claude/rules/new.md is added, from personal (40 bytes)",
		" changes (900 bytes, was 400)",
		"tool codex is added",
	} {
		if !strings.Contains(words, want) {
			t.Errorf("the words do not say %q:\n%s", want, words)
		}
	}
	if got := Compare(before, before).Words(); len(got) != 0 {
		t.Errorf("two equal locks differ in words: %v", got)
	}

	// Taking the changes back the other way reads as removals.
	back := strings.Join(Compare(after, before).Words(), "\n")
	for _, want := range []string{"source personal is removed", ".claude/rules/new.md is removed (it came from personal)", "tool codex is removed"} {
		if !strings.Contains(back, want) {
			t.Errorf("the words do not say %q:\n%s", want, back)
		}
	}
}
