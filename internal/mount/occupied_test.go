package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// mustNotAsk is a resolver for mounts where there is nothing to decide.
type mustNotAsk struct{ t *testing.T }

func (r mustNotAsk) Resolve(conflict Conflict) (ConflictAction, error) {
	r.t.Helper()
	r.t.Errorf("csaw asked what to do about %s, and there was nothing to decide", conflict.RelativePath)
	return ConflictSkip, nil
}

func writeProjectFile(t *testing.T, project string, rel string, content string) string {
	t.Helper()
	path := filepath.Join(project, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	return path
}

func readOrFail(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s) error = %v", path, err)
	}
	return string(content)
}

// A file the project already had is the project's, even when it holds the
// same bytes as the source. csaw mounts over it without asking, because
// there is nothing to choose between, and unmount puts it back. Before the
// fix csaw took such a file for its own and unmount deleted it.
func TestAFileThatWasThereBeforeTheMountIsThereAfterUnmount(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "v1\n") // the same bytes as the source

	result, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Linked != 1 || result.Stashed != 1 || result.AlreadyLinked != 0 {
		t.Fatalf("the project's file should be set aside and csaw's copy placed: %#v", result)
	}

	// The source moves on and the mounted copy follows it.
	if err := os.WriteFile(sourceFile, []byte("v2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t}); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if got := readOrFail(t, target); got != "v2\n" {
		t.Fatalf("mounted copy = %q, want the source's current content", got)
	}

	unmounted, err := Unmount(project, Selection{})
	if err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if unmounted.Restored != 1 {
		t.Fatalf("unmount should restore the file that was there: %#v", unmounted)
	}
	if got := readOrFail(t, target); got != "v1\n" {
		t.Fatalf("after unmount the project should hold what it held before csaw, got %q", got)
	}
}

// Mounting again over csaw's own copy, when the source has moved on, must
// not put that copy in the place of the original it displaced. Before the
// fix a forced remount did, and unmount gave the user back csaw's old copy
// instead of their file.
func TestRemountingOverCsawsOwnCopyKeepsTheOriginalThatWasSetAside(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "mine\n")

	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := os.WriteFile(sourceFile, []byte("v2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	again, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite})
	if err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if again.Linked != 1 || again.Stashed != 0 {
		t.Fatalf("csaw's own stale copy should be replaced, not set aside: %#v", again)
	}
	if got := readOrFail(t, target); got != "v2\n" {
		t.Fatalf("mounted copy = %q, want v2", got)
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, target); got != "mine\n" {
		t.Fatalf("unmount should bring back the user's file, got %q", got)
	}
}

// Replacing csaw's own stale copy is not a question for the user.
func TestRemountingOverCsawsOwnStaleCopyDoesNotAsk(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	if _, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := os.WriteFile(sourceFile, []byte("v2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	again, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t})
	if err != nil || again.Linked != 1 || again.Stashed != 0 || len(again.KeptModified) != 0 {
		t.Fatalf("second Apply() = %#v, err %v", again, err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(project, ".claude", "rules", "go.md")); !os.IsNotExist(err) {
		t.Fatalf("nothing was there before csaw, so nothing should be there after unmount (err %v)", err)
	}
}

// A mounted copy the user edited keeps its edits when the mount is applied
// again, and the original it displaced is still the one that comes back.
func TestRemountKeepsEditsToAMountedCopyAndTheOriginal(t *testing.T) {
	project, paths, entry, sourceFile := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "mine\n")
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if err := os.WriteFile(target, []byte("v1 with my edits\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(sourceFile, []byte("v2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	again, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t})
	if err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if len(again.KeptModified) != 1 || again.Stashed != 0 {
		t.Fatalf("the edits should be kept and the original left alone: %#v", again)
	}
	if got := readOrFail(t, again.KeptModified[0]); got != "v1 with my edits\n" {
		t.Fatalf("kept edits = %q", got)
	}
	if !strings.Contains(filepath.ToSlash(again.KeptModified[0]), ".csaw-stash/modified/") {
		t.Fatalf("edits should be kept with the other edited files, got %s", again.KeptModified[0])
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, target); got != "mine\n" {
		t.Fatalf("unmount should bring back the user's original, got %q", got)
	}
}

// With the mount state gone but an original still kept, a file that holds
// what csaw would mount is csaw's own: it displaced that original. It is
// taken back into the mount, and the original is still what unmount
// restores.
func TestAMatchingFileIsCsawsOwnWhenItsOriginalIsAlreadyAside(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "mine\n")
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	statePath := filepath.Join(workspace.StashDir(project), "mount-state.json")
	if err := os.Remove(statePath); err != nil {
		t.Fatalf("Remove(mount state) error = %v", err)
	}

	again, err := Apply(project, paths, []SourceEntry{entry}, mustNotAsk{t})
	if err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if again.AlreadyLinked != 1 || again.Stashed != 0 {
		t.Fatalf("csaw's copy should be taken back as mounted, not set aside over the original: %#v", again)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, target); got != "mine\n" {
		t.Fatalf("unmount should bring back the user's original, got %q", got)
	}
}

// Something that is not csaw's and differs from the source is still a
// question, and skipping leaves it exactly as it was.
func TestAFileThatDiffersFromTheSourceIsStillAskedAbout(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "mine\n")

	result, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Skipped != 1 || result.Linked != 0 || result.Stashed != 0 {
		t.Fatalf("Apply() = %#v, want the file skipped", result)
	}
	if got := readOrFail(t, target); got != "mine\n" {
		t.Fatalf("a skipped file must be untouched, got %q", got)
	}
}

// In symlink mode a plain file with the source's content is in the way of
// a link. It is the project's, there is nothing to decide, and it comes
// back as the plain file it was.
func TestSymlinkModeSetsAsideAMatchingFileAndRestoresIt(t *testing.T) {
	if canSymlink, reason := canCreateSymlink(); !canSymlink {
		t.Skip(reason)
	}
	project, paths, entry, _ := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "v1\n")

	result, err := ApplyWithOptions(project, paths, []SourceEntry{entry}, mustNotAsk{t}, ApplyOptions{Mode: ModeSymlink})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Linked != 1 || result.Stashed != 1 {
		t.Fatalf("Apply() = %#v", result)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		t.Fatalf("the project's plain file should be back (err %v)", err)
	}
	if got := readOrFail(t, target); got != "v1\n" {
		t.Fatalf("restored content = %q", got)
	}
}

