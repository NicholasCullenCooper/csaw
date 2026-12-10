package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// treeOf reads every file below dir, by path from dir.
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		content, err := os.ReadFile(path)
		tree[filepath.ToSlash(rel)] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func sameTree(a map[string]string, b map[string]string) []string {
	var differ []string
	for name, content := range a {
		if other, ok := b[name]; !ok || other != content {
			differ = append(differ, name)
		}
	}
	for name := range b {
		if _, ok := a[name]; !ok {
			differ = append(differ, name)
		}
	}
	sort.Strings(differ)
	return differ
}

// What a pipeline in the source's repository does: export, and fail the
// build when the published copy is behind the source.
func TestE2EExportCheckSaysWhenAPublishedPluginIsBehindItsSource(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":                  "all:\n  include:\n    - skills/**\n    - agents/**\n",
		"skills/demo/SKILL.md":      "---\nname: demo\ndescription: a demo skill\n---\n",
		"skills/demo/scripts/go.sh": "#!/bin/sh\n",
		"agents/reviewer.md":        "---\nname: reviewer\ndescription: Reviews changes\n---\n",
	})
	env.run("source", "add", "team", reg)
	dist := filepath.Join(filepath.Dir(env.projectDir), "dist")
	plugin := filepath.Join(dist, "plugin")

	// Nothing published yet: --check fails, says what is missing, and
	// writes nothing.
	doc, err := env.jsonRun("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0", "--check")
	if exitCode(err) != 4 || errorCode(err) != "export.stale" {
		t.Fatalf("export --check with nothing published: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
	if at(doc, "result", "up_to_date") != false || len(strs(at(doc, "result", "missing"))) == 0 {
		t.Fatalf("export --check result = %v", doc)
	}
	if _, statErr := os.Stat(plugin); !os.IsNotExist(statErr) {
		t.Fatal("export --check wrote the plugin")
	}

	// A dry run of the export itself writes nothing either.
	plan, err := env.jsonRun("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0", "--dry-run")
	if err != nil || at(plan, "dry_run") != true || len(at(plan, "result", "plan").([]any)) == 0 {
		t.Fatalf("export --dry-run = %v (%v)", plan, err)
	}
	if _, statErr := os.Stat(plugin); !os.IsNotExist(statErr) {
		t.Fatal("export --dry-run wrote the plugin")
	}

	env.run("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0")
	if doc, err := env.jsonRun("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0", "--check"); err != nil || at(doc, "result", "up_to_date") != true {
		t.Fatalf("export --check on a fresh export = %v (%v)", doc, err)
	}
	// The same source exports to the same files, wherever it is written.
	second := filepath.Join(dist, "second")
	env.run("export", "plugin", "team/all", "--out", second, "--version", "1.0.0", "--name", "team-all")
	if differ := sameTree(treeOf(t, plugin), treeOf(t, second)); len(differ) != 0 {
		t.Fatalf("two exports of one source differ in %v", differ)
	}

	// The source gains a skill and changes one. The published copy is now
	// behind, and --check names both without touching it.
	writeFile(t, filepath.Join(reg, "skills", "deploy", "SKILL.md"), "---\nname: deploy\ndescription: Ship a build\n---\n")
	writeFile(t, filepath.Join(reg, "skills", "demo", "SKILL.md"), "---\nname: demo\ndescription: a demo skill, improved\n---\n")
	published := treeOf(t, plugin)
	doc, err = env.jsonRun("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0", "--check")
	if exitCode(err) != 4 || errorCode(err) != "export.stale" || !strings.Contains(err.Error(), "--force in place of --check") {
		t.Fatalf("export --check on a stale export: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
	if missing, changed := strs(at(doc, "result", "missing")), strs(at(doc, "result", "changed")); !contains(missing, "skills/deploy/SKILL.md") || !contains(changed, "skills/demo/SKILL.md") {
		t.Fatalf("export --check: missing %v, changed %v", missing, changed)
	}
	if differ := sameTree(published, treeOf(t, plugin)); len(differ) != 0 {
		t.Fatalf("export --check changed %v", differ)
	}

	// Published again, it passes; and a file left over from before is
	// caught as extra once the source drops it.
	env.run("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0", "--force")
	env.run("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0", "--check")
	if err := os.RemoveAll(filepath.Join(reg, "skills", "deploy")); err != nil {
		t.Fatal(err)
	}
	doc, err = env.jsonRun("export", "plugin", "team/all", "--out", plugin, "--version", "1.0.0", "--check")
	if exitCode(err) != 4 || !contains(strs(at(doc, "result", "extra")), "skills/deploy/SKILL.md") {
		t.Fatalf("export --check with a file the source dropped: exit %d, %v", exitCode(err), doc)
	}
}

func TestE2EMarketplaceCheckCoversEveryPlugin(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":            "backend:\n  include:\n    - skills/api/**\nfrontend:\n  include:\n    - skills/ui/**\n",
		"skills/api/SKILL.md": "---\nname: api\ndescription: Work on the API\n---\n",
		"skills/ui/SKILL.md":  "---\nname: ui\ndescription: Work on the UI\n---\n",
	})
	env.run("source", "add", "team", reg)
	market := filepath.Join(filepath.Dir(env.projectDir), "market")

	env.run("export", "marketplace", "team", "--out", market, "--version", "1.0.0")
	if doc, err := env.jsonRun("export", "marketplace", "team", "--out", market, "--version", "1.0.0", "--check"); err != nil || at(doc, "result", "up_to_date") != true {
		t.Fatalf("marketplace --check on a fresh export = %v (%v)", doc, err)
	}
	writeFile(t, filepath.Join(reg, "skills", "ui", "SKILL.md"), "---\nname: ui\ndescription: Work on the UI, carefully\n---\n")
	doc, err := env.jsonRun("export", "marketplace", "team", "--out", market, "--version", "1.0.0", "--check")
	if exitCode(err) != 4 || errorCode(err) != "export.stale" {
		t.Fatalf("marketplace --check on a stale export: exit %d, code %s (%v)", exitCode(err), errorCode(err), err)
	}
	changed := strings.Join(strs(at(doc, "result", "changed")), "\n")
	if !strings.Contains(changed, "skills/ui/SKILL.md") || strings.Contains(changed, "skills/api/SKILL.md") {
		t.Fatalf("marketplace --check changed = %v", changed)
	}
}
