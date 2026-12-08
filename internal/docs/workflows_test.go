package docs

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A workflow that names an action by tag runs whatever that tag points at on
// the day: whoever can move the tag upstream decides what runs in the job
// that publishes a release and signs its build record. So every action is
// named by commit, with the version it stood for beside it for the reader,
// and the build tool by exact version.
var pinnedUses = regexp.MustCompile(`^\s*(?:- )?uses: ([A-Za-z0-9._/-]+)@([0-9a-f]{40}) # v\d+(?:\.\d+)*$`)

func workflowPaths(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(repoRoot(t), ".github", "workflows", "*.yml"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no workflows found (err %v)", err)
	}
	return paths
}

func TestWorkflowsNameEveryActionByCommit(t *testing.T) {
	commits := map[string]string{} // action -> commit, across every workflow
	for _, path := range workflowPaths(t) {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		name := filepath.Base(path)
		for number, line := range strings.Split(string(data), "\n") {
			line = strings.TrimRight(line, "\r")
			if !strings.Contains(line, "uses:") || strings.HasPrefix(strings.TrimSpace(line), "#") {
				continue
			}
			match := pinnedUses.FindStringSubmatch(line)
			if match == nil {
				t.Errorf("%s:%d: an action must be named by its full commit, with the version in a comment (uses: owner/repo@<40 hex> # v1.2.3), got %q", name, number+1, strings.TrimSpace(line))
				continue
			}
			action, commit := match[1], match[2]
			if earlier, ok := commits[action]; ok && earlier != commit {
				t.Errorf("%s:%d: %s is named by commit %s here and %s elsewhere; one action, one commit", name, number+1, action, commit, earlier)
			}
			commits[action] = commit
		}
	}
	if len(commits) == 0 {
		t.Fatal("found no actions at all; the test is not reading the workflows")
	}
}

// CI builds the release on every pull request so that the release workflow
// has nothing new to try on the day of a tag. That holds only while both
// run the same GoReleaser.
func TestWorkflowsBuildTheReleaseWithOneGoReleaser(t *testing.T) {
	exact := regexp.MustCompile(`^v\d+\.\d+\.\d+$`)
	versions := map[string][]string{}
	for _, path := range workflowPaths(t) {
		var workflow workflowFile
		readYAML(t, path, &workflow)
		for jobName, job := range workflow.Jobs {
			for _, step := range job.Steps {
				if !strings.HasPrefix(step.Uses, "goreleaser/goreleaser-action@") {
					continue
				}
				version, _ := step.With["version"].(string)
				where := filepath.Base(path) + " " + jobName
				if !exact.MatchString(version) {
					t.Errorf("%s: GoReleaser's version is %q; name one exact version (v1.2.3), not a range or latest", where, version)
					continue
				}
				versions[version] = append(versions[version], where)
			}
		}
	}
	if len(versions) != 1 {
		t.Errorf("the workflows build with more than one GoReleaser, or none: %v", versions)
	}
	for _, where := range versions {
		ci, release := false, false
		for _, job := range where {
			ci = ci || strings.HasPrefix(job, "ci.yml ")
			release = release || strings.HasPrefix(job, "release.yml ")
		}
		if !ci || !release {
			t.Errorf("both ci.yml and release.yml should run GoReleaser, got %v", where)
		}
	}
}

func TestPinnedUsesPattern(t *testing.T) {
	cases := []struct {
		line string
		ok   bool
	}{
		{"      - uses: actions/checkout@fbc6f3992d24b796d5a048ff273f7fcc4a7b6c09 # v5.1.0", true},
		{"        uses: anchore/sbom-action/download-syft@e22c389904149dbc22b58101806040fa8d37a610 # v0.24.0", true},
		{"      - uses: actions/checkout@v5", false},
		{"      - uses: actions/checkout@fbc6f3992d24b796d5a048ff273f7fcc4a7b6c09", false},
		{"      - uses: actions/checkout@fbc6f39 # v5.1.0", false},
		{"        uses: pypa/gh-action-pypi-publish@release/v1", false},
		{"      - uses: actions/checkout@main # v5.1.0", false},
	}
	for _, tc := range cases {
		if got := pinnedUses.MatchString(tc.line); got != tc.ok {
			t.Errorf("pinnedUses.MatchString(%q) = %v, want %v", tc.line, got, tc.ok)
		}
	}
}
