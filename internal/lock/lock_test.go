package lock

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

func TestFromStateHashesSymlinkEntriesAndRelativizesPaths(t *testing.T) {
	root := t.TempDir()
	sourceRoot := filepath.Join(root, "team")
	os.MkdirAll(filepath.Join(sourceRoot, "rules"), 0o755)
	rule := filepath.Join(sourceRoot, "rules", "go.md")
	os.WriteFile(rule, []byte("v1\n"), 0o644)
	wantHash, _ := workspace.FileSHA256(rule)

	state := workspace.MountState{Entries: []workspace.MountedStateEntry{
		{RelativePath: ".claude/rules/go.md", SourceName: "team", SourcePath: rule},
		{RelativePath: "CLAUDE.md", SourceName: "team", SourcePath: filepath.Join(sourceRoot, "AGENTS.md"), Generated: true, ContentSHA256: "abc"},
		{RelativePath: "AGENTS.md", SourceName: "team", SourcePath: filepath.Join(sourceRoot, "AGENTS.md"), Mode: "copy", ContentSHA256: "def"},
	}}
	infos := map[string]SourceInfo{"team": {Root: sourceRoot, Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: "0123456789abcdef"}}

	file, err := FromState(state, infos)
	if err != nil {
		t.Fatalf("FromState() error = %v", err)
	}
	if len(file.Sources) != 1 || file.Sources[0].RefResolved != "0123456789abcdef" {
		t.Fatalf("sources = %#v", file.Sources)
	}
	byPath := map[string]EntryLock{}
	for _, e := range file.Entries {
		byPath[e.Path] = e
	}
	if got := byPath[".claude/rules/go.md"]; got.Mode != "symlink" || got.ContentSHA256 != wantHash || got.SourcePath != "rules/go.md" {
		t.Fatalf("symlink entry = %#v", got)
	}
	if got := byPath["CLAUDE.md"]; got.Mode != "generated" || got.ContentSHA256 != "abc" {
		t.Fatalf("generated entry = %#v", got)
	}
	if got := byPath["AGENTS.md"]; got.Mode != "copy" || got.ContentSHA256 != "def" || got.SourcePath != "AGENTS.md" {
		t.Fatalf("copy entry = %#v", got)
	}
}

func TestWriteReadRoundTrip(t *testing.T) {
	project := t.TempDir()
	want := File{
		Sources: []SourceLock{{Name: "team", Kind: "remote", URL: "u", RefRequested: "main", RefResolved: "sha"}},
		Entries: []EntryLock{{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: "h", Bytes: 12}},
	}
	if err := Write(project, want); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	got, found, err := Read(project)
	if err != nil || !found {
		t.Fatalf("Read() = found %v, err %v", found, err)
	}
	if got.Version != Version || got.GeneratedAt == "" {
		t.Fatalf("Read() = %#v", got)
	}
	// Every lock says which csaw wrote it and by which rules it counted.
	if got.WrittenBy == nil || got.WrittenBy.Csaw != ToolVersion || got.WrittenBy.ContentHash != "sha256" || got.WrittenBy.TokenEstimate != "bytes/4" {
		t.Fatalf("written_by = %+v", got.WrittenBy)
	}
	got.GeneratedAt, got.WrittenBy = "", nil
	want.Version = Version
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch:\n got %#v\nwant %#v", got, want)
	}

	if _, found, err := Read(t.TempDir()); err != nil || found {
		t.Fatalf("Read() on empty project = found %v, err %v", found, err)
	}
}

func TestDiffReportsEveryDifference(t *testing.T) {
	locked := File{
		Sources: []SourceLock{{Name: "team", URL: "u", RefRequested: "main", RefResolved: "aaaaaaaaaaaaaaaa"}, {Name: "gone"}},
		Entries: []EntryLock{
			{Path: "AGENTS.md", Source: "team", Mode: "copy", ContentSHA256: "h1"},
			{Path: "removed.md", Source: "team", Mode: "copy", ContentSHA256: "h3"},
		},
	}
	current := File{
		Sources: []SourceLock{{Name: "team", URL: "u", RefRequested: "main", RefResolved: "bbbbbbbbbbbbbbbb"}, {Name: "extra"}},
		Entries: []EntryLock{
			{Path: "AGENTS.md", Source: "team", Mode: "symlink", ContentSHA256: "h2"},
			{Path: "added.md", Source: "team", Mode: "copy", ContentSHA256: "h4"},
		},
	}
	diffs := Diff(locked, current)
	joined := strings.Join(diffs, "\n")
	for _, want := range []string{
		"source extra: mounted but not locked",
		"source gone: locked but not mounted",
		"source team: commit bbbbbbbbbbbb, locked aaaaaaaaaaaa",
		"AGENTS.md: mode symlink, locked copy",
		"AGENTS.md: content h2, locked h1",
		"added.md: mounted but not locked",
		"removed.md: locked but not mounted",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("Diff() missing %q in:\n%s", want, joined)
		}
	}
	if got := Diff(locked, locked); len(got) != 0 {
		t.Fatalf("identical files should not differ: %v", got)
	}
}

