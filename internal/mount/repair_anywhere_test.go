package mount

import (
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// The tests of repair keep their sources in temporary folders that no
// csaw home has registered. These run it without the check on where a
// record may point; recorded_source_test.go is where that check is tested.

func anySource(workspace.MountedStateEntry) error { return nil }

func repairAnywhere(projectRoot string) (Result, []drift.Status, error) {
	return repair(projectRoot, nil, anySource)
}

func repairHooksAnywhere(projectRoot string, relativePaths []string) (Result, error) {
	return repairHooks(projectRoot, relativePaths, anySource)
}
