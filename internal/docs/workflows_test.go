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

// The PyPI job builds its wheels with two tools no action brings: uv, which
// the setup action installs at whatever version it is told, and go-to-wheel,
// which uv fetches from PyPI. Left unnamed, both are the newest on the day
// of a release, in the job that publishes under csaw's name. CI builds the
// wheels on every push, which stands in for the release only while both
// use the same versions.
var wheelBuild = regexp.MustCompile(`^uv run --with go-to-wheel==(\d+(?:\.\d+)+) python scripts/build-pypi-wheels\.py "[^"]+"$`)

func TestWorkflowsBuildTheWheelsWithOneUvAndOneGoToWheel(t *testing.T) {
	exact := regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	uv := map[string][]string{}
	goToWheel := map[string][]string{}
	for _, path := range workflowPaths(t) {
		var workflow workflowFile
		readYAML(t, path, &workflow)
		for jobName, job := range workflow.Jobs {
			where := filepath.Base(path) + " " + jobName
			for _, step := range job.Steps {
				if strings.HasPrefix(step.Uses, "astral-sh/setup-uv@") {
					version, _ := step.With["version"].(string)
					if !exact.MatchString(version) {
						t.Errorf("%s: uv's version is %q; name one exact version (1.2.3)", where, version)
					} else {
						uv[version] = append(uv[version], where)
					}
					if cache, ok := step.With["enable-cache"].(bool); !ok || cache {
						t.Errorf("%s: setup-uv must have enable-cache: false, so that nothing an earlier run left goes into the wheels", where)
					}
				}
				for _, line := range strings.Split(step.Run, "\n") {
					line = strings.TrimSpace(line)
					if !strings.Contains(line, "uv ") && !strings.Contains(line, "build-pypi-wheels") {
						continue
					}
					match := wheelBuild.FindStringSubmatch(line)
					if match == nil {
						t.Errorf("%s: %q is not the wheel build with go-to-wheel at an exact version (uv run --with go-to-wheel==1.2 python scripts/build-pypi-wheels.py \"<version>\")", where, line)
						continue
					}
					goToWheel[match[1]] = append(goToWheel[match[1]], where)
				}
			}
		}
	}
	for tool, versions := range map[string]map[string][]string{"uv": uv, "go-to-wheel": goToWheel} {
		if len(versions) != 1 {
			t.Errorf("the workflows use more than one %s, or none: %v", tool, versions)
		}
		for _, where := range versions {
			ci, release := false, false
			for _, job := range where {
				ci = ci || strings.HasPrefix(job, "ci.yml ")
				release = release || strings.HasPrefix(job, "release.yml ")
			}
			if !ci || !release {
				t.Errorf("both ci.yml and release.yml should build the wheels with %s, got %v", tool, where)
			}
		}
	}
}

// A release's bytes must not depend on what an earlier run left behind.
// setup-go restores Go's module and build caches unless told not to, and
// Go keeps in the module cache the version it worked out for a commit: a
// cache saved by a build of that commit before it was tagged makes the
// build at the tag stamp the untagged version, and the binary differs from
// the one anybody else builds from the tag. So every job that builds what
// a release publishes, and the CI job that rehearses it, starts with none.
func TestReleaseBuildsStartWithNoGoCache(t *testing.T) {
	checked := map[string]bool{}
	for _, path := range workflowPaths(t) {
		var workflow workflowFile
		readYAML(t, path, &workflow)
		for jobName, job := range workflow.Jobs {
			where := filepath.Base(path) + " " + jobName
			if filepath.Base(path) == "ci.yml" && jobName != "release-build" {
				continue
			}
			for _, step := range job.Steps {
				if !strings.HasPrefix(step.Uses, "actions/setup-go@") {
					continue
				}
				checked[where] = true
				if cache, ok := step.With["cache"].(bool); !ok || cache {
					t.Errorf("%s: setup-go must have cache: false, so that a Go cache from an earlier run cannot change the bytes of a release", where)
				}
			}
		}
	}
	for _, want := range []string{"release.yml release", "release.yml pypi", "ci.yml release-build"} {
		if !checked[want] {
			t.Errorf("%s has no setup-go step to check; if the job moved, move this test with it", want)
		}
	}
}

func TestWheelBuildPattern(t *testing.T) {
	cases := []struct {
		line string
		ok   bool
	}{
		{`uv run --with go-to-wheel==0.2 python scripts/build-pypi-wheels.py "${{ steps.version.outputs.version }}"`, true},
		{`uv run --with go-to-wheel==0.2 python scripts/build-pypi-wheels.py "$(jq -r .version dist/metadata.json)"`, true},
		{`uv run --with go-to-wheel==1.4.2 python scripts/build-pypi-wheels.py "1.0.0"`, true},
		{`uv run --with go-to-wheel python scripts/build-pypi-wheels.py "1.0.0"`, false},
		{`uv run --with go-to-wheel>=0.2 python scripts/build-pypi-wheels.py "1.0.0"`, false},
		{`uv run --with go-to-wheel==0.2 --with requests python scripts/build-pypi-wheels.py "1.0.0"`, false},
		{`uvx go-to-wheel . --name csaw`, false},
		{`pip install go-to-wheel && python scripts/build-pypi-wheels.py "1.0.0"`, false},
	}
	for _, tc := range cases {
		if got := wheelBuild.MatchString(tc.line); got != tc.ok {
			t.Errorf("wheelBuild.MatchString(%q) = %v, want %v", tc.line, got, tc.ok)
		}
	}
}

// A step that runs tests by name passes when the name matches nothing: go
// test says there were no tests to run and exits 0. So a test that CI runs
// by name has to exist under that name.
func TestWorkflowsRunTestsThatExist(t *testing.T) {
	byName := regexp.MustCompile(`go test\b.* -run '([^']+)' (\./\S+)`)
	declared := regexp.MustCompile(`(?m)^func (Test\w+)\(`)
	found := 0
	for _, path := range workflowPaths(t) {
		var workflow workflowFile
		readYAML(t, path, &workflow)
		for jobName, job := range workflow.Jobs {
			for _, step := range job.Steps {
				for _, match := range byName.FindAllStringSubmatch(step.Run, -1) {
					found++
					where := filepath.Base(path) + " " + jobName
					pattern, err := regexp.Compile(match[1])
					if err != nil {
						t.Errorf("%s: -run '%s' is not a pattern: %v", where, match[1], err)
						continue
					}
					files, err := filepath.Glob(filepath.Join(repoRoot(t), filepath.FromSlash(match[2]), "*_test.go"))
					if err != nil || len(files) == 0 {
						t.Errorf("%s: -run '%s' names %s, which has no tests (err %v)", where, match[1], match[2], err)
						continue
					}
					matched := false
					for _, file := range files {
						data, err := os.ReadFile(file)
						if err != nil {
							t.Fatalf("read %s: %v", file, err)
						}
						for _, name := range declared.FindAllStringSubmatch(string(data), -1) {
							matched = matched || pattern.MatchString(name[1])
						}
					}
					if !matched {
						t.Errorf("%s: -run '%s' matches no test in %s, so the step would pass having run nothing", where, match[1], match[2])
					}
				}
			}
		}
	}
	if found == 0 {
		t.Fatal("found no step that runs tests by name; the test is not reading the workflows")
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
