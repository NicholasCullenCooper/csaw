package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// The reference says it lists every command. This walks the commands csaw
// really has and looks each one up there, so a command added without its
// line in the reference fails here and not in front of a reader.
func TestEveryCommandIsInTheReference(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference.md"))
	if err != nil {
		t.Fatal(err)
	}
	reference := string(content)

	var missing []string
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, sub := range cmd.Commands() {
			if sub.Hidden || sub.Name() == "help" || sub.Name() == "completion" {
				continue
			}
			path := sub.CommandPath()
			// A command is in the reference when its name is written
			// there as code, followed by its arguments, a flag, or
			// nothing: "`csaw pin <source>@<ref>`", "`csaw check`".
			if !strings.Contains(reference, "`"+path+"`") && !strings.Contains(reference, "`"+path+" ") {
				missing = append(missing, path)
			}
			walk(sub)
		}
	}
	walk(newRootCommand())
	if len(missing) > 0 {
		t.Fatalf("docs/reference.md does not list:\n  %s", strings.Join(missing, "\n  "))
	}
}
