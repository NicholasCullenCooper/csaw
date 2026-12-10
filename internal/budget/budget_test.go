package budget

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func TestTokensRoundsUpForEachFile(t *testing.T) {
	for _, tc := range []struct {
		bytes int64
		want  int64
	}{{0, 0}, {-3, 0}, {1, 1}, {4, 1}, {5, 2}, {4000, 1000}, {4001, 1001}} {
		if got := Tokens(tc.bytes); got != tc.want {
			t.Errorf("Tokens(%d) = %d, want %d", tc.bytes, got, tc.want)
		}
	}
}

func TestOfCountsEachSourceFileOnceAndSplitsByKind(t *testing.T) {
	file := lock.File{Entries: []lock.EntryLock{
		{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Bytes: 400, ContentSHA256: "a"},
		{Path: "CLAUDE.md", Source: "team", Mode: "generated", Bytes: 11, ContentSHA256: "b"},
		{Path: ".claude/rules/go.md", Source: "team", SourcePath: "rules/go.md", Bytes: 41, ContentSHA256: "c"},
		// One skill file, mounted for two tools.
		{Path: ".claude/skills/review/SKILL.md", Source: "team", SourcePath: "skills/review/SKILL.md", Bytes: 2000, ContentSHA256: "d"},
		{Path: ".agents/skills/review/SKILL.md", Source: "team", SourcePath: "skills/review/SKILL.md", Bytes: 2000, ContentSHA256: "d"},
	}}
	report := Of(file)
	if report.Files != 4 || report.Bytes != 2452 {
		t.Fatalf("files %d bytes %d, want 4 files and 2452 bytes: %+v", report.Files, report.Bytes, report)
	}
	// 100 + 3 + 11 + 500
	if report.Tokens != 614 {
		t.Errorf("tokens = %d, want 614", report.Tokens)
	}
	// Instructions and rules: 100 + 3 + 11.
	if report.AlwaysTokens != 114 {
		t.Errorf("always tokens = %d, want 114", report.AlwaysTokens)
	}
	if !report.Known() {
		t.Errorf("every file has a size, and the report says %d do not", report.Unsized)
	}
	kinds := map[string]KindCount{}
	for _, count := range report.ByKind {
		kinds[count.Kind] = count
	}
	if got := kinds["skill"]; got.Files != 1 || got.Tokens != 500 {
		t.Errorf("skill = %+v, want one file of 500 tokens", got)
	}
	if got := kinds["instruction"]; got.Files != 2 || got.Tokens != 103 {
		t.Errorf("instruction = %+v, want two files of 103 tokens", got)
	}
}

// A lock from before sizes were recorded must not read as a budget of zero.
func TestOfSaysWhichFilesHaveNoSize(t *testing.T) {
	file := lock.File{Entries: []lock.EntryLock{
		{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", ContentSHA256: "a"},
		{Path: ".claude/rules/go.md", Source: "team", SourcePath: "rules/go.md", Bytes: 8, ContentSHA256: "c"},
		// An empty file is a file of no bytes, not one of unknown size.
		{Path: ".claude/rules/empty.md", Source: "team", SourcePath: "rules/empty.md", ContentSHA256: emptySHA256},
	}}
	report := Of(file)
	if report.Unsized != 1 || report.Known() {
		t.Fatalf("unsized = %d, want 1: %+v", report.Unsized, report)
	}
	if report.Files != 2 || report.Tokens != 2 {
		t.Errorf("files %d tokens %d, want 2 files and 2 tokens", report.Files, report.Tokens)
	}
}

func TestSized(t *testing.T) {
	for _, tc := range []struct {
		name  string
		entry lock.EntryLock
		want  bool
	}{
		{"a size on record", lock.EntryLock{Bytes: 12, ContentSHA256: "abc"}, true},
		{"an empty file", lock.EntryLock{ContentSHA256: emptySHA256}, true},
		{"no size, some content", lock.EntryLock{ContentSHA256: "abc"}, false},
		{"nothing on record", lock.EntryLock{}, false},
	} {
		if got := Sized(tc.entry); got != tc.want {
			t.Errorf("Sized(%s) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestWithSizesReadsASizeOnlyFromTheFileThatWasMounted(t *testing.T) {
	projectRoot := t.TempDir()
	write := func(rel string, content string) string {
		t.Helper()
		full := filepath.Join(projectRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return workspace.ContentSHA256([]byte(content))
	}
	same := write("AGENTS.md", "twelve bytes")
	write(".claude/rules/go.md", "edited since it was mounted")
	recorded := write("kept.md", "x")

	file := lock.File{Entries: []lock.EntryLock{
		{Path: "AGENTS.md", ContentSHA256: same},
		{Path: ".claude/rules/go.md", ContentSHA256: workspace.ContentSHA256([]byte("as mounted"))},
		{Path: "kept.md", ContentSHA256: recorded, Bytes: 999},
		{Path: "gone.md", ContentSHA256: same},
		{Path: "../outside.md", ContentSHA256: same},
		{Path: "empty.md", ContentSHA256: emptySHA256},
		{Path: "nohash.md"},
	}}
	got := WithSizes(projectRoot, file)
	want := []int64{12, 0, 999, 0, 0, 0, 0}
	for index, entry := range got.Entries {
		if entry.Bytes != want[index] {
			t.Errorf("%s: %d bytes, want %d", entry.Path, entry.Bytes, want[index])
		}
	}
	// The lock it was given is left as it was.
	if file.Entries[0].Bytes != 0 {
		t.Error("WithSizes wrote into the lock it was given")
	}
	// And it is what OfMount counts.
	if a, b := Of(got), OfMount(projectRoot, file); a.Tokens != b.Tokens || a.Unsized != b.Unsized || a.Files != b.Files {
		t.Errorf("Of(WithSizes) = %+v, OfMount = %+v", a, b)
	}
}
