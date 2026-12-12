package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// handWritten is a settings file as a person keeps one: keys in the order
// they chose, a command with shell characters in it, a number longer than
// a float holds, and a hook of their own.
const handWritten = `{
  "permissions": {
    "allow": [
      "Bash(go test:*)",
      "Bash(make lint && make test)"
    ]
  },
  "model": "opus",
  "hooks": {
    "PreToolUse": [
      {
        "matcher": "Edit",
        "hooks": [
          {
            "type": "command",
            "command": "test -f a && echo <ok>",
            "timeout": 5
          }
        ]
      }
    ]
  },
  "env": {
    "BIG": 12345678901234567890
  }
}
`

func sessionStart(command string) Config {
	return Config{Hooks: map[string][]Group{
		"SessionStart": {{Hooks: []map[string]any{{"type": "command", "command": command}}}},
	}}
}

func settingsFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func fileText(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// Merging a hook into a settings file used to write the whole file again
// from its decoded form: keys sorted, && spelled &&, and the long
// number rounded to 12345678901234567000. Only the hook is new now.
func TestMergeChangesOnlyTheHooksItAdds(t *testing.T) {
	path := settingsFile(t, handWritten)
	if _, err := Merge(path, sessionStart("csaw hook session-start && true")); err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	want := strings.Replace(handWritten, `    ]
  },
  "env"`, `    ],
    "SessionStart": [
      {
        "hooks": [
          {
            "command": "csaw hook session-start && true",
            "type": "command"
          }
        ]
      }
    ]
  },
  "env"`, 1)
	if got := fileText(t, path); got != want {
		t.Fatalf("Merge() wrote\n%s\nwant\n%s", got, want)
	}
}

// A second hook for an event the file already has goes after the ones
// there, which stay as they are written.
func TestMergeAddsToAnEventWithoutTouchingTheHooksAlreadyThere(t *testing.T) {
	path := settingsFile(t, handWritten)
	owned := Config{Hooks: map[string][]Group{
		"PreToolUse": {{Matcher: "Bash", Hooks: []map[string]any{{"type": "command", "command": "echo from-source"}}}},
	}}
	if _, err := Merge(path, owned); err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	want := strings.Replace(handWritten, `        ]
      }
    ]
  },`, `        ]
      },
      {
        "hooks": [
          {
            "command": "echo from-source",
            "type": "command"
          }
        ],
        "matcher": "Bash"
      }
    ]
  },`, 1)
	if got := fileText(t, path); got != want {
		t.Fatalf("Merge() wrote\n%s\nwant\n%s", got, want)
	}
	if _, err := Remove(path, owned, false); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	if got := fileText(t, path); got != handWritten {
		t.Fatalf("Remove() did not give the file back:\n%s", got)
	}
}

// Taking csaw's hooks out gives back the file there was, byte for byte,
// however that file indents and ends its lines.
func TestMergeThenRemoveGivesBackTheFileAsItWas(t *testing.T) {
	noHooks := "{\n  \"model\": \"opus\",\n  \"env\": {\n    \"A\": \"1 < 2\"\n  }\n}\n"
	cases := map[string]string{
		"two spaces":                   handWritten,
		"four spaces":                  strings.ReplaceAll(handWritten, "  ", "    "),
		"tabs":                         strings.ReplaceAll(handWritten, "  ", "\t"),
		"windows line endings":         strings.ReplaceAll(handWritten, "\n", "\r\n"),
		"no newline at the end":        strings.TrimRight(handWritten, "\n"),
		"no hooks yet":                 noHooks,
		"no hooks, tabs":               strings.ReplaceAll(noHooks, "  ", "\t"),
		"an array on one line":         strings.Replace(handWritten, "[\n      \"Bash(go test:*)\",\n      \"Bash(make lint && make test)\"\n    ]", `["Bash(go test:*)", "Bash(make lint && make test)"]`, 1),
		"a blank line between members": strings.Replace(handWritten, "  \"model\"", "\n  \"model\"", 1),
		"space before the colon":       strings.ReplaceAll(handWritten, `": `, `" : `),
		"no hooks, a blank line":       strings.Replace(noHooks, "  \"env\"", "\n  \"env\"", 1),
		"all on one line":              `{"permissions":{"allow":["Bash(a && b)"]},"hooks":{"PreToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"x"}]}]},"n":12345678901234567890}`,
		"one line, no hooks":           `{"model": "opus", "n": 12345678901234567890}`,
		"hooks is the first member":    "{\n  \"hooks\": {\n    \"PreToolUse\": [\n      {\n        \"hooks\": [\n          {\n            \"type\": \"command\",\n            \"command\": \"x\"\n          }\n        ]\n      }\n    ]\n  },\n  \"model\": \"opus\"\n}\n",
	}
	for name, original := range cases {
		t.Run(name, func(t *testing.T) {
			for _, owned := range []Config{
				sessionStart("csaw hook session-start"),
				{Hooks: map[string][]Group{"PreToolUse": {{Matcher: "Bash", Hooks: []map[string]any{{"type": "command", "command": "x"}}}}}},
			} {
				path := settingsFile(t, original)
				if _, err := Merge(path, owned); err != nil {
					t.Fatalf("Merge() error = %v", err)
				}
				merged := fileText(t, path)
				if merged == original {
					t.Fatal("Merge() changed nothing")
				}
				if present, missing, err := Inspect(path, owned); err != nil || present != 1 || missing != 0 {
					t.Fatalf("after Merge(), Inspect() = %d present, %d missing, %v\n%s", present, missing, err, merged)
				}
				if strings.Contains(merged, `\u00`) || strings.Contains(original, "12345678901234567890") && !strings.Contains(merged, "12345678901234567890") {
					t.Errorf("Merge() spelled the user's values again:\n%s", merged)
				}
				if strings.Contains(original, "\r\n") && strings.Contains(strings.ReplaceAll(merged, "\r\n", ""), "\n") {
					t.Errorf("Merge() wrote a bare newline into a file with Windows line endings:\n%q", merged)
				}
				if _, err := Remove(path, owned, false); err != nil {
					t.Fatalf("Remove() error = %v", err)
				}
				if got := fileText(t, path); got != original {
					t.Fatalf("Remove() did not give the file back.\ngot:\n%q\nwant:\n%q", got, original)
				}
			}
		})
	}
}

// A file laid out some way render does not write (all on one line, or
// with a space before each colon) still comes out holding what it held,
// and what csaw did not change in it is not spelled again. Only the
// object csaw adds a member to is laid out its own way.
func TestMergeIntoAFileOnOneLineKeepsWhatItHolds(t *testing.T) {
	original := `{"permissions":{"allow":["Bash(a && b)"]},"hooks":{"PreToolUse":[{"matcher":"Edit","hooks":[{"type":"command","command":"x"}]}]},"n":12345678901234567890}`
	spaced := strings.ReplaceAll(handWritten, `": `, `" : `)
	spacedPath := settingsFile(t, spaced)
	if _, err := Merge(spacedPath, sessionStart("csaw hook session-start")); err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	for _, kept := range []string{`"permissions" : {`, `"model" : "opus"`, `"timeout" : 5`, `"BIG" : 12345678901234567890`} {
		if !strings.Contains(fileText(t, spacedPath), kept) {
			t.Errorf("Merge() spelled again what it did not change (%s):\n%s", kept, fileText(t, spacedPath))
		}
	}
	path := settingsFile(t, original)
	owned := sessionStart("csaw hook session-start")
	if _, err := Merge(path, owned); err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	merged := fileText(t, path)
	for _, kept := range []string{`{"permissions":{"allow":["Bash(a && b)"]},"hooks":`, `[{"matcher":"Edit","hooks":[{"type":"command","command":"x"}]}]`, `"n":12345678901234567890}`} {
		if !strings.Contains(merged, kept) {
			t.Errorf("Merge() spelled again what it did not change (%s):\n%s", kept, merged)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(merged), &doc); err != nil {
		t.Fatalf("Merge() wrote something that is not JSON: %v\n%s", err, merged)
	}
	if _, err := Remove(path, owned, false); err != nil {
		t.Fatalf("Remove() error = %v", err)
	}
	var before, after any
	_ = json.Unmarshal([]byte(original), &before)
	if err := json.Unmarshal([]byte(fileText(t, path)), &after); err != nil || canonical(before) != canonical(after) {
		t.Fatalf("Remove() left a file that holds something else: %v\n%s", err, fileText(t, path))
	}
}

// A file csaw makes is written plainly, and a command in it reads as the
// source wrote it.
func TestMergeWritesANewFileAsItReads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "hooks.json")
	if created, err := Merge(path, sessionStart("a && b > c")); err != nil || !created {
		t.Fatalf("Merge() = %v, %v", created, err)
	}
	want := `{
  "hooks": {
    "SessionStart": [
      {
        "hooks": [
          {
            "command": "a && b > c",
            "type": "command"
          }
        ]
      }
    ]
  }
}
`
	if got := fileText(t, path); got != want {
		t.Fatalf("Merge() wrote\n%s\nwant\n%s", got, want)
	}
}

