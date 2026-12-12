package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/output"
	"github.com/NicholasCullenCooper/csaw/internal/reproduce"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
)

// What csaw promises a program that runs it, an agent or a script:
//
//   - With --json, standard output holds exactly one JSON document. A
//     command that reports (status, check, audit, find, ...) prints its
//     report. Every other command prints a result document: ok, command,
//     dry_run, result, messages. A command that fails before it has
//     printed a document prints one with ok false and an error.
//   - An error has a code that does not change between releases, and a
//     class. The exit status says the class.
//   - A command that would have asked a question does not ask one. It
//     stops, and the error names the flags that answer the question.
//   - A command that changes something takes --dry-run, and then changes
//     nothing and says what it would have done.
//
// The field names, the codes and the exit statuses are a contract, like the
// lock format: add, don't rename.

// Error classes, and the exit status each one gives.
const (
	classFailed   = "failed"   // exit 1: csaw could not do it
	classUsage    = "usage"    // exit 2: the command line is wrong
	classDecision = "decision" // exit 3: csaw stopped where it would have asked
	classFindings = "findings" // exit 4: the check ran and found something
)

func exitFor(class string) int {
	switch class {
	case classUsage:
		return 2
	case classDecision:
		return 3
	case classFindings:
		return 4
	default:
		return 1
	}
}

// decisionOption is one way to answer the question csaw did not ask.
type decisionOption struct {
	Flag string `json:"flag"`
	Does string `json:"does"`
}

// decision is the question csaw would have asked a person, as data.
type decision struct {
	Question string           `json:"question"`
	Paths    []string         `json:"paths,omitempty"`
	Sources  []string         `json:"sources,omitempty"`
	Options  []decisionOption `json:"options"`
}

// cliError is an error with a code and a class. Its text is the text of
// the error it wraps, so a person reads what they always read.
type cliError struct {
	Code     string
	Class    string
	Decision *decision
	err      error
}

func (e *cliError) Error() string { return e.err.Error() }
func (e *cliError) Unwrap() error { return e.err }

// coded gives err a code and the class "failed".
func coded(code string, err error) error {
	if err == nil {
		return nil
	}
	return &cliError{Code: code, Class: classFailed, err: err}
}

// usageError marks err as a mistake on the command line.
func usageError(err error) error {
	if err == nil {
		return nil
	}
	var already *cliError
	if errors.As(err, &already) {
		return err
	}
	return &cliError{Code: "usage", Class: classUsage, err: err}
}

// findingsError marks err as the result of a check that found something.
func findingsError(code string, err error) error {
	if err == nil {
		return nil
	}
	return &cliError{Code: code, Class: classFindings, err: err}
}

// needsDecision marks err as a stop where csaw would have asked.
func needsDecision(code string, err error, asked decision) error {
	if err == nil {
		return nil
	}
	return &cliError{Code: code, Class: classDecision, Decision: &asked, err: err}
}

