package registry

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lint"
)

// csaw's own starter skills are held to the rules csaw lint asks of
// everyone's: the default scaffold and every preset pass --strict.
func TestEveryStarterSkillPassesLintStrict(t *testing.T) {
	sets := map[string]map[string]string{"default": defaultStarterFiles()}
	for _, preset := range ListPresets() {
		sets[preset.Name] = preset.Files
	}
	for name, files := range sets {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for rel, content := range files {
				full := filepath.Join(root, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			report, err := lint.Source(root)
			if err != nil {
				t.Fatalf("lint: %v", err)
			}
			if report.Skills == 0 {
				t.Fatal("the starter has no skill to lint")
			}
			if _, has := files["skills/find-skills/SKILL.md"]; !has {
				t.Error("the starter does not ship the find-skills skill")
			}
			for _, finding := range report.Findings {
				t.Errorf("%s: %s %s: %s", finding.Path, finding.Severity, finding.Rule, finding.Message)
			}
		})
	}
}
