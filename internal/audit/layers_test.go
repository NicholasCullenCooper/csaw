package audit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
)

// No test reads the policy of the machine it runs on.
func init() {
	SystemPolicyPath = ""
	os.Unsetenv(OrgPolicyEnv)
}

func writeLockFor(t *testing.T, projectRoot string, file lock.File) {
	t.Helper()
	if err := lock.Write(projectRoot, file); err != nil {
		t.Fatalf("write lock: %v", err)
	}
}

func lockWithSizes() lock.File {
	return lock.File{
		Version: lock.Version,
		Tools:   []string{"claude"},
		Sources: []lock.SourceLock{{Name: "team", Kind: "remote", URL: "git@example.com:org/team.git", RefResolved: strings.Repeat("a", 40)}},
		Entries: []lock.EntryLock{
			{Path: "AGENTS.md", Source: "team", SourcePath: "AGENTS.md", Mode: "copy", ContentSHA256: strings.Repeat("1", 64), Bytes: 400},
			{Path: ".claude/rules/go.md", Source: "team", SourcePath: "rules/go.md", Mode: "copy", ContentSHA256: strings.Repeat("2", 64), Bytes: 200},
			{Path: ".claude/skills/review/SKILL.md", Source: "team", SourcePath: "skills/review/SKILL.md", Mode: "copy", ContentSHA256: strings.Repeat("3", 64), Bytes: 4000},
		},
	}
}

func findingsByID(report Report) map[string][]Finding {
	byID := map[string][]Finding{}
	for _, finding := range report.Findings {
		byID[finding.ID] = append(byID[finding.ID], finding)
	}
	return byID
}

func writePolicyFile(t *testing.T, path string, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAContextLimitInThePolicyIsHeldAgainstTheLock(t *testing.T) {
	tests := []struct {
		name    string
		policy  string
		want    string
		notWant string
	}{
		// 400+200+4000 bytes is 100+50+1000 tokens.
		{"under the limit", "max_context_tokens: 1150\n", "budget.within", "budget.exceeded"},
		{"over the limit", "max_context_tokens: 1149\n", "budget.exceeded", "budget.within"},
		{"always-read part under", "max_always_tokens: 150\n", "budget.always.within", "budget.always.exceeded"},
		{"always-read part over", "max_always_tokens: 149\n", "budget.always.exceeded", "budget.always.within"},
		{"zero is no limit", "max_context_tokens: 0\nblocked_kinds: [mcp]\n", "kind.blocked.clear", "budget.within"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			projectRoot := t.TempDir()
			writeLockFor(t, projectRoot, lockWithSizes())
			writePolicyFile(t, filepath.Join(projectRoot, ".csaw", "policy.yml"), test.policy)

			report, err := RunLock(projectRoot)
			if err != nil {
				t.Fatalf("RunLock: %v", err)
			}
			byID := findingsByID(report)
			if len(byID[test.want]) != 1 {
				t.Fatalf("want one %s finding, got %+v", test.want, report.Findings)
			}
			if len(byID[test.notWant]) != 0 {
				t.Fatalf("want no %s finding, got %+v", test.notWant, byID[test.notWant])
			}
			if report.Budget == nil || report.Budget.Tokens != 1150 || report.Budget.AlwaysTokens != 150 {
				t.Fatalf("budget in the report = %+v, want 1150 tokens, 150 always", report.Budget)
			}
		})
	}
}

func TestALimitThatCannotBeCheckedIsAnErrorNotAPass(t *testing.T) {
	projectRoot := t.TempDir()
	locked := lockWithSizes()
	locked.Entries[2].Bytes = 0 // as a csaw before sizes wrote it
	writeLockFor(t, projectRoot, locked)
	writePolicyFile(t, filepath.Join(projectRoot, ".csaw", "policy.yml"), "max_context_tokens: 100000\n")

	report, err := RunLock(projectRoot)
	if err != nil {
		t.Fatalf("RunLock: %v", err)
	}
	byID := findingsByID(report)
	if len(byID["budget.unknown"]) != 1 || byID["budget.unknown"][0].Severity != SeverityError {
		t.Fatalf("want one budget.unknown error, got %+v", report.Findings)
	}
	if len(byID["budget.within"]) != 0 {
		t.Fatalf("a limit that was not checked was reported as kept: %+v", byID["budget.within"])
	}
}

