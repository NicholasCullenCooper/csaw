package mount

import (
	"reflect"
	"testing"
)

func TestSplitToolNames(t *testing.T) {
	cases := []struct {
		name        string
		names       []string
		wantKnown   []string
		wantUnknown []string
	}{
		{name: "nothing"},
		{name: "the tools csaw mounts for", names: []string{"claude", "codex"}, wantKnown: []string{"claude", "codex"}},
		{name: "the order given is kept", names: []string{"codex", "claude"}, wantKnown: []string{"codex", "claude"}},
		{name: "a name v0.10.0 knew", names: []string{"claude", "cursor", "codex"}, wantKnown: []string{"claude", "codex"}, wantUnknown: []string{"cursor"}},
		{name: "spaces are no part of a name", names: []string{" claude", "codex ", "\tcursor"}, wantKnown: []string{"claude", "codex"}, wantUnknown: []string{"cursor"}},
		{name: "a repeat counts once", names: []string{"claude", "claude", " claude", "goose", "goose"}, wantKnown: []string{"claude"}, wantUnknown: []string{"goose"}},
		{name: "an empty name is passed by", names: []string{"", " ", "codex"}, wantKnown: []string{"codex"}},
		{name: "names are not folded to lower case", names: []string{"Claude"}, wantUnknown: []string{"Claude"}},
		// The neutral layout has a name in the lock, but it is not a tool
		// anyone can ask for.
		{name: "the fallback's name", names: []string{StandardFallback.Name}, wantUnknown: []string{StandardFallback.Name}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			known, unknown := SplitToolNames(tc.names)
			if !reflect.DeepEqual(known, tc.wantKnown) || !reflect.DeepEqual(unknown, tc.wantUnknown) {
				t.Fatalf("SplitToolNames(%q) = %q, %q; want %q, %q", tc.names, known, unknown, tc.wantKnown, tc.wantUnknown)
			}
		})
	}
}

// Every name v0.10.0 accepted is either a tool this csaw mounts for or one
// it says it no longer does. The list is v0.10.0's own, from its error for
// an unknown tool.
func TestEveryToolOfV0100IsKnownOrRetired(t *testing.T) {
	for _, name := range []string{"antigravity", "claude", "codex", "copilot", "cursor", "goose", "opencode"} {
		_, mounted := ToolRegistry[name]
		if mounted == retiredTools[name] {
			t.Errorf("%s: mounted for = %v, retired = %v; it must be exactly one", name, mounted, retiredTools[name])
		}
	}
}

func TestDescribeUnknownTools(t *testing.T) {
	cases := []struct {
		names []string
		want  string
	}{
		{nil, ""},
		{[]string{"cursor"}, "csaw mounted for cursor through v0.10.0 and no longer does"},
		{[]string{"cursor", "goose"}, "csaw mounted for cursor, goose through v0.10.0 and no longer does"},
		{[]string{"windsurf"}, `"windsurf" is not a tool csaw knows`},
		{[]string{"windsurf", " x"}, `"windsurf", " x" are not tools csaw knows`},
		{[]string{"made-up", "cursor"}, `csaw mounted for cursor through v0.10.0 and no longer does; "made-up" is not a tool csaw knows`},
	}
	for _, tc := range cases {
		if got := DescribeUnknownTools(tc.names); got != tc.want {
			t.Errorf("DescribeUnknownTools(%q) = %q, want %q", tc.names, got, tc.want)
		}
	}
}
