package inspect

import (
	"context"
	"encoding/json"
	"sort"

	"github.com/NicholasCullenCooper/csaw/internal/budget"
	"github.com/NicholasCullenCooper/csaw/internal/drift"
	"github.com/NicholasCullenCooper/csaw/internal/linkmode"
	"github.com/NicholasCullenCooper/csaw/internal/lock"
	"github.com/NicholasCullenCooper/csaw/internal/mount"
	"github.com/NicholasCullenCooper/csaw/internal/pinning"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
	"github.com/NicholasCullenCooper/csaw/internal/sources"
	"github.com/NicholasCullenCooper/csaw/internal/workspace"
)

// What a mounted file needs, if anything.
const (
	// FileOK is a file that is exactly what csaw put there, from a source
	// that has not changed since.
	FileOK = "ok"
	// FileBehind is a file that is exactly what csaw put there, whose
	// source has since changed. `csaw update` takes the newer version.
	FileBehind = "behind"
	// FileEdited is a file changed in the project. csaw never overwrites it.
	FileEdited = "edited"
	// FileRepairable is a file that is missing or no longer linked, which
	// `csaw update` puts back.
	FileRepairable = "repairable"
	// FileBroken is anything else: replaced by something that is not a
	// file, unreadable, or linked to a source that is gone.
	FileBroken = "broken"
)

// How the mount relates to .csaw/lock.yml.
const (
	LockNone      = "none"      // the project has no lock
	LockUnmounted = "unmounted" // there is a lock and nothing is mounted
	LockMatch     = "match"     // the mount is what the lock describes
	LockDiffers   = "differs"   // the mount is something else
)

// Report is the answer to "what context does this project have, and is it
// what it should be?" in a form scripts can read. `csaw status` prints it
// and `csaw status --json` emits it as is; the field names are a contract.
type Report struct {
	ProjectRoot string         `json:"project_root"`
	CsawHome    string         `json:"csaw_home"`
	Tools       []string       `json:"tools"`
	Profiles    []string       `json:"profiles"`
	Sources     []SourceReport `json:"sources"`
	Files       []FileReport   `json:"files"`
	Summary     Counts         `json:"summary"`
	Lock        LockReport     `json:"lock"`
	// Budget is how much context the mount asks an agent to read, by
	// csaw's fixed estimate. With nothing mounted and a lock in the
	// project, it is the budget of what csaw sync would mount. Absent
	// when there is neither.
	Budget *budget.Report `json:"budget,omitempty"`
}

type SourceReport struct {
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"`
	URL  string `json:"url,omitempty"`
	// Registered is false for a source that has files mounted here but
	// has since been removed from this machine's configuration.
	Registered bool `json:"registered"`
	// Mounted counts the files mounted from the source in this project.
	Mounted int `json:"mounted"`
	// Pin is the ref this project pins the source to, if any.
	Pin string `json:"pin,omitempty"`
	// PinIgnored is true when the project has a pin for the source and
	// the source is a local folder: csaw mounts a local source as the
	// folder stands, so the pin is on record and not in force.
	PinIgnored bool `json:"pin_ignored,omitempty"`
	// Commit is where the source's checkout is now. MountedCommit is the
	// commit the mounted files came from. They differ after `csaw pull`
	// until `csaw update`, and after `csaw sync` to an older lock.
	Commit        string `json:"commit,omitempty"`
	MountedCommit string `json:"mounted_commit,omitempty"`
	// LacksMountedCommit is true when the checkout does not hold the
	// commit the mounted files came from, though the source's remote has
	// it: the checkout is behind that commit or has gone another way. A
	// mounted file that differs from the checkout's is then not behind
	// it, and `csaw update` refuses to copy from it; `csaw pull` brings
	// the checkout up to date. It is not reported for a pinned source,
	// whose ref the project chose.
	LacksMountedCommit bool `json:"lacks_mounted_commit,omitempty"`
	// Uncommitted counts files with uncommitted changes in the checkout.
	Uncommitted int `json:"uncommitted"`
	// ForeignOrigin is set when csaw's checkout of the source is a clone
	// of another repository than the one the source is registered at: the
	// URL that checkout was cloned from. What is mounted from the source
	// is then compared with that other repository's files.
	ForeignOrigin string `json:"foreign_origin,omitempty"`
	// Unreadable is set when csaw has nothing on this machine to read for
	// a registered source, and says why: a local folder that is gone, or
	// a remote that was never cloned. No profile of such a source can be
	// mounted.
	Unreadable string `json:"unreadable,omitempty"`
}

