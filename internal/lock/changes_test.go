package lock

import (
	"strings"
	"testing"
)

// csaw lock diff is what a failed digest check points at, so whatever
// moves the digest has to show there.
func TestCompareReportsEveryChangeTheDigestCovers(t *testing.T) {
	cases := []struct {
		name   string
		change func(*File)
		says   string
	}{
		{"a file made from another path of its source", func(f *File) { f.Entries[0].SourcePath = "docs/AGENTS.md" }, "docs/AGENTS.md"},
		{"a source of another kind", func(f *File) { f.Sources[0].Kind = "local" }, "local"},
		{"a source's URL written another way", func(f *File) { f.Sources[0].URL = "https://example.com/org/team.git" }, "the same repository"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before, after := digestLock(), digestLock()
			tc.change(&after)
			if Digest(before) == Digest(after) {
				t.Fatal("the test's change does not move the digest")
			}
			changes := Compare(before, after)
			words := strings.Join(changes.Words(), "\n")
			if changes.Empty() || !strings.Contains(words, tc.says) {
				t.Fatalf("Compare says nothing changed (%q), and the digest moved", words)
			}
		})
	}
}

// A size the lock records beside a hash is the size of that content. Two
// locks that give one hash two sizes do not describe the same mount.
func TestDiffAndSaveHoldARecordedSizeToItsContent(t *testing.T) {
	want, have := digestLock(), digestLock()
	want.Entries[0].Bytes = 1
	diffs := Diff(want, have)
	if len(diffs) != 1 || !strings.Contains(diffs[0], "AGENTS.md") || !strings.Contains(diffs[0], "bytes") {
		t.Fatalf("Diff = %v, want the one size that differs", diffs)
	}
	if !CorrectsSizes(want, have) {
		t.Fatal("CorrectsSizes = false for a lock whose recorded size is wrong")
	}

	// A lock with no size for a file says nothing about its size.
	want.Entries[0].Bytes = 0
	if diffs := Diff(want, have); len(diffs) != 0 {
		t.Fatalf("Diff = %v for a lock that records no size", diffs)
	}
	if CorrectsSizes(want, have) {
		t.Fatal("CorrectsSizes = true where there was no size to correct")
	}
}
