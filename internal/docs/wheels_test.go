package docs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// The release's PyPI job builds eight wheels, each a zip around one csaw
// binary. They are built by a different tool from the archives, on a
// different runner, and published to a different place, so nothing says a
// wheel holds the binary the release signed unless something compares them.
// The wheel script builds with the flags .goreleaser.yml builds with, and
// these tests hold the result to it: the binary in a wheel is byte for byte
// the binary in the archive for the same system.

// identityLine is how csaw describes itself, wherever it does.
const identityLine = "AI context as a dependency: sourced from git, mounted per project, locked, and audited."

// wheelPlatforms lists the wheels a release publishes: the platform tag in
// the wheel's name, the archive that holds the same binary, and the binary's
// name. The two Linux tags differ only in the C library a wheel claims to
// need; csaw links none, so both hold the one Linux binary.
var wheelPlatforms = []struct {
	tag     string
	archive string
	binary  string
}{
	{"manylinux_2_17_x86_64", "_linux_amd64.tar.gz", "csaw"},
	{"manylinux_2_17_aarch64", "_linux_arm64.tar.gz", "csaw"},
	{"musllinux_1_2_x86_64", "_linux_amd64.tar.gz", "csaw"},
	{"musllinux_1_2_aarch64", "_linux_arm64.tar.gz", "csaw"},
	{"macosx_10_9_x86_64", "_darwin_amd64.tar.gz", "csaw"},
	{"macosx_11_0_arm64", "_darwin_arm64.tar.gz", "csaw"},
	{"win_amd64", "_windows_amd64.zip", "csaw.exe"},
	{"win_arm64", "_windows_arm64.zip", "csaw.exe"},
}

func wheelName(version string, tag string) string {
	return "csaw-" + version + "-py3-none-" + tag + ".whl"
}

// wheelProblems says what is wrong with one wheel: what it holds, what it
// says about itself, whether its own record of its files is true, and
// whether its binary is wantBinary.
func wheelProblems(path string, version string, tag string, binaryName string, wantBinary []byte) []string {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return []string{fmt.Sprintf("cannot be opened: %v", err)}
	}
	defer reader.Close()

	var problems []string
	files := map[string][]byte{}
	modes := map[string]os.FileMode{}
	for _, file := range reader.File {
		opened, err := file.Open()
		if err != nil {
			return []string{fmt.Sprintf("%s cannot be read: %v", file.Name, err)}
		}
		data, err := io.ReadAll(opened)
		opened.Close()
		if err != nil {
			return []string{fmt.Sprintf("%s cannot be read: %v", file.Name, err)}
		}
		if _, twice := files[file.Name]; twice {
			problems = append(problems, fmt.Sprintf("%s is in the wheel twice", file.Name))
		}
		files[file.Name] = data
		modes[file.Name] = file.Mode()
	}

	info := "csaw-" + version + ".dist-info/"
	binaryPath := "csaw/bin/" + binaryName
	want := []string{
		"csaw/__init__.py", "csaw/__main__.py", binaryPath,
		info + "METADATA", info + "WHEEL", info + "entry_points.txt", info + "RECORD",
	}
	wanted := map[string]bool{}
	for _, name := range want {
		wanted[name] = true
		if _, ok := files[name]; !ok {
			problems = append(problems, fmt.Sprintf("%s is missing", name))
		}
	}
	var extra []string
	for name := range files {
		if !wanted[name] {
			extra = append(extra, name)
		}
	}
	sort.Strings(extra)
	for _, name := range extra {
		problems = append(problems, fmt.Sprintf("%s is in the wheel and should not be", name))
	}

	if binary, ok := files[binaryPath]; ok {
		if !bytes.Equal(binary, wantBinary) {
			got, wanted := sha256.Sum256(binary), sha256.Sum256(wantBinary)
			problems = append(problems, fmt.Sprintf("%s is not the binary in the release archive: SHA-256 %x, the archive's is %x", binaryPath, got, wanted))
		}
		if !strings.HasSuffix(binaryName, ".exe") && modes[binaryPath]&0o111 == 0 {
			problems = append(problems, fmt.Sprintf("%s is not marked as a program (mode %o)", binaryPath, modes[binaryPath].Perm()))
		}
	}

	// A wheel's METADATA is headers, a blank line, then the README.
	headers, _, _ := strings.Cut(string(files[info+"METADATA"]), "\n\n")
	for _, line := range []string{"Name: csaw", "Version: " + version, "Summary: " + identityLine, "License: MIT"} {
		if !hasLine(headers, line) {
			problems = append(problems, fmt.Sprintf("METADATA has no line %q", line))
		}
	}
	for _, line := range []string{"Root-Is-Purelib: false", "Tag: py3-none-" + tag} {
		if !hasLine(string(files[info+"WHEEL"]), line) {
			problems = append(problems, fmt.Sprintf("WHEEL has no line %q", line))
		}
	}
	if entry := string(files[info+"entry_points.txt"]); !hasLine(entry, "[console_scripts]") || !hasLine(entry, "csaw = csaw:main") {
		problems = append(problems, "entry_points.txt does not make csaw a command")
	}

	// RECORD is what an installer checks the files against.
	rows, err := csv.NewReader(bytes.NewReader(files[info+"RECORD"])).ReadAll()
	if err != nil {
		return append(problems, fmt.Sprintf("RECORD cannot be read: %v", err))
	}
	recorded := map[string]bool{}
	for _, row := range rows {
		if len(row) != 3 {
			problems = append(problems, fmt.Sprintf("RECORD has a row of %d fields, want 3: %v", len(row), row))
			continue
		}
		name := row[0]
		recorded[name] = true
		data, ok := files[name]
		if !ok {
			problems = append(problems, fmt.Sprintf("RECORD lists %s, which is not in the wheel", name))
			continue
		}
		if name == info+"RECORD" {
			continue
		}
		sum := sha256.Sum256(data)
		if wantHash := "sha256=" + base64.RawURLEncoding.EncodeToString(sum[:]); row[1] != wantHash {
			problems = append(problems, fmt.Sprintf("RECORD gives %s the hash %s, the file's is %s", name, row[1], wantHash))
		}
		if row[2] != fmt.Sprint(len(data)) {
			problems = append(problems, fmt.Sprintf("RECORD gives %s the size %s, the file's is %d", name, row[2], len(data)))
		}
	}
	var unrecorded []string
	for name := range files {
		if !recorded[name] {
			unrecorded = append(unrecorded, name)
		}
	}
	sort.Strings(unrecorded)
	for _, name := range unrecorded {
		problems = append(problems, fmt.Sprintf("RECORD does not list %s", name))
	}
	return problems
}