func TestAPolicyRejectsALimitThatIsNotAWholeNumber(t *testing.T) {
	for _, content := range []string{"max_context_tokens: lots\n", "max_context_tokens: -1\n", "max_always_tokens: 1.5\n"} {
		if _, err := parsePolicy([]byte(content)); err == nil {
			t.Fatalf("parsePolicy(%q) passed, want an error", content)
		}
	}
}

func TestAnOrganizationPolicyIsCheckedAsWellAndCannotBeLoosened(t *testing.T) {
	projectRoot := t.TempDir()
	writeLockFor(t, projectRoot, lockWithSizes())
	// The project's own policy allows everything the lock holds.
	writePolicyFile(t, filepath.Join(projectRoot, ".csaw", "policy.yml"), "allowed_sources:\n  - example.com/org/*\nmax_context_tokens: 100000\n")
	orgPath := filepath.Join(t.TempDir(), "org", "policy.yml")
	writePolicyFile(t, orgPath, "blocked_kinds: [skills]\nmax_context_tokens: 1000\n")

	SystemPolicyPath = orgPath
	t.Cleanup(func() { SystemPolicyPath = "" })

	report, err := RunLock(projectRoot)
	if err != nil {
		t.Fatalf("RunLock: %v", err)
	}
	if len(report.OrgPolicies) != 1 || report.OrgPolicies[0] != orgPath {
		t.Fatalf("org policies in the report = %v, want %s", report.OrgPolicies, orgPath)
	}
	byID := findingsByID(report)
	blocked := byID["kind.blocked.active"]
	if len(blocked) != 1 || blocked[0].Policy != PolicyOrg || blocked[0].Severity != SeverityError {
		t.Fatalf("want one kind.blocked.active error from the organization policy, got %+v", blocked)
	}
	var orgBudget, projectBudget int
	for _, finding := range byID["budget.exceeded"] {
		if finding.Policy == PolicyOrg {
			orgBudget++
		}
	}
	for _, finding := range byID["budget.within"] {
		if finding.Policy == "" {
			projectBudget++
		}
	}
	if orgBudget != 1 || projectBudget != 1 {
		t.Fatalf("want the organization's limit exceeded and the project's kept, got %+v", report.Findings)
	}
	if !report.Failed(false) {
		t.Fatal("the audit passed although the organization policy forbids what the lock holds")
	}
	if text := RenderText(report); !strings.Contains(text, "[organization policy]") || !strings.Contains(text, orgPath) {
		t.Fatalf("the text report does not say which findings are the organization's:\n%s", text)
	}
}

func TestAnOrganizationPolicyNamedByTheEnvironmentIsReadAsWell(t *testing.T) {
	projectRoot := t.TempDir()
	writeLockFor(t, projectRoot, lockWithSizes())
	system := filepath.Join(t.TempDir(), "system.yml")
	writePolicyFile(t, system, "blocked_kinds: [skills]\n")
	named := filepath.Join(t.TempDir(), "named.yml")
	writePolicyFile(t, named, "blocked_paths: [AGENTS.md]\n")

	SystemPolicyPath = system
	t.Cleanup(func() { SystemPolicyPath = "" })
	t.Setenv(OrgPolicyEnv, named)

	report, err := RunLock(projectRoot)
	if err != nil {
		t.Fatalf("RunLock: %v", err)
	}
	byID := findingsByID(report)
	if len(byID["kind.blocked.active"]) != 1 || len(byID["path.blocked.active"]) != 1 {
		t.Fatalf("want a finding from each organization policy, got %+v", report.Findings)
	}
	if len(report.OrgPolicies) != 2 {
		t.Fatalf("org policies = %v, want both", report.OrgPolicies)
	}
}

