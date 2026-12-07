package sources

import (
	"context"
	"sort"
	"strings"
)

// ConvertedLineEndings lists the files among paths that git checked out
// with CRLF line endings although the repository stores them with LF and
// no .gitattributes asks for CRLF. That is this machine's own
// core.autocrlf at work (the Git for Windows default), and it makes the
// files hash differently here than the same commit does anywhere else.
// paths are relative to checkout, with forward slashes. Clones csaw makes
// turn the conversion off; this is for directories csaw did not clone.
func (m Manager) ConvertedLineEndings(ctx context.Context, checkout string, paths []string) []string {
	if len(paths) == 0 {
		return nil
	}
	out, err := m.Git.Run(ctx, checkout, "ls-files", "--eol", "-z")
	if err != nil {
		return nil
	}
	wanted := make(map[string]bool, len(paths))
	for _, path := range paths {
		wanted[path] = true
	}
	var converted []string
	// Each record is "i/<index> w/<worktree> attr/<attributes>\t<path>".
	for _, record := range strings.Split(out, "\x00") {
		info, path, ok := strings.Cut(record, "\t")
		if !ok || !wanted[path] {
			continue
		}
		fields := strings.Fields(info)
		if len(fields) < 2 || fields[0] != "i/lf" || fields[1] != "w/crlf" {
			continue
		}
		if strings.Contains(info, "eol=crlf") {
			// The repository asks for CRLF, so every machine gets it.
			continue
		}
		converted = append(converted, path)
	}
	sort.Strings(converted)
	return converted
}