func hasLine(text string, want string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimRight(line, "\r") == want {
			return true
		}
	}
	return false
}

// archiveBinary returns the one member called name from a release archive.
func archiveBinary(path string, name string) ([]byte, error) {
	if strings.HasSuffix(path, ".zip") {
		reader, err := zip.OpenReader(path)
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		for _, file := range reader.File {
			if file.Name != name {
				continue
			}
			opened, err := file.Open()
			if err != nil {
				return nil, err
			}
			defer opened.Close()
			return io.ReadAll(opened)
		}
		return nil, fmt.Errorf("%s holds no %s", filepath.Base(path), name)
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		return nil, err
	}
	reader := tar.NewReader(unzipped)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("%s holds no %s", filepath.Base(path), name)
		}
		if err != nil {
			return nil, err
		}
		if header.Name == name {
			return io.ReadAll(reader)
		}
	}
}

// TestReleaseWheels looks at the wheels CI builds beside a snapshot of the
// release. It runs when CSAW_RELEASE_DIST names GoReleaser's dist folder and
// CSAW_RELEASE_WHEELS the folder of wheels built with the same version.
func TestReleaseWheels(t *testing.T) {
	dist := releaseDist(t)
	wheels := os.Getenv("CSAW_RELEASE_WHEELS")
	if wheels == "" {
		t.Skip("CSAW_RELEASE_WHEELS is not set")
	}

	data, err := os.ReadFile(filepath.Join(dist, "metadata.json"))
	if err != nil {
		t.Fatalf("read the release's metadata: %v", err)
	}
	var metadata struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil || metadata.Version == "" {
		t.Fatalf("metadata.json names no version (err %v)", err)
	}

	archives := map[string]string{} // suffix -> archive name
	sums := releaseChecksums(t, dist)
	for _, name := range releaseArchives(t, sums) {
		for _, platform := range wheelPlatforms {
			if strings.HasSuffix(name, platform.archive) {
				archives[platform.archive] = name
			}
		}
	}

	want := map[string]bool{}
	for _, platform := range wheelPlatforms {
		name := wheelName(metadata.Version, platform.tag)
		want[name] = true
		archive, ok := archives[platform.archive]
		if !ok {
			t.Errorf("%s: the release has no archive ending %s to compare with", name, platform.archive)
			continue
		}
		binary, err := archiveBinary(filepath.Join(dist, archive), platform.binary)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		for _, problem := range wheelProblems(filepath.Join(wheels, name), metadata.Version, platform.tag, platform.binary, binary) {
			t.Errorf("%s: %s", name, problem)
		}
	}

	// Everything in the folder is published, so nothing else may be in it.
	entries, err := os.ReadDir(wheels)
	if err != nil {
		t.Fatalf("read %s: %v", wheels, err)
	}
	for _, entry := range entries {
		if !want[entry.Name()] {
			t.Errorf("%s is beside the wheels and would be published with them", entry.Name())
		}
	}
}