// classify gives every error a code and a class. An error csaw made with
// one keeps it; the typed errors of the packages below get theirs here;
// anything else is "failed".
func classify(err error) *cliError {
	var already *cliError
	if errors.As(err, &already) {
		// The outermost text is what the person reads.
		return &cliError{Code: already.Code, Class: already.Class, Decision: already.Decision, err: err}
	}
	as := func(code string, class string) *cliError {
		return &cliError{Code: code, Class: class, err: err}
	}

	var (
		newer        *lock.NewerError
		conflict     *lock.ConflictError
		invalid      *lock.InvalidError
		signIn       *sources.SignInError
		unreachable  *sources.UnreachableError
		dirty        *sources.DirtySourceError
		diverged     *sources.DivergedSourceError
		behindMount  *sources.BehindMountError
		foreign      *sources.ForeignCheckoutError
		pushFailed   *sources.PushFailedError
		branchFailed *sources.BranchPushFailedError
		mismatch     *reproduce.Mismatch
		declined     *reproduce.Declined
		unfetchable  *reproduce.Unfetchable
		sourceMoved  *reproduce.SourceConflict
		unknownShort = strings.HasPrefix(err.Error(), "unknown command ") || strings.HasPrefix(err.Error(), "unknown flag") || strings.HasPrefix(err.Error(), "unknown shorthand flag")
	)
	switch {
	case errors.As(err, &newer):
		return as("lock.newer", classFailed)
	case errors.As(err, &conflict):
		return as("lock.conflict", classFailed)
	case errors.As(err, &invalid):
		return as("lock.invalid", classFailed)
	case errors.As(err, &signIn):
		return as("source.sign_in", classFailed)
	case errors.As(err, &unreachable):
		return as("source.unreachable", classFailed)
	case errors.As(err, &dirty):
		return as("source.dirty", classFailed)
	case errors.As(err, &diverged):
		return as("source.diverged", classFailed)
	case errors.As(err, &behindMount):
		return as("source.behind_mount", classFailed)
	case errors.As(err, &foreign):
		return as("source.foreign_checkout", classFailed)
	case errors.As(err, &pushFailed), errors.As(err, &branchFailed):
		return as("source.push_failed", classFailed)
	case errors.As(err, &mismatch):
		return as("sync.mismatch", classFailed)
	case errors.As(err, &declined):
		names := make([]string, 0, len(declined.Sources))
		for _, source := range declined.Sources {
			names = append(names, source.Name)
		}
		sort.Strings(names)
		failure := as("sync.sources_unregistered", classDecision)
		failure.Decision = &decision{
			Question: "Register and clone the sources this project's lock names?",
			Sources:  names,
			Options: []decisionOption{
				{Flag: "--yes", Does: "registers and clones them, then mounts what the lock describes"},
			},
		}
		return failure
	case errors.As(err, &unfetchable):
		return as("sync.sources_unfetchable", classFailed)
	case errors.As(err, &sourceMoved):
		return as("sync.source_conflict", classFailed)
	case errors.Is(err, runtime.ErrLockBusy):
		return as("busy", classFailed)
	case unknownShort:
		return as("usage", classUsage)
	default:
		return as("failed", classFailed)
	}
}

// exitCode is the exit status for err.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	return exitFor(classify(err).Class)
}

// message is one line csaw would have printed for a person.
type message struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

type errorDoc struct {
	Code     string    `json:"code"`
	Class    string    `json:"class"`
	Exit     int       `json:"exit"`
	Message  string    `json:"message"`
	Decision *decision `json:"decision,omitempty"`
}

// envelope is the document a command prints with --json when it has no
// report of its own.
type envelope struct {
	OK       bool      `json:"ok"`
	Command  string    `json:"command"`
	DryRun   bool      `json:"dry_run"`
	Result   any       `json:"result,omitempty"`
	Error    *errorDoc `json:"error,omitempty"`
	Messages []message `json:"messages"`
}

// runState is what one run of a command collects.
type runState struct {
	json   bool
	dryRun bool
	// unattended is set by a command that a tool runs, not a person: it
	// never asks, whatever its standard input is.
	unattended bool
	// out is where the document goes: what the command's standard output
	// was before the run took it over.
	out io.Writer
	// documented is set once the command has printed its own document.
	documented bool
	finished   bool
	result     any
	// keepResult is set by a command whose result says what it did
	// before it failed, and so belongs in the document either way.
	keepResult bool
	messages   []message
	pending    bytes.Buffer
}

// current is the run in progress. csaw runs one command per process; the
// tests run one after another.
var current *runState

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// note records one line for the document.
func (s *runState) note(level string, text string) {
	text = strings.TrimRight(ansi.ReplaceAllString(text, ""), " \t\r")
	if strings.TrimSpace(text) == "" {
		return
	}
	s.messages = append(s.messages, message{Level: level, Text: text})
}

// Write takes what a command writes for a person and keeps it line by line.
func (s *runState) Write(content []byte) (int, error) {
	s.pending.Write(content)
	for {
		line, err := s.pending.ReadString('\n')
		if err != nil {
			// Not a whole line yet: keep it for the next write.
			s.pending.Reset()
			s.pending.WriteString(line)
			break
		}
		s.note(output.LevelText, strings.TrimSuffix(line, "\n"))
	}
	return len(content), nil
}

func flagSet(cmd *cobra.Command, name string) bool {
	flag := cmd.Flags().Lookup(name)
	return flag != nil && flag.Value.String() == "true"
}

// wantsJSON reports whether the command was asked for a JSON document.
func wantsJSON(cmd *cobra.Command) bool {
	return flagSet(cmd, "json")
}

