package hooks

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Codex gained two events after csaw's list was written. A hook on either
// reaches Codex, and is skipped for Claude Code, which has no such event.
func TestPlanKeepsTheModelRequestEventsForCodex(t *testing.T) {
	cfg, err := Parse([]byte(`{"hooks": {
	  "PreModelRequest":  [{"hooks": [{"type": "command", "command": "before"}]}],
	  "PostModelRequest": [{"hooks": [{"type": "command", "command": "after"}]}]
	}}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	owned, notes := Plan(cfg, Targets["codex"])
	for _, event := range []string{"PreModelRequest", "PostModelRequest"} {
		if len(owned.Hooks[event]) != 1 {
			t.Errorf("codex: %s was not planned (notes: %v)", event, notes)
		}
	}

	owned, notes = Plan(cfg, Targets["claude"])
	if Count(owned) != 0 || len(notes) != 2 {
		t.Errorf("claude: planned %d groups with notes %v, want none and a note for each event", Count(owned), notes)
	}
}

// Codex fails the whole of .codex/hooks.json over one handler it cannot
// read, and then none of the file's hooks load, the user's own with them.
// fitCodex says which handlers those are.
func TestFitCodex(t *testing.T) {
	cases := []struct {
		name    string
		handler map[string]any
		problem string // part of the problem; "" when the handler is fine
	}{
		{"a command", map[string]any{"type": "command", "command": "run", "timeout": float64(30), "async": true, "statusMessage": "running", "onFailure": "block"}, ""},
		{"a command for Windows too", map[string]any{"type": "command", "command": "run", "commandWindows": "run.cmd"}, ""},
		{"a field Codex does not know", map[string]any{"type": "command", "command": "run", "if": "Bash(git *)"}, ""},
		{"nulls where Codex takes them", map[string]any{"type": "command", "command": "run", "timeout": nil, "statusMessage": nil, "onFailure": nil}, ""},
		{"a timeout with a fraction", map[string]any{"type": "command", "command": "run", "timeout": 1.5}, `"timeout" is not a whole number`},
		{"a timeout in quotes", map[string]any{"type": "command", "command": "run", "timeout": "30"}, `"timeout" is not a whole number`},
		{"a timeout below zero", map[string]any{"type": "command", "command": "run", "timeout": float64(-1)}, `"timeout" is not a whole number`},
		{"a timeout of minus zero, written back as -0", map[string]any{"type": "command", "command": "run", "timeout": math.Copysign(0, -1)}, `"timeout" is not a whole number`},
		{"a timeout written back with an exponent", map[string]any{"type": "command", "command": "run", "timeout": 1e21}, `"timeout" is too large a number`},
		{"a timeout past sixty-four bits", map[string]any{"type": "command", "command": "run", "timeout": 2e19}, `"timeout" is too large a number`},
		{"the largest timeout a JSON number holds exactly", map[string]any{"type": "command", "command": "run", "timeout": float64(1 << 53)}, ""},
		{"a context limit past sixty-four bits", map[string]any{"type": "command", "command": "run", "additionalContextLimit": 2e19}, `"additionalContextLimit" is too large a number`},
		{"both spellings of the Windows command", map[string]any{"type": "command", "command": "run", "commandWindows": "a.cmd", "command_windows": "b.cmd"}, `both "commandWindows" and "command_windows"`},
		{"the other spelling of the Windows command", map[string]any{"type": "command", "command": "run", "command_windows": "b.cmd"}, ""},
		{"async in quotes", map[string]any{"type": "command", "command": "run", "async": "true"}, `"async" is neither true nor false`},
		{"async null", map[string]any{"type": "command", "command": "run", "async": nil}, `"async" is neither true nor false`},
		{"a status that is a number", map[string]any{"type": "command", "command": "run", "statusMessage": float64(3)}, `"statusMessage" is not text`},
		{"a failure policy Codex has not", map[string]any{"type": "command", "command": "run", "onFailure": "stop"}, `"onFailure" is neither`},
		{"a context limit with a fraction", map[string]any{"type": "command", "command": "run", "additionalContextLimit": 2.5}, `"additionalContextLimit" is not a whole number`},
		{"a Windows command that is a list", map[string]any{"type": "command", "command": "run", "commandWindows": []any{"run"}}, `"commandWindows" is not text`},
		{"an MCP tool", map[string]any{"type": "mcp_tool", "server": "docs", "tool": "search", "input": map[string]any{"q": "x", "n": float64(3), "tags": []any{"a"}}}, ""},
		{"an MCP tool with no input", map[string]any{"type": "mcp_tool", "server": "docs", "tool": "search"}, ""},
		{"an MCP tool with no server", map[string]any{"type": "mcp_tool", "tool": "search"}, `it has no "server"`},
		{"an MCP tool whose tool is null", map[string]any{"type": "mcp_tool", "server": "docs", "tool": nil}, `it has no "tool"`},
		{"an MCP tool whose input is null", map[string]any{"type": "mcp_tool", "server": "docs", "tool": "search", "input": nil}, `"input" is not an object`},
		{"an MCP tool with a null in its input", map[string]any{"type": "mcp_tool", "server": "docs", "tool": "search", "input": map[string]any{"filters": []any{map[string]any{"owner": nil}}}}, `"input" holds a null`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fitted, problem := fitCodex(tc.handler)
			if tc.problem == "" {
				if problem != "" {
					t.Fatalf("fitCodex() problem = %q, want none", problem)
				}
				for key, want := range tc.handler {
					if got, ok := fitted[key]; !ok || !sameJSON(got, want) {
						t.Errorf("fitCodex() changed %q: %v, was %v", key, got, want)
					}
				}
				return
			}
			if !strings.Contains(problem, tc.problem) {
				t.Fatalf("fitCodex() problem = %q, want it to say %q", problem, tc.problem)
			}
			if fitted != nil {
				t.Errorf("fitCodex() returned a handler it found a problem with: %v", fitted)
			}
		})
	}
}

func sameJSON(a any, b any) bool {
	return canonical(a) == canonical(b)
}

// A handler that names no type is a command hook to csaw. Codex needs the
// type written out, or it reads none of the file.
func TestFitCodexWritesTheTypeAHandlerLeftOut(t *testing.T) {
	handler := map[string]any{"command": "run"}
	fitted, problem := fitCodex(handler)
	if problem != "" {
		t.Fatalf("fitCodex() problem = %q", problem)
	}
	if fitted["type"] != "command" {
		t.Errorf(`fitCodex() type = %v, want "command"`, fitted["type"])
	}
	if _, changed := handler["type"]; changed {
		t.Error("fitCodex() wrote into the handler it was given")
	}
}

// One handler Codex cannot read is left out with a note that says why. The
// rest of its group, and Claude Code's copy of the same hook, are untouched.
func TestPlanSkipsAHookCodexCannotReadAndSaysWhy(t *testing.T) {
	cfg, err := Parse([]byte(`{"hooks": {"PreToolUse": [{"matcher": "Bash", "hooks": [
	  {"type": "command", "command": "scripts/guard.sh", "timeout": 1.5},
	  {"type": "command", "command": "scripts/log.sh", "timeout": 5}
	]}]}}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	owned, notes := Plan(cfg, Targets["codex"])
	groups := owned.Hooks["PreToolUse"]
	if len(groups) != 1 || len(groups[0].Hooks) != 1 {
		t.Fatalf("codex: planned %+v, want the one handler Codex can read", groups)
	}
	if command, _ := groups[0].Hooks[0]["command"].(string); !strings.Contains(command, "scripts/log.sh") {
		t.Errorf("codex: kept %q, want the log hook", command)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], `"timeout" is not a whole number`) || !strings.Contains(notes[0], ".codex/hooks.json") || !strings.Contains(notes[0], "PreToolUse") {
		t.Errorf("codex: notes = %v, want one that names the file, the event, and the field", notes)
	}

	owned, notes = Plan(cfg, Targets["claude"])
	if got := len(owned.Hooks["PreToolUse"][0].Hooks); got != 2 || len(notes) != 0 {
		t.Errorf("claude: planned %d handlers with notes %v, want both and no note", got, notes)
	}
}

func TestScriptsCalledListsTheCopiedScriptsPlannedHooksRun(t *testing.T) {
	cfg, err := Parse([]byte(`{"hooks":{
		"Stop":[{"hooks":[
			{"type":"command","command":"scripts/done.sh --quiet"},
			{"type":"command","command":"./scripts/done.sh"},
			{"type":"command","command":"echo scripts/not-a-script.sh"}
		]}],
		"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"scripts/sub/guard.sh"}]}],
		"Notification":[{"hooks":[{"type":"command","command":"scripts/claude-only.sh"}]}]
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		tool string
		want []string
	}{
		{"codex", []string{".codex/hooks/scripts/done.sh", ".codex/hooks/scripts/sub/guard.sh"}},
		{"claude", []string{".claude/hooks/scripts/claude-only.sh", ".claude/hooks/scripts/done.sh", ".claude/hooks/scripts/sub/guard.sh"}},
	}
	for _, tc := range cases {
		target := Targets[tc.tool]
		owned, _ := Plan(cfg, target)
		got := ScriptsCalled(owned, target)
		if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
			t.Errorf("%s: ScriptsCalled = %q, want %q", tc.tool, got, tc.want)
		}
	}
	if got := ScriptsCalled(Config{}, Target{}); got != nil {
		t.Errorf("a target with no scripts folder lists %q", got)
	}
}

func TestTargetAtFindsTheToolByItsHooksFile(t *testing.T) {
	for name, target := range Targets {
		got, ok := TargetAt(target.Path)
		if !ok || got.Name != name {
			t.Errorf("TargetAt(%q) = %q, %v", target.Path, got.Name, ok)
		}
	}
	if _, ok := TargetAt("hooks/hooks.json"); ok {
		t.Error("a path no tool keeps hooks at was matched")
	}
}

func TestDeclaredIsTheSameForTheSameHooksHoweverTheFileIsLaidOut(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	compact := write("compact.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"a"}]},{"hooks":[{"type":"command","command":"b"}]}]}}`)
	spread := write("spread.json", "{\n  \"description\": \"mine\",\n  \"hooks\": {\n    \"Stop\": [\n      {\"hooks\": [{\"command\": \"a\", \"type\": \"command\"}]},\n      {\"hooks\": [{\"command\": \"b\", \"type\": \"command\"}]}\n    ]\n  }\n}\n")
	swapped := write("swapped.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"b"}]},{"hooks":[{"type":"command","command":"a"}]}]}}`)

	if Declared(compact) == "" || Declared(compact) != Declared(spread) {
		t.Errorf("the same hooks read differently:\n%s\n%s", Declared(compact), Declared(spread))
	}
	// Codex keeps its trust in a hook by where the hook stands.
	if Declared(compact) == Declared(swapped) {
		t.Error("hooks in another order read the same")
	}
	if got := Declared(filepath.Join(dir, "absent.json")); got != "" {
		t.Errorf("a file that is not there reads %q", got)
	}
	if got := Declared(write("broken.json", `{"hooks":`)); got != "" {
		t.Errorf("a file that does not parse reads %q", got)
	}
}
