package pinning

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

const pinStateFileName = workspace.PinStateFileName

// relPath is the pins file as an error message names it.
const relPath = ".csaw-stash/" + pinStateFileName

type Pin struct {
	Source string `json:"source"`
	Ref    string `json:"ref"`
}

type PinState struct {
	Pins []Pin `json:"pins"`
}

func PinStatePath(projectRoot string) string {
	return filepath.Join(projectRoot, ".csaw-stash", pinStateFileName)
}

// Read gives the project's pins, and none when it has no pins file. A file
// that is there and cannot be read is an error, never "no pins": without
// them csaw would take each source at its default branch where the project
// asked for something else. The error says which file and what to do.
func Read(projectRoot string) (PinState, error) {
	const cannot = "cannot read this project's pins, so csaw cannot tell which version of each source it wants: "
	content, err := workspace.ReadRecord(PinStatePath(projectRoot))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return PinState{}, nil
		}
		return PinState{}, fmt.Errorf(cannot+"%w", err)
	}

	var state PinState
	if err := json.Unmarshal(content, &state); err != nil {
		return PinState{}, fmt.Errorf(cannot+"%s does not parse (%w). Delete it and pin again with csaw pin <source>@<ref>", relPath, err)
	}
	return state, nil
}

func Write(projectRoot string, state PinState) error {
	// Refuses a .csaw-stash directory that is a link out of the project.
	path, err := workspace.ProjectPath(projectRoot, ".csaw-stash/"+pinStateFileName)
	if err != nil {
		return err
	}
	if len(state.Pins) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}

	content, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	content = append(content, '\n')
	return runtime.WriteFileAtomic(path, content, 0o644)
}

func Set(state PinState, source, ref string) PinState {
	for i, pin := range state.Pins {
		if pin.Source == source {
			state.Pins[i].Ref = ref
			return state
		}
	}
	state.Pins = append(state.Pins, Pin{Source: source, Ref: ref})
	return state
}

func Remove(state PinState, source string) PinState {
	filtered := state.Pins[:0]
	for _, pin := range state.Pins {
		if pin.Source != source {
			filtered = append(filtered, pin)
		}
	}
	state.Pins = filtered
	return state
}

func Get(state PinState, source string) (string, bool) {
	for _, pin := range state.Pins {
		if pin.Source == source {
			return pin.Ref, true
		}
	}
	return "", false
}
