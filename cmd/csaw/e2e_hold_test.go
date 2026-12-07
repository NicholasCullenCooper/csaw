package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// These tests cover csaw commands that run at the same moment in one
// repository: they take turns.

// TestHelperRunCsaw is not a test. It is csaw, for the tests that need
// several csaw processes at once: started with CSAW_TEST_RUN set to the
// arguments, it runs that command in the folder it was started in. With
// CSAW_TEST_GATE set it first waits for that file to appear, so that
// every process started with the same gate begins together.
func TestHelperRunCsaw(t *testing.T) {
	args := os.Getenv("CSAW_TEST_RUN")
	if args == "" {
		t.Skip("a helper for other tests")
	}
	if gate := os.Getenv("CSAW_TEST_GATE"); gate != "" {
		for {
			if _, err := os.Stat(gate); err == nil {
				break
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	cmd := newRootCommand()
	cmd.SetArgs(strings.Fields(args))
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "csaw:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// csawProcess starts csaw as a process of its own in dir.
func csawProcess(t *testing.T, dir string, gate string, args ...string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperRunCsaw$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CSAW_TEST_RUN="+strings.Join(args, " "), "CSAW_TEST_GATE="+gate)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	// An empty pipe, so that no system takes the process for one with a
	// person at it.
	cmd.Stdin = strings.NewReader("")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start csaw %s: %v", strings.Join(args, " "), err)
	}
	return cmd, &out
}

func TestE2EWorktreesUnmountingAtTheSameMomentLeaveNoExcludeLines(t *testing.T) {
	env := newE2EEnv(t)
	mainDir := env.projectDir
	env.seedProject()

	reg := env.createRegistry("reg", map[string]string{
		"csaw.yml":      "default:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":     "instructions",
		"rules/go.md":   "rule",
		"rules/sql.md":  "rule",
		"rules/test.md": "rule",
	})
	env.run("source", "add", "reg", reg)

	// Every worktree mounts the same paths, so each line in the shared
	// exclude file is one all of them use.
	const worktrees = 8
	var dirs []string
	for i := 0; i < worktrees; i++ {
		dir := filepath.Join(filepath.Dir(mainDir), fmt.Sprintf("wt%d", i))
		runGit(t, mainDir, "worktree", "add", "-q", dir, "-b", fmt.Sprintf("b%d", i))
		env.chdir(dir)
		env.run("use", "reg/default", "--tools", "claude")
		dirs = append(dirs, dir)
	}
	env.chdir(mainDir)

	// A line is kept while another worktree still mounts its path. Left
	// to run together, each unmount sees the others still mounted and
	// keeps every line; nobody is left to take them out.
	gate := filepath.Join(t.TempDir(), "go")
	var procs []*exec.Cmd
	var outs []*bytes.Buffer
	for _, dir := range dirs {
		proc, out := csawProcess(t, dir, gate, "unmount")
		procs = append(procs, proc)
		outs = append(outs, out)
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for i, proc := range procs {
		if err := proc.Wait(); err != nil {
			t.Errorf("csaw unmount in worktree %d: %v\n%s", i, err, outs[i])
		}
	}

	exclude, _ := os.ReadFile(filepath.Join(mainDir, ".git", "info", "exclude"))
	if strings.Contains(string(exclude), "csaw-managed") {
		t.Fatalf("every worktree unmounted, and the exclude file they share still holds csaw's lines:\n%s", exclude)
	}
	for i, dir := range dirs {
		if status := gitOutput(t, dir, "status", "--porcelain", "--untracked-files=all"); status != "" {
			t.Errorf("git status in worktree %d after unmount:\n%s", i, status)
		}
	}
	if _, err := os.Lstat(filepath.Join(mainDir, ".git", "info", "csaw.lock")); !os.IsNotExist(err) {
		t.Fatalf("the lock file is still there when no command is running: %v", err)
	}
}

func TestE2ECommandsMountingInOneCheckoutAtTheSameMomentAllRecordTheirFiles(t *testing.T) {
	env := newE2EEnv(t)
	env.seedProject()

	// Five sources, one file each, mounted beside what is there
	// already: every command adds its own record to the same state file.
	const commands = 5
	for i := 0; i < commands; i++ {
		name := fmt.Sprintf("s%d", i)
		reg := env.createRegistry(name, map[string]string{
			"csaw.yml":                            "default:\n  include:\n    - rules/**\n",
			fmt.Sprintf("rules/from-%s.md", name): "rule",
		})
		env.run("source", "add", name, reg)
	}

	gate := filepath.Join(t.TempDir(), "go")
	var procs []*exec.Cmd
	var outs []*bytes.Buffer
	for i := 0; i < commands; i++ {
		proc, out := csawProcess(t, env.projectDir, gate, "mount", "--profile", fmt.Sprintf("s%d/default", i), "--tools", "claude", "--keep")
		procs = append(procs, proc)
		outs = append(outs, out)
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for i, proc := range procs {
		if err := proc.Wait(); err != nil {
			t.Fatalf("csaw mount of source %d: %v\n%s", i, err, outs[i])
		}
	}

	state, err := workspace.ReadMountState(env.projectDir)
	if err != nil {
		t.Fatalf("ReadMountState: %v", err)
	}
	recorded := map[string]bool{}
	for _, entry := range state.Entries {
		recorded[entry.RelativePath] = true
	}
	for i := 0; i < commands; i++ {
		rel := fmt.Sprintf(".claude/rules/from-s%d.md", i)
		if !env.fileExists(rel) {
			t.Errorf("%s was not mounted", rel)
		}
		if !recorded[rel] {
			t.Errorf("%s is in the project and not in the mount state: a later command wrote over the record", rel)
		}
	}

	env.run("unmount")
	for i := 0; i < commands; i++ {
		if rel := fmt.Sprintf(".claude/rules/from-s%d.md", i); env.fileExists(rel) {
			t.Errorf("%s is still there after unmount", rel)
		}
	}
	if status := gitOutput(t, env.projectDir, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("git status after unmount:\n%s", status)
	}
}

func TestE2EEveryCommandThatChangesMountsWaitsForTheRepository(t *testing.T) {
	env := newE2EEnv(t)
	_, url := env.remoteSource("team", map[string]string{
		"csaw.yml":       "backend:\n  include:\n    - AGENTS.md\n    - rules/**\n",
		"AGENTS.md":      "instructions",
		"rules/go.md":    "rule",
		"mcp/codex.toml": "[mcp_servers.docs]\ncommand = \"docs-server\"\n",
	})
	env.run("source", "add", "team", url)
	env.run("use", "team/backend", "--tools", "claude")
	stateBefore := env.readFile(".csaw-stash/mount-state.json")
	excludeBefore := env.readFile(".git/info/exclude")

	// Another csaw process is stood in for by holding its lock.
	path, ok := workspace.RepositoryLockPath(env.projectDir)
	if !ok {
		t.Fatal("the project has no place for its lock")
	}
	other, err := runtime.AcquireLock(path, time.Second, nil)
	if err != nil {
		t.Fatalf("AcquireLock: %v", err)
	}
	defer other.Release()
	patience := workspace.RepositoryPatience
	workspace.RepositoryPatience = 100 * time.Millisecond
	t.Cleanup(func() { workspace.RepositoryPatience = patience })

	for _, args := range [][]string{
		{"use", "team/backend", "--tools", "claude"},
		{"mount", "--profile", "team/backend", "--tools", "claude"},
		{"sync", "--yes"},
		{"update"},
		{"unmount"},
		{"pin", "team@main"},
		{"unpin", "team"},
		{"show", "AGENTS.md"},
		{"hide", "AGENTS.md"},
		{"mcp", "sync", "codex", "--from", "team", "--apply"},
		{"mcp", "sync", "codex", "--remove"},
	} {
		name := strings.Join(args, " ")
		var stdout, stderr bytes.Buffer
		cmd := newRootCommand()
		cmd.SetOut(&stdout)
		cmd.SetErr(&stderr)
		cmd.SetArgs(args)
		err := cmd.Execute()
		if err == nil {
			t.Fatalf("csaw %s ran while another command held the repository", name)
		}
		if !strings.Contains(err.Error(), "another csaw command in this repository had not finished") {
			t.Fatalf("csaw %s failed for another reason: %v", name, err)
		}
		if !strings.Contains(stderr.String(), "waiting for another csaw command in this repository to finish") {
			t.Fatalf("csaw %s did not say it was waiting:\n%s", name, stderr.String())
		}
	}

	if got := env.readFile(".csaw-stash/mount-state.json"); got != stateBefore {
		t.Fatal("a command that was kept waiting changed the mount state")
	}
	if got := env.readFile(".git/info/exclude"); got != excludeBefore {
		t.Fatal("a command that was kept waiting changed the exclude file")
	}

	// Reading is never held up.
	env.run("status")
	env.run("check")
	env.run("audit")
	env.run("mcp", "sync", "codex", "--from", "team")

	other.Release()
	env.run("unmount")
	if env.fileExists("AGENTS.md") {
		t.Fatal("unmount did not run once the repository was free")
	}
}
