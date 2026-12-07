package docs

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

// The release workflow runs only when a tag is pushed, so a mistake in how
// its jobs fit together would first show on the day of a release. This test
// reads the workflow and the GoReleaser configuration and holds them to
// each other.

type workflowFile struct {
	Permissions map[string]string      `yaml:"permissions"`
	Jobs        map[string]workflowJob `yaml:"jobs"`
}

type workflowJob struct {
	Needs       yaml.Node         `yaml:"needs"`
	Permissions map[string]string `yaml:"permissions"`
	Outputs     map[string]string `yaml:"outputs"`
	Steps       []workflowStep    `yaml:"steps"`
}

type workflowStep struct {
	ID   string            `yaml:"id"`
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]any    `yaml:"with"`
	Env  map[string]string `yaml:"env"`
}

func (j workflowJob) needs(t *testing.T) []string {
	t.Helper()
	var one string
	if err := j.Needs.Decode(&one); err == nil && one != "" {
		return []string{one}
	}
	var many []string
	if err := j.Needs.Decode(&many); err != nil {
		t.Fatalf("needs is neither a name nor a list of names: %v", err)
	}
	return many
}

// stepUsing returns the position of the first step that uses the action,
// whatever its version, or -1.
func (j workflowJob) stepUsing(action string) int {
	for i, step := range j.Steps {
		if strings.HasPrefix(step.Uses, action+"@") {
			return i
		}
	}
	return -1
}

func readYAML(t *testing.T, path string, into any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if err := yaml.Unmarshal(data, into); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
}

func TestTheReleaseWorkflowAttestsTheChecksumsGoReleaserWrites(t *testing.T) {
	root := repoRoot(t)

	var config struct {
		Checksum struct {
			NameTemplate string `yaml:"name_template"`
		} `yaml:"checksum"`
		SBOMs []struct {
			Artifacts string `yaml:"artifacts"`
		} `yaml:"sboms"`
	}
	readYAML(t, filepath.Join(root, ".goreleaser.yml"), &config)
	if config.Checksum.NameTemplate != "checksums.txt" {
		t.Fatalf("GoReleaser writes its checksums to %q; the release workflow reads dist/checksums.txt", config.Checksum.NameTemplate)
	}
	if len(config.SBOMs) != 1 || config.SBOMs[0].Artifacts != "archive" {
		t.Fatalf("GoReleaser should write one SBOM per archive, got %+v", config.SBOMs)
	}

	var workflow workflowFile
	readYAML(t, filepath.Join(root, ".github", "workflows", "release.yml"), &workflow)

	if want := map[string]string{"contents": "read"}; !reflect.DeepEqual(workflow.Permissions, want) {
		t.Errorf("the workflow's own permissions = %v, want %v: each job asks for what it needs", workflow.Permissions, want)
	}

	release, ok := workflow.Jobs["release"]
	if !ok {
		t.Fatal("no release job")
	}
	if want := map[string]string{"contents": "write"}; !reflect.DeepEqual(release.Permissions, want) {
		t.Errorf("release job permissions = %v, want %v", release.Permissions, want)
	}
	syft, goreleaser := release.stepUsing("anchore/sbom-action/download-syft"), release.stepUsing("goreleaser/goreleaser-action")
	if syft < 0 || goreleaser < 0 || syft > goreleaser {
		t.Errorf("syft must be installed before GoReleaser runs (steps %d and %d)", syft, goreleaser)
	}
	if got, want := release.Outputs["checksums"], "${{ steps.checksums.outputs.base64 }}"; got != want {
		t.Errorf("release job output checksums = %q, want %q", got, want)
	}
	handed := false
	for i, step := range release.Steps {
		if step.ID != "checksums" {
			continue
		}
		handed = i > goreleaser &&
			strings.Contains(step.Run, "base64=") &&
			strings.Contains(step.Run, "dist/"+config.Checksum.NameTemplate) &&
			strings.Contains(step.Run, "$GITHUB_OUTPUT")
	}
	if !handed {
		t.Error("after GoReleaser, the release job needs a step with id checksums that writes base64=<dist/checksums.txt> to $GITHUB_OUTPUT")
	}

	attest, ok := workflow.Jobs["attest"]
	if !ok {
		t.Fatal("no attest job")
	}
	if got := attest.needs(t); !reflect.DeepEqual(got, []string{"release"}) {
		t.Errorf("attest job needs %v, want [release]", got)
	}
	if want := map[string]string{"id-token": "write", "attestations": "write"}; !reflect.DeepEqual(attest.Permissions, want) {
		t.Errorf("attest job permissions = %v, want %v", attest.Permissions, want)
	}
	at := attest.stepUsing("actions/attest")
	if at < 0 {
		t.Fatal("the attest job does not use actions/attest")
	}
	subject, _ := attest.Steps[at].With["subject-checksums"].(string)
	if subject == "" {
		t.Fatal("actions/attest is not given subject-checksums")
	}
	written := false
	for _, step := range attest.Steps[:at] {
		for name, value := range step.Env {
			if value == "${{ needs.release.outputs.checksums }}" &&
				strings.Contains(step.Run, "$"+name) &&
				strings.Contains(step.Run, "base64 -d > "+subject) {
				written = true
			}
		}
	}
	if !written {
		t.Errorf("before actions/attest, a step must decode needs.release.outputs.checksums into %s", subject)
	}

	// A failed attestation must not hold back the other channels.
	pypi, ok := workflow.Jobs["pypi"]
	if !ok {
		t.Fatal("no pypi job")
	}
	if got := pypi.needs(t); !reflect.DeepEqual(got, []string{"release"}) {
		t.Errorf("pypi job needs %v, want [release]", got)
	}
}

