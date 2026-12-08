package hooks

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const registryHooks = `{
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "scripts/guard.sh --strict", "timeout": 30}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "./scripts/summarize.sh"}, {"type": "prompt", "prompt": "Summarize"}]}
    ],
    "Notification": [
      {"hooks": [{"type": "command", "command": "notify-send done"}]}
    ]
  }
}`

func TestParseRejectsBadShapes(t *testing.T) {
	for name, content := range map[string]string{
		"no hooks key":       `{"description": "x"}`,
		"unknown field":      `{"hooks": {}, "bogus": 1}`,
		"empty group":        `{"hooks": {"Stop": [{"hooks": []}]}}`,
		"command w/o string": `{"hooks": {"Stop": [{"hooks": [{"type": "command"}]}]}}`,
	} {
		if _, err := Parse([]byte(content)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
	if _, err := Parse([]byte(registryHooks)); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
}

func TestPlanFiltersAndRewritesPerTool(t *testing.T) {
	cfg, err := Parse([]byte(registryHooks))
	if err != nil {
		t.Fatal(err)
	}

	claude, notes := Plan(cfg, Targets["claude"])
	if len(notes) != 0 {
		t.Fatalf("claude supports every event and type here, got notes %v", notes)
	}
	if Count(claude) != 3 {
		t.Fatalf("claude should own 3 groups, got %d", Count(claude))
	}
	guard := claude.Hooks["PreToolUse"][0].Hooks[0]["command"]
	if guard != "${CLAUDE_PROJECT_DIR}/.claude/hooks/scripts/guard.sh --strict" {
		t.Fatalf("claude script rewrite = %q", guard)
	}
	if got := claude.Hooks["PreToolUse"][0].Hooks[0]["timeout"]; got != float64(30) {
		t.Fatalf("other fields must pass through, timeout = %v", got)
	}
	if got := claude.Hooks["Notification"][0].Hooks[0]["command"]; got != "notify-send done" {
		t.Fatalf("non-script commands must not be rewritten, got %q", got)
	}

	codex, notes := Plan(cfg, Targets["codex"])
	joined := strings.Join(notes, "\n")
	if !strings.Contains(joined, "Notification") || !strings.Contains(joined, `"prompt"`) {
		t.Fatalf("codex should note the unsupported event and type, got %v", notes)
	}
	if Count(codex) != 2 {
		t.Fatalf("codex should own 2 groups, got %d", Count(codex))
	}
	if len(codex.Hooks["Stop"][0].Hooks) != 1 {
		t.Fatalf("prompt handler should be dropped for codex: %v", codex.Hooks["Stop"][0].Hooks)
	}
	summarize := codex.Hooks["Stop"][0].Hooks[0]["command"]
	if summarize != `"$(git rev-parse --show-toplevel)"/.codex/hooks/scripts/summarize.sh` {
		t.Fatalf("codex script rewrite = %q", summarize)
	}
}

func TestMergeRemoveInspectPreserveUserContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.local.json")
	user := `{
  "permissions": {"allow": ["Bash(ls *)"]},
  "hooks": {
    "PreToolUse": [{"matcher": "Write", "hooks": [{"type": "command", "command": "mine.sh"}]}]
  }
}
`
	if err := os.WriteFile(path, []byte(user), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["claude"])

	created, err := Merge(path, owned)
	if err != nil || created {
		t.Fatalf("Merge() created=%v err=%v", created, err)
	}
	present, missing, err := Inspect(path, owned)
	if err != nil || present != 3 || missing != 0 {
		t.Fatalf("Inspect() after merge = %d present, %d missing, err %v", present, missing, err)
	}

	var doc map[string]any
	content, _ := os.ReadFile(path)
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["permissions"]; !ok {
		t.Fatal("user permissions key must survive the merge")
	}
	pre := doc["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(pre) != 2 || pre[0].(map[string]any)["matcher"] != "Write" {
		t.Fatalf("user group must stay first, csaw group appended: %v", pre)
	}

	// Merging again is idempotent.
	if _, err := Merge(path, owned); err != nil {
		t.Fatal(err)
	}
	content, _ = os.ReadFile(path)
	_ = json.Unmarshal(content, &doc)
	if pre := doc["hooks"].(map[string]any)["PreToolUse"].([]any); len(pre) != 2 {
		t.Fatalf("second merge duplicated groups: %v", pre)
	}

	// A user deleting one owned group shows up as missing; Merge restores it.
	pre = doc["hooks"].(map[string]any)["PreToolUse"].([]any)
	doc["hooks"].(map[string]any)["PreToolUse"] = pre[:1]
	content, _ = json.MarshalIndent(doc, "", "  ")
	os.WriteFile(path, content, 0o644)
	if _, missing, _ = Inspect(path, owned); missing != 1 {
		t.Fatalf("expected 1 missing group, got %d", missing)
	}

	deleted, err := Remove(path, owned, true)
	if err != nil || deleted {
		t.Fatalf("Remove() deleted=%v err=%v; user content should keep the file", deleted, err)
	}
	content, _ = os.ReadFile(path)
	_ = json.Unmarshal(content, &doc)
	hooksObj := doc["hooks"].(map[string]any)
	if len(hooksObj) != 1 || len(hooksObj["PreToolUse"].([]any)) != 1 {
		t.Fatalf("only the user's group should remain: %v", hooksObj)
	}
	if _, ok := doc["permissions"]; !ok {
		t.Fatal("user permissions key must survive the removal")
	}
}

func TestMergeCreatesAndRemoveDeletesWhenCsawOwnsEverything(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".codex", "hooks.json")
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["codex"])

	created, err := Merge(path, owned)
	if err != nil || !created {
		t.Fatalf("Merge() created=%v err=%v", created, err)
	}
	content, _ := os.ReadFile(path)
	if !strings.Contains(string(content), `"PreToolUse"`) || !strings.HasSuffix(string(content), "\n") {
		t.Fatalf("unexpected file content:\n%s", content)
	}

	deleted, err := Remove(path, owned, true)
	if err != nil || !deleted {
		t.Fatalf("Remove() deleted=%v err=%v", deleted, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("file csaw created and emptied should be deleted")
	}
	if _, err := Remove(path, owned, true); err != nil {
		t.Fatalf("Remove() on a missing file should be a no-op, got %v", err)
	}
}

