package report

import (
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
)

func TestArgument(t *testing.T) {
	cases := []struct {
		value string
		want  string
		ok    bool
	}{
		{"team/backend", "team/backend", true},
		{".claude/rules/go.md", ".claude/rules/go.md", true},
		{"team@v1.2.0", "team@v1.2.0", true},
		{"a_b-c.d+e=f:g", "a_b-c.d+e=f:g", true},
		// Quoted: a star a shell would expand, a space, a comma.
		{"team/skills/review/**", `"team/skills/review/**"`, true},
		{"my notes/plan.md", `"my notes/plan.md"`, true},
		{"a,b", `"a,b"`, true},
		{"règles/général.md", `"règles/général.md"`, true},
		// PowerShell reads a leading @ as its own.
		{"@team", `"@team"`, true},
		// Refused: nothing makes these mean the same in every shell.
		{"", "", false},
		{"-rf", "", false},
		{"--force", "", false},
		{"x; rm -rf ~", "", false},
		{"$(whoami)", "", false},
		{"`whoami`", "", false},
		{"a|b", "", false},
		{"a&b", "", false},
		{"a>b", "", false},
		{"a<b", "", false},
		{`a"b`, "", false},
		{"a'b", "", false},
		{`a\b`, "", false},
		{"a\nb", "", false},
		{"a\tb", "", false},
		{"%PATH%", "", false},
		{"a!b", "", false},
		{"~/x", "", false},
		{"a#b", "", false},
		{"{a,b}", "", false},
		{"a?b", "", false},
		{"a[1]", "", false},
		{"a(b)", "", false},
		{"a^b", "", false},
	}
	for _, tc := range cases {
		got, ok := argument(tc.value)
		if got != tc.want || ok != tc.ok {
			t.Errorf("argument(%q) = %q, %v; want %q, %v", tc.value, got, ok, tc.want, tc.ok)
		}
	}
}

func TestCommand(t *testing.T) {
	if got, ok := command("csaw unmount", "a.md", "b c.md"); !ok || got != `csaw unmount a.md "b c.md"` {
		t.Errorf("command = %q, %v", got, ok)
	}
	// One argument that cannot be written safely, and there is no command.
	if got, ok := command("csaw unmount", "a.md", "b;c"); ok || got != "" {
		t.Errorf("command with a hostile argument = %q, %v", got, ok)
	}
}

func TestUseAgain(t *testing.T) {
	fixes := useAgain([]string{"team/backend", "personal/mine"}, "mounts it")
	if len(fixes) != 2 || fixes[0].Command != "csaw use team/backend" || fixes[0].Does != "mounts it" || fixes[1].Command != "csaw use personal/mine --keep" {
		t.Errorf("useAgain = %+v", fixes)
	}
	if fixes := useAgain(nil, "x"); fixes != nil {
		t.Errorf("useAgain with no profile = %+v", fixes)
	}
	// A profile whose name is not safe gives no commands at all: half the
	// mount would be worse than none.
	if fixes := useAgain([]string{"team/backend", "x;y"}, "x"); fixes != nil {
		t.Errorf("useAgain with a hostile profile = %+v", fixes)
	}
}

