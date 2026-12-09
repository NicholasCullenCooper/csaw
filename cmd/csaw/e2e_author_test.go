package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// authorsSource registers a source as its author keeps it: profiles that
// extend each other, two of them with mistakes, and a skill being tried out
// beside the stable ones.
func authorsSource(env *e2eEnv) string {
	root := env.createRegistry("team", map[string]string{
		"csaw.yml": `base:
  description: what every project gets
  include: [AGENTS.md]
backend:
  extends: base
  include: [rules/go.md, skills/**]
labs:
  extends: backend
  includeExperimental: true
typo:
  extends: bse
  include: [rules/go.md]
loop-a:
  extends: loop-b
loop-b:
  extends: loop-a
`,
		"AGENTS.md":                           "instructions",
		"rules/go.md":                         "go",
		"skills/review/SKILL.md":              "---\nname: review\ndescription: review\n---\nstable\n",
		"skills/experimental/debug/SKILL.md":  "---\nname: debug\ndescription: debug\n---\nbeing tried\n",
		"skills/experimental/review/SKILL.md": "---\nname: review\ndescription: review\n---\nthe next version\n",
	})
	env.run("source", "add", "team", root)
	return root
}

// One profile with a mistake in it failed csaw profile list for every
// profile of every source, and the error named neither the profile nor the
// source: "profile cycle detected", or "unknown profile team/bse".
func TestE2EProfileListShowsTheRestWhenOneProfileCannotBeResolved(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	authorsSource(env)

	for _, args := range [][]string{{"profile", "list"}, {"profile"}} {
		out := env.said(args...)
		for _, want := range []string{
			"team/backend",
			"team/base  what every project gets",
			"team/typo cannot be used: profile team/typo extends team/bse, and there is no profile of that name",
			"team/loop-a cannot be used: profile cycle: team/loop-a extends team/loop-b extends team/loop-a",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("csaw %s should say %q:\n%s", strings.Join(args, " "), want, out)
			}
		}
	}

	// Asked for by name, each says which profile holds the mistake.
	_, err := env.runAllowError("use", "team/typo", "--tools", "claude")
	if err == nil || !strings.Contains(err.Error(), "profile team/typo extends team/bse") || !strings.Contains(err.Error(), "team/base") {
		t.Errorf("use team/typo should name the profile, the parent it asks for, and what the source has: %v", err)
	}
	_, err = env.runAllowError("profile", "show", "team/loop-b")
	if err == nil || !strings.Contains(err.Error(), "team/loop-b extends team/loop-a extends team/loop-b") {
		t.Errorf("profile show team/loop-b should give the cycle: %v", err)
	}
	// And the profiles that are right are not held up by the ones that are not.
	env.run("use", "team/backend", "--tools", "claude")
	if !env.fileExists(".claude/rules/go.md") {
		t.Error("team/backend was not mounted")
	}
}

// A skill being tried out under the name of a stable one lands on the
// stable one's path. The error said "multiple sources with equal priority
// provide the same target path: ... (team, team)" and advised --priority.
func TestE2EAnExperimentalCopyOfAStableSkillIsNamedAsSuch(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	authorsSource(env)

	_, err := env.runAllowError("use", "team/labs", "--tools", "claude")
	if err == nil {
		t.Fatal("two files were mounted at one path")
	}
	for _, want := range []string{
		"two files of one source would be mounted at the same path",
		"skills/experimental/review/SKILL.md and skills/review/SKILL.md, both in team",
		"Rename the experimental one",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error should say %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "--priority") || strings.Contains(err.Error(), "(team, team)") {
		t.Errorf("priority is between sources and settles nothing here:\n%v", err)
	}
}

// csaw promote with the source left off took the first folder of the path
// for the source and complained about a path nobody had typed; its other
// refusals gave an absolute path and no way on.
func TestE2EPromoteSaysWhatIsWrong(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	root := authorsSource(env)

	cases := []struct {
		arg  string
		want []string
	}{
		{"skills/experimental/debug", []string{`source "skills" not found`, "csaw promote <source>/skills/experimental/<name>"}},
		{"team/skills/experimental/nope", []string{"source team has no skills/experimental/nope", "Its experimental skills: debug, review"}},
		{"team/skills/experimental/review", []string{"source team already has skills/review", "Give the experimental one another name"}},
	}
	for _, tc := range cases {
		_, err := env.runAllowError("promote", tc.arg)
		if err == nil {
			t.Errorf("csaw promote %s should be refused", tc.arg)
			continue
		}
		for _, want := range tc.want {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("csaw promote %s should say %q:\n%v", tc.arg, want, err)
			}
		}
	}

	env.run("promote", "team/skills/experimental/debug")
	if _, err := os.Stat(filepath.Join(root, "skills", "debug", "SKILL.md")); err != nil {
		t.Errorf("the skill should be at skills/debug: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "skills", "experimental", "debug")); !os.IsNotExist(err) {
		t.Errorf("the skill should be gone from skills/experimental (stat error = %v)", err)
	}
}

// A marketplace holds one plugin per profile of a source. A profile of that
// source that cannot be resolved stops the export and is named; one in
// some other source is not this export's business, and used to fail it.
func TestE2EExportMarketplaceIsStoppedOnlyByItsOwnSourcesProfiles(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()
	authorsSource(env)
	other := env.createRegistry("other", map[string]string{
		"csaw.yml":  "default:\n  include: [AGENTS.md]\n",
		"AGENTS.md": "the other source",
	})
	env.run("source", "add", "other", other)
	out := filepath.Join(filepath.Dir(env.projectDir), "dist")

	env.run("export", "marketplace", "other", "--out", filepath.Join(out, "other"))
	if _, err := os.Stat(filepath.Join(out, "other", ".claude-plugin", "marketplace.json")); err != nil {
		t.Errorf("the marketplace of a source with no mistakes should be written: %v", err)
	}

	_, err := env.runAllowError("export", "marketplace", "team", "--out", filepath.Join(out, "team"))
	if err == nil || !strings.Contains(err.Error(), "team/loop-a") {
		t.Errorf("the export should name the profile of its source that cannot be resolved: %v", err)
	}
}
