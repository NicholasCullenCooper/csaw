package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ownSettings is a settings file as a person keeps one: keys in their own
// order, a hook of their own, shell characters, and a number longer than a
// float holds.
const ownSettings = `{
  "permissions": {
    "allow": ["Bash(go test:*)", "Bash(make lint && make test)"]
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
    "BUILD": 12345678901234567890
  }
}
`

// csaw hook install rewrote the whole of a person's settings file to add
// one hook: keys sorted, && as &&, and a long number rounded to
// what a float holds. csaw hook remove left it that way. Only the hook is
// written now, and taking it out gives back the file there was.
func TestE2EHookInstallAndRemoveLeaveTheRestOfASettingsFileAsItWas(t *testing.T) {
	env := newE2EEnv(t)
	claude, codex := toolHomes(t)
	settings := filepath.Join(claude, "settings.json")
	writeFile(t, settings, ownSettings)
	if err := os.MkdirAll(codex, 0o755); err != nil {
		t.Fatal(err)
	}

	env.run("hook", "install")
	installed, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	// Everything but the new event is the text that was there.
	start := strings.Index(string(installed), `,
    "SessionStart": [`)
	end := strings.Index(string(installed), "\n  },\n  \"env\"")
	if start < 0 || end < start {
		t.Fatalf("csaw hook install did not add its hook after the person's own:\n%s", installed)
	}
	if without := string(installed[:start]) + string(installed[end:]); without != ownSettings {
		t.Fatalf("csaw hook install changed more than its hook. Without the hook the file is:\n%s", without)
	}
	if got := sessionStartCommands(t, settings); len(got) != 1 || got[0] != sessionStartCommandFor("claude") {
		t.Fatalf("the hook csaw hook install added runs %v", got)
	}

	env.run("hook", "remove")
	if got, _ := os.ReadFile(settings); string(got) != ownSettings {
		t.Fatalf("csaw hook remove did not give the settings file back:\n%s", got)
	}
}

// The same holds for a project: a source's hooks go into the person's own
// .claude/settings.local.json, and csaw unmount gives that file back.
func TestE2EMountAndUnmountGiveBackASettingsFileOfThePersonsOwn(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":         "default:\n  include:\n    - AGENTS.md\n    - hooks/**\n",
		"AGENTS.md":        "instructions",
		"hooks/hooks.json": `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo a && echo b"}]}]}}`,
	})
	env.run("source", "add", "team", reg)
	local := filepath.Join(env.projectDir, ".claude", "settings.local.json")
	writeFile(t, local, ownSettings)

	env.run("use", "team/default", "--tools", "claude")
	mounted := env.readFile(".claude/settings.local.json")
	if !strings.Contains(mounted, `"command": "echo a && echo b"`) {
		t.Fatalf("the source's hook was not merged as it reads:\n%s", mounted)
	}
	for _, kept := range []string{`"allow": ["Bash(go test:*)", "Bash(make lint && make test)"]`, `"command": "test -f a && echo <ok>"`, `"BUILD": 12345678901234567890`} {
		if !strings.Contains(mounted, kept) {
			t.Errorf("the mount spelled again what was the person's (%s):\n%s", kept, mounted)
		}
	}
	if strings.Index(mounted, `"permissions"`) > strings.Index(mounted, `"model"`) || strings.Index(mounted, `"hooks"`) > strings.Index(mounted, `"env"`) {
		t.Errorf("the mount put the person's settings in another order:\n%s", mounted)
	}

	env.run("unmount")
	if got := env.readFile(".claude/settings.local.json"); got != ownSettings {
		t.Fatalf("csaw unmount did not give the settings file back:\n%s", got)
	}
}