// isDryRun reports whether the command was asked to change nothing.
func isDryRun(cmd *cobra.Command) bool {
	return flagSet(cmd, "dry-run")
}

// addDryRunFlag gives a command that changes something its --dry-run.
func addDryRunFlag(cmd *cobra.Command) {
	if cmd.Flags().Lookup("dry-run") == nil {
		cmd.Flags().Bool("dry-run", false, "change nothing; say what would be done")
	}
}

// writes names every command that changes something: in the project, in
// csaw's home, in a source, or somewhere it is told to write. Each takes
// --dry-run. A command is in this list or in reads, and a test holds every
// command to one of the two.
var writes = map[string]bool{
	"csaw use":                true,
	"csaw mount":              true,
	"csaw mount profile":      true,
	"csaw mount paths":        true,
	"csaw sync":               true,
	"csaw update":             true,
	"csaw unmount":            true,
	"csaw pin":                true,
	"csaw unpin":              true,
	"csaw bundle":             true,
	"csaw init":               true,
	"csaw source add":         true,
	"csaw source remove":      true,
	"csaw source clone":       true,
	"csaw pull":               true,
	"csaw push":               true,
	"csaw fork":               true,
	"csaw promote":            true,
	"csaw propose":            true,
	"csaw vendor add":         true,
	"csaw vendor sync":        true,
	"csaw vendor promote":     true,
	"csaw vendor remove":      true,
	"csaw export plugin":      true,
	"csaw export marketplace": true,
	"csaw mcp sync":           true,
	"csaw show":               true,
	"csaw hide":               true,
	"csaw config set":         true,
	"csaw hook install":       true,
	"csaw hook remove":        true,
	"csaw hook session-start": true,
	// csaw audit reports, and has one flag that writes: --init.
	"csaw audit": true,
}

// reads names every command that only reports. With --json each prints a
// report of its own.
//
// csaw report is the one that differs. It reads the project and changes
// nothing in it, in a source, or in a tool's settings, so it is here and
// takes no --dry-run. What it reports is a page, which it writes to a file
// under csaw's home or where --out says; with --json it prints a result
// document that names the file.
var reads = map[string]bool{
	"csaw status":       true,
	"csaw report":       true,
	"csaw check":        true,
	"csaw inspect":      true,
	"csaw diff":         true,
	"csaw verify":       true,
	"csaw which":        true,
	"csaw lock digest":  true,
	"csaw lock diff":    true,
	"csaw find":         true,
	"csaw lint":         true,
	"csaw config get":   true,
	"csaw config list":  true,
	"csaw source list":  true,
	"csaw profile":      true,
	"csaw profile list": true,
	"csaw profile show": true,
	"csaw vendor list":  true,
	"csaw vendor audit": true,
	"csaw hook status":  true,
	"csaw version":      true,
}

func begin(cmd *cobra.Command) *runState {
	state := &runState{json: wantsJSON(cmd), dryRun: isDryRun(cmd), out: cmd.OutOrStdout()}
	current = state
	if state.json {
		cmd.SetOut(state)
		output.Capture(state.note)
	}
	return state
}

// finish ends the run: with --json it prints the document, unless the
// command printed one of its own. The error comes back with its class.
func (s *runState) finish(cmd *cobra.Command, err error) error {
	s.finished = true
	if s.json {
		output.Capture(nil)
		if s.pending.Len() > 0 {
			s.note(output.LevelText, s.pending.String())
			s.pending.Reset()
		}
		if !s.documented {
			doc := envelope{OK: err == nil, Command: cmd.CommandPath(), DryRun: s.dryRun, Result: s.result, Messages: s.messages}
			if err != nil {
				// A dry run that ends in an error still says what it
				// found: the plan is why it failed. So does a check
				// that found something: what it found is the result.
				// And a command that did part of its work says which
				// part, where it asked for that.
				if !s.dryRun && !s.keepResult && classify(err).Class != classFindings {
					doc.Result = nil
				}
				doc.Error = errorDocFor(err)
			}
			writeDocument(s.out, doc)
		}
	}
	if err == nil {
		return nil
	}
	return classify(err)
}

func errorDocFor(err error) *errorDoc {
	failure := classify(err)
	return &errorDoc{
		Code:     failure.Code,
		Class:    failure.Class,
		Exit:     exitFor(failure.Class),
		Message:  ansi.ReplaceAllString(err.Error(), ""),
		Decision: failure.Decision,
	}
}