func TestAnOrganizationPolicyThatCannotBeReadStopsTheAudit(t *testing.T) {
	projectRoot := t.TempDir()
	writeLockFor(t, projectRoot, lockWithSizes())

	t.Run("named and missing", func(t *testing.T) {
		t.Setenv(OrgPolicyEnv, filepath.Join(t.TempDir(), "gone.yml"))
		if _, err := RunLock(projectRoot); err == nil || !strings.Contains(err.Error(), "organization policy") {
			t.Fatalf("RunLock = %v, want an error about the organization policy", err)
		}
	})
	t.Run("not a policy", func(t *testing.T) {
		broken := filepath.Join(t.TempDir(), "policy.yml")
		writePolicyFile(t, broken, "- just\n- a list\n")
		SystemPolicyPath = broken
		t.Cleanup(func() { SystemPolicyPath = "" })
		if _, err := RunLock(projectRoot); err == nil || !strings.Contains(err.Error(), "organization policy") {
			t.Fatalf("RunLock = %v, want an error about the organization policy", err)
		}
	})
	t.Run("the machine has none", func(t *testing.T) {
		SystemPolicyPath = filepath.Join(t.TempDir(), "none.yml")
		t.Cleanup(func() { SystemPolicyPath = "" })
		report, err := RunLock(projectRoot)
		if err != nil {
			t.Fatalf("RunLock: %v", err)
		}
		if len(report.OrgPolicies) != 0 {
			t.Fatalf("org policies = %v, want none", report.OrgPolicies)
		}
	})
}

func TestAnOrganizationPolicyCanRequireTheLock(t *testing.T) {
	projectRoot := t.TempDir()
	orgPath := filepath.Join(t.TempDir(), "policy.yml")
	writePolicyFile(t, orgPath, "require_lock: true\n")
	SystemPolicyPath = orgPath
	t.Cleanup(func() { SystemPolicyPath = "" })
	writeLockFor(t, projectRoot, lockWithSizes())

	report, err := RunLock(projectRoot)
	if err != nil {
		t.Fatalf("RunLock: %v", err)
	}
	// The temp folder is no git checkout, so git cannot say whether the
	// lock is committed. The audit says so only when a lock is required,
	// which here only the organization's policy asks.
	unknown := findingsByID(report)["lock.tracking_unknown"]
	if len(unknown) != 1 || !strings.Contains(unknown[0].Detail, "require_lock") {
		t.Fatalf("an organization policy that requires the lock was not applied: %+v", report.Findings)
	}
	if !report.Failed(true) {
		t.Fatal("a required lock that git cannot vouch for passed a strict audit")
	}
}

func TestTheExpectedDigestIsCheckedAgainstTheLock(t *testing.T) {
	projectRoot := t.TempDir()
	locked := lockWithSizes()
	writeLockFor(t, projectRoot, locked)
	digest := lock.Digest(locked)

	report, err := RunLockWith(projectRoot, Options{ExpectDigest: digest})
	if err != nil {
		t.Fatalf("RunLockWith: %v", err)
	}
	if report.LockDigest != digest {
		t.Fatalf("lock digest in the report = %s, want %s", report.LockDigest, digest)
	}
	if byID := findingsByID(report); len(byID["lock.digest.match"]) != 1 || len(byID["lock.digest.mismatch"]) != 0 {
		t.Fatalf("want lock.digest.match, got %+v", report.Findings)
	}

	other := "sha256:" + strings.Repeat("0", 64)
	report, err = RunLockWith(projectRoot, Options{ExpectDigest: other})
	if err != nil {
		t.Fatalf("RunLockWith: %v", err)
	}
	mismatch := findingsByID(report)["lock.digest.mismatch"]
	if len(mismatch) != 1 || mismatch[0].Severity != SeverityError || !strings.Contains(mismatch[0].Detail, digest) {
		t.Fatalf("want one lock.digest.mismatch error naming the lock's digest, got %+v", mismatch)
	}

	empty := t.TempDir()
	report, err = RunLockWith(empty, Options{ExpectDigest: digest})
	if err != nil {
		t.Fatalf("RunLockWith: %v", err)
	}
	if len(findingsByID(report)["lock.digest.mismatch"]) != 1 {
		t.Fatalf("a project with no lock passed the digest check: %+v", report.Findings)
	}
}