// ForeignCheckouts lists the sources with files mounted here whose
// checkout is a clone of another repository.
func (r Report) ForeignCheckouts() []SourceReport {
	var foreign []SourceReport
	for _, source := range r.Sources {
		if source.ForeignOrigin != "" && source.Mounted > 0 {
			foreign = append(foreign, source)
		}
	}
	return foreign
}

type FileReport struct {
	Path   string `json:"path"`
	Source string `json:"source,omitempty"`
	Kind   string `json:"kind"`
	// Needs is one of the File* constants.
	Needs string `json:"needs"`
	// Detail is the precise mount state when the file is not ok, as
	// listed under "Mount states" in the reference.
	Detail string `json:"detail,omitempty"`
	// TrackedByGit is true when git tracks the path in the project, so
	// csaw cannot hide it and git shows it as changed whenever what is
	// mounted differs from the commit.
	TrackedByGit bool `json:"tracked_by_git,omitempty"`
	// Personal is true for a file from a personal source. It is on this
	// machine only and is not in the lock.
	Personal bool `json:"personal,omitempty"`
	// Covers names the source whose file for this path a personal file is
	// mounted over. The lock describes that file, and it comes back when
	// the personal one is unmounted.
	Covers string `json:"covers,omitempty"`
}

type Counts struct {
	Mounted    int `json:"mounted"`
	OK         int `json:"ok"`
	Behind     int `json:"behind"`
	Edited     int `json:"edited"`
	Repairable int `json:"repairable"`
	Broken     int `json:"broken"`
	// Stashed counts project files csaw moved aside to mount over them.
	Stashed int `json:"stashed"`
	// KeptEdits counts the edited files csaw set aside in
	// .csaw-stash/modified. They stay after unmount until the user moves
	// or deletes them.
	KeptEdits int `json:"kept_edits"`
	// Personal counts the mounted files that come from a personal source,
	// and Covering those of them mounted over another source's file.
	Personal int `json:"personal"`
	Covering int `json:"covering"`
}

type LockReport struct {
	Path      string `json:"path"`
	Present   bool   `json:"present"`
	Committed bool   `json:"committed"`
	// State is one of the Lock* constants.
	State       string   `json:"state"`
	Differences []string `json:"differences,omitempty"`
	// Digest is one value that stands for everything the lock commits the
	// project to; csaw lock digest prints the same.
	Digest string `json:"digest,omitempty"`
}

// Settled reports whether a committed lock decides what belongs in the
// project and the mount is that. A source that has since moved on is then
// an update on offer, not something wrong.
func (r Report) Settled() bool {
	return r.Lock.Committed && r.Lock.State == LockMatch
}

// NeedsAttention counts the files someone should look at. Files that are
// merely behind their source count unless a committed lock settles which
// version is wanted.
func (r Report) NeedsAttention() int {
	count := r.Summary.Edited + r.Summary.Repairable + r.Summary.Broken
	if !r.Settled() {
		count += r.Summary.Behind
	}
	return count
}

// GoneFromSource counts the files that are still exactly what csaw put
// there and whose source file is no longer in the source. They are among
// the files counted as behind, and `csaw update` has nothing to refresh
// them from: mounting the profile again takes them out. Hooks merged from
// a hooks file that is gone are among them.
func (r Report) GoneFromSource() int {
	count := 0
	for _, file := range r.Files {
		if file.Needs == FileBehind && file.Detail == drift.IssueMissingSource {
			count++
		}
	}
	return count
}