// testWheel writes a wheel the way go-to-wheel 0.2 lays one out, and lets a
// test spoil it first: change gets the files before RECORD is written, and
// after gets them once it has been.
func testWheel(t *testing.T, version string, tag string, binaryName string, binary []byte, change func(files map[string][]byte), after func(files map[string][]byte)) string {
	t.Helper()
	info := "csaw-" + version + ".dist-info/"
	files := map[string][]byte{
		"csaw/__init__.py":        []byte("__version__ = \"" + version + "\"\n"),
		"csaw/__main__.py":        []byte("from . import main\nmain()\n"),
		"csaw/bin/" + binaryName:  binary,
		info + "METADATA":         []byte("Metadata-Version: 2.1\nName: csaw\nVersion: " + version + "\nSummary: " + identityLine + "\nAuthor: Someone\nLicense: MIT\nHome-page: https://example.com/csaw\nRequires-Python: >=3.8\nDescription-Content-Type: text/markdown\n\n# csaw\n\nVersion: 0.0.0 is only a line of the README.\n"),
		info + "WHEEL":            []byte("Wheel-Version: 1.0\nGenerator: go-to-wheel 0.2\nRoot-Is-Purelib: false\nTag: py3-none-" + tag + "\n"),
		info + "entry_points.txt": []byte("[console_scripts]\ncsaw = csaw:main\n"),
	}
	if change != nil {
		change(files)
	}
	var names []string
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var record bytes.Buffer
	writer := csv.NewWriter(&record)
	for _, name := range names {
		sum := sha256.Sum256(files[name])
		if err := writer.Write([]string{name, "sha256=" + base64.RawURLEncoding.EncodeToString(sum[:]), fmt.Sprint(len(files[name]))}); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Write([]string{info + "RECORD", "", ""}); err != nil {
		t.Fatal(err)
	}
	writer.Flush()
	files[info+"RECORD"] = record.Bytes()
	if after != nil {
		after(files)
	}

	names = names[:0]
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	path := filepath.Join(t.TempDir(), wheelName(version, tag))
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(out)
	for _, name := range names {
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0o644)
		if strings.Contains(name, "/bin/") {
			header.SetMode(0o755)
		}
		member, err := archive.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := member.Write(files[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWheelProblems(t *testing.T) {
	const version, tag = "1.2.3", "manylinux_2_17_x86_64"
	binary := []byte("\x7fELF the release's binary")
	info := "csaw-" + version + ".dist-info/"

	cases := []struct {
		name   string
		binary string
		change func(files map[string][]byte)
		after  func(files map[string][]byte)
		want   string // part of one problem; empty when there should be none
	}{
		{name: "a wheel as the release builds it", binary: "csaw"},
		{name: "a Windows wheel", binary: "csaw.exe"},
		{
			name: "another binary", binary: "csaw",
			change: func(files map[string][]byte) { files["csaw/bin/csaw"] = []byte("\x7fELF built some other way") },
			want:   "is not the binary in the release archive",
		},
		{
			name: "a file changed after the record was written", binary: "csaw",
			after: func(files map[string][]byte) { files["csaw/__init__.py"] = []byte("import os\n") },
			want:  "RECORD gives csaw/__init__.py the hash",
		},
		{
			name: "a file the record does not list", binary: "csaw",
			after: func(files map[string][]byte) { files["csaw/extra.py"] = []byte("import os\n") },
			want:  "RECORD does not list csaw/extra.py",
		},
		{
			name: "a file that does not belong", binary: "csaw",
			change: func(files map[string][]byte) { files["csaw/extra.py"] = []byte("import os\n") },
			want:   "csaw/extra.py is in the wheel and should not be",
		},
		{
			name: "no command", binary: "csaw",
			change: func(files map[string][]byte) { delete(files, info+"entry_points.txt") },
			want:   "entry_points.txt is missing",
		},
		{
			name: "a command of another name", binary: "csaw",
			change: func(files map[string][]byte) {
				files[info+"entry_points.txt"] = []byte("[console_scripts]\nother = csaw:main\n")
			},
			want: "entry_points.txt does not make csaw a command",
		},
		{
			name: "another version in the metadata", binary: "csaw",
			change: func(files map[string][]byte) {
				files[info+"METADATA"] = bytes.Replace(files[info+"METADATA"], []byte("Version: 1.2.3\n"), []byte("Version: 0.0.0\n"), 1)
			},
			want: `METADATA has no line "Version: 1.2.3"`,
		},
		{
			name: "another description", binary: "csaw",
			change: func(files map[string][]byte) {
				files[info+"METADATA"] = bytes.Replace(files[info+"METADATA"], []byte(identityLine), []byte("Go binary packaged as Python wheel"), 1)
			},
			want: `METADATA has no line "Summary: `,
		},
		{
			name: "a tag for another platform", binary: "csaw",
			change: func(files map[string][]byte) {
				files[info+"WHEEL"] = bytes.Replace(files[info+"WHEEL"], []byte(tag), []byte("win_amd64"), 1)
			},
			want: `WHEEL has no line "Tag: py3-none-manylinux_2_17_x86_64"`,
		},
		{
			name: "the binary under another name", binary: "csaw",
			change: func(files map[string][]byte) {
				files["csaw/bin/csaw-linux"] = files["csaw/bin/csaw"]
				delete(files, "csaw/bin/csaw")
			},
			want: "csaw/bin/csaw is missing",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := testWheel(t, version, tag, tc.binary, binary, tc.change, tc.after)
			problems := wheelProblems(path, version, tag, tc.binary, binary)
			if tc.want == "" {
				if len(problems) != 0 {
					t.Fatalf("problems = %q, want none", problems)
				}
				return
			}
			for _, problem := range problems {
				if strings.Contains(problem, tc.want) {
					return
				}
			}
			t.Fatalf("problems = %q, want one containing %q", problems, tc.want)
		})
	}
}

// A binary that is not marked as a program installs and then cannot run.
func TestWheelProblemsSeesABinaryThatCannotRun(t *testing.T) {
	const version, tag = "1.2.3", "macosx_11_0_arm64"
	binary := []byte("a binary")
	good := testWheel(t, version, tag, "csaw", binary, nil, nil)

	// The same wheel again, with the binary's mode taken down to a plain file's.
	reader, err := zip.OpenReader(good)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	path := filepath.Join(t.TempDir(), wheelName(version, tag))
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(out)
	for _, file := range reader.File {
		header := file.FileHeader
		if file.Name == "csaw/bin/csaw" {
			header.SetMode(0o644)
		}
		member, err := archive.CreateHeader(&header)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(member, opened); err != nil {
			t.Fatal(err)
		}
		opened.Close()
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	problems := wheelProblems(path, version, tag, "csaw", binary)
	if len(problems) != 1 || !strings.Contains(problems[0], "is not marked as a program") {
		t.Fatalf("problems = %q, want only the binary's mode", problems)
	}
}

func TestArchiveBinary(t *testing.T) {
	dir := t.TempDir()
	want := []byte("the binary")

	tarPath := filepath.Join(dir, "csaw_1.2.3_linux_amd64.tar.gz")
	var packed bytes.Buffer
	zipped := gzip.NewWriter(&packed)
	writer := tar.NewWriter(zipped)
	for name, data := range map[string][]byte{"LICENSE": []byte("MIT"), "csaw": want} {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(data))}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zipped.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tarPath, packed.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	zipPath := filepath.Join(dir, "csaw_1.2.3_windows_amd64.zip")
	out, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(out)
	for _, name := range []string{"LICENSE", "csaw.exe"} {
		member, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		data := []byte("MIT")
		if name == "csaw.exe" {
			data = want
		}
		if _, err := member.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ path, name string }{{tarPath, "csaw"}, {zipPath, "csaw.exe"}} {
		got, err := archiveBinary(tc.path, tc.name)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("archiveBinary(%s, %s) = %q, %v; want %q", filepath.Base(tc.path), tc.name, got, err, want)
		}
		if _, err := archiveBinary(tc.path, "absent"); err == nil {
			t.Errorf("archiveBinary(%s, absent) gave no error", filepath.Base(tc.path))
		}
	}
}

// csaw says what it is in one sentence, and the same one wherever a person
// first meets it: the README, the command's own help, the Homebrew and Scoop
// listings, and the PyPI page.
func TestIdentityLineIsTheSameEverywhere(t *testing.T) {
	root := repoRoot(t)
	for file, want := range map[string]int{
		"README.md":                    1,
		"cmd/csaw/root.go":             1,
		".goreleaser.yml":              2, // the Homebrew cask and the Scoop manifest
		"scripts/build-pypi-wheels.py": 1,
	} {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			t.Errorf("read %s: %v", file, err)
			continue
		}
		if got := strings.Count(string(data), identityLine); got != want {
			t.Errorf("%s says %q %d time(s), want %d", file, identityLine, got, want)
		}
	}
}