func TestFixesFor(t *testing.T) {
	ctx := fixContext{
		profiles:   []string{"team/backend"},
		registered: 1,
		files: []inspect.FileReport{
			{Path: ".mcp.json", Kind: "mcp", Needs: inspect.FileOK},
			{Path: ".claude/hooks/a.sh", Kind: "hook", Needs: inspect.FileOK},
			{Path: ".claude/hooks/gone.sh", Kind: "hook", Needs: inspect.FileRepairable},
		},
		requiredRefs: map[string]string{"team": "v2.0.0"},
	}
	locked := ctx
	locked.lockPresent = true
	bare := ctx
	bare.registered = 0
	many := ctx
	for index := 0; index < 7; index++ {
		many.files = append(many.files, inspect.FileReport{Path: ".claude/agents/" + strings.Repeat("a", index+1) + ".md", Kind: "agent"})
	}

	cases := []struct {
		name    string
		finding audit.Finding
		ctx     fixContext
		want    []string
	}{
		{"no policy", audit.Finding{ID: "policy.missing"}, ctx, []string{"csaw audit --init"}},
		{"nothing mounted, a lock", audit.Finding{ID: "mount.none"}, locked, []string{"csaw sync"}},
		{"nothing mounted, sources", audit.Finding{ID: "mount.none"}, ctx, []string{"csaw profile list"}},
		{"nothing mounted, no sources", audit.Finding{ID: "mount.none"}, bare, nil},
		{"behind", audit.Finding{ID: "mount.stale", Detail: drift.IssueStale}, ctx, []string{"csaw update"}},
		{"gone from the source", audit.Finding{ID: "mount.stale", Detail: drift.IssueMissingSource}, ctx, []string{"csaw use team/backend"}},
		{"missing", audit.Finding{ID: "mount.unhealthy", Detail: drift.IssueMissingFile, Path: "a.md"}, ctx, []string{"csaw update"}},
		{"edited", audit.Finding{ID: "mount.unhealthy", Detail: drift.IssueModifiedLocally, Path: ".claude/rules/go.md"}, ctx, []string{"csaw diff .claude/rules/go.md"}},
		{"edited, a hostile path", audit.Finding{ID: "mount.unhealthy", Detail: drift.IssueModifiedLocally, Path: "a.md; rm -rf ~"}, ctx, []string{"csaw check"}},
		{"replaced", audit.Finding{ID: "mount.unhealthy", Detail: drift.IssueReplacedFile, Path: "a.md"}, ctx, []string{"csaw check"}},
		{"no lock", audit.Finding{ID: "lock.missing"}, ctx, []string{"csaw use team/backend"}},
		{"lock not mounted", audit.Finding{ID: "lock.unmounted"}, ctx, []string{"csaw sync"}},
		{"lock mismatch", audit.Finding{ID: "lock.mismatch"}, ctx, []string{"csaw sync", "csaw update"}},
		{"lock not committed", audit.Finding{ID: "lock.untracked"}, ctx, []string{"git add -f .csaw/lock.yml"}},
		{"lock without tools", audit.Finding{ID: "lock.tools_missing"}, ctx, []string{"csaw use team/backend"}},
		{"sizes unknown", audit.Finding{ID: "budget.unknown"}, ctx, []string{"csaw update"}},
		{"foreign checkout", audit.Finding{ID: "source.checkout.foreign", Source: "team"}, ctx, []string{"csaw pull team"}},
		{"wrong ref", audit.Finding{ID: "source.required.ref_mismatch", Source: "team"}, ctx, []string{"csaw pin team@v2.0.0"}},
		{"wrong ref, an organization's rule", audit.Finding{ID: "source.required.ref_mismatch", Source: "team", Policy: audit.PolicyOrg}, ctx, nil},
		{"wrong ref, no ref on record", audit.Finding{ID: "source.required.ref_mismatch", Source: "other"}, ctx, nil},
		{"blocked source", audit.Finding{ID: "source.blocked.active", Source: "team"}, ctx, []string{`csaw unmount "team/**"`}},
		{"unlisted source", audit.Finding{ID: "source.allowed.unlisted", Source: "team"}, ctx, []string{`csaw unmount "team/**"`}},
		{"blocked source, no name", audit.Finding{ID: "source.blocked.active"}, ctx, nil},
		{"blocked source, a hostile name", audit.Finding{ID: "source.blocked.active", Source: "x`id`"}, ctx, nil},
		{"blocked path", audit.Finding{ID: "path.blocked.active", Path: ".mcp.json"}, ctx, []string{"csaw unmount .mcp.json"}},
		{"blocked path, hostile", audit.Finding{ID: "path.blocked.active", Path: "$(id)"}, ctx, nil},
		{"blocked kind", audit.Finding{ID: "kind.blocked.active", Kind: "mcp"}, ctx, []string{"csaw unmount .mcp.json"}},
		{"blocked kind, leaving out a file that is gone", audit.Finding{ID: "kind.blocked.active", Kind: "hook"}, ctx, []string{"csaw unmount .claude/hooks/a.sh"}},
		{"blocked kind, too many files to list", audit.Finding{ID: "kind.blocked.active", Kind: "agent"}, many, nil},
		{"blocked kind, none mounted", audit.Finding{ID: "kind.blocked.active", Kind: "skill"}, ctx, nil},
		{"edited servers", audit.Finding{ID: "mcp.merged.edited", Path: ".codex/config.toml", Source: "team"}, ctx, []string{"csaw mcp sync codex --from team --apply --force"}},
		{"edited servers, source unknown", audit.Finding{ID: "mcp.merged.edited", Path: ".codex/config.toml", Source: "unknown"}, ctx, nil},
		{"a finding with no command", audit.Finding{ID: "kind.required.missing", Kind: "instruction"}, ctx, nil},
		{"a finding csaw does not know", audit.Finding{ID: "something.new"}, ctx, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			for _, fix := range fixesFor(tc.finding, tc.ctx) {
				got = append(got, fix.Command)
				if fix.Does == "" {
					t.Errorf("the fix %q does not say what it does", fix.Command)
				}
			}
			if strings.Join(got, " | ") != strings.Join(tc.want, " | ") {
				t.Errorf("fixes = %q, want %q", got, tc.want)
			}
		})
	}
}