// The two tests below look at a release that GoReleaser has built. They run
// when CSAW_RELEASE_DIST names its dist folder, which CI sets after building
// a snapshot; otherwise they are skipped.

func releaseDist(t *testing.T) string {
	t.Helper()
	dir := os.Getenv("CSAW_RELEASE_DIST")
	if dir == "" {
		t.Skip("CSAW_RELEASE_DIST is not set")
	}
	return dir
}

// releaseChecksums reads checksums.txt: file name to SHA-256.
func releaseChecksums(t *testing.T, dist string) map[string]string {
	t.Helper()
	file, err := os.Open(filepath.Join(dist, "checksums.txt"))
	if err != nil {
		t.Fatalf("open checksums: %v", err)
	}
	defer file.Close()
	sums := map[string]string{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) != 2 {
			t.Fatalf("checksums.txt line %q is not a hash and a name", scanner.Text())
		}
		sums[fields[1]] = fields[0]
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("read checksums: %v", err)
	}
	return sums
}

// releaseArchives returns the archive for each system a release covers.
func releaseArchives(t *testing.T, sums map[string]string) []string {
	t.Helper()
	var archives []string
	for _, suffix := range []string{
		"_linux_amd64.tar.gz", "_linux_arm64.tar.gz",
		"_darwin_amd64.tar.gz", "_darwin_arm64.tar.gz",
		"_windows_amd64.zip", "_windows_arm64.zip",
	} {
		var found []string
		for name := range sums {
			if strings.HasPrefix(name, "csaw_") && strings.HasSuffix(name, suffix) {
				found = append(found, name)
			}
		}
		if len(found) != 1 {
			t.Fatalf("checksums.txt lists %d archives ending %s, want 1: %v", len(found), suffix, found)
		}
		archives = append(archives, found[0])
	}
	return archives
}

