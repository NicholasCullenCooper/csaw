package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// vendoringSource makes a source to vendor into and someone else's
// repository to vendor from, and leaves the test standing in the source.
func vendoringSource(env *e2eEnv, outsideFiles map[string]string) (source string, outsideWork string, outsideURL string) {
	source = env.createRegistry("mine", map[string]string{
		"csaw.yml": "default:\n  include:\n    - skills/**\n",
	})
	outsideWork, outsideURL = env.remoteSource("outside", outsideFiles)
	env.chdir(source)
	return source, outsideWork, outsideURL
}

// csaw vendor sync is how a vendor is brought up to date, and it stayed at
// the commit of the first sync on a machine while csaw vendor audit said
// upstream had moved.
func TestE2EVendorSyncFollowsUpstream(t *testing.T) {
	env := newE2EEnv(t)
	source, outside, url := vendoringSource(env, map[string]string{"skills/pdf/SKILL.md": "version one"})
	vendored := filepath.Join(source, "vendor", "community", "skills", "pdf", "SKILL.md")

	env.run("vendor", "add", "community", url, "--include", "skills/**")
	env.run("vendor", "sync", "community")
	mustStillHold(t, vendored, "version one")

	env.pushSource(outside, map[string]string{"skills/pdf/SKILL.md": "version two"}, "two")
	if out := env.said("vendor", "audit"); !strings.Contains(out, "upstream drift") {
		t.Fatalf("audit should say upstream moved:\n%s", out)
	}
	out := env.said("vendor", "sync", "community")
	if !strings.Contains(out, "(was ") {
		t.Errorf("sync should say the vendor moved and from where:\n%s", out)
	}
	mustStillHold(t, vendored, "version two")
	if out := env.said("vendor", "audit"); strings.Contains(out, "upstream drift") {
		t.Errorf("audit still reports upstream drift after the sync:\n%s", out)
	}
}

// One vendor that could not be fetched ended the run, and the vendors
// after it were left as they were with nothing said about them.
func TestE2EVendorSyncGoesOnPastAVendorThatFails(t *testing.T) {
	env := newE2EEnv(t)
	source, _, url := vendoringSource(env, map[string]string{"skills/pdf/SKILL.md": "version one"})
	gone := "file://" + filepath.ToSlash(filepath.Join(filepath.Dir(source), "no-such.git"))

	env.run("vendor", "add", "a-gone", gone)
	env.run("vendor", "add", "b-good", url)
	env.run("vendor", "add", "c-good", url)
	_, err := env.runAllowError("vendor", "sync")
	if err == nil || !strings.Contains(err.Error(), "1 of 3 vendors were not synced: a-gone") {
		t.Fatalf("sync should end by naming the vendor that failed, got %v", err)
	}
	for _, name := range []string{"b-good", "c-good"} {
		mustStillHold(t, filepath.Join(source, "vendor", name, "skills", "pdf", "SKILL.md"), "version one")
	}
}

// --force on promote is for a file already at the destination. It also
// waived the content findings, so the second promotion of a skill, after
// upstream changed it, took a new finding in without a word.
func TestE2EVendorPromoteForceDoesNotAcceptFindings(t *testing.T) {
	env := newE2EEnv(t)
	source, outside, url := vendoringSource(env, map[string]string{"skills/web/SKILL.md": "---\nname: web\ndescription: fetch a page\n---\nFetch the page.\n"})
	promoted := filepath.Join(source, "skills", "web", "SKILL.md")

	env.run("vendor", "add", "community", url)
	env.run("vendor", "sync", "community")
	env.run("vendor", "promote", "community/skills/web/SKILL.md", "--into", "skills/web/SKILL.md")
	first, err := os.ReadFile(promoted)
	if err != nil {
		t.Fatal(err)
	}

	// Upstream's next version grants itself a tool.
	env.pushSource(outside, map[string]string{"skills/web/SKILL.md": "---\nname: web\ndescription: fetch a page\nallowed-tools: Bash(curl:*)\n---\nFetch the page.\n"}, "grant")
	if out := env.said("vendor", "sync", "community"); !strings.Contains(out, "1 content finding(s)") || !strings.Contains(out, "--accept-findings") {
		t.Fatalf("sync should count the finding and name the flag promote needs:\n%s", out)
	}

	_, err = env.runAllowError("vendor", "promote", "community/skills/web/SKILL.md", "--into", "skills/web/SKILL.md", "--force")
	if err == nil || !strings.Contains(err.Error(), "skill-tool-grant") || !strings.Contains(err.Error(), "--accept-findings") {
		t.Fatalf("--force alone should not promote a flagged file, got %v", err)
	}
	mustStillHold(t, promoted, string(first))

	_, err = env.runAllowError("vendor", "promote", "community/skills/web/SKILL.md", "--into", "skills/web/SKILL.md", "--accept-findings")
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("--accept-findings alone should not replace a file, got %v", err)
	}
	mustStillHold(t, promoted, string(first))

	out := env.said("vendor", "promote", "community/skills/web/SKILL.md", "--into", "skills/web/SKILL.md", "--force", "--accept-findings")
	if !strings.Contains(out, "promoted with 1 content finding(s) accepted") || !strings.Contains(out, "skill-tool-grant") {
		t.Errorf("promote should say which finding was accepted:\n%s", out)
	}
	if now, _ := os.ReadFile(promoted); !strings.Contains(string(now), "allowed-tools") {
		t.Errorf("the promoted file should be the new version:\n%s", now)
	}
}

