package mount

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// The tests here are for what the ninth review found in update and unpin.

func stopHookJSON(command string) string {
	return `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"` + command + `"}]}]}}`
}

// hooksMounted sets up a project with a source's Stop hook merged into
// Codex's hooks file. before is what the file holds first, "" for no file.
func hooksMounted(t *testing.T, before string, command string) (project string, target string, entry SourceEntry) {
	t.Helper()
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project = filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	target = filepath.Join(project, ".codex", "hooks.json")
	if before != "" {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(before), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	entry = plannedHooksEntry(t, filepath.Join(root, "team"), "codex", stopHookJSON(command))
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	return project, target, entry
}

func hooksRecordOf(t *testing.T, project string) workspace.MountedStateEntry {
	t.Helper()
	for _, entry := range mustState(t, project).Entries {
		if entry.RelativePath == ".codex/hooks.json" {
			return entry
		}
	}
	t.Fatalf("no record for .codex/hooks.json in %#v", mustState(t, project).Entries)
	return workspace.MountedStateEntry{}
}

// stopUpdateBeforeItsMerge leaves the project as an update leaves it when
// it is stopped after taking the old hooks out and writing the record for
// the new ones, and before the new ones go in.
func stopUpdateBeforeItsMerge(t *testing.T, project string, target string, entry SourceEntry, command string) {
	t.Helper()
	next := plannedHooksEntry(t, filepath.Dir(filepath.Dir(entry.FullPath)), "codex", stopHookJSON(command))
	state := mustState(t, project)
	for index := range state.Entries {
		if state.Entries[index].RelativePath != ".codex/hooks.json" {
			continue
		}
		record, _, err := hooksRecord(target, next, state.Entries[index], true)
		if err != nil {
			t.Fatalf("hooksRecord() error = %v", err)
		}
		record.Pending = true
		state.Entries[index] = record
	}
	if err := workspace.WriteMountState(project, state); err != nil {
		t.Fatal(err)
	}
}

// An update takes the old hooks out, writes the record for the new ones,
// and merges them. Stopped before the merge, the hooks are in neither the
// file nor anywhere else: the record is all that is left of them. Running
// update again puts them in. It used to drop the record and call the
// project up to date, with the source's hook gone.
func TestAnUpdateStoppedBeforeItsHooksWentInIsFinishedByRunningItAgain(t *testing.T) {
	project, target, entry := hooksMounted(t, stopHookJSON("mine.sh"), "first.sh")
	stopUpdateBeforeItsMerge(t, project, target, entry, "second.sh")
	if content := readOrFail(t, target); strings.Contains(content, "first.sh") || strings.Contains(content, "second.sh") {
		t.Fatalf("the test needs csaw's hooks out of the file:\n%s", content)
	}

	result, after, err := repairAnywhere(project)
	if err != nil || result.Linked != 1 {
		t.Fatalf("Repair() = %#v, err %v", result, err)
	}
	for _, status := range after {
		if !status.Healthy {
			t.Fatalf("%s is %s after the update was run again", status.RelativePath, status.Issue)
		}
	}
	content := readOrFail(t, target)
	if !strings.Contains(content, "second.sh") || !strings.Contains(content, "mine.sh") || strings.Contains(content, "first.sh") {
		t.Fatalf("the file should hold the project's hook and the source's new one:\n%s", content)
	}
	if record := hooksRecordOf(t, project); record.Pending || record.CreatedFile || record.AlreadyThere != "" {
		t.Fatalf("record = %#v", record)
	}

	// And it is still csaw's to take out.
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if content := readOrFail(t, target); strings.Contains(content, "second.sh") || !strings.Contains(content, "mine.sh") {
		t.Fatalf("unmount should take out csaw's hook and leave the project's:\n%s", content)
	}
}

// The same when csaw made the hooks file: taking the old hooks out deleted
// it, and the record made ahead is for a path that is empty.
func TestAnUpdateStoppedBeforeItsHooksWentInRemakesAFileCsawMade(t *testing.T) {
	project, target, entry := hooksMounted(t, "", "first.sh")
	stopUpdateBeforeItsMerge(t, project, target, entry, "second.sh")
	mustNotExist(t, target)

	if result, _, err := repairAnywhere(project); err != nil || result.Linked != 1 {
		t.Fatalf("Repair() = %#v, err %v", result, err)
	}
	if content := readOrFail(t, target); !strings.Contains(content, "second.sh") {
		t.Fatalf("the hooks did not go in:\n%s", content)
	}
	if record := hooksRecordOf(t, project); record.Pending || !record.CreatedFile {
		t.Fatalf("record = %#v", record)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	mustNotExist(t, target)
}

// A record made ahead of hooks that never went in stays, but it no longer
// says csaw made the file: a file is there with nothing of csaw's in it,
// so it is someone else's, and git is not asked to hide it.
func TestSettleKeepsAHooksRecordWhoseHooksNeverWentInAndDisownsTheFile(t *testing.T) {
	project, target, entry := hooksMounted(t, "", "first.sh")
	stopUpdateBeforeItsMerge(t, project, target, entry, "second.sh")
	// Someone makes the file while the record waits.
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := workspace.AddExclusion(project, ".codex/hooks.json"); err != nil {
		t.Fatal(err)
	}

	if err := Settle(project); err != nil {
		t.Fatalf("Settle() error = %v", err)
	}
	record := hooksRecordOf(t, project)
	if record.Pending || record.CreatedFile || record.AlreadyThere != "" || !strings.Contains(record.Content, "second.sh") {
		t.Fatalf("record = %#v", record)
	}
	exclude, _ := os.ReadFile(filepath.Join(project, ".git", "info", "exclude"))
	if strings.Contains(string(exclude), ".codex/hooks.json") {
		t.Fatalf("git's exclude file still hides a file that is not csaw's:\n%s", exclude)
	}

	// Unmount takes nothing from the file and does not delete it.
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if got := readOrFail(t, target); got != "{}\n" {
		t.Fatalf("the file someone else made = %q", got)
	}
}

// A source's hooks file that cannot be read as hooks is a mistake in the
// source, not a decision to have none. Hooks are often what holds an agent
// back from something, so an update leaves them in and says why. It used to
// take them out, and they did not come back when the source was mended.
func TestRepairLeavesHooksInWhenTheSourcesHooksFileCannotBeRead(t *testing.T) {
	breakIt := map[string]func(t *testing.T, sourceFile string){
		"it does not parse": func(t *testing.T, sourceFile string) {
			if err := os.WriteFile(sourceFile, []byte(`{"hooks":`), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"it is a link out of the source": func(t *testing.T, sourceFile string) {
			elsewhere := filepath.Join(t.TempDir(), "hooks.json")
			if err := os.WriteFile(elsewhere, []byte(stopHookJSON("theirs.sh")), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(sourceFile); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, sourceFile); err != nil {
				t.Skipf("symbolic links are not allowed here: %v", err)
			}
		},
	}
	for name, change := range breakIt {
		t.Run(name, func(t *testing.T) {
			project, target, entry := hooksMounted(t, "", "first.sh")
			before := hooksRecordOf(t, project)
			change(t, entry.FullPath)

			result, _, err := repairAnywhere(project)
			if err != nil || result.Linked != 0 || result.Removed != 0 || len(result.MergedHooks) != 0 {
				t.Fatalf("Repair() = %#v, err %v", result, err)
			}
			notes := strings.Join(result.Notes, "\n")
			if !strings.Contains(notes, "left as they are") || !strings.Contains(notes, ".codex/hooks.json") {
				t.Fatalf("the notes should say the hooks were left and where, got %q", notes)
			}
			if content := readOrFail(t, target); !strings.Contains(content, "first.sh") || strings.Contains(content, "theirs.sh") {
				t.Fatalf("the hooks should be as they were:\n%s", content)
			}
			if after := hooksRecordOf(t, project); after != before {
				t.Fatalf("record changed:\n before %#v\n after  %#v", before, after)
			}

			// Mended, the source's hooks are taken as any changed hook is.
			if err := os.Remove(entry.FullPath); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(entry.FullPath, []byte(stopHookJSON("mended.sh")), 0o644); err != nil {
				t.Fatal(err)
			}
			if result, _, err := repairAnywhere(project); err != nil || result.Linked != 1 {
				t.Fatalf("Repair() after the source was mended = %#v, err %v", result, err)
			}
			if content := readOrFail(t, target); !strings.Contains(content, "mended.sh") || strings.Contains(content, "first.sh") {
				t.Fatalf("the mended hook should be in:\n%s", content)
			}
		})
	}
}

// A hook the project had before csaw came, the same as one of the source's,
// is the project's, and unmount leaves it. Once its owner deletes it and an
// update puts it back, it is csaw's: unmount takes it out. It used to stay
// behind, put there by csaw and owned by nobody.
func TestAHookTheUserDeletedAndUpdatePutBackIsCsawsToTakeOut(t *testing.T) {
	project, target, _ := hooksMounted(t, stopHookJSON("same.sh"), "same.sh")
	if record := hooksRecordOf(t, project); record.AlreadyThere == "" {
		t.Fatalf("the test needs the hook recorded as the project's own: %#v", record)
	}
	if err := os.WriteFile(target, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if result, _, err := repairAnywhere(project); err != nil || result.Linked != 1 {
		t.Fatalf("Repair() = %#v, err %v", result, err)
	}
	if content := readOrFail(t, target); !strings.Contains(content, "same.sh") {
		t.Fatalf("update should put the source's hook back:\n%s", content)
	}
	if record := hooksRecordOf(t, project); record.AlreadyThere != "" {
		t.Fatalf("the hook csaw put back is still recorded as the project's: %#v", record)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	if content := readOrFail(t, target); strings.Contains(content, "same.sh") {
		t.Fatalf("unmount left the hook csaw put in:\n%s", content)
	}
}

// One the owner kept stays theirs through an update that had other hooks
// to put back.
func TestAHookTheUserKeptStaysTheirsWhenUpdatePutsAnotherBack(t *testing.T) {
	both := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"same.sh"}]}],"SessionStart":[{"hooks":[{"type":"command","command":"start.sh"}]}]}}`
	root := t.TempDir()
	paths := runtime.BuildPaths(filepath.Join(root, ".csaw"))
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(filepath.Join(project, ".git", "info"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(project, ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte(stopHookJSON("same.sh")), 0o644); err != nil {
		t.Fatal(err)
	}
	entry := plannedHooksEntry(t, filepath.Join(root, "team"), "codex", both)
	if _, err := Apply(project, paths, []SourceEntry{entry}, staticResolver{action: ConflictSkip}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	// The source's other hook is deleted by hand; the shared one is kept.
	if err := os.WriteFile(target, []byte(stopHookJSON("same.sh")), 0o644); err != nil {
		t.Fatal(err)
	}

	if result, _, err := repairAnywhere(project); err != nil || result.Linked != 1 {
		t.Fatalf("Repair() = %#v, err %v", result, err)
	}
	if _, err := Unmount(project, Selection{}); err != nil {
		t.Fatalf("Unmount() error = %v", err)
	}
	content := readOrFail(t, target)
	if !strings.Contains(content, "same.sh") || strings.Contains(content, "start.sh") {
		t.Fatalf("unmount should leave the project's hook and take csaw's:\n%s", content)
	}
}