// BehindTheMount lists the sources whose checkout does not hold the commit
// this project's files came from. What differs between such a checkout and
// the mount is not news from the source.
func (r Report) BehindTheMount() []SourceReport {
	var behind []SourceReport
	for _, source := range r.Sources {
		if source.LacksMountedCommit {
			behind = append(behind, source)
		}
	}
	return behind
}

// TrackedByGit lists the mounted paths git tracks in the project.
func (r Report) TrackedByGit() []string {
	var paths []string
	for _, file := range r.Files {
		if file.TrackedByGit {
			paths = append(paths, file.Path)
		}
	}
	return paths
}

// JSON renders the report for scripts.
func (r Report) JSON() ([]byte, error) {
	content, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(content, '\n'), nil
}

// ClassifyFile says what a mounted file needs.
func ClassifyFile(status drift.Status) string {
	switch {
	case status.Healthy:
		return FileOK
	case status.SourceOnly():
		return FileBehind
	case status.LocallyModified():
		return FileEdited
	case status.NeedsUpdate():
		return FileRepairable
	default:
		return FileBroken
	}
}

// BuildReport inspects the project's mount, its sources, and its lock.
func BuildReport(ctx context.Context, projectRoot string, paths runtime.Paths, manager sources.Manager) (Report, error) {
	report := Report{
		ProjectRoot: projectRoot,
		CsawHome:    paths.Root,
		Tools:       []string{},
		Profiles:    []string{},
		Sources:     []SourceReport{},
		Files:       []FileReport{},
		Lock:        LockReport{Path: lock.RelPath, State: LockNone},
	}

	cfg, err := manager.Load()
	if err != nil {
		return Report{}, err
	}
	state, err := workspace.ReadMountState(projectRoot)
	if err != nil {
		return Report{}, err
	}
	report.Tools = append(report.Tools, state.Tools...)
	report.Profiles = append(report.Profiles, state.Profiles...)

	var statuses []drift.Status
	if len(state.Entries) > 0 {
		statuses = drift.InspectMountState(projectRoot, state, linkmode.Detect())
	} else {
		links, err := workspace.FindMountedLinks(projectRoot, paths.Root)
		if err != nil {
			return Report{}, err
		}
		statuses = drift.InspectLinks(links)
	}

	personal := map[string]bool{}
	for _, entry := range state.Entries {
		if entry.Personal {
			personal[runtime.NormalizeRegistryPath(entry.RelativePath)] = true
		}
	}
	mountedBySource := make(map[string]int)
	for _, status := range statuses {
		needs := ClassifyFile(status)
		file := FileReport{
			Path:   status.RelativePath,
			Source: status.SourceName,
			Kind:   string(mount.KindOfProjectPath(status.RelativePath)),
			Needs:  needs,
		}
		if needs != FileOK {
			file.Detail = status.Issue
		}
		if personal[runtime.NormalizeRegistryPath(status.RelativePath)] {
			file.Personal = true
			report.Summary.Personal++
			if under, covered := state.CoveredAt(status.RelativePath); covered {
				file.Covers = under.SourceName
				report.Summary.Covering++
			}
		}
		report.Files = append(report.Files, file)
		mountedBySource[status.SourceName]++

		report.Summary.Mounted++
		switch needs {
		case FileOK:
			report.Summary.OK++
		case FileBehind:
			report.Summary.Behind++
		case FileEdited:
			report.Summary.Edited++
		case FileRepairable:
			report.Summary.Repairable++
		default:
			report.Summary.Broken++
		}
	}
	sort.Slice(report.Files, func(i, j int) bool { return report.Files[i].Path < report.Files[j].Path })

	mountedPaths := make([]string, 0, len(report.Files))
	for _, file := range report.Files {
		mountedPaths = append(mountedPaths, file.Path)
	}
	tracked := map[string]bool{}
	for _, path := range workspace.GitTracked(projectRoot, mountedPaths) {
		tracked[path] = true
	}
	for i := range report.Files {
		report.Files[i].TrackedByGit = tracked[report.Files[i].Path]
	}

	if manifest, err := (workspace.FileStateStore{}).ReadManifest(projectRoot); err == nil {
		report.Summary.Stashed = len(manifest)
	}
	if kept, err := workspace.KeptEdits(projectRoot); err == nil {
		report.Summary.KeptEdits = len(kept)
	}

	infos, err := lock.SourceInfos(ctx, manager.Git, paths, projectRoot)
	if err != nil {
		return Report{}, err
	}
	pinState, err := pinning.Read(projectRoot)
	if err != nil {
		return Report{}, err
	}

	registered := make(map[string]bool, len(cfg.Sources))
	for _, source := range cfg.Sources {
		registered[source.Name] = true
		entry := SourceReport{
			Name:       source.Name,
			Kind:       source.Kind,
			URL:        infos[source.Name].URL,
			Registered: true,
			Mounted:    mountedBySource[source.Name],
			Commit:     infos[source.Name].RefResolved,
		}
		if ref, ok := pinning.Get(pinState, source.Name); ok {
			entry.Pin = ref
			entry.PinIgnored = source.Kind != sources.KindRemote
		}
		if recorded, ok := state.Source(source.Name); ok {
			entry.MountedCommit = recorded.RefResolved
		}
		if root := infos[source.Name].Root; entry.Pin == "" && root != "" && entry.Mounted > 0 && entry.MountedCommit != "" && entry.Commit != "" && entry.MountedCommit != entry.Commit {
			entry.LacksMountedCommit = manager.LacksPublishedCommit(ctx, root, entry.MountedCommit)
		}
		if dirty, err := manager.DirtyFiles(ctx, source.Name); err == nil {
			entry.Uncommitted = len(dirty)
		}
		if foreign := manager.ForeignCheckout(ctx, source); foreign != nil {
			entry.ForeignOrigin = foreign.Origin
		}
		if unreadable, is := manager.WhyUnreadable(source); is {
			entry.Unreadable = unreadable.Why
		}
		report.Sources = append(report.Sources, entry)
	}
	// Files can outlive their source's registration.
	for _, recorded := range state.Sources {
		if registered[recorded.Name] {
			continue
		}
		report.Sources = append(report.Sources, SourceReport{
			Name:          recorded.Name,
			Kind:          recorded.Kind,
			URL:           recorded.URL,
			Mounted:       mountedBySource[recorded.Name],
			MountedCommit: recorded.RefResolved,
		})
	}
	sort.Slice(report.Sources, func(i, j int) bool { return report.Sources[i].Name < report.Sources[j].Name })

	locked, found, err := lock.Read(projectRoot)
	if err != nil {
		return Report{}, err
	}
	var current lock.File
	if len(state.Entries) > 0 {
		current, err = lock.FromStateToCompare(state, infos)
		if err != nil {
			return Report{}, err
		}
		// The budget is of what an agent here reads, personal files
		// included; the lock is compared with the rest.
		everything := current
		if state.HasPersonal() {
			if everything, err = lock.OfEverythingMounted(state, infos); err != nil {
				return Report{}, err
			}
		}
		context := budget.OfMount(projectRoot, everything)
		report.Budget = &context
	}
	if !found {
		return report, nil
	}
	report.Lock.Present = true
	report.Lock.Digest = lock.Digest(locked)
	if tracked, err := lock.Tracked(ctx, manager.Git, projectRoot); err == nil {
		report.Lock.Committed = tracked
	}
	if len(state.Entries) == 0 {
		report.Lock.State = LockUnmounted
		context := budget.Of(locked)
		report.Budget = &context
		return report, nil
	}
	if diffs := lock.Diff(locked, current); len(diffs) > 0 {
		report.Lock.State = LockDiffers
		report.Lock.Differences = diffs
		return report, nil
	}
	report.Lock.State = LockMatch
	return report, nil
}