func writeDocument(out io.Writer, doc any) error {
	if env, ok := doc.(envelope); ok && env.Messages == nil {
		env.Messages = []message{}
		doc = env
	}
	content, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	_, err = out.Write(append(content, '\n'))
	return err
}

// emitJSON prints doc as the command's own document.
func emitJSON(cmd *cobra.Command, doc any) error {
	content, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return emitRaw(cmd, append(content, '\n'))
}

// emitRaw prints a document that is already JSON.
func emitRaw(cmd *cobra.Command, content []byte) error {
	out := cmd.OutOrStdout()
	if current != nil && current.json {
		out = current.out
		current.documented = true
	}
	_, err := out.Write(content)
	return err
}

// setResult gives the result document its command-specific part. It does
// nothing when the command was not asked for JSON.
func setResult(result any) {
	if current != nil {
		current.result = result
	}
}

// keepResultOnFailure is for a command that can fail part-way with work
// done: what it sets with setResult is printed whether it fails or not,
// so a program that ran it can tell what moved. A command that changes
// nothing before it fails does not call this, and prints no result then.
func keepResultOnFailure() {
	if current != nil {
		current.keepResult = true
	}
}

// planStep is one thing a command would do.
type planStep struct {
	Action string `json:"action"`
	Path   string `json:"path,omitempty"`
	Source string `json:"source,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// showPlan is how a dry run ends. It prints the steps for a person and puts
// them in the result as "plan", beside whatever else the command adds.
func showPlan(cmd *cobra.Command, steps []planStep, more map[string]any) {
	if steps == nil {
		steps = []planStep{}
	}
	result := map[string]any{"plan": steps}
	for key, value := range more {
		result[key] = value
	}
	setResult(result)

	out := cmd.OutOrStdout()
	if len(steps) == 0 {
		fmt.Fprintln(out, "dry run: there is nothing to do, and nothing was changed")
		return
	}
	fmt.Fprintln(out, "dry run: nothing was changed. csaw would:")
	for _, step := range steps {
		line := "  " + step.Action
		if step.Path != "" {
			line += " " + step.Path
		}
		if step.Source != "" {
			line += " (from " + step.Source + ")"
		}
		if step.Detail != "" {
			line += ": " + step.Detail
		}
		fmt.Fprintln(out, line)
	}
}

// wireContract makes every command of the tree keep the contract: each run
// goes through begin and finish, and a mistake on the command line is a
// usage error.
func wireContract(root *cobra.Command) {
	root.PersistentFlags().Bool("json", false, "print one JSON document on standard output instead of text; never ask a question")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError(err)
	})
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		for _, child := range cmd.Commands() {
			walk(child)
		}
		run := cmd.RunE
		if run == nil && cmd.Run != nil {
			plain := cmd.Run
			run = func(c *cobra.Command, args []string) error {
				plain(c, args)
				return nil
			}
			cmd.Run = nil
		}
		if run == nil {
			return
		}
		if writes[cmd.CommandPath()] {
			addDryRunFlag(cmd)
		}
		cmd.RunE = func(c *cobra.Command, args []string) error {
			state := begin(c)
			return state.finish(c, run(c, args))
		}
	}
	walk(root)
}

// runCLI runs csaw once and returns its exit status.
func runCLI(args []string, stdout io.Writer, stderr io.Writer) int {
	current = nil
	root := newRootCommand()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.Execute()
	if err == nil {
		return 0
	}
	// A run that stopped before its command began has printed nothing: a
	// flag csaw does not know, a wrong number of arguments, a project
	// whose state csaw refuses to act on.
	if (current == nil || !current.finished) && askedForJSON(args) {
		command := root.CommandPath()
		if found, _, findErr := root.Find(args); findErr == nil && found != nil {
			command = found.CommandPath()
		}
		writeDocument(stdout, envelope{Command: command, Error: errorDocFor(err)})
	}
	fmt.Fprintln(stderr, err)
	return exitCode(err)
}

func askedForJSON(args []string) bool {
	for _, arg := range args {
		if arg == "--" {
			return false
		}
		if arg == "--json" || arg == "--json=true" {
			return true
		}
	}
	return false
}
