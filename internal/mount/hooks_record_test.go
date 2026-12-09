package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

func hooksEntry(root string, source string, target string, command string) SourceEntry {
	return SourceEntry{
		SourceName:   source,
		RelativePath: target,
		FullPath:     filepath.Join(root, source, "hooks", "hooks.json"),
		MergeHooks:   true,
		Content:      `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"` + command + `"}]}]}}`,
	}
}

func hooksProject(t *testing.T) (root string, project string, paths runtime.Paths) {
	t.Helper()
	root = t.TempDir()
	paths = runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project = filepath.Join(root, "project")
	for _, dir := range []string{filepath.Join(project, ".git", "info"), filepath.Join(project, ".claude", "rules"), filepath.Join(root, "team")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("MkdirAll() error = %v", err)
		}
	}
	return root, project, paths
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile() error = %v", err)
	}
	return string(content)
}

// csaw merged its hooks into the tool's settings and recorded that only at
// the end of the mount. Stopped in between, it had no record of them, and
// unmount left them in the settings file, calling scripts that were gone.
func TestAMountStoppedAfterMergingHooksStillTakesThemBackOut(t *testing.T) {
	root, project, paths := hooksProject(t)
	settings := filepath.Join(project, ".claude", "settings.local.json")
	mine := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`
	if err := os.WriteFile(settings, []byte(mine), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	sourceFile := filepath.Join(root, "team", "b.md")
	if err := os.WriteFile(sourceFile, []byte("from the source\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(project, ".claude", "rules", "b.md"), []byte("the project's\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	entries := []SourceEntry{
		hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh"),
		{SourceName: "team", RelativePath: ".claude/rules/b.md", QualifiedPath: "team/rules/b.md", FullPath: sourceFile},
	}

	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, entries, stopAt{path: ".claude/rules/b.md"})
	})
	if !strings.Contains(mustRead(t, settings), "guard.sh") {
		t.Fatalf("the test needs the mount stopped after the hooks were merged:\n%s", mustRead(t, settings))
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	after := mustRead(t, settings)
	if strings.Contains(after, "guard.sh") {
		t.Fatalf("csaw's hooks were left in the settings file:\n%s", after)
	}
	if !strings.Contains(after, "mine.sh") {
		t.Fatalf("the project's own hooks are gone:\n%s", after)
	}
}

// A mount that fails before it reaches the hooks leaves no record of them.
func TestAFailedMountKeepsNoRecordOfHooksItNeverMerged(t *testing.T) {
	root, project, paths := hooksProject(t)
	sourceFile := filepath.Join(root, "team", "b.md")
	if err := os.WriteFile(sourceFile, []byte("from the source\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(project, ".claude", "rules", "b.md"), []byte("the project's\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	entries := []SourceEntry{
		{SourceName: "team", RelativePath: ".claude/rules/b.md", QualifiedPath: "team/rules/b.md", FullPath: sourceFile},
		hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh"),
	}
	if _, err := Apply(project, paths, entries, refuse{}); err == nil {
		t.Fatal("Apply() should have failed at the file in the way")
	}
	if state := mustState(t, project); len(state.Entries) != 0 {
		t.Fatalf("a record was kept for hooks that were never merged: %#v", state.Entries)
	}
	mustNotExist(t, filepath.Join(project, ".claude", "settings.local.json"))
}

// Unmount deleted a hooks file left with nothing in it, whether or not
// csaw had made the file. A project's own empty settings file went with it.
func TestUnmountKeepsAnEmptyHooksFileTheProjectAlreadyHad(t *testing.T) {
	for name, before := range map[string]string{
		"empty object": "{}\n",
		"empty hooks":  `{"hooks":{}}` + "\n",
		"no content":   "",
	} {
		t.Run(name, func(t *testing.T) {
			root, project, paths := hooksProject(t)
			settings := filepath.Join(project, ".claude", "settings.local.json")
			if err := os.WriteFile(settings, []byte(before), 0o644); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			entry := hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh")
			if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if _, err := Unmount(project, Selection{}); err != nil {
				t.Fatalf("Unmount() error = %v", err)
			}
			after, err := os.ReadFile(settings)
			if err != nil {
				t.Fatalf("the project's own settings file is gone: %v", err)
			}
			if strings.Contains(string(after), "guard.sh") {
				t.Fatalf("csaw's hooks are still there:\n%s", after)
			}
		})
	}
}

// A second mount added to the first replaced the record of the first one's
// hooks with its own, and left the first one's in the file. Unmount then
// took out only the second's.
func TestHooksFromAnEarlierMountComeOutWhenALaterOneReplacesThem(t *testing.T) {
	root, project, paths := hooksProject(t)
	settings := filepath.Join(project, ".claude", "settings.local.json")
	mine := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"mine.sh"}]}]}}`
	if err := os.WriteFile(settings, []byte(mine), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	first := hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh")
	second := hooksEntry(root, "other", ".claude/settings.local.json", "other.sh")

	if _, err := Apply(project, paths, []SourceEntry{first}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if _, err := Apply(project, paths, []SourceEntry{second}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	merged := mustRead(t, settings)
	if strings.Contains(merged, "guard.sh") || !strings.Contains(merged, "other.sh") || !strings.Contains(merged, "mine.sh") {
		t.Fatalf("the later mount's hooks should have taken the earlier one's place:\n%s", merged)
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	after := mustRead(t, settings)
	if strings.Contains(after, "guard.sh") || strings.Contains(after, "other.sh") {
		t.Fatalf("csaw's hooks were left in the settings file:\n%s", after)
	}
	if !strings.Contains(after, "mine.sh") {
		t.Fatalf("the project's own hooks are gone:\n%s", after)
	}
}

// A hooks file csaw made stays csaw's to delete when a later mount's hooks
// replace the first one's in it.
func TestAHooksFileCsawMadeIsStillDeletedAfterALaterMountReplacesItsHooks(t *testing.T) {
	root, project, paths := hooksProject(t)
	target := filepath.Join(project, ".codex", "hooks.json")
	first := hooksEntry(root, "team", ".codex/hooks.json", "guard.sh")
	second := hooksEntry(root, "other", ".codex/hooks.json", "other.sh")
	for _, entry := range []SourceEntry{first, second} {
		if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
			t.Fatalf("Apply() error = %v", err)
		}
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, target)
}

const guardGroup = `{"matcher":"Bash","hooks":[{"type":"command","command":"guard.sh"}]}`

// A hook the project already had, the same as one the source brings, was
// taken for csaw's and removed on unmount. It is the project's: csaw
// records that it was there first and leaves it.
func TestUnmountLeavesAHookTheProjectAlreadyHad(t *testing.T) {
	root, project, paths := hooksProject(t)
	settings := filepath.Join(project, ".claude", "settings.local.json")
	before := `{"hooks":{"PreToolUse":[` + guardGroup + `]}}`
	if err := os.WriteFile(settings, []byte(before), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	entry := hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh")
	entry.Content = `{"hooks":{"PreToolUse":[` + guardGroup + `],"Stop":[{"hooks":[{"type":"command","command":"done.sh"}]}]}}`

	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	// Mounting again must not forget whose the hook was.
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("second Apply() error = %v", err)
	}
	if merged := mustRead(t, settings); !strings.Contains(merged, "done.sh") || strings.Count(merged, "guard.sh") != 1 {
		t.Fatalf("the source's hooks should be merged, the shared one once:\n%s", merged)
	}

	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	after := mustRead(t, settings)
	if !strings.Contains(after, "guard.sh") {
		t.Fatalf("the project's own hook was removed:\n%s", after)
	}
	if strings.Contains(after, "done.sh") {
		t.Fatalf("csaw's hook was left behind:\n%s", after)
	}
}

// The same, when the first mount was stopped before it finished and run
// again: the record made before the merge is the one that knows.
func TestAHookTheProjectAlreadyHadSurvivesAStoppedMountRunAgain(t *testing.T) {
	root, project, paths := hooksProject(t)
	settings := filepath.Join(project, ".claude", "settings.local.json")
	if err := os.WriteFile(settings, []byte(`{"hooks":{"PreToolUse":[`+guardGroup+`]}}`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	sourceFile := filepath.Join(root, "team", "b.md")
	if err := os.WriteFile(sourceFile, []byte("from the source\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(project, ".claude", "rules", "b.md"), []byte("the project's\n"), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	hooksIn := hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh")
	hooksIn.Content = `{"hooks":{"PreToolUse":[` + guardGroup + `],"Stop":[{"hooks":[{"type":"command","command":"done.sh"}]}]}}`
	entries := []SourceEntry{
		hooksIn,
		{SourceName: "team", RelativePath: ".claude/rules/b.md", QualifiedPath: "team/rules/b.md", FullPath: sourceFile},
	}

	applyUntilStopped(t, func() {
		_, _ = Apply(project, paths, entries, stopAt{path: ".claude/rules/b.md"})
	})
	if _, err := Apply(project, paths, entries, staticResolver{action: ConflictOverwrite}); err != nil {
		t.Fatalf("Apply() again error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	after := mustRead(t, settings)
	if !strings.Contains(after, "guard.sh") || strings.Contains(after, "done.sh") {
		t.Fatalf("want the project's hook kept and csaw's gone:\n%s", after)
	}
	if got := mustRead(t, filepath.Join(project, ".claude", "rules", "b.md")); got != "the project's\n" {
		t.Fatalf("the project's file came back as %q", got)
	}
}

// A hooks file that holds nothing of csaw's is left byte for byte as it
// was, not rewritten from parsed JSON.
func TestUnmountDoesNotRewriteAHooksFileThatHoldsNoneOfCsawsHooks(t *testing.T) {
	root, project, paths := hooksProject(t)
	settings := filepath.Join(project, ".claude", "settings.local.json")
	entry := hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh")
	if err := os.WriteFile(settings, []byte(`{"zeta":1,"alpha":2}`), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	// The user takes csaw's hooks out by hand and lays the file out their way.
	mine := "{\n\t\"zeta\": 1,\n\t\"alpha\": 2\n}\n"
	if err := os.WriteFile(settings, []byte(mine), 0o644); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := mustRead(t, settings); got != mine {
		t.Fatalf("the file was rewritten:\n%q", got)
	}
}

// The project's hooks file is deleted while csaw's hooks are mounted, and
// csaw writes it again, on the next mount or on update. Nothing in the new
// file is the project's, so unmount takes all of it away.
func TestAHooksFileCsawWritesAgainAfterItWasDeletedIsCsawsToRemove(t *testing.T) {
	for name, again := range map[string]func(project string, paths runtime.Paths, entry SourceEntry) error{
		"mount again": func(project string, paths runtime.Paths, entry SourceEntry) error {
			_, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip})
			return err
		},
		"update": func(project string, _ runtime.Paths, _ SourceEntry) error {
			_, _, err := repairAnywhere(project)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, project, paths := hooksProject(t)
			target := filepath.Join(project, ".codex", "hooks.json")
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatalf("MkdirAll() error = %v", err)
			}
			if err := os.WriteFile(target, []byte(`{"hooks":{"PreToolUse":[`+guardGroup+`]}}`), 0o644); err != nil {
				t.Fatalf("WriteFile() error = %v", err)
			}
			entry := hooksEntry(root, "team", ".codex/hooks.json", "guard.sh")
			if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if err := os.Remove(target); err != nil {
				t.Fatalf("Remove() error = %v", err)
			}
			if err := again(project, paths, entry); err != nil {
				t.Fatalf("%s error = %v", name, err)
			}
			if !strings.Contains(mustRead(t, target), "guard.sh") {
				t.Fatalf("the hooks should have been written again:\n%s", mustRead(t, target))
			}
			if _, err := Unmount(project, Selection{}); err != nil {
				t.Fatalf("Unmount() error = %v", err)
			}
			mustNotExist(t, target)
		})
	}
}

// A hooks file holds one source's hooks at a time. When a later mount's
// hooks take an earlier one's place, the result says so: for a file the
// user is asked first, and here nothing asked.
func TestApplyReportsHooksThatTookAnotherSourcesPlace(t *testing.T) {
	root, project, paths := hooksProject(t)
	first := hooksEntry(root, "team", ".claude/settings.local.json", "guard.sh")
	second := hooksEntry(root, "other", ".claude/settings.local.json", "other.sh")

	result, err := Apply(project, paths, []SourceEntry{first}, staticResolver{action: ConflictSkip})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(result.ReplacedHooks) != 0 {
		t.Fatalf("a first mount replaced nothing, got %v", result.ReplacedHooks)
	}
	// The same source again, with other hooks, is an update and not a
	// replacement.
	updated := hooksEntry(root, "team", ".claude/settings.local.json", "guard2.sh")
	if result, err = Apply(project, paths, []SourceEntry{updated}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if len(result.ReplacedHooks) != 0 {
		t.Fatalf("a source's own newer hooks are not a replacement, got %v", result.ReplacedHooks)
	}

	if result, err = Apply(project, paths, []SourceEntry{second}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	want := HooksReplaced{RelativePath: ".claude/settings.local.json", From: "team", By: "other"}
	if len(result.ReplacedHooks) != 1 || result.ReplacedHooks[0] != want {
		t.Fatalf("ReplacedHooks = %v, want %v", result.ReplacedHooks, want)
	}
}

// What was skipped is named, so the command can say which files it left.
func TestApplyNamesThePathsItSkipped(t *testing.T) {
	project, paths, entry, _ := copyFixture(t)
	writeProjectFile(t, project, ".claude/rules/go.md", "the project's\n")
	result, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Skipped != 1 || len(result.SkippedPaths) != 1 || result.SkippedPaths[0] != ".claude/rules/go.md" {
		t.Fatalf("Skipped = %d, SkippedPaths = %v", result.Skipped, result.SkippedPaths)
	}
}
