package main

import (
	"os"
	"path/filepath"
	"regexp"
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

// flagLine matches one line of a command's flag help: an optional short
// name, then the long one. Hidden flags are not in that help.
var flagLine = regexp.MustCompile(`(?m)^\s+(?:-(\w), )?--([a-z0-9-]+)`)

// The same for flags: each flag a command takes is named in the reference,
// by its long name or, where the reference uses the short one, by that.
func TestEveryFlagIsInTheReference(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference.md"))
	if err != nil {
		t.Fatal(err)
	}
	reference := string(content)

	var missing []string
	check := func(command string, usages string) {
		for _, match := range flagLine.FindAllStringSubmatch(usages, -1) {
			short, long := match[1], match[2]
			if long == "help" || strings.Contains(reference, "--"+long) {
				continue
			}
			if short != "" && strings.Contains(reference, "`-"+short+" ") {
				continue
			}
			missing = append(missing, command+" --"+long)
		}
	}
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, sub := range cmd.Commands() {
			if sub.Hidden || sub.Name() == "help" || sub.Name() == "completion" {
				continue
			}
			check(sub.CommandPath(), sub.LocalFlags().FlagUsages())
			walk(sub)
		}
	}
	root := newRootCommand()
	walk(root)
	check("csaw", root.PersistentFlags().FlagUsages())
	if len(missing) > 0 {
		t.Fatalf("docs/reference.md does not name:\n  %s", strings.Join(missing, "\n  "))
	}
}

// The test above is only worth having if it can fail.
func TestFlagLineReadsFlagHelp(t *testing.T) {
	usages := "  -m, --message string   commit message\n      --skip-conflicts   leave files in the way\n"
	var got []string
	for _, match := range flagLine.FindAllStringSubmatch(usages, -1) {
		got = append(got, match[1]+"/"+match[2])
	}
	if strings.Join(got, " ") != "m/message /skip-conflicts" {
		t.Fatalf("flagLine read %q", got)
	}
}