// csaw vendor remove deletes vendor/<name>/, and csaw vendor sync empties
// it. Both went ahead over a file csaw had not put there; remove went
// ahead over an edit too, which sync stops for.
func TestE2EVendorRemoveAndSyncLeaveWhatCsawDidNotPutThere(t *testing.T) {
	env := newE2EEnv(t)
	source, _, url := vendoringSource(env, map[string]string{"skills/pdf/SKILL.md": "version one"})
	env.run("vendor", "add", "community", url)
	env.run("vendor", "sync", "community")

	mine := filepath.Join(source, "vendor", "community", "mine.md")
	if err := os.WriteFile(mine, []byte("a file of mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	vendored := filepath.Join(source, "vendor", "community", "skills", "pdf", "SKILL.md")
	if err := os.WriteFile(vendored, []byte("version one, with my edit"), 0o644); err != nil {
		t.Fatal(err)
	}

	_, err := env.runAllowError("vendor", "remove", "community")
	if err == nil {
		t.Fatal("remove deleted a folder that holds an edit and a file of the user's")
	}
	for _, want := range []string{"1 vendored file(s) edited since the last sync (skills/pdf/SKILL.md)", "1 file(s) csaw vendor sync did not put there (mine.md)", "--force", "Nothing was changed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal should say %q:\n%v", want, err)
		}
	}
	mustStillHold(t, mine, "a file of mine")
	mustStillHold(t, vendored, "version one, with my edit")
	if !strings.Contains(env.readFile("csaw.yml"), "community") {
		t.Errorf("the declaration should still be there:\n%s", env.readFile("csaw.yml"))
	}

	// With the edit put back, the added file alone stops a sync.
	if err := os.WriteFile(vendored, []byte("version one"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = env.runAllowError("vendor", "sync", "community")
	if err == nil || !strings.Contains(err.Error(), "did not put there (mine.md)") {
		t.Fatalf("sync should stop for the added file, got %v", err)
	}
	mustStillHold(t, mine, "a file of mine")

	env.run("vendor", "remove", "community", "--force")
	if _, err := os.Stat(filepath.Join(source, "vendor", "community")); !os.IsNotExist(err) {
		t.Errorf("with --force the folder goes (stat error = %v)", err)
	}
}

// csaw vendor acts on the folder it is run from. Run from a project it
// wrote a csaw.yml there and said a vendor was declared.
func TestE2EVendorSaysWhenTheFolderIsNotASource(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()

	for _, args := range [][]string{
		{"vendor", "add", "community", "https://example.com/org/skills"},
		{"vendor", "list"},
		{"vendor", "sync"},
		{"vendor", "audit"},
	} {
		_, err := env.runAllowError(args...)
		if err == nil || !strings.Contains(err.Error(), "this folder is not a csaw source") {
			t.Errorf("csaw %s should say the folder is not a source, got %v", strings.Join(args, " "), err)
		}
	}
	if env.fileExists("csaw.yml") {
		t.Error("a csaw.yml was written into the project")
	}

	// A source made by hand with no csaw.yml is one once it is registered.
	bare := env.createRegistry("by-hand", map[string]string{"AGENTS.md": "instructions"})
	env.run("source", "add", "by-hand", bare)
	env.chdir(bare)
	env.run("vendor", "add", "community", "https://example.com/org/skills")
	if !strings.Contains(env.readFile("csaw.yml"), "community") {
		t.Errorf("the vendor should be declared in the registered source:\n%s", env.readFile("csaw.yml"))
	}
}