func TestSameAsEntry(t *testing.T) {
	project, _, entry, _ := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "v1\n")
	if !SameAsEntry(target, entry) {
		t.Error("a plain file with the source's bytes should match")
	}
	if err := os.WriteFile(target, []byte("other\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if SameAsEntry(target, entry) {
		t.Error("a file with other content should not match")
	}
	if SameAsEntry(filepath.Join(project, "missing.md"), entry) {
		t.Error("a missing file should not match")
	}
	if SameAsEntry(filepath.Dir(target), entry) {
		t.Error("a directory should not match")
	}
	generated := SourceEntry{RelativePath: "CLAUDE.md", Generated: true, Content: "@AGENTS.md\n"}
	claude := writeProjectFile(t, project, "CLAUDE.md", "@AGENTS.md\n")
	if !SameAsEntry(claude, generated) {
		t.Error("a file with the generated content should match a generated entry")
	}
}

// askedResolver records whether csaw asked, and answers overwrite.
type askedResolver struct{ asked *int }

func (r askedResolver) Resolve(Conflict) (ConflictAction, error) {
	*r.asked++
	return ConflictOverwrite, nil
}

// A file mounted from one source is not quietly replaced by another
// source's file at the same path: that is still the user's call. When they
// say yes, csaw's own copy is not kept as if it were the project's file.
func TestAnotherSourcesFileAtAMountedPathIsAskedAboutAndNotStashed(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	target := writeProjectFile(t, project, ".claude/rules/go.md", "mine\n")
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	otherFile := filepath.Join(filepath.Dir(project), "personal", "rules", "go.md")
	if err := os.MkdirAll(filepath.Dir(otherFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(otherFile, []byte("personal rule\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := SourceEntry{
		SourceName:    "personal",
		RelativePath:  ".claude/rules/go.md",
		QualifiedPath: "personal/rules/go.md",
		FullPath:      otherFile,
	}

	asked := 0
	result, err := Apply(project, paths, []SourceEntry{other}, askedResolver{&asked})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if asked != 1 {
		t.Fatalf("replacing one source's file with another's should be asked about, asked %d times", asked)
	}
	if result.Linked != 1 || result.Stashed != 0 {
		t.Fatalf("csaw's own copy must not be set aside as an original: %#v", result)
	}
	if got := readOrFail(t, target); got != "personal rule\n" {
		t.Fatalf("mounted = %q", got)
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, target); got != "mine\n" {
		t.Fatalf("unmount should bring back the project's own file, got %q", got)
	}
}
