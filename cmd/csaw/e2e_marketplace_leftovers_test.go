package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A marketplace is published from the folder an export writes. When the
// source drops a profile, the plugin that profile gave is still in that
// folder, and --check used to pass over it: it looked only inside the
// plugins it was about to write. --force left it there as well.
func TestE2EMarketplaceCheckNamesLeftoversAndForceRemovesAPluginTheSourceDropped(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":            "backend:\n  include:\n    - skills/api/**\nfrontend:\n  include:\n    - skills/ui/**\n",
		"skills/api/SKILL.md": "---\nname: api\ndescription: Work on the API\n---\n",
		"skills/ui/SKILL.md":  "---\nname: ui\ndescription: Work on the UI\n---\n",
	})
	env.run("source", "add", "team", reg)
	market := filepath.Join(filepath.Dir(env.projectDir), "market")
	export := []string{"export", "marketplace", "team", "--out", market, "--version", "1.0.0"}
	with := func(flags ...string) []string { return append(append([]string{}, export...), flags...) }

	env.run(export...)
	// The repository the marketplace is published from has files of its
	// own beside what the export writes. They are not the export's.
	writeFile(t, filepath.Join(market, "README.md"), "# our marketplace\n")
	writeFile(t, filepath.Join(market, ".github", "workflows", "publish.yml"), "on: push\n")
	if doc, err := env.jsonRun(with("--check")...); err != nil || at(doc, "result", "up_to_date") != true {
		t.Fatalf("marketplace --check with a README beside the export = %v (%v)", doc, err)
	}

	// The source drops a profile, and two files arrive that no export wrote.
	writeFile(t, filepath.Join(reg, "csaw.yml"), "backend:\n  include:\n    - skills/api/**\n")
	writeFile(t, filepath.Join(market, "plugins", "stray", "note.txt"), "not an export")
	writeFile(t, filepath.Join(market, ".claude-plugin", "plugin.json"), "{}\n")
	leftovers := []string{".claude-plugin/plugin.json", "plugins/stray/note.txt"}

	doc, err := env.jsonRun(with("--check")...)
	if exitCode(err) != 4 || errorCode(err) != "export.stale" {
		t.Fatalf("marketplace --check with a dropped plugin: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
	extra := strs(at(doc, "result", "extra"))
	for _, want := range append([]string{"plugins/team-frontend/.claude-plugin/plugin.json", "plugins/team-frontend/skills/ui/SKILL.md"}, leftovers...) {
		if !contains(extra, want) {
			t.Errorf("marketplace --check does not name %s as extra: %v", want, extra)
		}
	}
	for _, path := range extra {
		if strings.HasPrefix(path, "README") || strings.HasPrefix(path, ".github") || strings.HasPrefix(path, "plugins/team-backend/") {
			t.Errorf("marketplace --check calls %s extra", path)
		}
	}

	// The plan says which of them --force takes out.
	plan := env.dryRun(with("--force")...)
	said := map[string]string{}
	for _, step := range at(plan, "result", "plan").([]any) {
		said[at(step, "path").(string)] = at(step, "action").(string)
	}
	if said["plugins/team-frontend/skills/ui/SKILL.md"] != "remove" || said["plugins/stray/note.txt"] != "leave" || said[".claude-plugin/plugin.json"] != "leave" {
		t.Errorf("the plan of a forced export = %v", said)
	}

	doc, err = env.jsonRun(with("--force")...)
	if err != nil || !contains(strs(at(doc, "result", "removed")), "team-frontend") {
		t.Fatalf("marketplace --force = %v (%v); want team-frontend removed", doc, err)
	}
	if _, err := os.Stat(filepath.Join(market, "plugins", "team-frontend")); !os.IsNotExist(err) {
		t.Errorf("the plugin the source dropped is still in the marketplace: %v", err)
	}
	for _, rel := range append([]string{"README.md", ".github/workflows/publish.yml", "plugins/team-backend/skills/api/SKILL.md"}, leftovers...) {
		if _, err := os.Stat(filepath.Join(market, filepath.FromSlash(rel))); err != nil {
			t.Errorf("%s was removed by --force: %v", rel, err)
		}
	}

	// What csaw did not write it does not remove, and it goes on saying so.
	if out := env.said(with("--force")...); !strings.Contains(out, "plugins/stray/note.txt") || !strings.Contains(out, "did not write") {
		t.Errorf("a forced export does not say what it left:\n%s", out)
	}
	doc, err = env.jsonRun(with("--check")...)
	extra = strs(at(doc, "result", "extra"))
	sort.Strings(extra)
	if exitCode(err) != 4 || strings.Join(extra, ",") != strings.Join(leftovers, ",") {
		t.Fatalf("marketplace --check after --force: exit %d, extra %v; want exactly %v", exitCode(err), extra, leftovers)
	}
	for _, rel := range leftovers {
		if err := os.Remove(filepath.Join(market, filepath.FromSlash(rel))); err != nil {
			t.Fatal(err)
		}
	}
	if doc, err := env.jsonRun(with("--check")...); err != nil || at(doc, "result", "up_to_date") != true {
		t.Fatalf("marketplace --check once the leftovers are gone = %v (%v)", doc, err)
	}
}