func TestReleaseBuildArchives(t *testing.T) {
	dist := releaseDist(t)
	sums := releaseChecksums(t, dist)
	archives := releaseArchives(t, sums)

	for name, want := range sums {
		data, err := os.ReadFile(filepath.Join(dist, name))
		if err != nil {
			t.Errorf("checksums.txt lists %s: %v", name, err)
			continue
		}
		sum := sha256.Sum256(data)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s has SHA-256 %s, checksums.txt says %s", name, got, want)
		}
	}

	// Nothing about the machine that built an archive goes into it: every
	// member carries the same time, and a tar names root as its owner.
	for _, name := range archives {
		path := filepath.Join(dist, name)
		var members []string
		var times []time.Time
		var binary []byte
		if strings.HasSuffix(name, ".zip") {
			reader, err := zip.OpenReader(path)
			if err != nil {
				t.Fatalf("open %s: %v", name, err)
			}
			for _, file := range reader.File {
				members = append(members, file.Name)
				times = append(times, file.Modified)
				if file.Name == "csaw.exe" {
					opened, err := file.Open()
					if err != nil {
						t.Fatalf("open %s in %s: %v", file.Name, name, err)
					}
					binary, err = io.ReadAll(opened)
					opened.Close()
					if err != nil {
						t.Fatalf("read %s in %s: %v", file.Name, name, err)
					}
				}
			}
			reader.Close()
			if want := []string{"LICENSE", "README.md", "csaw.exe"}; !reflect.DeepEqual(members, want) {
				t.Errorf("%s holds %v, want %v", name, members, want)
			}
		} else {
			file, err := os.Open(path)
			if err != nil {
				t.Fatalf("open %s: %v", name, err)
			}
			unzipped, err := gzip.NewReader(file)
			if err != nil {
				t.Fatalf("read %s: %v", name, err)
			}
			reader := tar.NewReader(unzipped)
			for {
				header, err := reader.Next()
				if errors.Is(err, io.EOF) {
					break
				}
				if err != nil {
					t.Fatalf("read %s: %v", name, err)
				}
				members = append(members, header.Name)
				times = append(times, header.ModTime)
				if header.Uname != "root" || header.Gname != "root" {
					t.Errorf("%s: %s belongs to %s:%s, want root:root", name, header.Name, header.Uname, header.Gname)
				}
				wantMode := int64(0o644)
				if header.Name == "csaw" {
					wantMode = 0o755
				}
				if header.Mode != wantMode {
					t.Errorf("%s: %s has mode %o, want %o", name, header.Name, header.Mode, wantMode)
				}
				if header.Name == "csaw" {
					if binary, err = io.ReadAll(reader); err != nil {
						t.Fatalf("read %s in %s: %v", header.Name, name, err)
					}
				}
			}
			file.Close()
			if want := []string{"LICENSE", "README.md", "csaw"}; !reflect.DeepEqual(members, want) {
				t.Errorf("%s holds %v, want %v", name, members, want)
			}
		}
		for i, at := range times {
			if !at.Equal(times[0]) {
				t.Errorf("%s: %s is dated %s and %s is dated %s; every member should carry the commit's time", name, members[i], at, members[0], times[0])
			}
		}

		// The binary says how it was built: with no path of the build
		// machine in it, and with no C code linked in.
		info, err := buildinfo.Read(bytes.NewReader(binary))
		if err != nil {
			t.Errorf("%s: the binary does not say how it was built: %v", name, err)
			continue
		}
		settings := map[string]string{}
		for _, setting := range info.Settings {
			settings[setting.Key] = setting.Value
		}
		if settings["-trimpath"] != "true" {
			t.Errorf("%s: the binary was built with -trimpath=%q, want true", name, settings["-trimpath"])
		}
		if settings["CGO_ENABLED"] != "0" {
			t.Errorf("%s: the binary was built with CGO_ENABLED=%q, want 0", name, settings["CGO_ENABLED"])
		}
	}
}

func TestReleaseBuildSBOMs(t *testing.T) {
	dist := releaseDist(t)
	sums := releaseChecksums(t, dist)

	for _, archive := range releaseArchives(t, sums) {
		name := archive + ".sbom.json"
		if _, listed := sums[name]; !listed {
			t.Errorf("checksums.txt does not list %s, so the release would not attest it", name)
			continue
		}
		data, err := os.ReadFile(filepath.Join(dist, name))
		if err != nil {
			t.Errorf("read %s: %v", name, err)
			continue
		}
		var sbom struct {
			SPDXVersion string `json:"spdxVersion"`
			Packages    []struct {
				Name string `json:"name"`
			} `json:"packages"`
		}
		if err := json.Unmarshal(data, &sbom); err != nil {
			t.Errorf("%s is not JSON: %v", name, err)
			continue
		}
		if !strings.HasPrefix(sbom.SPDXVersion, "SPDX-") {
			t.Errorf("%s has spdxVersion %q, want an SPDX document", name, sbom.SPDXVersion)
		}
		// A module csaw is built from must be in the list, or the SBOM
		// describes the archive without having looked inside the binary.
		found := false
		for _, pkg := range sbom.Packages {
			if pkg.Name == "github.com/spf13/cobra" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s lists %d packages and github.com/spf13/cobra is not one of them", name, len(sbom.Packages))
		}
	}
}
