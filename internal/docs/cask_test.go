package docs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// macOS will not run a Homebrew install of csaw until the person removes the
// mark Homebrew puts on the download, because the binaries are not notarized
// by Apple. The cask tells them so when it installs, and the README and the
// guide repeat the command. This test holds all three to the same command,
// and holds the cask to telling the person rather than removing the mark for
// them.

const firstRunCommand = `xattr -d com.apple.quarantine "$(brew --prefix)/bin/csaw"`

type caskSettings struct {
	Name    string    `yaml:"name"`
	Caveats string    `yaml:"caveats"`
	Hooks   yaml.Node `yaml:"hooks"`
}

func readCasks(t *testing.T, path string) []caskSettings {
	t.Helper()
	var config struct {
		Casks []caskSettings `yaml:"homebrew_casks"`
	}
	readYAML(t, path, &config)
	return config.Casks
}

// caskProblems says what is wrong with how a cask handles the mark, or
// nothing.
func caskProblems(t *testing.T, cask caskSettings) []string {
	t.Helper()
	var problems []string
	if !strings.Contains(cask.Caveats, firstRunCommand) {
		problems = append(problems, "its caveats do not give the command "+firstRunCommand)
	}
	if !cask.Hooks.IsZero() {
		hooks, err := yaml.Marshal(&cask.Hooks)
		if err != nil {
			t.Fatalf("write the hooks back out: %v", err)
		}
		if strings.Contains(string(hooks), "quarantine") {
			problems = append(problems, "a hook removes the mark, where the cask is meant to tell the person and leave it to them")
		}
	}
	return problems
}

func TestTheCaskAndTheDocsGiveTheSameFirstRunCommand(t *testing.T) {
	root := repoRoot(t)

	casks := readCasks(t, filepath.Join(root, ".goreleaser.yml"))
	if len(casks) != 1 {
		t.Fatalf(".goreleaser.yml has %d casks, want 1", len(casks))
	}
	for _, problem := range caskProblems(t, casks[0]) {
		t.Errorf("the %s cask: %s", casks[0].Name, problem)
	}

	for _, name := range []string{"README.md", filepath.Join("docs", "guide.md")} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if !strings.Contains(string(data), firstRunCommand) {
			t.Errorf("%s does not give the command the cask prints: %s", name, firstRunCommand)
		}
	}
}

func TestCaskProblems(t *testing.T) {
	note := "On macOS, run:\n\n  " + firstRunCommand + "\n"
	cases := []struct {
		name string
		yaml string
		want []string
	}{
		{
			name: "a note with the command and no hooks",
			yaml: "homebrew_casks:\n  - name: csaw\n    caveats: |\n      " + strings.ReplaceAll(note, "\n", "\n      ") + "\n",
		},
		{
			name: "no note",
			yaml: "homebrew_casks:\n  - name: csaw\n",
			want: []string{"its caveats do not give the command"},
		},
		{
			name: "a note that names another path",
			yaml: "homebrew_casks:\n  - name: csaw\n    caveats: |\n      xattr -d com.apple.quarantine \"$(which csaw)\"\n",
			want: []string{"its caveats do not give the command"},
		},
		{
			name: "a hook that removes the mark",
			yaml: "homebrew_casks:\n  - name: csaw\n    caveats: |\n      " + firstRunCommand + "\n    hooks:\n      post:\n        install_steps: |\n          run \"/usr/bin/xattr\", args: [\"-dr\", \"com.apple.quarantine\", \"csaw\"]\n",
			want: []string{"a hook removes the mark"},
		},
		{
			name: "a hook that does something else",
			yaml: "homebrew_casks:\n  - name: csaw\n    caveats: |\n      " + firstRunCommand + "\n    hooks:\n      post:\n        install_steps: |\n          run \"/usr/bin/true\"\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "goreleaser.yml")
			if err := os.WriteFile(path, []byte(tc.yaml), 0o644); err != nil {
				t.Fatalf("write %s: %v", path, err)
			}
			casks := readCasks(t, path)
			if len(casks) != 1 {
				t.Fatalf("read %d casks, want 1", len(casks))
			}
			got := caskProblems(t, casks[0])
			if len(got) != len(tc.want) {
				t.Fatalf("problems = %q, want %d matching %q", got, len(tc.want), tc.want)
			}
			for i, want := range tc.want {
				if !strings.Contains(got[i], want) {
					t.Errorf("problem %d = %q, want it to contain %q", i, got[i], want)
				}
			}
		})
	}
}
