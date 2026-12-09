package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// csaw's records sit in the project folder, and a folder can come from
// anywhere. Where csaw keeps a file, a link is not read: every command
// starts by reading these, and a link can lead to a device whose content
// never ends.
func TestRecordsAreReadOnlyFromPlainFiles(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "record.json")
	if err := os.WriteFile(outside, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	records := map[string]func(projectRoot string) (string, error){
		"the mount state": func(projectRoot string) (string, error) {
			_, err := ReadMountState(projectRoot)
			return mountStatePath(projectRoot), err
		},
		"the list of what was set aside": func(projectRoot string) (string, error) {
			_, err := FileStateStore{}.ReadManifest(projectRoot)
			return ManifestPath(projectRoot), err
		},
	}
	for name, read := range records {
		for target, what := range map[string]string{outside: "a file elsewhere", os.DevNull: "the null device", filepath.Join(t.TempDir(), "gone"): "nothing"} {
			project := t.TempDir()
			path, _ := read(project)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, path); err != nil {
				t.Skipf("symbolic links are not allowed here: %v", err)
			}
			if _, err := read(project); err == nil || !strings.Contains(err.Error(), "is a link or a folder") {
				t.Errorf("reading %s as a link to %s: error = %v, want it refused as a link", name, what, err)
			}
		}
	}
}

func TestReadRecordReadsAPlainFileAndSaysWhenThereIsNone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "record.json")
	if _, err := ReadRecord(path); !os.IsNotExist(err) {
		t.Fatalf("ReadRecord(nothing there) error = %v, want not-exist", err)
	}
	if err := os.WriteFile(path, []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, err := ReadRecord(path); err != nil || string(got) != "kept" {
		t.Fatalf("ReadRecord() = %q, %v", got, err)
	}
}
