package mcpmerge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// sourcePrefix and checksumPrefix begin the two comment lines under the
// start marker. The first names the source the servers came from. The
// second is the SHA-256 of every byte between its own line and the end
// marker, so csaw can tell a section it wrote from one that was edited
// since, on any machine and in any number of projects, with no record
// kept anywhere else.
const (
	sourcePrefix   = "# Source: "
	checksumPrefix = "# Checksum: sha256:"
)

// Section describes the csaw-managed section of a target file as it
// stands on disk.
type Section struct {
	Found bool
	// Start and End bound the section in the content it was found in.
	Start, End int
	// Source is the source the header names; empty when the header line
	// is gone.
	Source string
	// Servers are the names of the mcp_servers tables in the section,
	// sorted; nil when what is there no longer parses.
	Servers []string
	// Checked reports whether the section carries a checksum. One written
	// by an earlier csaw does not.
	Checked bool
	// Edited reports whether the section carries a checksum that what
	// follows it no longer matches: someone changed it by hand.
	Edited bool
}

// InspectSection finds the csaw-managed section in content and says what
// it holds. It returns the error FindManagedSection does when the start
// marker has no end.
func InspectSection(content []byte, target MergeTarget) (Section, error) {
	start, end, found, err := FindManagedSection(content, target)
	if err != nil || !found {
		return Section{}, err
	}
	section := Section{Found: true, Start: start, End: end}
	text := content[start:end]

	rest := text
	for len(rest) > 0 {
		line := rest
		if newline := bytes.IndexByte(rest, '\n'); newline >= 0 {
			line, rest = rest[:newline], rest[newline+1:]
		} else {
			rest = nil
		}
		switch {
		case bytes.HasPrefix(line, []byte(sourcePrefix)) && section.Source == "":
			name := string(line[len(sourcePrefix):])
			if cut := strings.Index(name, " "); cut >= 0 {
				name = name[:cut]
			}
			section.Source = name
		case bytes.HasPrefix(line, []byte(checksumPrefix)) && !section.Checked:
			section.Checked = true
			body := rest
			if marker := bytes.LastIndex(body, []byte(target.EndMarker)); marker >= 0 {
				body = body[:marker]
			}
			sum := sha256.Sum256(body)
			section.Edited = hex.EncodeToString(sum[:]) != strings.TrimSpace(string(line[len(checksumPrefix):]))
		}
	}

	if target.Format == FormatTOML {
		var parsed map[string]interface{}
		if err := toml.Unmarshal(text, &parsed); err == nil {
			if servers, ok := parsed["mcp_servers"].(map[string]interface{}); ok {
				for name := range servers {
					section.Servers = append(section.Servers, name)
				}
				sort.Strings(section.Servers)
			}
		}
	}
	return section, nil
}

// FindManagedSection locates an existing csaw-managed section in target file
// content. The section bytes start at the StartMarker line and end after
// the EndMarker line's trailing newline — separator whitespace before or
// after the section is NOT included (callers handle that separately).
//
// Returns (0, 0, false, nil) when no markers are present. Returns an
// error if a start marker is found but no end marker — the file has been
// corrupted (user edited the markers); caller should refuse to overwrite.
//
// The strict "section is markers-only" definition is load-bearing: the
// manifest's SHA is computed on the same byte range, so Render → Write →
// Find → SHA must round-trip exactly.
func FindManagedSection(content []byte, target MergeTarget) (start, end int, found bool, err error) {
	startBytes := []byte(target.StartMarker)
	endBytes := []byte(target.EndMarker)

	startIdx := bytes.Index(content, startBytes)
	if startIdx < 0 {
		return 0, 0, false, nil
	}

	// Find the end marker after the start marker.
	endIdx := bytes.Index(content[startIdx:], endBytes)
	if endIdx < 0 {
		return 0, 0, false, fmt.Errorf("found start marker but no matching end marker — target file may have been corrupted; refusing to write")
	}
	endIdx += startIdx

	// Extend `end` to include the end-marker line's trailing newline if present.
	endLineEnd := endIdx + len(endBytes)
	if endLineEnd < len(content) && content[endLineEnd] == '\n' {
		endLineEnd++
	}

	return startIdx, endLineEnd, true, nil
}

// RenderManagedSection produces the bounded-section text to write into a
// target file. Each MCP server's RawTOML is included verbatim (preserving
// source-author formatting and comments), separated by blank lines. The
// section is prefixed by a leading blank line for visual separation from
// preceding user content.
//
// Output shape:
//
//	<blank line>
//	# === csaw managed start ... ===
//	# Source: <source> · <count> server(s) · ...
//	# Checksum: sha256:<of everything from the next line to the end marker>
//
//	[mcp_servers.<name1>]
//	... server 1 body ...
//
//	[mcp_servers.<name2>]
//	... server 2 body ...
//
//	# === csaw managed end ===
func RenderManagedSection(servers []MCPServer, target MergeTarget, sourceName string) []byte {
	var b strings.Builder
	b.WriteString(target.StartMarker)
	b.WriteByte('\n')
	b.WriteString(fmt.Sprintf("%s%s · %d server(s) · regenerate: csaw mcp sync %s --apply · remove: csaw mcp sync %s --remove\n",
		sourcePrefix, sourceName, len(servers), target.Name, target.Name))

	var body strings.Builder
	body.WriteByte('\n')
	for i, s := range servers {
		body.WriteString(s.RawTOML)
		// RawTOML already ends with \n; add a blank separator line between
		// servers (but not after the last).
		if i < len(servers)-1 {
			body.WriteByte('\n')
		}
	}
	sum := sha256.Sum256([]byte(body.String()))
	b.WriteString(checksumPrefix + hex.EncodeToString(sum[:]) + "\n")
	b.WriteString(body.String())

	b.WriteString(target.EndMarker)
	b.WriteByte('\n')
	return []byte(b.String())
}