// render is given whatever a settings file holds. Whatever that is, what
// it returns reads as the document it was asked to write.
func TestRenderAlwaysWritesTheDocumentItWasGiven(t *testing.T) {
	doc := map[string]any{
		"model": "opus",
		"hooks": map[string]any{"SessionStart": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "x"}}}}},
	}
	for name, original := range map[string]string{
		"nothing":                     "",
		"only spaces":                 " \n\t",
		"not JSON":                    "{ model: opus }",
		"an array":                    `["a"]`,
		"a key written twice":         `{"model": "sonnet", "model": "opus", "hooks": {}}`,
		"hooks that is not an object": `{"model": "opus", "hooks": []}`,
		"an event that is a string":   `{"model": "opus", "hooks": {"SessionStart": "soon"}}`,
		"cut off":                     `{"model": "opus", "hooks": {`,
		"text after the document":     "{\"model\": \"opus\"}\n{}",
		"other keys entirely":         "{\n\t\"theme\": \"dark\"\n}\n",
	} {
		t.Run(name, func(t *testing.T) {
			var back any
			out := render([]byte(original), doc)
			if err := json.Unmarshal(out, &back); err != nil || canonical(back) != canonical(doc) {
				t.Fatalf("render() = %q, which does not read as the document (%v)", out, err)
			}
		})
	}
}

func TestIndentUnit(t *testing.T) {
	for original, want := range map[string]string{
		"{\n  \"a\": 1\n}":       "  ",
		"{\n    \"a\": 1\n}":     "    ",
		"{\n\t\"a\": 1\n}":       "\t",
		"{\r\n\t\t\"a\": 1\r\n}": "\t\t",
		"{\"a\": 1}":             "  ",
		"{ \"a\": 1 }":           "  ",
		"{\n\"a\": 1\n}":         "  ",
		"{\n \t\"a\": 1\n}":      "  ",
		"{}":                     "  ",
	} {
		if got := indentUnit([]byte(original)); got != want {
			t.Errorf("indentUnit(%q) = %q, want %q", original, got, want)
		}
	}
}
