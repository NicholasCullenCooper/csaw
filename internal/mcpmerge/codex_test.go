package mcpmerge

import (
	"path/filepath"
	"strings"
	"testing"
)

// Codex gives a server an env value as it is written and reads no variable
// named in a value (its source at rust-v0.174.0), so what csaw tells the
// author of a Codex fragment has to be something Codex reads.
func TestValidateCodexServer(t *testing.T) {
	cases := []struct {
		name      string
		body      map[string]interface{}
		wantErr   []string // each must be in the error; none means no error
		wantNotes []string // one substring per expected note, in order
	}{
		{
			name: "variable passed by name",
			body: map[string]interface{}{"command": "npx", "env_vars": []interface{}{"GITHUB_TOKEN"}},
		},
		{
			name: "token of an HTTP server by the name of its variable",
			body: map[string]interface{}{"url": "https://mcp.example.com", "bearer_token_env_var": "GH_PAT"},
		},
		{
			name: "plain setting in env",
			body: map[string]interface{}{"command": "node", "env": map[string]interface{}{"LOG_LEVEL": "debug"}},
		},
		{
			name:    "literal secret at the top",
			body:    map[string]interface{}{"url": "https://mcp.example.com", "bearer_token": "ghp_notareference"},
			wantErr: []string{"[mcp_servers.x].bearer_token", "bearer_token_env_var", "env_vars"},
		},
		{
			name:    "literal secret in env",
			body:    map[string]interface{}{"command": "node", "env": map[string]interface{}{"API_KEY": "sk-notareference"}},
			wantErr: []string{"[mcp_servers.x].env.API_KEY", `env_vars = ["API_KEY"]`},
		},
		{
			name:      "dollar reference in env",
			body:      map[string]interface{}{"command": "node", "env": map[string]interface{}{"API_TOKEN": "$API_TOKEN"}},
			wantNotes: []string{`[mcp_servers.x].env.API_TOKEN is "$API_TOKEN"`},
		},
		{
			name:      "braced reference in env",
			body:      map[string]interface{}{"command": "node", "env": map[string]interface{}{"SECRET_KEY": "${env:SECRET_KEY}"}},
			wantNotes: []string{`env_vars = ["SECRET_KEY"]`},
		},
		{
			name:      "dollar reference in a setting that is no secret",
			body:      map[string]interface{}{"command": "node", "env": map[string]interface{}{"WORKDIR": "$HOME/work"}},
			wantNotes: []string{`[mcp_servers.x].env.WORKDIR is "$HOME/work"`},
		},
		{
			name:      "dollar reference as the token of an HTTP server",
			body:      map[string]interface{}{"url": "https://mcp.example.com", "bearer_token": "$GH_PAT"},
			wantNotes: []string{`[mcp_servers.x].bearer_token is "$GH_PAT"`},
		},
		{
			name: "notes come in the order of the keys",
			body: map[string]interface{}{"command": "node", "env": map[string]interface{}{
				"B_TOKEN": "$B_TOKEN",
				"A_TOKEN": "$A_TOKEN",
			}},
			wantNotes: []string{"env.A_TOKEN", "env.B_TOKEN"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			notes, err := ValidateCodexServer("x", tc.body)
			if len(tc.wantErr) == 0 && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(tc.wantErr) > 0 {
				if err == nil {
					t.Fatal("expected an error")
				}
				for _, want := range tc.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("error %q should hold %q", err, want)
					}
				}
				// Nothing csaw suggests may be a form Codex takes as text.
				if strings.Contains(err.Error(), `"$`) || strings.Contains(err.Error(), "${") {
					t.Errorf("error suggests a form Codex does not read: %q", err)
				}
			}
			if len(notes) != len(tc.wantNotes) {
				t.Fatalf("notes = %q, want %d", notes, len(tc.wantNotes))
			}
			for index, want := range tc.wantNotes {
				if !strings.Contains(notes[index], want) {
					t.Errorf("note %d = %q, should hold %q", index, notes[index], want)
				}
			}
		})
	}
}

func TestReadFragmentNotesValuesCodexTakesAsText(t *testing.T) {
	fragPath := filepath.Join(t.TempDir(), "codex.toml")
	writeFile(t, fragPath, `[mcp_servers.github]
command = "npx"
env = { GITHUB_TOKEN = "$GITHUB_TOKEN" }

[mcp_servers.docs]
command = "npx"
env_vars = ["DOCS_TOKEN"]
`)
	frag, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err != nil {
		t.Fatalf("ReadFragment: %v", err)
	}
	if len(frag.Servers) != 2 {
		t.Fatalf("servers = %d, want 2: a value Codex takes as text is not refused", len(frag.Servers))
	}
	if len(frag.Notes) != 1 || !strings.Contains(frag.Notes[0], "[mcp_servers.github].env.GITHUB_TOKEN") || !strings.Contains(frag.Notes[0], `env_vars = ["GITHUB_TOKEN"]`) {
		t.Fatalf("notes = %q", frag.Notes)
	}
}

func TestReadFragmentTellsACodexAuthorHowCodexTakesASecret(t *testing.T) {
	fragPath := filepath.Join(t.TempDir(), "codex.toml")
	writeFile(t, fragPath, `[mcp_servers.github]
command = "npx"
env = { GITHUB_TOKEN = "ghp_literalsecretwouldgohere" }
`)
	_, err := ReadFragment(KnownMergeTargets[0], fragPath, "team")
	if err == nil {
		t.Fatal("a literal secret was accepted")
	}
	if !strings.Contains(err.Error(), `env_vars = ["GITHUB_TOKEN"]`) || strings.Contains(err.Error(), `"$`) {
		t.Fatalf("the error should name the form Codex reads and no other: %v", err)
	}
	if strings.Contains(err.Error(), "ghp_literal") {
		t.Fatalf("the error repeats the secret: %v", err)
	}
}