func TestDiffIgnoresURLWhenOneSideHasNone(t *testing.T) {
	// Local sources record no URL; a lock written before that rule, or by a
	// teammate who registered the source differently, must still match.
	locked := File{Sources: []SourceLock{{Name: "team", Kind: "local", URL: "/somewhere/team"}}}
	current := File{Sources: []SourceLock{{Name: "team", Kind: "local"}}}
	if diffs := Diff(locked, current); len(diffs) != 0 {
		t.Fatalf("Diff() = %v, want none", diffs)
	}

	remoteA := File{Sources: []SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/a.git"}}}
	remoteB := File{Sources: []SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/b.git"}}}
	if diffs := Diff(remoteA, remoteB); len(diffs) != 1 || !strings.Contains(diffs[0], "url") {
		t.Fatalf("Diff() = %v, want a url difference", diffs)
	}
}

// newGitProject makes a git repository with a fixed identity and an empty
// global config, so the tests behave the same everywhere.
func newGitProject(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	empty := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", empty)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	project := t.TempDir()
	mustGit(t, project, "init", "-q")
	return project
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.ExecGit{}.Run(context.Background(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func excludeHasLock(t *testing.T, project string) bool {
	t.Helper()
	lines, err := workspace.ReadExclude(project)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range lines {
		if strings.TrimSpace(line) == RelPath {
			return true
		}
	}
	return false
}

func sampleLock() File {
	return File{
		Sources: []SourceLock{{Name: "team", Kind: "local"}},
		Entries: []EntryLock{{Path: "AGENTS.md", Source: "team", Mode: "copy", ContentSHA256: "h1"}},
	}
}

func TestSaveHidesAnUntrackedLock(t *testing.T) {
	project := newGitProject(t)
	ctx := context.Background()

	if err := Save(ctx, git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if !excludeHasLock(t, project) {
		t.Fatal("an untracked lock should be listed in .git/info/exclude")
	}
	if status := mustGit(t, project, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status should not show the lock:\n%s", status)
	}
}

func TestSaveLeavesATrackedLockVisible(t *testing.T) {
	project := newGitProject(t)
	ctx := context.Background()

	if err := Save(ctx, git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	mustGit(t, project, "add", "-f", RelPath)
	mustGit(t, project, "commit", "-q", "-m", "lock")

	changed := sampleLock()
	changed.Entries[0].ContentSHA256 = "h2"
	if err := Save(ctx, git.ExecGit{}, project, changed); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if excludeHasLock(t, project) {
		t.Fatal("a tracked lock should not stay in .git/info/exclude")
	}
	if status := mustGit(t, project, "status", "--porcelain"); !strings.Contains(status, RelPath) {
		t.Fatalf("a change to a tracked lock should show in git status, got %q", status)
	}
}

func TestRemoveUntrackedDeletesLockExcludeAndEmptyDir(t *testing.T) {
	project := newGitProject(t)
	ctx := context.Background()

	if err := Save(ctx, git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	removed, err := RemoveUntracked(ctx, git.ExecGit{}, project)
	if err != nil || !removed {
		t.Fatalf("RemoveUntracked() = %v, %v; want removed", removed, err)
	}
	if _, err := os.Stat(filepath.Join(project, DirName)); !os.IsNotExist(err) {
		t.Fatalf(".csaw should be gone, stat err = %v", err)
	}
	if excludeHasLock(t, project) {
		t.Fatal("the exclude entry should be removed with the lock")
	}

	// Nothing to remove the second time.
	if removed, err := RemoveUntracked(ctx, git.ExecGit{}, project); err != nil || removed {
		t.Fatalf("second RemoveUntracked() = %v, %v; want nothing removed", removed, err)
	}
}

func TestRemoveUntrackedKeepsOtherCsawFiles(t *testing.T) {
	project := newGitProject(t)
	ctx := context.Background()

	if err := Save(ctx, git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	policy := filepath.Join(project, DirName, "policy.yml")
	if err := os.WriteFile(policy, []byte("require_lock: false\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveUntracked(ctx, git.ExecGit{}, project); err != nil {
		t.Fatalf("RemoveUntracked() error = %v", err)
	}
	if _, err := os.Stat(policy); err != nil {
		t.Fatalf("policy.yml should survive, stat err = %v", err)
	}
	if _, err := os.Stat(Path(project)); !os.IsNotExist(err) {
		t.Fatalf("lock should be gone, stat err = %v", err)
	}
}

func TestRemoveUntrackedKeepsACommittedLock(t *testing.T) {
	project := newGitProject(t)
	ctx := context.Background()

	if err := Save(ctx, git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	mustGit(t, project, "add", "-f", RelPath)
	mustGit(t, project, "commit", "-q", "-m", "lock")

	removed, err := RemoveUntracked(ctx, git.ExecGit{}, project)
	if err != nil || removed {
		t.Fatalf("RemoveUntracked() = %v, %v; want the committed lock kept", removed, err)
	}
	if _, err := os.Stat(Path(project)); err != nil {
		t.Fatalf("committed lock should remain, stat err = %v", err)
	}
}

func TestFromStatePrefersRecordedProvenanceOverTheLiveCheckout(t *testing.T) {
	state := workspace.MountState{
		Tools:    []string{"codex", "claude"},
		Profiles: []string{"team/backend"},
		Entries: []workspace.MountedStateEntry{
			{RelativePath: "AGENTS.md", SourceName: "team", SourcePath: "/elsewhere/AGENTS.md", SourceRel: "AGENTS.md", Mode: "copy", ContentSHA256: "h"},
		},
		Sources: []workspace.MountedSource{
			{Name: "team", Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: "mounted-commit"},
		},
	}
	// The checkout has moved on since the mount; the lock must keep
	// describing the commit the mounted bytes came from.
	live := map[string]SourceInfo{"team": {Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: "newer-commit"}}

	file, err := FromState(state, live)
	if err != nil {
		t.Fatalf("FromState() error = %v", err)
	}
	if len(file.Sources) != 1 || file.Sources[0].RefResolved != "mounted-commit" {
		t.Fatalf("sources = %#v, want the recorded commit", file.Sources)
	}
	if !reflect.DeepEqual(file.Tools, []string{"claude", "codex"}) {
		t.Fatalf("tools = %v, want sorted claude, codex", file.Tools)
	}
	if !reflect.DeepEqual(file.Profiles, []string{"team/backend"}) {
		t.Fatalf("profiles = %v", file.Profiles)
	}
	// SourceRel is used even though the source root is unknown here.
	if file.Entries[0].SourcePath != "AGENTS.md" {
		t.Fatalf("source_path = %q, want AGENTS.md", file.Entries[0].SourcePath)
	}
}

func TestFromStateFallsBackToLiveInfoForStateWithoutProvenance(t *testing.T) {
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{
		{RelativePath: "AGENTS.md", SourceName: "team", Mode: "copy", ContentSHA256: "h"},
	}}
	live := map[string]SourceInfo{"team": {Kind: "remote", URL: "u", RefResolved: "live-commit"}}

	file, err := FromState(state, live)
	if err != nil {
		t.Fatal(err)
	}
	if file.Sources[0].RefResolved != "live-commit" {
		t.Fatalf("sources = %#v, want the live commit", file.Sources)
	}
}

func TestDiffTreatsSSHAndHTTPSURLsOfOneRepoAsEqual(t *testing.T) {
	want := File{Sources: []SourceLock{{Name: "team", URL: "git@github.com:acme/ai-team.git", RefResolved: "sha"}}}
	have := File{Sources: []SourceLock{{Name: "team", URL: "https://github.com/acme/ai-team", RefResolved: "sha"}}}
	if diffs := Diff(want, have); len(diffs) != 0 {
		t.Fatalf("Diff() = %v, want none for two URLs of the same repository", diffs)
	}

	have.Sources[0].URL = "https://github.com/someone-else/ai-team"
	if diffs := Diff(want, have); len(diffs) != 1 || !strings.Contains(diffs[0], "url") {
		t.Fatalf("Diff() = %v, want one url difference", diffs)
	}
}

func TestDiffReportsDifferentTools(t *testing.T) {
	want := File{Tools: []string{"claude", "codex"}}
	have := File{Tools: []string{"codex"}}
	diffs := Diff(want, have)
	if len(diffs) != 1 || diffs[0] != "tools codex, locked claude, codex" {
		t.Fatalf("Diff() = %v", diffs)
	}

	// Order does not matter, and a lock without tools is not compared.
	if diffs := Diff(File{Tools: []string{"codex", "claude"}}, File{Tools: []string{"claude", "codex"}}); len(diffs) != 0 {
		t.Fatalf("Diff() = %v, want none for reordered tools", diffs)
	}
	if diffs := Diff(File{}, have); len(diffs) != 0 {
		t.Fatalf("Diff() = %v, want none when the lock records no tools", diffs)
	}
}

func TestEquivalentIgnoresOnlyTheTimestamp(t *testing.T) {
	base := sampleLock()
	base.Tools = []string{"claude"}
	base.GeneratedAt = "2026-01-01T00:00:00Z"

	later := sampleLock()
	later.Tools = []string{"claude"}
	later.GeneratedAt = "2026-06-01T00:00:00Z"
	if !Equivalent(base, later) {
		t.Fatal("locks that differ only in generated_at should be equivalent")
	}

	changed := later
	changed.Entries = []EntryLock{{Path: "AGENTS.md", Source: "team", Mode: "copy", ContentSHA256: "h2"}}
	if Equivalent(base, changed) {
		t.Fatal("a different content hash is not equivalent")
	}

	// Unlike Diff, Equivalent is strict about a commit that one side lacks.
	withCommit := later
	withCommit.Sources = []SourceLock{{Name: "team", Kind: "local", RefResolved: "sha"}}
	if Equivalent(base, withCommit) {
		t.Fatal("a newly recorded commit is a change worth writing")
	}
}

func TestSaveLeavesAnEquivalentLockUntouched(t *testing.T) {
	project := newGitProject(t)
	ctx := context.Background()

	first := sampleLock()
	first.GeneratedAt = "2026-01-01T00:00:00Z"
	if err := Save(ctx, git.ExecGit{}, project, first); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(Path(project))
	if err != nil {
		t.Fatal(err)
	}

	// Saving the same mount again, as a remount does, must not touch the
	// file: a committed lock would otherwise change on every `csaw use`.
	if err := Save(ctx, git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(Path(project))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf("an equivalent lock was rewritten:\nbefore:\n%s\nafter:\n%s", before, after)
	}

	changed := sampleLock()
	changed.Entries[0].ContentSHA256 = "h2"
	if err := Save(ctx, git.ExecGit{}, project, changed); err != nil {
		t.Fatal(err)
	}
	rewritten, _ := os.ReadFile(Path(project))
	if !strings.Contains(string(rewritten), "h2") {
		t.Fatalf("a changed lock must be written:\n%s", rewritten)
	}
}

func TestSourceInfosRecordsOriginURLForALocalGitSource(t *testing.T) {
	project := newGitProject(t)
	root := t.TempDir()
	home := filepath.Join(root, ".csaw")
	local := filepath.Join(root, "ai-team")
	if err := os.MkdirAll(local, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, local, "init", "-q")
	mustGit(t, local, "remote", "add", "origin", "git@example.com:org/ai-team.git")
	plain := filepath.Join(root, "notes")
	if err := os.MkdirAll(plain, 0o755); err != nil {
		t.Fatal(err)
	}

	paths := runtime.BuildPaths(home)
	manager := sources.Manager{Paths: paths, Git: git.ExecGit{}}
	for name, dir := range map[string]string{"team": local, "notes": plain} {
		if err := manager.Add(sources.Source{Name: name, Kind: sources.KindLocal, Path: dir}); err != nil {
			t.Fatal(err)
		}
	}

	infos, err := SourceInfos(context.Background(), git.ExecGit{}, paths, project)
	if err != nil {
		t.Fatalf("SourceInfos() error = %v", err)
	}
	// A working copy of a shared repository can be fetched by teammates
	// from its origin, so that URL is what the lock should carry.
	if got := infos["team"].URL; got != "git@example.com:org/ai-team.git" {
		t.Fatalf("team URL = %q, want the origin URL", got)
	}
	// A directory with no remote has nothing to record, and its path never is.
	if got := infos["notes"].URL; got != "" {
		t.Fatalf("notes URL = %q, want empty", got)
	}
}

// An unmount stopped right after it deleted the lock left the lock's line
// in the exclude file and the empty .csaw folder, and no later unmount took
// them out: with no lock, there was nothing it thought it had to do.
func TestRemoveUntrackedFinishesWhatAStoppedUnmountLeft(t *testing.T) {
	project := newGitProject(t)
	ctx := context.Background()

	if err := Save(ctx, git.ExecGit{}, project, sampleLock()); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	// Stopped here: the lock is gone, its line and folder are not.
	if err := Remove(project); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if !excludeHasLock(t, project) {
		t.Fatal("setup: the exclude entry should still be there")
	}

	removed, err := RemoveUntracked(ctx, git.ExecGit{}, project)
	if err != nil || removed {
		t.Fatalf("RemoveUntracked() = %v, %v; want no lock removed and no error", removed, err)
	}
	if excludeHasLock(t, project) {
		t.Fatal("the exclude entry hides a lock that is not there")
	}
	if _, err := os.Lstat(filepath.Join(project, DirName)); !os.IsNotExist(err) {
		t.Fatalf(".csaw should be gone, stat err = %v", err)
	}
}

// With no lock, a .csaw folder that holds something else stays, and so does
// one that is a link.
func TestRemoveUntrackedWithNoLockKeepsWhatIsNotItsOwn(t *testing.T) {
	t.Run("a policy", func(t *testing.T) {
		project := newGitProject(t)
		policy := filepath.Join(project, DirName, "policy.yml")
		if err := os.MkdirAll(filepath.Dir(policy), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(policy, []byte("require_lock: false\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := RemoveUntracked(context.Background(), git.ExecGit{}, project); err != nil {
			t.Fatalf("RemoveUntracked() error = %v", err)
		}
		if _, err := os.Stat(policy); err != nil {
			t.Fatalf("policy.yml should survive, stat err = %v", err)
		}
	})
	t.Run("a link", func(t *testing.T) {
		project := newGitProject(t)
		elsewhere := filepath.Join(project, "shared")
		if err := os.MkdirAll(elsewhere, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(project, DirName)
		if err := os.Symlink("shared", link); err != nil {
			t.Skipf("cannot make a symlink here: %v", err)
		}
		if _, err := RemoveUntracked(context.Background(), git.ExecGit{}, project); err != nil {
			t.Fatalf("RemoveUntracked() error = %v", err)
		}
		if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("the .csaw link should be left alone, stat err = %v", err)
		}
	})
}

// A link whose source file is gone has no content. A lock about to be
// written cannot hold it, and the error says what to do; a command that
// only compares gets it with no content, and Diff says the file is gone.
// csaw status, check and audit stopped at this with a bare stat error.
func TestALinkWhoseSourceFileIsGoneIsDescribedForComparingAndRefusedForWriting(t *testing.T) {
	sourceRoot := t.TempDir()
	kept := filepath.Join(sourceRoot, "go.md")
	if err := os.WriteFile(kept, []byte("go\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keptHash, err := workspace.FileSHA256(kept)
	if err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(sourceRoot, "py.md")
	state := workspace.MountState{Entries: []workspace.MountedStateEntry{
		{RelativePath: ".claude/rules/go.md", SourceName: "team", SourcePath: kept, SourceRel: "go.md"},
		{RelativePath: ".claude/rules/py.md", SourceName: "team", SourcePath: gone, SourceRel: "py.md"},
	}}

	_, err = FromState(state, nil)
	if err == nil {
		t.Fatal("FromState described a link to a file that is gone")
	}
	for _, want := range []string{".claude/rules/py.md", "no longer in its source", "csaw use <profile>", "csaw unmount .claude/rules/py.md"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("FromState error = %v, want it to say %q", err, want)
		}
	}

	have, err := FromStateToCompare(state, nil)
	if err != nil {
		t.Fatalf("FromStateToCompare() error = %v", err)
	}
	if len(have.Entries) != 2 || have.Entries[0].ContentSHA256 != keptHash || have.Entries[1].ContentSHA256 != "" {
		t.Fatalf("entries = %+v, want the kept file hashed and the gone one with no content", have.Entries)
	}

	want := File{Version: Version, Sources: have.Sources, Entries: []EntryLock{
		{Path: ".claude/rules/go.md", Source: "team", SourcePath: "go.md", Mode: "symlink", ContentSHA256: keptHash},
		{Path: ".claude/rules/py.md", Source: "team", SourcePath: "py.md", Mode: "symlink", ContentSHA256: "0123456789abcdef0123"},
	}}
	diffs := Diff(want, have)
	if len(diffs) != 1 || diffs[0] != ".claude/rules/py.md: its source file is gone, locked 0123456789ab" {
		t.Fatalf("Diff = %q, want one line saying the source file is gone", diffs)
	}
}
