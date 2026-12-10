package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/hooks"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// sessionStartCommand is what a tool runs at the start of a session. It
// names csaw as the PATH finds it, so the same line works on every machine
// a person's settings are copied to.
const sessionStartCommand = "csaw hook session-start"

// sessionStartHook is the hook csaw adds to a tool's own settings: one
// SessionStart handler, for every way a session starts.
func sessionStartHook() hooks.Config {
	return hooks.Config{Hooks: map[string][]hooks.Group{
		"SessionStart": {{Hooks: []map[string]any{{"type": "command", "command": sessionStartCommand, "timeout": 60}}}},
	}}
}

// userHookFile is where one tool reads a person's own hooks from.
type userHookFile struct {
	Tool  string
	Label string
	// Dir is the tool's folder in the person's home, and Path the file
	// in it that holds hooks.
	Dir  string
	Path string
}

// userHookFiles lists the file for each tool csaw can add the hook to.
// Claude Code reads hooks from settings.json in ~/.claude, or in the folder
// CLAUDE_CONFIG_DIR names. Codex reads hooks.json in ~/.codex, or in the
// folder CODEX_HOME names.
func userHookFiles() ([]userHookFile, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	claude := filepath.Join(home, ".claude")
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		claude = dir
	}
	codex := filepath.Join(home, ".codex")
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		codex = dir
	}
	return []userHookFile{
		{Tool: "claude", Label: "Claude Code", Dir: claude, Path: filepath.Join(claude, "settings.json")},
		{Tool: "codex", Label: "Codex", Dir: codex, Path: filepath.Join(codex, "hooks.json")},
	}, nil
}

// chosenHookFiles narrows the tools to the ones named with --tool, or with
// none named, to the tools that have a folder on this machine.
func chosenHookFiles(names []string) ([]userHookFile, error) {
	all, err := userHookFiles()
	if err != nil {
		return nil, err
	}
	if len(names) == 0 {
		var present []userHookFile
		for _, file := range all {
			if dirExists(file.Dir) {
				present = append(present, file)
			}
		}
		if len(present) == 0 {
			return nil, usageError(fmt.Errorf("neither Claude Code's folder (%s) nor Codex's (%s) is on this machine. Name the tool: --tool claude or --tool codex", all[0].Dir, all[1].Dir))
		}
		return present, nil
	}
	var chosen []userHookFile
	seen := map[string]bool{}
	for _, name := range names {
		name = strings.ToLower(strings.TrimSpace(name))
		found := false
		for _, file := range all {
			if file.Tool == name && !seen[name] {
				chosen = append(chosen, file)
				seen[name] = true
				found = true
			} else if file.Tool == name {
				found = true
			}
		}
		if !found {
			return nil, usageError(fmt.Errorf("unknown tool %q: csaw can add its hook to claude and codex", name))
		}
	}
	return chosen, nil
}

// realFile follows a link at path to the file it stands for. A person's
// settings are often a link into the folder they keep their configuration
// in, and the file there is the one to change.
func realFile(path string) string {
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return path
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	if target, err := os.Readlink(path); err == nil {
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		return target
	}
	return path
}

// hookDoc is one tool's hook, in csaw hook status and the results of
// install and remove.
type hookDoc struct {
	Tool string `json:"tool"`
	Path string `json:"path"`
	// Installed says whether the file holds csaw's hook now.
	Installed bool `json:"installed"`
	// Changed says whether this run changed the file.
	Changed bool `json:"changed"`
}

type hookReport struct {
	// Command is what the hook runs.
	Command string    `json:"command"`
	Hooks   []hookDoc `json:"hooks"`
	// OnPath says whether a csaw is on the PATH for the hook to find.
	OnPath bool `json:"csaw_on_path"`
}

func csawOnPath() bool {
	_, err := exec.LookPath("csaw")
	return err == nil
}

func newHookCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "hook",
		Short: "Sync a project's AI context when a Claude Code or Codex session starts",
		Long: `Have Claude Code and Codex bring a project's AI context in line with its
lock at the start of every session, so nobody has to remember csaw sync.

  csaw hook install        # add the hook to your own settings for each tool
  csaw hook status         # is it there?
  csaw hook remove

The hook is one line in your own settings, not in any project: Claude Code's
~/.claude/settings.json and Codex's ~/.codex/hooks.json. It runs

  csaw hook session-start

which does what csaw sync does when nobody is there to answer: it mounts
what the project's .csaw/lock.yml describes, from sources this machine has
already registered. It never registers a source, never replaces a file that
is in the way, and never stops a session from starting.`,
	}
	cmd.AddCommand(newHookInstallCommand(), newHookRemoveCommand(), newHookStatusCommand(), newHookSessionStartCommand())
	return cmd
}

func newHookInstallCommand() *cobra.Command {
	var tools []string
	cmd := &cobra.Command{
		Use:   "install",
		Short: "Add the session-start hook to your own Claude Code and Codex settings",
		Long: `Add one SessionStart hook to your own settings for each tool, beside any
hooks already there:

  Claude Code   ~/.claude/settings.json   (or the folder CLAUDE_CONFIG_DIR names)
  Codex         ~/.codex/hooks.json       (or the folder CODEX_HOME names)

With no --tool, it is added for each tool that has its folder on this
machine. Nothing else in the file is changed, and csaw hook remove takes out
exactly what this put in. A file that is a link is changed where it points.

Codex asks you to review a hook before it runs it: start Codex and run
/hooks once after installing.

If you keep these files under a dotfile manager, run this with --dry-run to
see the hook and add it to the managed copy yourself.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeUserHooks(cmd, tools, true)
		},
	}
	cmd.Flags().StringSliceVar(&tools, "tool", nil, "the tool to add the hook for: claude, codex (repeatable; default: each tool found on this machine)")
	return cmd
}

func newHookRemoveCommand() *cobra.Command {
	var tools []string
	cmd := &cobra.Command{
		Use:   "remove",
		Short: "Take the session-start hook out of your Claude Code and Codex settings",
		Long: `Take out the hook csaw hook install added, and nothing else. The file stays,
with whatever else it holds.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return changeUserHooks(cmd, tools, false)
		},
	}
	cmd.Flags().StringSliceVar(&tools, "tool", nil, "the tool to remove the hook for: claude, codex (repeatable; default: each tool found on this machine)")
	return cmd
}

// changeUserHooks adds csaw's hook to each chosen tool's file, or takes it
// out.
func changeUserHooks(cmd *cobra.Command, tools []string, install bool) error {
	files, err := chosenHookFiles(tools)
	if err != nil {
		return err
	}
	owned := sessionStartHook()
	dry := isDryRun(cmd)
	out := cmd.OutOrStdout()
	report := hookReport{Command: sessionStartCommand, Hooks: []hookDoc{}, OnPath: csawOnPath()}
	var steps []planStep
	for _, file := range files {
		path := realFile(file.Path)
		present, _, err := hooks.Inspect(path, owned)
		if err != nil {
			return fmt.Errorf("%s: %w", file.Label, err)
		}
		has := present > 0
		doc := hookDoc{Tool: file.Tool, Path: file.Path, Installed: has}
		switch {
		case install && has:
			steps = append(steps, planStep{Action: "keep", Path: file.Path, Detail: file.Label + " already has the hook"})
			if !dry {
				fmt.Fprintf(out, "%s %s already has the hook (%s)\n", output.SymbolOK, file.Label, file.Path)
			}
		case install:
			steps = append(steps, planStep{Action: "add", Path: file.Path, Detail: fmt.Sprintf("a SessionStart hook for %s that runs: %s", file.Label, sessionStartCommand)})
			if !dry {
				if _, err := hooks.Merge(path, owned); err != nil {
					return fmt.Errorf("%s: %w", file.Label, err)
				}
				doc.Installed, doc.Changed = true, true
				fmt.Fprintf(out, "%s %s: added the session-start hook to %s\n", output.SymbolOK, file.Label, file.Path)
				if file.Tool == "codex" {
					fmt.Fprintf(out, "  %s\n", output.Faint("Codex runs a hook only after you have reviewed it: start Codex and run /hooks"))
				}
			}
		case has:
			steps = append(steps, planStep{Action: "remove", Path: file.Path, Detail: "the SessionStart hook csaw added for " + file.Label})
			if !dry {
				if _, err := hooks.Remove(path, owned, false); err != nil {
					return fmt.Errorf("%s: %w", file.Label, err)
				}
				doc.Installed, doc.Changed = false, true
				fmt.Fprintf(out, "%s %s: took the session-start hook out of %s\n", output.SymbolOK, file.Label, file.Path)
			}
		default:
			steps = append(steps, planStep{Action: "keep", Path: file.Path, Detail: file.Label + " has no csaw hook"})
			if !dry {
				fmt.Fprintf(out, "%s %s has no csaw hook (%s)\n", output.Faint("·"), file.Label, file.Path)
			}
		}
		report.Hooks = append(report.Hooks, doc)
	}
	if dry {
		showPlan(cmd, steps, map[string]any{"command": sessionStartCommand, "hook": sessionStartHook(), "hooks": report.Hooks, "csaw_on_path": report.OnPath})
		if install {
			fmt.Fprintf(out, "\nThe hook, to add by hand under \"hooks\" where a file is managed for you:\n  %s\n", hooks.Encode(sessionStartHook()))
		}
		return nil
	}
	setResult(report)
	if install && !report.OnPath {
		output.Warnf("csaw is not on your PATH, so the hook will not find it: the tools run %q as written. Install csaw where your shell finds it", sessionStartCommand)
	}
	return nil
}

func newHookStatusCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Say whether the session-start hook is in your Claude Code and Codex settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			files, err := userHookFiles()
			if err != nil {
				return err
			}
			owned := sessionStartHook()
			report := hookReport{Command: sessionStartCommand, Hooks: []hookDoc{}, OnPath: csawOnPath()}
			unreadable := map[string]string{}
			for _, file := range files {
				present, _, err := hooks.Inspect(realFile(file.Path), owned)
				if err != nil {
					unreadable[file.Tool] = err.Error()
				}
				report.Hooks = append(report.Hooks, hookDoc{Tool: file.Tool, Path: file.Path, Installed: err == nil && present > 0})
			}
			if wantsJSON(cmd) {
				return emitJSON(cmd, report)
			}
			out := cmd.OutOrStdout()
			for index, file := range files {
				switch {
				case unreadable[file.Tool] != "":
					fmt.Fprintf(out, "%s %s: %s\n", output.SymbolWarn, file.Label, unreadable[file.Tool])
				case report.Hooks[index].Installed:
					fmt.Fprintf(out, "%s %s: installed in %s\n", output.SymbolOK, file.Label, file.Path)
				default:
					fmt.Fprintf(out, "%s %s: not installed (%s)\n", output.Faint("·"), file.Label, file.Path)
				}
			}
			if !report.OnPath {
				fmt.Fprintf(out, "%s csaw is not on your PATH, so a hook would not find it\n", output.SymbolWarn)
			}
			return nil
		},
	}
}

