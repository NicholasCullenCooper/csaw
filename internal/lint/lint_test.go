package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeSkill(t *testing.T, root string, rel string, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const goodSkill = `---
name: deploy
description: Deploy the service to staging. Use it when asked to ship a build for testing.
---

# Deploy

## Steps

1. Build the image:

   ` + "```" + `
   make image
   ` + "```" + `

2. Push it with ` + "`make push`" + `.
3. Check that the new version is serving: ` + "`curl -s https://staging.example.com/version`" + ` should print the commit.

## If something fails

- **The push is refused.** Sign in again and repeat step 2.
`

func rulesOf(report Report) map[string]int {
	found := map[string]int{}
	for _, finding := range report.Findings {
		found[finding.Rule]++
	}
	return found
}

func TestASkillWrittenToTheRulesPasses(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "skills/deploy/SKILL.md", goodSkill)
	// A file beside it is part of the skill, and not a second skill.
	writeSkill(t, root, "skills/deploy/scripts/push.sh", "#!/bin/sh\n")

	report, err := Source(root)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if report.Skills != 1 || len(report.Findings) != 0 || report.Failed(true) {
		t.Fatalf("a skill written to the rules was faulted: %+v", report)
	}
}

func TestEachRuleFiresOnTheSkillThatBreaksIt(t *testing.T) {
	long := strings.Repeat("word ", 70)        // 350 characters
	overLimit := strings.Repeat("word ", 210)  // 1050
	manyLines := strings.Repeat("line\n", 501) // over the body limit
	frontmatter := func(name string, description string) string {
		return "---\nname: " + name + "\ndescription: " + description + "\n---\n"
	}
	body := strings.SplitN(goodSkill, "---\n", 3)[2]

	tests := []struct {
		name     string
		files    map[string]string
		rule     string
		severity string
	}{
		{"a folder name the tools do not agree on", map[string]string{"skills/My_Skill/SKILL.md": frontmatter("My_Skill", "Does a thing.") + body}, "skill.name.invalid", SeverityError},
		{"no SKILL.md", map[string]string{"skills/deploy/notes.md": "notes"}, "skill.file.missing", SeverityError},
		{"no frontmatter", map[string]string{"skills/deploy/SKILL.md": "# Deploy\n" + body}, "skill.frontmatter.missing", SeverityError},
		{"a name that is not the folder's", map[string]string{"skills/deploy/SKILL.md": frontmatter("ship", "Does a thing.") + body}, "skill.name.mismatch", SeverityError},
		{"no description", map[string]string{"skills/deploy/SKILL.md": "---\nname: deploy\n---\n" + body}, "skill.description.missing", SeverityError},
		{"a description over the limit", map[string]string{"skills/deploy/SKILL.md": frontmatter("deploy", overLimit) + body}, "skill.description.over_limit", SeverityError},
		{"an MCP config beside the skill", map[string]string{"skills/deploy/SKILL.md": goodSkill, "skills/deploy/.mcp.json": `{"mcpServers": {}}`}, "skill.mcp.inside", SeverityError},
		{"an MCP folder inside the skill", map[string]string{"skills/deploy/SKILL.md": goodSkill, "skills/deploy/mcp/servers.toml": ""}, "skill.mcp.inside", SeverityError},
		{"MCP servers in the frontmatter", map[string]string{"skills/deploy/SKILL.md": "---\nname: deploy\ndescription: Does a thing.\nmcpServers:\n  db:\n    command: db-mcp\n---\n" + body}, "skill.mcp.inside", SeverityError},
		{"no name", map[string]string{"skills/deploy/SKILL.md": "---\ndescription: Does a thing.\n---\n" + body}, "skill.name.missing", SeverityWarn},
		{"a long description", map[string]string{"skills/deploy/SKILL.md": frontmatter("deploy", long) + body}, "skill.description.long", SeverityWarn},
		{"a long body", map[string]string{"skills/deploy/SKILL.md": goodSkill + manyLines}, "skill.body.long", SeverityWarn},
		{"no numbered steps", map[string]string{"skills/deploy/SKILL.md": frontmatter("deploy", "Does a thing.") + "Run `make image`, then check that it passes.\n\n## If something fails\n\nTry again.\n"}, "skill.steps.missing", SeverityWarn},
		{"no command", map[string]string{"skills/deploy/SKILL.md": frontmatter("deploy", "Does a thing.") + "1. Build it.\n2. Check that it works.\n\n## If something fails\n\nTry again.\n"}, "skill.commands.missing", SeverityWarn},
		{"no way to check", map[string]string{"skills/deploy/SKILL.md": frontmatter("deploy", "Does a thing.") + "1. Run `make image`.\n2. Run `make push`.\n\n## If something fails\n\nTry again.\n"}, "skill.verify.missing", SeverityWarn},
		{"no recovery section", map[string]string{"skills/deploy/SKILL.md": frontmatter("deploy", "Does a thing.") + "1. Run `make image`.\n2. Check that it passes.\n"}, "skill.recovery.missing", SeverityWarn},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			for rel, content := range test.files {
				writeSkill(t, root, rel, content)
			}
			report, err := Source(root)
			if err != nil {
				t.Fatalf("Source: %v", err)
			}
			var hit *Finding
			for i := range report.Findings {
				if report.Findings[i].Rule == test.rule {
					hit = &report.Findings[i]
				}
			}
			if hit == nil {
				t.Fatalf("%s did not fire; findings: %+v", test.rule, report.Findings)
			}
			if hit.Severity != test.severity {
				t.Fatalf("%s is %s, want %s", test.rule, hit.Severity, test.severity)
			}
			// Each case breaks one rule, so nothing else is said about it.
			if len(report.Findings) != 1 {
				t.Fatalf("want only %s, got %+v", test.rule, report.Findings)
			}
			if wantFail := test.severity == SeverityError; report.Failed(false) != wantFail {
				t.Fatalf("Failed(false) = %v, want %v", report.Failed(false), wantFail)
			}
			if !report.Failed(true) {
				t.Fatal("a finding did not fail a strict lint")
			}
		})
	}
}

