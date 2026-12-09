package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A project's policy arrives in the same pull request as the lock it is
// checked against: whoever adds a source to the lock can take the rule
// against it out of the policy, and csaw audit --lock then passes. With
// --policy the lock is held to a policy that pull request cannot write.
func TestE2EAuditAgainstAPolicyThePullRequestCannotChange(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	root := env.createRegistry("mine", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "instructions",
	})
	env.run("source", "add", "mine", root)
	env.run("use", "mine/default", "--tools", "claude")

	// The project's own policy, as the pull request left it: nothing in it
	// objects to the source.
	writeProjectFile(t, env, ".csaw/policy.yml", "required_kinds: [instructions]\n")
	for _, args := range [][]string{{"audit"}, {"audit", "--lock"}} {
		if out, err := env.runAllowError(args...); err != nil {
			t.Fatalf("csaw %s against the project's own policy = %v\n%s", strings.Join(args, " "), err, out)
		}
	}

	// The organization's policy, kept outside the project.
	outside := filepath.Join(filepath.Dir(env.projectDir), "org-policy.yml")
	if err := os.WriteFile(outside, []byte("allowed_sources: [\"git@example.com:org/approved.git\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"audit", "--policy", outside}, {"audit", "--lock", "--policy", outside}} {
		_, err := env.runAllowError(args...)
		if err == nil {
			t.Errorf("csaw %s passed a source the given policy does not allow", strings.Join(args, " "))
		}
		out := env.said(args...)
		for _, want := range []string{"source.allowed.unlisted", "given with --policy", "org-policy.yml"} {
			if !strings.Contains(out, want) {
				t.Errorf("csaw %s should say %q:\n%s", strings.Join(args, " "), want, out)
			}
		}
		if strings.Contains(out, "kind.required") {
			t.Errorf("csaw %s applied the project's own policy as well:\n%s", strings.Join(args, " "), out)
		}
	}
	if out := env.said("audit", "--lock", "--json", "--policy", outside); !strings.Contains(out, `"policy_given": true`) {
		t.Errorf("the JSON report should say the policy was given:\n%s", out)
	}

	// What is not a plain file there is not read as a policy.
	if _, err := env.runAllowError("audit", "--policy", filepath.Join(filepath.Dir(outside), "nowhere.yml")); err == nil || !strings.Contains(err.Error(), "there is no policy file at") {
		t.Errorf("a policy file that is not there = %v", err)
	}
	link := filepath.Join(filepath.Dir(outside), "link.yml")
	if err := os.Symlink(outside, link); err == nil {
		if _, err := env.runAllowError("audit", "--policy", link); err == nil || !strings.Contains(err.Error(), "only from a plain file") {
			t.Errorf("a link given as the policy = %v", err)
		}
	}
	if _, err := env.runAllowError("audit", "--init", "--policy", outside); err == nil || !strings.Contains(err.Error(), "--init cannot be combined") {
		t.Errorf("--init with --policy = %v", err)
	}
	if got := readProjectFile(t, env, ".csaw/policy.yml"); got != "required_kinds: [instructions]\n" {
		t.Errorf("the project's own policy changed:\n%s", got)
	}
}

// csaw use takes a profile as its argument and csaw mount takes paths. A
// profile's name given to csaw mount matched no path, and the error only
// said to check the source, profile, path, or kind filter.
func TestE2EMountSaysWhenItsArgumentIsAProfile(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	team := env.createRegistry("team", map[string]string{
		"csaw.yml":    "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md":   "instructions",
		"rules/go.md": "go",
	})
	mine := env.createRegistry("mine", map[string]string{
		"csaw.yml":      "extra:\n  include: [rules/**]\n",
		"rules/mine.md": "mine",
	})
	env.run("source", "add", "team", team)
	env.run("source", "add", "mine", mine)
	env.run("use", "team/default", "--tools", "claude")

	_, err := env.runAllowError("mount", "mine/extra", "--tools", "claude")
	if err == nil {
		t.Fatal("a profile name given as a path matched something")
	}
	for _, want := range []string{"mine/extra is the name of a profile", "csaw use mine/extra", "csaw mount --profile mine/extra --keep"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should say %q:\n%v", want, err)
		}
	}
	if !env.fileExists("AGENTS.md") {
		t.Error("a mount that matched nothing took away what was mounted")
	}

	// What the message offers does what it says.
	env.run("mount", "--profile", "mine/extra", "--keep", "--tools", "claude")
	if !env.fileExists(".claude/rules/mine.md") || !env.fileExists("AGENTS.md") {
		t.Error("--profile with --keep should add the profile to what is mounted")
	}

	// A pattern that is no profile's name gets the general message.
	_, err = env.runAllowError("mount", "team/nothing/**", "--tools", "claude")
	if err == nil || strings.Contains(err.Error(), "name of a profile") || !strings.Contains(err.Error(), "no source files matched") {
		t.Errorf("a pattern that matches nothing = %v", err)
	}
}