// sessionStartResult is the result of csaw hook session-start.
type sessionStartResult struct {
	// Project is empty when the session did not start in a project that
	// has csaw context to sync.
	Project string `json:"project,omitempty"`
	// Synced says the project holds what its lock describes; Changed that
	// this run is what made it so.
	Synced  bool `json:"synced"`
	Changed bool `json:"changed"`
	Files   int  `json:"files,omitempty"`
	// KeptEdits are the copies of files edited in the project that this
	// run set aside before it wrote the locked ones.
	KeptEdits []string `json:"kept_edits,omitempty"`
	// Code and Message say why not, when Synced is false.
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

func newHookSessionStartCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "session-start",
		Short: "What the hook runs: sync this project's context, unattended",
		Long: `Bring the project in the current folder in line with its .csaw/lock.yml, as
a tool's session-start hook. You do not run this yourself; csaw hook install
has Claude Code and Codex run it.

It is csaw sync with nobody to answer:

  - Only sources this machine has already registered are read. A lock that
    names another is not mounted, and the reason is said: registering a
    source means trusting it, and that is yours to decide (csaw sync).
  - A file that is in the way is left alone.
  - Outside a git repository, or in one with no lock, it does nothing and
    says nothing.
  - It always exits 0, so it cannot stop a session from starting.

It prints one line when it changed the project's files or could not, and
nothing when the project was already in sync: what it prints is put in front
of the agent.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if current != nil {
				current.unattended = true
			}
			result := sessionStartResult{}
			projectRoot, err := runtime.FindRepoRoot(".")
			if err != nil || !hasContextToSync(projectRoot) {
				setResult(result)
				return nil
			}
			result.Project = projectRoot
			if isDryRun(cmd) {
				return runSync(cmd, syncOptions{})
			}

			// What a sync says is for a person at a terminal. Here it
			// would be put in front of the agent, so it is kept back and
			// one line is said in its place.
			outcome := &syncOutcome{}
			real := cmd.OutOrStdout()
			var said bytes.Buffer
			cmd.SetOut(&said)
			// The warnings do not go through the command's output. With
			// --json they are already going into the document.
			quiet := !output.Capturing()
			if quiet {
				output.Capture(func(string, string) {})
			}
			syncErr := runSync(cmd, syncOptions{outcome: outcome})
			if quiet {
				output.Capture(nil)
			}
			cmd.SetOut(real)

			switch {
			case syncErr == nil:
				result.Synced, result.Changed, result.Files = true, outcome.changed, outcome.files
				result.KeptEdits = append(result.KeptEdits, outcome.kept...)
				if outcome.changed {
					line := fmt.Sprintf("csaw: mounted this project's AI context from %s (%s).", lock.RelPath, countLabel(outcome.files, "file"))
					if len(outcome.kept) > 0 {
						line += fmt.Sprintf(" %s edited in this project %s replaced; the edited %s kept in %s/%s.",
							countLabel(len(outcome.kept), "file"), wasOrWere(len(outcome.kept)), copyIsOrCopiesAre(len(outcome.kept)), runtime.StashDirName, workspace.ModifiedDirName)
					}
					fmt.Fprintln(real, line)
				}
			default:
				failure := classify(syncErr)
				result.Code, result.Message = failure.Code, firstLine(syncErr.Error(), 400)
				fmt.Fprintln(real, sessionStartNote(failure, result.Message))
			}
			setResult(result)
			return nil
		},
	}
}

func copyIsOrCopiesAre(count int) string {
	if count == 1 {
		return "copy is"
	}
	return "copies are"
}

// hasContextToSync reports whether a session-start sync has anything to do
// in a project: it has a lock, or it is a linked worktree of a checkout
// that has context mounted.
func hasContextToSync(projectRoot string) bool {
	if _, err := os.Lstat(lock.Path(projectRoot)); err == nil {
		return true
	}
	mainRoot, ok := workspace.MainWorktree(projectRoot)
	if !ok {
		return false
	}
	state, err := workspace.ReadMountState(mainRoot)
	return err == nil && len(state.Entries) > 0
}

// sessionStartNote is the one line said when the hook could not sync.
func sessionStartNote(failure *cliError, message string) string {
	lead := "csaw: this project's AI context is not what " + lock.RelPath + " describes, and csaw did not change that unattended"
	switch {
	case failure.Code == "sync.sources_unregistered" && failure.Decision != nil:
		names := append([]string{}, failure.Decision.Sources...)
		sort.Strings(names)
		return fmt.Sprintf("%s: the lock names %s this machine has not registered (%s). Registering a source means trusting it, which is for the person at this machine to decide: they can run \"csaw sync\" in a terminal.",
			lead, sourcesPhrase(len(names)), strings.Join(names, ", "))
	case failure.Code == "mount.conflict":
		return lead + ": a file csaw did not put there is in the way. Running \"csaw sync\" in a terminal says which, and what the choices are."
	default:
		return lead + ": " + message + " Running \"csaw sync\" in a terminal shows the whole message."
	}
}

func sourcesPhrase(count int) string {
	if count == 1 {
		return "a source"
	}
	return "sources"
}

// firstLine is the first line of text, cut to limit, ending in a full stop.
func firstLine(text string, limit int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	line = strings.TrimSpace(line)
	if len([]rune(line)) > limit {
		line = string([]rune(line)[:limit]) + "…"
	}
	if line != "" && !strings.HasSuffix(line, ".") && !strings.HasSuffix(line, "…") {
		line += "."
	}
	return line
}