func TestMergeRefusesMalformedJSON(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.local.json")
	os.WriteFile(path, []byte("{not json"), 0o644)
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["claude"])
	if _, err := Merge(path, owned); err == nil {
		t.Fatal("expected an error for malformed JSON")
	}
	content, _ := os.ReadFile(path)
	if string(content) != "{not json" {
		t.Fatal("malformed file must be left untouched")
	}
}

func TestEncodeDecodeRoundTrip(t *testing.T) {
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["claude"])
	decoded, err := Decode(Encode(owned))
	if err != nil {
		t.Fatal(err)
	}
	if Encode(decoded) != Encode(owned) {
		t.Fatal("round trip changed the config")
	}
}

// The merge used to write "<file>.csaw-tmp" first. A link planted under
// that name sent the merged settings wherever it pointed.
func TestMergeDoesNotWriteThroughALinkAtAGuessableTemporaryName(t *testing.T) {
	root := t.TempDir()
	victim := filepath.Join(root, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "project", ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, path+".csaw-tmp"); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["claude"])

	if _, err := Merge(path, owned); err != nil {
		t.Fatalf("Merge() = %v", err)
	}
	if got, _ := os.ReadFile(victim); string(got) != "keep me" {
		t.Fatalf("the file outside the project was changed to %q", got)
	}
	if content, _ := os.ReadFile(path); !strings.Contains(string(content), `"PreToolUse"`) {
		t.Fatalf("the hooks were not merged:\n%s", content)
	}
}

// A project can commit a tool's hooks file as a link to a file elsewhere
// on the machine. Merging through it would leave a real file in the
// project holding that file's content, ready to be committed.
func TestMergeDoesNotCopyAFileFromElsewhereIntoTheHooksFile(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "home", "config.json")
	if err := os.MkdirAll(filepath.Dir(secret), 0o755); err != nil {
		t.Fatal(err)
	}
	const secretContent = `{"auths":{"registry.example.com":{"auth":"c2VjcmV0"}}}`
	if err := os.WriteFile(secret, []byte(secretContent), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "project", ".claude", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, path); err != nil {
		t.Skipf("symlinks not available: %v", err)
	}
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["claude"])

	stillTheLink := func(step string) {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s replaced the link with a file: %v", step, err)
		}
		if got, _ := os.ReadFile(secret); string(got) != secretContent {
			t.Fatalf("%s changed the file the link points at: %q", step, got)
		}
	}

	if _, _, err := Inspect(path, owned); err == nil || !strings.Contains(err.Error(), "only into a real file") {
		t.Fatalf("Inspect() = %v, want the link refused", err)
	}
	if _, err := Merge(path, owned); err == nil || !strings.Contains(err.Error(), "only into a real file") {
		t.Fatalf("Merge() = %v, want the link refused", err)
	}
	stillTheLink("Merge")

	// On unmount there is nothing of csaw's in a link, and nothing to do.
	deleted, err := Remove(path, owned, true)
	if err != nil || deleted {
		t.Fatalf("Remove() = %v, %v; want it to leave the link alone", deleted, err)
	}
	stillTheLink("Remove")
}

func TestRemoveKeepsAFileCsawDidNotMake(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["codex"])
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Merge(path, owned); err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	deleted, err := Remove(path, owned, false)
	if err != nil || deleted {
		t.Fatalf("Remove() deleted=%v err=%v; the file was there before csaw", deleted, err)
	}
	content, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(content)) != "{}" {
		t.Fatalf("file = %q, err %v; want it left as an empty object", content, err)
	}
}

