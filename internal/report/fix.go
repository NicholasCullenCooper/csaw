package report

import (
	"strings"
	"unicode"

	"github.com/NicholasCullenCooper/csaw/internal/audit"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/inspect"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
)

// Fix is one command that puts something right, and what it does. The page
// shows the command with a button that copies it.
type Fix struct {
	Command string
	Does    string
}

// The commands a page offers are pasted into a shell by whoever reads it,
// and parts of them come from the project and its sources: a file's name, a
// source's name, a profile's. A name written to do harm ("x; rm -rf ~")
// must never become a command. So a name goes into one only as a single
// argument that means the same in sh, PowerShell and cmd.exe, and a name
// that cannot be written that way gets no command: the page still says
// what is wrong, in words.

// argument writes value as one shell argument. It reports false for a value
// no quoting makes safe in every shell.
func argument(value string) (string, bool) {
	if value == "" || strings.HasPrefix(value, "-") {
		return "", false
	}
	bare := !strings.HasPrefix(value, "@")
	for _, char := range value {
		switch {
		case char < 128 && (unicode.IsLetter(char) || unicode.IsDigit(char)):
		case strings.ContainsRune("_./@:+=-", char):
		case char >= 128 && (unicode.IsLetter(char) || unicode.IsDigit(char)), strings.ContainsRune(" ,*", char):
			// Safe between double quotes, and not outside them: a space
			// ends an argument, a comma makes a list in PowerShell, and a
			// star is expanded.
			bare = false
		default:
			return "", false
		}
	}
	if bare {
		return value, true
	}
	return `"` + value + `"`, true
}

// command joins a command's fixed words with arguments taken from the
// project. It reports false when any argument cannot be written safely.
func command(words string, values ...string) (string, bool) {
	parts := []string{words}
	for _, value := range values {
		written, ok := argument(value)
		if !ok {
			return "", false
		}
		parts = append(parts, written)
	}
	return strings.Join(parts, " "), true
}

func one(command string, does string) []Fix {
	return []Fix{{Command: command, Does: does}}
}

// fixContext is what the fixes for a finding depend on beside the finding.
type fixContext struct {
	// profiles are the mounted profiles, in the order they were mounted.
	profiles    []string
	lockPresent bool
	// registered is how many sources this machine has registered.
	registered int
	files      []inspect.FileReport
	// requiredRefs is the ref the project's own policy requires of each
	// source it names one for.
	requiredRefs map[string]string
}

// useAgain is the commands that mount the project's profiles again: the
// first replaces the mount and each one after it adds to it.
func useAgain(profiles []string, does string) []Fix {
	var fixes []Fix
	for index, profile := range profiles {
		written, ok := command("csaw use", profile)
		if !ok {
			return nil
		}
		if index > 0 {
			written += " --keep"
		}
		fixes = append(fixes, Fix{Command: written, Does: does})
		does = "adds the next profile to it"
	}
	return fixes
}

// fixesFor gives the commands that put an audit finding right. The mapping
// from a finding's id lives here, and only here: the audit's own JSON does
// not carry it. A finding with no command, or whose command would need a
// name that is not safe to paste, gets none.
func fixesFor(finding audit.Finding, ctx fixContext) []Fix {
	switch finding.ID {
	case "policy.missing":
		return one("csaw audit --init", "writes a starter policy to fill in")
	case "mount.none":
		switch {
		case ctx.lockPresent:
			return one("csaw sync", "mounts what the lock describes")
		case ctx.registered > 0:
			return one("csaw profile list", "shows what can be mounted here")
		}
	case "mount.stale":
		if finding.Detail == drift.IssueMissingSource {
			return useAgain(ctx.profiles, "mounts the profile again, without this file")
		}
		return one("csaw update", "takes the newer version and moves the lock")
	case "mount.unhealthy":
		switch finding.Detail {
		case drift.IssueMissingFile, drift.IssueMissingLink, drift.IssueDriftedLink, drift.IssueHooksMissing:
			return one("csaw update", "puts it back")
		case drift.IssueModifiedLocally, drift.IssueStaleAndModified, drift.IssueProtectedContentDrift:
			if written, ok := command("csaw diff", finding.Path); ok {
				return one(written, "shows how it differs from its source")
			}
		}
		return one("csaw check", "lists what each file needs")
	case "lock.missing":
		return useAgain(ctx.profiles, "mounts the profile again and writes the lock")
	case "lock.unmounted":
		return one("csaw sync", "mounts what the lock describes")
	case "lock.mismatch":
		return []Fix{
			{Command: "csaw sync", Does: "puts back what the lock describes"},
			{Command: "csaw update", Does: "moves the lock to what the sources hold now"},
		}
	case "lock.untracked":
		return one("git add -f "+lock.RelPath, "stages the lock, ready to commit")
	case "lock.tools_missing":
		return useAgain(ctx.profiles, "rewrites the lock with the tools it is for")
	case "budget.unknown":
		return one("csaw update", "records the size of each file in the lock")
	case "source.checkout.foreign":
		if written, ok := command("csaw pull", finding.Source); ok {
			return one(written, "replaces the checkout with a clone of the registered repository")
		}
	case "source.required.ref_mismatch":
		if ref := ctx.requiredRefs[finding.Source]; ref != "" && finding.Policy == "" {
			if written, ok := command("csaw pin", finding.Source+"@"+ref); ok {
				return one(written, "pins the source to the ref the policy asks for")
			}
		}
	case "source.blocked.active", "source.allowed.unlisted":
		if written, ok := command("csaw unmount", finding.Source+"/**"); ok && finding.Source != "" {
			return one(written, "takes out everything mounted from that source")
		}
	case "path.blocked.active":
		if written, ok := command("csaw unmount", finding.Path); ok {
			return one(written, "takes the file out of the mount")
		}
	case "kind.blocked.active":
		var paths []string
		for _, file := range ctx.files {
			if file.Kind == finding.Kind && file.Needs != inspect.FileRepairable {
				paths = append(paths, file.Path)
			}
		}
		// A long list is no command to read before pasting.
		if len(paths) > 0 && len(paths) <= 6 {
			if written, ok := command("csaw unmount", paths...); ok {
				return one(written, "takes those files out of the mount")
			}
		}
	case "mcp.merged.edited":
		if finding.Path == mount.CodexMCPPath && finding.Source != "" && finding.Source != "unknown" {
			if written, ok := command("csaw mcp sync codex --from", finding.Source); ok {
				return one(written+" --apply --force", "writes the source's servers again, over the edit")
			}
		}
	}
	return nil
}
