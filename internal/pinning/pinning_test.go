package pinning

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetAndGet(t *testing.T) {
	state := PinState{}
	state = Set(state, "team", "feature/new-rules")

	ref, ok := Get(state, "team")
	if !ok || ref != "feature/new-rules" {
		t.Fatalf("Get(team) = %q, %v; want feature/new-rules, true", ref, ok)
	}

	_, ok = Get(state, "other")
	if ok {
		t.Fatal("Get(other) should return false")
	}
}

func TestSetOverwrites(t *testing.T) {
	state := PinState{}
	state = Set(state, "team", "v1")
	state = Set(state, "team", "v2")

	ref, _ := Get(state, "team")
	if ref != "v2" {
		t.Fatalf("Get(team) = %q, want v2", ref)
	}
	if len(state.Pins) != 1 {
		t.Fatalf("len(Pins) = %d, want 1", len(state.Pins))
	}
}

func TestRemove(t *testing.T) {
	state := PinState{}
	state = Set(state, "team", "v1")
	state = Set(state, "personal", "main")
	state = Remove(state, "team")

	_, ok := Get(state, "team")
	if ok {
		t.Fatal("team should be removed")
	}

	ref, ok := Get(state, "personal")
	if !ok || ref != "main" {
		t.Fatalf("personal should still exist: %q, %v", ref, ok)
	}
}

func TestReadWriteRoundtrip(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Join(project, ".csaw-stash"), 0o755); err != nil {
		t.Fatal(err)
	}

	state := PinState{}
	state = Set(state, "team", "feature/branch")
	if err := Write(project, state); err != nil {
		t.Fatalf("Write() error = %v", err)
	}

	loaded, err := Read(project)
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}

	ref, ok := Get(loaded, "team")
	if !ok || ref != "feature/branch" {
		t.Fatalf("roundtrip failed: %q, %v", ref, ok)
	}
}

func TestWriteEmptyRemovesFile(t *testing.T) {
	project := t.TempDir()
	stashDir := filepath.Join(project, ".csaw-stash")
	if err := os.MkdirAll(stashDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Write then clear
	state := Set(PinState{}, "team", "v1")
	if err := Write(project, state); err != nil {
		t.Fatal(err)
	}

	state = Remove(state, "team")
	if err := Write(project, state); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(PinStatePath(project)); !os.IsNotExist(err) {
		t.Fatal("pins.json should be deleted when empty")
	}
}

func TestReadNonexistent(t *testing.T) {
	state, err := Read(t.TempDir())
	if err != nil {
		t.Fatalf("Read() error = %v", err)
	}
	if len(state.Pins) != 0 {
		t.Fatalf("Pins = %v, want empty", state.Pins)
	}
}

// The pins sit in the project folder beside csaw's other records, and are
// read by every mount. A link where csaw keeps that file is not read.
func TestReadWillNotReadPinsThroughALink(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "pins.json")
	if err := os.WriteFile(outside, []byte(`{"pins":[{"source":"team","ref":"v1"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	for target, what := range map[string]string{outside: "pins kept elsewhere", os.DevNull: "the null device"} {
		project := t.TempDir()
		if err := os.MkdirAll(filepath.Dir(PinStatePath(project)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, PinStatePath(project)); err != nil {
			t.Skipf("symbolic links are not allowed here: %v", err)
		}
		state, err := Read(project)
		if err == nil || len(state.Pins) != 0 || !strings.Contains(err.Error(), "is a link or a folder") {
			t.Errorf("Read(a link to %s) = %v, %v; want it refused as a link", what, state.Pins, err)
		}
	}
}

// Pins that do not parse are an error that names the file and says what to
// do, never an empty list.
func TestReadSaysWhichFileDoesNotParse(t *testing.T) {
	project := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(PinStatePath(project)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(PinStatePath(project), []byte(`{"pins": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	state, err := Read(project)
	if err == nil || len(state.Pins) != 0 {
		t.Fatalf("Read = %v, %v; want an error", state.Pins, err)
	}
	for _, want := range []string{"cannot read this project's pins", ".csaw-stash/pins.json does not parse", "csaw pin <source>@<ref>"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to say %q", err, want)
		}
	}
}
