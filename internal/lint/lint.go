// Package lint holds the skills of a source to rules that can pass or fail.
//
// A skill is instructions an agent follows without its author in the room,
// so the rules ask for what makes that work: a name the tools agree on, a
// description that says when to use it, steps in order, commands that can
// be run as written, a way to tell that it worked, and what to do when it
// did not. The rules that a tool enforces, or that csaw enforces when it
// mounts, are errors. The rest are warnings, and --strict fails on them.
package lint

import (
	"fmt"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/NicholasCullenCooper/csaw/internal/catalog"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/skills"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

const (
	SeverityError = "error"
	SeverityWarn  = "warn"
)

// The limits the rules hold a skill to.
const (
	// MaxDescription is the Agent Skills limit on a description.
	MaxDescription = 1024
	// LongDescription is where a description starts to cost more than it
	// gives: every skill's description is read at the start of every
	// session, whether the skill is used or not.
	LongDescription = 300
	// MaxBodyLines is how long a SKILL.md may run before the rest belongs
	// in files beside it, read only when needed.
	MaxBodyLines = 500
)

// Rule is one thing lint checks.
type Rule struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	// Says is the rule in a sentence.
	Says string `json:"says"`
}

// Rules lists every rule, in the order they are reported.
var Rules = []Rule{
	{"skill.name.invalid", SeverityError, "the folder's name is 1 to 64 lowercase letters, digits and single hyphens"},
	{"skill.file.missing", SeverityError, "the folder has a SKILL.md"},
	{"skill.frontmatter.missing", SeverityError, "SKILL.md starts with frontmatter between two --- lines"},
	{"skill.name.mismatch", SeverityError, "the name in the frontmatter is the folder's name"},
	{"skill.description.missing", SeverityError, "the frontmatter has a description: it is how a tool decides to use the skill"},
	{"skill.description.over_limit", SeverityError, fmt.Sprintf("the description is at most %d characters, the Agent Skills limit", MaxDescription)},
	{"skill.mcp.inside", SeverityError, "the skill carries no MCP server configuration: servers are handed out where they can be reviewed, not inside a skill"},
	{"skill.name.missing", SeverityWarn, "the frontmatter has a name"},
	{"skill.description.long", SeverityWarn, fmt.Sprintf("the description is at most %d characters: it is read at the start of every session", LongDescription)},
	{"skill.body.long", SeverityWarn, fmt.Sprintf("SKILL.md is at most %d lines; longer material goes in files beside it", MaxBodyLines)},
	{"skill.steps.missing", SeverityWarn, "the work is set out as numbered steps"},
	{"skill.commands.missing", SeverityWarn, "at least one command or file is given exactly, in code formatting"},
	{"skill.verify.missing", SeverityWarn, "it says how to check that the work is done"},
	{"skill.recovery.missing", SeverityWarn, "a section says what to do when a step fails"},
}

var severityOf = func() map[string]string {
	byID := make(map[string]string, len(Rules))
	for _, rule := range Rules {
		byID[rule.ID] = rule.Severity
	}
	return byID
}()

// Finding is one rule a skill breaks.
type Finding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Skill    string `json:"skill"`
	// Path is the file, or the skill's folder, in the source.
	Path    string `json:"path"`
	Message string `json:"message"`
}

// Report is the result of linting one source.
type Report struct {
	Root     string    `json:"root"`
	Skills   int       `json:"skills"`
	Errors   int       `json:"errors"`
	Warnings int       `json:"warnings"`
	Findings []Finding `json:"findings"`
}

// Failed reports whether the source fails: on any error, and with strict
// on any warning.
func (r Report) Failed(strict bool) bool {
	return r.Errors > 0 || (strict && r.Warnings > 0)
}