func TestLimitsForTakesTheTightestLimitAndSaysWhoseItIs(t *testing.T) {
	tests := []struct {
		name    string
		project string
		org     string
		want    BudgetLimits
	}{
		{name: "no policy at all"},
		{name: "a policy with no limit", project: "require_lock: true\n"},
		{
			name:    "the project's own limits",
			project: "max_context_tokens: 9000\nmax_always_tokens: 2000\n",
			want:    BudgetLimits{MaxContextTokens: 9000, MaxAlwaysTokens: 2000},
		},
		{
			name: "an organization's limits with none in the project",
			org:  "max_context_tokens: 5000\n",
			want: BudgetLimits{MaxContextTokens: 5000, ContextFromOrg: true},
		},
		{
			name:    "the organization's is tighter on one and looser on the other",
			project: "max_context_tokens: 9000\nmax_always_tokens: 2000\n",
			org:     "max_context_tokens: 5000\nmax_always_tokens: 3000\n",
			want:    BudgetLimits{MaxContextTokens: 5000, ContextFromOrg: true, MaxAlwaysTokens: 2000},
		},
		{
			name:    "the same limit in both is the project's",
			project: "max_always_tokens: 2000\n",
			org:     "max_always_tokens: 2000\n",
			want:    BudgetLimits{MaxAlwaysTokens: 2000},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			projectRoot := t.TempDir()
			if tc.project != "" {
				writePolicyFile(t, filepath.Join(projectRoot, PolicyDirName, PolicyFileName), tc.project)
			}
			if tc.org != "" {
				orgPath := filepath.Join(t.TempDir(), "org.yml")
				writePolicyFile(t, orgPath, tc.org)
				t.Setenv(OrgPolicyEnv, orgPath)
			}
			got, err := LimitsFor(projectRoot)
			if err != nil {
				t.Fatalf("LimitsFor: %v", err)
			}
			if got != tc.want {
				t.Errorf("LimitsFor = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestLimitsForFailsOnAPolicyItCannotRead(t *testing.T) {
	projectRoot := t.TempDir()
	writePolicyFile(t, filepath.Join(projectRoot, PolicyDirName, PolicyFileName), "max_context_tokens: [not, a, number]\n")
	if _, err := LimitsFor(projectRoot); err == nil {
		t.Fatal("LimitsFor read a policy whose limit is not a number")
	}
	t.Setenv(OrgPolicyEnv, filepath.Join(t.TempDir(), "gone.yml"))
	if _, err := LimitsFor(t.TempDir()); err == nil {
		t.Fatal("LimitsFor went on without the organization policy it was told to read")
	}
}

// A finding says which organization policy made it, for a reader that lists
// each policy's rules, and the JSON of an audit does not: it only grows.
func TestFindingsKnowTheirOrganizationPolicyAndTheJSONDoesNotSay(t *testing.T) {
	projectRoot := t.TempDir()
	writeLockFor(t, projectRoot, lockWithSizes())
	writePolicyFile(t, filepath.Join(projectRoot, ".csaw", "policy.yml"), "blocked_kinds: [hooks]\n")
	system := filepath.Join(t.TempDir(), "system.yml")
	writePolicyFile(t, system, "blocked_kinds: [skills]\n")
	named := filepath.Join(t.TempDir(), "named.yml")
	writePolicyFile(t, named, "blocked_paths: [AGENTS.md]\nmax_context_tokens: 100\n")

	SystemPolicyPath = system
	t.Cleanup(func() { SystemPolicyPath = "" })
	t.Setenv(OrgPolicyEnv, named)

	policies, err := OrgPolicies()
	if err != nil {
		t.Fatalf("OrgPolicies: %v", err)
	}
	if len(policies) != 2 || policies[0].Path != system || policies[0].FromEnv || policies[1].Path != named || !policies[1].FromEnv {
		t.Fatalf("OrgPolicies = %+v, want the machine's and then the one the environment names", policies)
	}
	if len(policies[0].Policy.BlockedKinds) != 1 || len(policies[1].Policy.BlockedPaths) != 1 || policies[1].Policy.MaxContextTokens != 100 {
		t.Fatalf("OrgPolicies read %+v", policies)
	}

	report, err := RunLock(projectRoot)
	if err != nil {
		t.Fatalf("RunLock: %v", err)
	}
	layers := map[string]int{}
	for _, finding := range report.Findings {
		if (finding.Policy == PolicyOrg) != (finding.Layer > 0) {
			t.Errorf("%s: policy %q and layer %d disagree", finding.ID, finding.Policy, finding.Layer)
		}
		if finding.Layer > 0 {
			layers[finding.ID] = finding.Layer
		}
	}
	for id, want := range map[string]int{"kind.blocked.active": 1, "path.blocked.active": 2, "budget.exceeded": 2} {
		if layers[id] != want {
			t.Errorf("%s is from organization policy %d, want %d (%v)", id, layers[id], want, layers)
		}
	}

	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(encoded)), `"layer"`) {
		t.Errorf("the audit's JSON has a layer field:\n%s", encoded)
	}
}