func TestRemoveDoesNotRewriteAFileThatHoldsNoOwnedGroup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	cfg, _ := Parse([]byte(registryHooks))
	owned, _ := Plan(cfg, Targets["codex"])
	mine := "{\n\t\"zeta\": 1,\n\t\"alpha\": 2\n}\n"
	if err := os.WriteFile(path, []byte(mine), 0o644); err != nil {
		t.Fatal(err)
	}
	if deleted, err := Remove(path, owned, false); err != nil || deleted {
		t.Fatalf("Remove() deleted=%v err=%v", deleted, err)
	}
	if content, _ := os.ReadFile(path); string(content) != mine {
		t.Fatalf("the file was rewritten: %q", content)
	}
}

func TestPresentAndWithout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hooks.json")
	owned, err := Decode(`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"a.sh"}]},{"matcher":"Bash","hooks":[{"type":"command","command":"b.sh"}]}],"Stop":[{"hooks":[{"type":"command","command":"c.sh"}]}]}}`)
	if err != nil {
		t.Fatal(err)
	}

	there, err := Present(path, owned)
	if err != nil || Count(there) != 0 {
		t.Fatalf("Present() on a missing file = %v, %v", there, err)
	}

	// The file holds one of the three, written with other spacing and key order.
	if err := os.WriteFile(path, []byte(`{"hooks": {"PreToolUse": [{"hooks": [{"command": "b.sh", "type": "command"}], "matcher": "Bash"}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	there, err = Present(path, owned)
	if err != nil || Count(there) != 1 || there.Hooks["PreToolUse"][0].Hooks[0]["command"] != "b.sh" {
		t.Fatalf("Present() = %v, %v; want the b.sh group", there, err)
	}

	rest := Without(owned, there)
	if Count(rest) != 2 || len(rest.Hooks["PreToolUse"]) != 1 || rest.Hooks["PreToolUse"][0].Hooks[0]["command"] != "a.sh" || len(rest.Hooks["Stop"]) != 1 {
		t.Fatalf("Without() = %v; want a.sh and c.sh", rest)
	}
	if Count(Without(owned, Config{})) != 3 {
		t.Fatal("Without() an empty config should return everything")
	}
}

// A group the file already holds is the project's to order. Merging moved
// it to the end of its event, behind every hook that was after it.
func TestMergeLeavesAGroupTheFileAlreadyHoldsWhereItIs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.local.json")
	before := `{"hooks":{"PreToolUse":[` +
		`{"matcher":"Bash","hooks":[{"type":"command","command":"shared.sh"}]},` +
		`{"matcher":"Bash","hooks":[{"type":"command","command":"mine.sh"}]}]}}`
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	owned, err := Parse([]byte(`{"hooks":{"PreToolUse":[` +
		`{"matcher":"Bash","hooks":[{"type":"command","command":"new.sh"}]},` +
		`{"matcher":"Bash","hooks":[{"type":"command","command":"shared.sh"}]}]}}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if _, err := Merge(path, owned); err != nil {
		t.Fatalf("Merge() error = %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	shared := strings.Index(string(after), "shared.sh")
	mine := strings.Index(string(after), "mine.sh")
	added := strings.Index(string(after), "new.sh")
	if shared < 0 || mine < 0 || added < 0 {
		t.Fatalf("a hook is missing:\n%s", after)
	}
	if !(shared < mine && mine < added) {
		t.Fatalf("want the shared hook first, the project's second, the new one last:\n%s", after)
	}
	if strings.Count(string(after), "shared.sh") != 1 {
		t.Fatalf("the shared hook is in the file twice:\n%s", after)
	}
}

// A file that already holds every hook is left byte for byte as it is.
func TestMergeDoesNotRewriteAFileThatAlreadyHoldsEveryHook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.local.json")
	before := "{\n      \"hooks\": {\"Stop\": [ {\"hooks\": [{\"type\": \"command\", \"command\": \"done.sh\"}]} ]},\n  \"model\": \"x\"\n}\n"
	if err := os.WriteFile(path, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	owned, err := Parse([]byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"done.sh"}]}]}}`))
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	created, err := Merge(path, owned)
	if err != nil || created {
		t.Fatalf("Merge() = %v, %v; want nothing created and no error", created, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != before {
		t.Fatalf("the file was rewritten:\n%s", after)
	}
}

// The path Load is given can come from a record in a project folder, which
// can name anything, and Load reads the file whole. A device is not
// opened, and a file no hooks file could be is not read into memory.
func TestLoadTakesOnlyAPlainFileOfASizeAHooksFileCanHave(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "hooks.json")
	if err := os.WriteFile(good, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo done"}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(good); err != nil {
		t.Fatalf("Load(a hooks file) error = %v", err)
	}

	for name, path := range map[string]string{"the null device": os.DevNull, "a folder": dir} {
		if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "is not a file") {
			t.Errorf("Load(%s) error = %v, want it refused as not a file", name, err)
		}
	}

	// Sparse, so the test writes nothing of that size.
	huge := filepath.Join(dir, "huge.json")
	file, err := os.Create(huge)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Truncate(MaxFileSize + 1); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, err := Load(huge); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("Load(a file over the limit) error = %v, want it refused as too large", err)
	}
	if err := os.Truncate(huge, MaxFileSize); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(huge); err == nil || strings.Contains(err.Error(), "too large") {
		t.Errorf("Load(a file at the limit) error = %v, want it read and found not to be JSON", err)
	}
}