// Source lints every skill in the source at root.
func Source(root string) (Report, error) {
	report := Report{Root: root, Findings: []Finding{}}
	entries, err := mount.EnumerateSourceEntries(sources.CatalogSource{Name: "source", Root: root})
	if err != nil {
		return Report{}, err
	}

	type skill struct {
		name  string
		dir   string
		main  string
		files []string
	}
	found := map[string]*skill{}
	var order []string
	for _, entry := range entries {
		rel := entry.SourceRel
		if rel == "" {
			rel = entry.RelativePath
		}
		name, rest, ok := mount.SkillParts(rel)
		if !ok {
			continue
		}
		dir := strings.TrimSuffix(rel, "/"+rest)
		item := found[dir]
		if item == nil {
			item = &skill{name: name, dir: dir}
			found[dir] = item
			order = append(order, dir)
		}
		item.files = append(item.files, rest)
		if rest == "SKILL.md" {
			item.main = entry.FullPath
		}
	}
	sort.Strings(order)

	for _, dir := range order {
		item := found[dir]
		report.Skills++
		add := func(rule string, where string, format string, args ...any) {
			report.Findings = append(report.Findings, Finding{
				Rule: rule, Severity: severityOf[rule], Skill: item.name, Path: where, Message: fmt.Sprintf(format, args...),
			})
		}

		if err := skills.ValidateName(item.name); err != nil {
			add("skill.name.invalid", dir, "%v", err)
		}
		for _, file := range item.files {
			if isMCPConfig(file) {
				add("skill.mcp.inside", dir+"/"+file, "%s is MCP server configuration inside a skill. Move it to the source's mcp/ folder, where a policy can allow or block it and a review sees it", file)
			}
		}
		if item.main == "" {
			add("skill.file.missing", dir, "%s has no SKILL.md, so no tool reads it as a skill", dir)
			continue
		}

		where := dir + "/SKILL.md"
		content, err := os.ReadFile(item.main)
		if err != nil {
			return Report{}, err
		}
		fields, body := catalog.Frontmatter(content)
		if len(fields) == 0 && !startsWithFrontmatter(content) {
			add("skill.frontmatter.missing", where, "SKILL.md does not start with frontmatter (a --- line, name and description, a --- line)")
		} else {
			switch declared := fields["name"]; {
			case declared == "":
				add("skill.name.missing", where, "the frontmatter has no name; add name: %s", item.name)
			case declared == catalog.NotText:
				add("skill.name.mismatch", where, "the frontmatter's name is not a line of text (a list, or a table), and the folder is %s. Write name: %s", item.name, item.name)
			case declared != item.name:
				add("skill.name.mismatch", where, "the frontmatter says name: %s and the folder is %s. Claude Code goes by the folder and Codex by the name, so the skill has two names", declared, item.name)
			}
			description := fields["description"]
			switch length := len([]rune(description)); {
			case description == "" || description == catalog.NotText:
				add("skill.description.missing", where, "the frontmatter has no description, so a tool cannot tell when to use the skill")
			case length > MaxDescription:
				add("skill.description.over_limit", where, "the description is %d characters; the limit is %d", length, MaxDescription)
			case length > LongDescription:
				add("skill.description.long", where, "the description is %d characters; over %d it costs context in every session, used or not. Say what the skill does and when to use it, and move the rest into the body", length, LongDescription)
			}
			for _, key := range []string{"mcpServers", "mcp_servers", "mcp-servers", "mcp"} {
				if _, has := fields[key]; has {
					add("skill.mcp.inside", where, "the frontmatter sets %s: MCP server configuration inside a skill. Move it to the source's mcp/ folder", key)
				}
			}
		}

		if lines := strings.Count(strings.TrimRight(body, "\n"), "\n") + 1; strings.TrimSpace(body) != "" && lines > MaxBodyLines {
			add("skill.body.long", where, "SKILL.md runs to %d lines after the frontmatter; over %d, move reference material into files beside it and name them where they are needed", lines, MaxBodyLines)
		}
		prose := withoutCodeBlocks(body)
		if len(numberedStep.FindAllString(prose, -1)) < 2 {
			add("skill.steps.missing", where, "the body has no numbered steps (1. 2. 3.), so nothing says what order the work is done in")
		}
		if !strings.Contains(body, "```") && !inlineCode.MatchString(body) {
			add("skill.commands.missing", where, "the body gives no command or file name in code formatting; say exactly what to run")
		}
		if !saysHowToCheck.MatchString(body) {
			add("skill.verify.missing", where, "the body never says how to check the result (what to run, and what it should show)")
		}
		if !hasRecoverySection(prose) {
			add("skill.recovery.missing", where, "no section says what to do when a step fails; add one, with a heading such as \"If something fails\"")
		}
	}

	for _, finding := range report.Findings {
		if finding.Severity == SeverityError {
			report.Errors++
		} else {
			report.Warnings++
		}
	}
	return report, nil
}

var (
	numberedStep   = regexp.MustCompile(`(?m)^[ \t]{0,3}\d{1,2}[.)][ \t]+\S`)
	inlineCode     = regexp.MustCompile("`[^`\n]+`")
	saysHowToCheck = regexp.MustCompile(`(?i)\b(verify|verifies|verified|check that|check the|checks? (it|whether|if)|confirm|expect(s|ed)?|should (see|print|show|return|pass|exit|be|say|list)|make sure|ensure|passes|exit (status|code)|done when|succeeded|success)\b`)
	recoveryWords  = regexp.MustCompile(`(?i)(recover|troubleshoot|fail|error|wrong|rollback|roll back|undo|problem|stuck|does not work|doesn't work)`)
	headingLine    = regexp.MustCompile(`^[ \t]{0,3}#{1,6}[ \t]+(.*)$`)
	boldLead       = regexp.MustCompile(`^[ \t]{0,3}(?:[-*][ \t]+)?\*\*([^*]+)\*\*`)
)

// hasRecoverySection looks for a heading, or a paragraph led by bold text,
// that is about something going wrong.
func hasRecoverySection(prose string) bool {
	for _, line := range strings.Split(prose, "\n") {
		if match := headingLine.FindStringSubmatch(line); match != nil && recoveryWords.MatchString(match[1]) {
			return true
		}
		if match := boldLead.FindStringSubmatch(line); match != nil && recoveryWords.MatchString(match[1]) {
			return true
		}
	}
	return false
}

// withoutCodeBlocks drops fenced code, so a numbered list or a heading in
// an example is not taken for the skill's own.
func withoutCodeBlocks(body string) string {
	var kept []string
	fenced := false
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fenced = !fenced
			continue
		}
		if !fenced {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func startsWithFrontmatter(content []byte) bool {
	text := strings.TrimPrefix(strings.ReplaceAll(string(content), "\r\n", "\n"), "\xef\xbb\xbf")
	if !strings.HasPrefix(text, "---\n") {
		return false
	}
	return strings.Contains(text[len("---\n"):], "\n---")
}

// isMCPConfig reports whether a file inside a skill, named by its path
// below the skill's folder, is MCP server configuration.
func isMCPConfig(rest string) bool {
	base := strings.ToLower(path.Base(rest))
	switch base {
	case ".mcp.json", "mcp.json", "mcp.toml", ".mcp.toml", "mcp.yml", "mcp.yaml":
		return true
	}
	if strings.HasSuffix(base, ".mcp.json") {
		return true
	}
	for _, segment := range strings.Split(strings.ToLower(path.Dir(rest)), "/") {
		if segment == "mcp" || segment == ".mcp" {
			return true
		}
	}
	return false
}
