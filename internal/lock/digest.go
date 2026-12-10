package lock

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// DigestPrefix starts every lock digest and names the hash.
const DigestPrefix = "sha256:"

// digested is what a lock's digest covers, in the order it is hashed. The
// field names are part of the digest and never change.
type digested struct {
	Format  string     `json:"format"`
	Tools   []string   `json:"tools"`
	Sources [][]string `json:"sources"`
	Entries [][]string `json:"entries"`
}

// Digest is one value that stands for everything a lock commits a project
// to: the tools, each source with its URL, ref and commit, and each file
// with its source, mode and content hash, in a fixed order. Two locks with
// the same digest mount the same files from the same commits.
//
// The timestamp, the writer, the profile names and the sizes are left out:
// none of them changes what is mounted. So a digest written down somewhere
// the project cannot write (a CI variable, an approval record) stays good
// until the mount itself changes.
func Digest(file File) string {
	doc := digested{Format: "csaw-lock-digest-1", Tools: sortedCopy(file.Tools), Sources: [][]string{}, Entries: [][]string{}}
	if doc.Tools == nil {
		doc.Tools = []string{}
	}
	for _, source := range file.Sources {
		doc.Sources = append(doc.Sources, []string{source.Name, source.Kind, source.URL, source.RefRequested, source.RefResolved})
	}
	sort.Slice(doc.Sources, func(i, j int) bool { return doc.Sources[i][0] < doc.Sources[j][0] })
	for _, entry := range file.Entries {
		doc.Entries = append(doc.Entries, []string{entry.Path, entry.Source, entry.SourcePath, entry.Mode, entry.ContentSHA256})
	}
	sort.Slice(doc.Entries, func(i, j int) bool { return doc.Entries[i][0] < doc.Entries[j][0] })

	// Marshal cannot fail for strings, and writes them the same way on
	// every machine.
	content, _ := json.Marshal(doc)
	sum := sha256.Sum256(content)
	return DigestPrefix + hex.EncodeToString(sum[:])
}

// ParseDigest reads a digest someone typed or pasted: with or without the
// "sha256:" in front, in either case. It returns the digest as Digest
// writes it.
func ParseDigest(value string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	trimmed = strings.TrimPrefix(trimmed, DigestPrefix)
	if len(trimmed) != sha256.Size*2 {
		return "", fmt.Errorf("%q is not a lock digest: a digest is sha256: followed by 64 hex digits, as csaw lock digest prints it", value)
	}
	if _, err := hex.DecodeString(trimmed); err != nil {
		return "", fmt.Errorf("%q is not a lock digest: a digest is sha256: followed by 64 hex digits, as csaw lock digest prints it", value)
	}
	return DigestPrefix + trimmed, nil
}