func TestStepsAndHeadingsInsideAnExampleDoNotCount(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "skills/deploy/SKILL.md", "---\nname: deploy\ndescription: Does a thing.\n---\n\nCheck that it works.\n\n```\n1. not a step\n2. of this skill\n## If something fails\n```\n")
	report, err := Source(root)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	found := rulesOf(report)
	if found["skill.steps.missing"] != 1 || found["skill.recovery.missing"] != 1 {
		t.Fatalf("text inside a code block was read as the skill's own: %+v", report.Findings)
	}
}

func TestEveryRuleHasASeverityAndIsCovered(t *testing.T) {
	seen := map[string]bool{}
	for _, rule := range Rules {
		if rule.Severity != SeverityError && rule.Severity != SeverityWarn {
			t.Errorf("rule %s has severity %q", rule.ID, rule.Severity)
		}
		if seen[rule.ID] {
			t.Errorf("rule %s is listed twice", rule.ID)
		}
		seen[rule.ID] = true
		if rule.Says == "" {
			t.Errorf("rule %s does not say what it asks", rule.ID)
		}
	}
}

func TestASourceWithNoSkillsPasses(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "AGENTS.md", "# Instructions\n")
	writeSkill(t, root, "rules/go.md", "1. a rule\n")
	report, err := Source(root)
	if err != nil {
		t.Fatalf("Source: %v", err)
	}
	if report.Skills != 0 || len(report.Findings) != 0 {
		t.Fatalf("a source with no skills: %+v", report)
	}
}

// A name that is not a line of text is said to be that, not printed.
func TestANameThatIsNotTextIsSaidInWords(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "skills/deploy/SKILL.md", strings.Replace(goodSkill, "name: deploy", "name: [deploy, ship]", 1))
	report, err := Source(root)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, finding := range report.Findings {
		if strings.ContainsRune(finding.Message, 0) {
			t.Errorf("%s prints a NUL: %q", finding.Rule, finding.Message)
		}
		found = found || finding.Rule == "skill.name.mismatch"
	}
	if !found {
		t.Errorf("no skill.name.mismatch for a name that is a list: %+v", report.Findings)
	}
}
