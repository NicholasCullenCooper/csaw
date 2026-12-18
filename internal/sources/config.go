package sources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/NicholasCullenCooper/csaw/internal/git"
	"github.com/NicholasCullenCooper/csaw/internal/runtime"
)

const (
	KindRemote = "remote"
	KindLocal  = "local"
)

type Source struct {
	Name     string `yaml:"name"`
	Kind     string `yaml:"kind"`
	URL      string `yaml:"url,omitempty"`
	Path     string `yaml:"path,omitempty"`
	Priority int    `yaml:"priority,omitempty"`
	// Ref, when set, is the git ref this remote source tracks by default
	// (branch, tag, or commit). Empty means default branch. Per-project
	// pins (`csaw pin source@ref`) take precedence over Source.Ref.
	// Only meaningful when Kind == KindRemote.
	Ref string `yaml:"ref,omitempty"`
	// Personal marks a source as this person's own: its files are mounted
	// over the other sources' and are never written into a project's lock.
	Personal bool `yaml:"personal,omitempty"`
}

type Config struct {
	Sources           []Source `yaml:"sources,omitempty"`
	DefaultForkTarget string   `yaml:"default_fork_target,omitempty"`
	Tools             []string `yaml:"tools,omitempty"`
	// MountMode is "copy" (default when empty) or "symlink". See
	// internal/mount/mode.go for what each means.
	MountMode string `yaml:"mount_mode,omitempty"`
	// Scanner is an optional external command run over every vendored
	// directory by `csaw vendor sync` (a "{dir}" token is replaced by the
	// directory; otherwise it is appended). Non-zero exit blocks promotion.
	Scanner string `yaml:"scanner,omitempty"`
}

type Manager struct {
	Paths runtime.Paths
	Git   git.Git
}

func NewSource(name string, location string) (Source, error) {
	name = strings.TrimSpace(name)
	if err := ValidName(name); err != nil {
		return Source{}, err
	}

	location = strings.TrimSpace(location)
	if location == "" {
		return Source{}, errors.New("source location is required")
	}
	if strings.HasPrefix(location, "-") {
		return Source{}, fmt.Errorf("invalid source location %q", location)
	}

	if isLocalPath(location) {
		location, err := expandUserHome(location)
		if err != nil {
			return Source{}, err
		}
		abs, err := filepath.Abs(location)
		if err != nil {
			return Source{}, err
		}
		// A local source is read where it is, and a bare repository
		// has no files there to read: registered as a folder it holds
		// no profile, and every mount from it says so and nothing more.
		if isBareRepository(abs) {
			return Source{}, fmt.Errorf("%s is a bare git repository, with no checked-out files for csaw to read. Add it by URL and csaw clones it: csaw source add %s %s", abs, name, fileURL(abs))
		}
		return Source{Name: name, Kind: KindLocal, Path: abs}, nil
	}

	// Expand host shorthand (gh:org/repo[#ref]) before treating as URL.
	if IsShorthand(location) {
		parsed, err := ParseShorthand(location)
		if err != nil {
			return Source{}, err
		}
		return Source{Name: name, Kind: KindRemote, URL: parsed.URL, Ref: parsed.Ref}, nil
	}

	return Source{Name: name, Kind: KindRemote, URL: location}, nil
}

// fileURL returns the file:// URL of a folder on this machine, in the form
// git clones from and a shell takes as one word. git reads %xx in such a
// URL as the character it stands for, so a space is written %20, and a
// percent sign that is really in a name is written %25.
func fileURL(abs string) string {
	const plain = "-._~:@+=,/"
	const hex = "0123456789ABCDEF"
	var out strings.Builder
	out.WriteString("file://")
	for _, c := range []byte(filepath.ToSlash(abs)) {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte(plain, c) >= 0:
			out.WriteByte(c)
		default:
			out.WriteByte('%')
			out.WriteByte(hex[c>>4])
			out.WriteByte(hex[c&15])
		}
	}
	return out.String()
}

// isBareRepository reports whether dir is a git repository with no working
// files, as git init --bare and git clone --bare make: git's own files at
// the top, and no .git.
func isBareRepository(dir string) bool {
	if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
		return false
	}
	if head, err := os.Stat(filepath.Join(dir, "HEAD")); err != nil || !head.Mode().IsRegular() {
		return false
	}
	for _, name := range []string{"objects", "refs"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func (s Source) CheckoutPath(paths runtime.Paths) string {
	if s.Kind == KindLocal && s.Path != "" {
		return s.Path
	}

	return filepath.Join(paths.Sources, s.Name)
}

func (m Manager) EnsureDirectories() error {
	for _, dir := range []string{m.Paths.Root, m.Paths.Sources, m.Paths.Contexts, m.Paths.State} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (m Manager) Load() (Config, error) {
	if err := m.EnsureDirectories(); err != nil {
		return Config{}, err
	}

	content, err := os.ReadFile(m.Paths.Config)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
		return Config{}, err
	}

	var cfg Config
	if err := yaml.Unmarshal([]byte(runtime.StripBOM(string(content))), &cfg); err != nil {
		return Config{}, err
	}

	sort.Slice(cfg.Sources, func(i, j int) bool { return cfg.Sources[i].Name < cfg.Sources[j].Name })

	// One command reads the config several times; it says each thing once.
	for _, w := range ValidateConfig(cfg) {
		if firstTime(w) {
			fmt.Fprintf(os.Stderr, "warning: %s\n", w)
		}
	}

	return cfg, nil
}

var (
	warnedMu sync.Mutex
	warned   = map[string]bool{}
)

// firstTime reports whether this process has not printed warning yet, and
// remembers it.
func firstTime(warning string) bool {
	warnedMu.Lock()
	defer warnedMu.Unlock()
	if warned[warning] {
		return false
	}
	warned[warning] = true
	return true
}

// ValidateConfig checks a config for structural issues and returns warnings.
// It does not error — broken configs are loaded with warnings for backward compat.
func ValidateConfig(cfg Config) []string {
	var warnings []string

	// Check for duplicate source names
	seen := make(map[string]bool)
	for _, source := range cfg.Sources {
		if source.Name == "" {
			warnings = append(warnings, "source with empty name in config.yml")
			continue
		}
		if seen[source.Name] {
			warnings = append(warnings, fmt.Sprintf("duplicate source name %q in config.yml", source.Name))
		}
		seen[source.Name] = true

		if source.Kind == "" {
			warnings = append(warnings, fmt.Sprintf("source %q has empty kind", source.Name))
		}
		if source.Kind == KindRemote && URLHasPassword(source.URL) {
			warnings = append(warnings, fmt.Sprintf("source %q: its URL in config.yml holds a password in plain text. Take it out of that file and let git supply it (a credential helper, an SSH key, or a token your CI gives git)", source.Name))
		}
	}

	// Check default_fork_target references an existing source
	if cfg.DefaultForkTarget != "" && !seen[cfg.DefaultForkTarget] {
		warnings = append(warnings, fmt.Sprintf("default_fork_target %q does not match any configured source", cfg.DefaultForkTarget))
	}

	return warnings
}

func (m Manager) Save(cfg Config) error {
	if err := m.EnsureDirectories(); err != nil {
		return err
	}

	sort.Slice(cfg.Sources, func(i, j int) bool { return cfg.Sources[i].Name < cfg.Sources[j].Name })

	content, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}

	// The user's own config may be a link into a dotfiles repository;
	// rewrite what it points at and keep the link.
	return runtime.WriteFileAtomicThroughLink(m.Paths.Config, content, 0o644)
}

func (m Manager) Add(source Source) error {
	// Checked here as well as where names are typed: a name decides the
	// directory a source is cloned into, whoever supplied it.
	if err := ValidName(source.Name); err != nil {
		return err
	}
	if source.Kind == KindRemote {
		if err := ValidCloneURL(source.URL); err != nil {
			return err
		}
		// The URL is written to config.yml as it is, a file people keep
		// in a dotfiles repository, and shown from there. The message
		// does not repeat it.
		if URLHasPassword(source.URL) {
			return fmt.Errorf("the URL for source %q holds a password, and csaw would have to keep it in config.yml in plain text. Leave it out of the URL and let git supply it: a credential helper, an SSH key, or a token your CI gives git", source.Name)
		}
	}
	cfg, err := m.Load()
	if err != nil {
		return err
	}

	for _, existing := range cfg.Sources {
		if existing.Name == source.Name {
			return fmt.Errorf("source %q already exists", source.Name)
		}
	}

	cfg.Sources = append(cfg.Sources, source)
	return m.Save(cfg)
}

func (m Manager) Remove(name string) error {
	cfg, err := m.Load()
	if err != nil {
		return err
	}

	filtered := cfg.Sources[:0]
	removed := false
	for _, source := range cfg.Sources {
		if source.Name == name {
			removed = true
			continue
		}
		filtered = append(filtered, source)
	}

	if !removed {
		return fmt.Errorf("source %q not found", name)
	}

	cfg.Sources = filtered
	return m.Save(cfg)
}

func (m Manager) Get(name string) (Source, error) {
	cfg, err := m.Load()
	if err != nil {
		return Source{}, err
	}

	for _, source := range cfg.Sources {
		if source.Name == name {
			return source, nil
		}
	}

	return Source{}, fmt.Errorf("source %q not found", name)
}

// DirtySourceError is returned when a source has uncommitted changes that
// prevent pulling. It provides the source name and checkout path so the
// command layer can display actionable guidance.
type DirtySourceError struct {
	Source string
	Path   string
}

func (e *DirtySourceError) Error() string {
	return fmt.Sprintf("source %q has uncommitted changes at %s", e.Source, e.Path)
}

// BehindMountError is returned when a project's files would be refreshed
// from a checkout that does not hold the commit they came from, though the
// source's remote has that commit: the checkout is behind it, or has
// commits of its own beside it. Its files are then not newer than the
// mounted ones, and copying them in would take the project backwards.
type BehindMountError struct {
	Source string
	// Mounted is the commit the project's files came from, and Checkout
	// the commit this machine's checkout of the source is at.
	Mounted  string
	Checkout string
	// Remount is the command that mounts what the checkout holds all the
	// same, for a person who means to.
	Remount string
}

func (e *BehindMountError) Error() string {
	return fmt.Sprintf("this project's files from %s were mounted from commit %.12s, and this machine's checkout of %s is at %.12s, which does not include that commit. Its files are not a newer version of the mounted ones: an update from it would put older files back and move the lock to it. Run csaw pull %s to bring the checkout up to date, then csaw update. To mount what the checkout holds all the same, run %s",
		e.Source, e.Mounted, e.Source, e.Checkout, e.Source, e.Remount)
}

// DivergedSourceError is returned when a source's local and remote branches
// have diverged (both have commits the other doesn't).
type DivergedSourceError struct {
	Source string
	Path   string
	Ahead  int
	Behind int
	// Upstream is the remote branch the checkout follows, as git names
	// it (origin/main); empty when git would not say.
	Upstream string
}

func (e *DivergedSourceError) Error() string {
	return fmt.Sprintf("source %q has diverged (%d local, %d remote commits) at %s",
		e.Source, e.Ahead, e.Behind, e.Path)
}

// DirtyFile describes an uncommitted change in a source's git working tree.
// Used to surface "you've edited a mounted symlink target" proactively in
// `csaw status` so users see the edit-while-mounted state without having to
// run `pull` and hit the DirtySourceError path.
type DirtyFile struct {
	// Path is the file path relative to the source's checkout root.
	Path string
	// Status is the git status code from `git status --porcelain` (e.g.,
	// "M" for modified, "??" for untracked, "A" for added).
	Status string
}

// DirtyFiles returns uncommitted changes in the given source's git working
// tree. Returns nil if the source isn't cloned yet (remote not pulled).
// Works for both local and remote sources — both are git repos.
func (m Manager) DirtyFiles(ctx context.Context, name string) ([]DirtyFile, error) {
	source, err := m.Get(name)
	if err != nil {
		return nil, err
	}

	checkout := source.CheckoutPath(m.Paths)
	if _, err := os.Stat(checkout); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}

	// Verify it's a git repo before running git status; some local sources
	// might point at a directory that isn't tracked.
	if _, err := os.Stat(filepath.Join(checkout, ".git")); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}

	ignoreWorktreesIfPresent(checkout)
	status, err := m.Git.Run(ctx, checkout, "status", "--porcelain")
	if err != nil {
		return nil, err
	}
	return parseDirtyFiles(status), nil
}

func parseDirtyFiles(porcelain string) []DirtyFile {
	if strings.TrimSpace(porcelain) == "" {
		return nil
	}
	// git status --porcelain uses fixed offsets (cols 0-1 = status, col 2 =
	// space, col 3+ = path). Git.Run trims its output, so when the first
	// line's status begins with a space (" M", a file changed and not
	// staged, the usual case) that space is gone and the line sits one
	// column to the left: the name lost its first letter. Such a line has
	// a space in column 1 and none in column 2, which no whole line has,
	// and the space is put back.
	var files []DirtyFile
	for i, line := range strings.Split(porcelain, "\n") {
		if i == 0 && len(line) >= 3 && line[1] == ' ' && line[2] != ' ' {
			line = " " + line
		}
		if len(line) < 4 {
			continue
		}
		// Format: "XY <path>" where X = index status, Y = worktree status.
		// TrimSpace the status to collapse "M " / " M" / "MM" sensibly.
		code := strings.TrimSpace(line[:2])
		path := strings.TrimRight(line[3:], "\r")
		files = append(files, DirtyFile{Path: path, Status: code})
	}
	return files
}

// ForeignCheckoutError is a folder where csaw keeps a remote source's
// checkout that is a clone of some other repository.
type ForeignCheckoutError struct {
	Source string
	Path   string
	Origin string // where the folder was cloned from
	URL    string // what the source is registered as
	// Holds is the work in the folder that exists nowhere else, and
	// LookErr is set when that could not be told.
	Holds   Unshared
	LookErr error
}

func (e *ForeignCheckoutError) Error() string {
	base := fmt.Sprintf("csaw's checkout of %s, at %s, is a clone of %s, and the source is registered as %s. Nothing is mounted from it or pulled into it: the lock would name one repository beside a commit of the other", e.Source, e.Path, e.Origin, e.URL)
	moved := fmt.Sprintf("If the repository moved, point the checkout at it: git -C %s remote set-url origin %s", e.Path, e.URL)
	switch {
	case e.LookErr != nil:
		return fmt.Sprintf("%s. Whether it holds work that is nowhere else could not be told (%v), so it is left as it is. %s. Otherwise move the folder away and run csaw pull %s", base, e.LookErr, moved, e.Source)
	case e.Holds.Any():
		return fmt.Sprintf("%s. It holds work that is nowhere else (%s, in %s), so it is left as it is. %s. Otherwise push or drop that work, delete the folder, and run csaw pull %s", base, e.Holds, strings.Join(e.Holds.Places, " and "), moved, e.Source)
	default:
		return fmt.Sprintf("%s. It holds nothing of its own: csaw pull %s puts a clone of %s in its place. %s", base, e.Source, e.URL, moved)
	}
}

// ForeignCheckout reports whether the folder csaw keeps a remote source's
// checkout in is a repository cloned from somewhere other than the
// source's URL, and what it holds. It returns nil when the folder is not
// there, is this source's checkout, or cannot be told to be another's.
//
// The URL read is the one stored in the checkout when it was cloned, not
// git remote get-url, which applies url.<base>.insteadOf: a machine that
// reaches every repository through a mirror would otherwise have every
// checkout look foreign.
func (m Manager) ForeignCheckout(ctx context.Context, source Source) *ForeignCheckoutError {
	if source.Kind != KindRemote || source.URL == "" {
		return nil
	}
	checkout := source.CheckoutPath(m.Paths)
	if _, err := os.Stat(filepath.Join(checkout, ".git")); err != nil {
		return nil
	}
	origin, err := m.Git.Run(ctx, checkout, "config", "--get", "remote.origin.url")
	origin = strings.TrimSpace(origin)
	if err != nil || origin == "" || NormalizeRepoURL(origin) == "" || NormalizeRepoURL(source.URL) == "" || SameRepo(origin, source.URL) {
		return nil
	}
	holds, lookErr := m.UnsharedWork(ctx, source)
	return &ForeignCheckoutError{
		Source:  source.Name,
		Path:    checkout,
		Origin:  ShareableURL(origin),
		URL:     ShareableURL(source.URL),
		Holds:   holds,
		LookErr: lookErr,
	}
}

func (m Manager) Pull(ctx context.Context, name string, stash bool) error {
	source, err := m.Get(name)
	if err != nil {
		return err
	}

	if source.Kind == KindLocal {
		// There is nothing to fetch for a folder of the user's own. One
		// that is gone was not pulled, and saying it was hid that.
		if unreadable, is := m.WhyUnreadable(source); is {
			return unreadable
		}
		return nil
	}

	checkout := source.CheckoutPath(m.Paths)
	// The folder may be what another source of this name left behind:
	// csaw source remove keeps the checkout. Taken for this source's, it
	// would be pulled from that repository and mounted from, and the lock
	// would name this source's URL beside the other repository's commit.
	if foreign := m.ForeignCheckout(ctx, source); foreign != nil {
		if foreign.LookErr != nil || foreign.Holds.Any() {
			return foreign
		}
		// Everything in it is on its own remote, so nothing is lost by
		// putting a clone of the right repository in its place.
		if err := os.RemoveAll(checkout); err != nil {
			return fmt.Errorf("%w; and the folder could not be removed: %v", foreign, err)
		}
	}
	if _, err := os.Stat(checkout); errors.Is(err, os.ErrNotExist) {
		if _, err := m.Git.Run(ctx, m.Paths.Sources, git.CloneArgs(source.URL, checkout)...); err != nil {
			return explainFetch(err, source.URL)
		}
		// If the source declares a default ref (set via shorthand like
		// gh:org/repo#v1.2.0), check it out after clone. The clone itself
		// pulls all branches/tags so the ref is always available.
		if source.Ref != "" {
			if _, err := m.Git.Run(ctx, checkout, "checkout", source.Ref); err != nil {
				return fmt.Errorf("clone succeeded but checkout of ref %q failed: %w", source.Ref, err)
			}
		}
		return nil
	} else if err != nil {
		return err
	}

	// Check for uncommitted changes before pulling
	ignoreWorktreesIfPresent(checkout)
	status, err := m.Git.Run(ctx, checkout, "status", "--porcelain")
	if err != nil {
		return err
	}
	dirty := strings.TrimSpace(status) != ""

	if dirty && !stash {
		return &DirtySourceError{Source: name, Path: checkout}
	}

	if dirty {
		if _, err := m.Git.Run(ctx, checkout, "stash"); err != nil {
			return err
		}
		defer m.Git.Run(ctx, checkout, "stash", "pop")
	}

	// Fetch and check for divergence before pulling
	if _, err := m.Git.Run(ctx, checkout, "fetch"); err != nil {
		return explainFetch(err, source.URL)
	}

	behindStr, _ := m.Git.Run(ctx, checkout, "rev-list", "--count", "HEAD..@{u}")
	aheadStr, _ := m.Git.Run(ctx, checkout, "rev-list", "--count", "@{u}..HEAD")
	behind := parseCount(behindStr)
	ahead := parseCount(aheadStr)

	if ahead > 0 && behind > 0 {
		upstream, _ := m.Git.Run(ctx, checkout, "rev-parse", "--abbrev-ref", "@{u}")
		return &DivergedSourceError{Source: name, Path: checkout, Ahead: ahead, Behind: behind, Upstream: strings.TrimSpace(upstream)}
	}

	if behind == 0 {
		// Already up to date
		return nil
	}

	_, err = m.Git.Run(ctx, checkout, "merge", "--ff-only", "@{u}")
	return err
}

func parseCount(s string) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			n = n*10 + int(c-'0')
		}
	}
	return n
}

// PullResult tracks the outcome of pulling a single source.
type PullResult struct {
	Source string
	Err    error
}

// UnreadableSource is a registered source with nothing on this machine for
// csaw to read: a local folder that is gone, or a remote that was never
// cloned. As an error it says which source, why, and what puts it right.
type UnreadableSource struct {
	Source Source
	// Short is the reason in a few words, for a list.
	Short string
	// Why is the reason as a clause, and Fix what to do about it.
	Why string
	Fix string
}

func (u UnreadableSource) Error() string {
	return fmt.Sprintf("source %s cannot be read: %s. %s", u.Source.Name, u.Why, u.Fix)
}

// WhyUnreadable reports whether csaw has nothing to read for a source on
// this machine, and why. It asks what ExistingCatalog asks: whether the
// folder the source is read from is there.
func (m Manager) WhyUnreadable(source Source) (UnreadableSource, bool) {
	root := source.CheckoutPath(m.Paths)
	info, err := os.Stat(root)
	if err == nil && info.IsDir() {
		return UnreadableSource{}, false
	}
	if source.Kind != KindLocal {
		return UnreadableSource{
			Source: source,
			Short:  "not cloned",
			Why:    "it is not cloned on this machine",
			Fix:    fmt.Sprintf("csaw pull %s clones it; csaw source remove %s drops the source", source.Name, source.Name),
		}, true
	}
	unreadable := UnreadableSource{
		Source: source,
		Short:  "folder not there",
		Why:    fmt.Sprintf("its folder %s is not there", root),
		Fix:    fmt.Sprintf("Put the folder back, or drop the source with csaw source remove %s", source.Name),
	}
	if err == nil {
		unreadable.Short, unreadable.Why = "not a folder", fmt.Sprintf("%s is not a folder", root)
	}
	return unreadable, true
}

// UnreadableSources lists the registered sources csaw has nothing to read
// for, in the order they are registered.
func (m Manager) UnreadableSources() ([]UnreadableSource, error) {
	cfg, err := m.Load()
	if err != nil {
		return nil, err
	}
	var unreadable []UnreadableSource
	for _, source := range cfg.Sources {
		if found, is := m.WhyUnreadable(source); is {
			unreadable = append(unreadable, found)
		}
	}
	return unreadable, nil
}

func (m Manager) PullAll(ctx context.Context, stash bool) ([]PullResult, error) {
	cfg, err := m.Load()
	if err != nil {
		return nil, err
	}

	var results []PullResult
	for _, source := range cfg.Sources {
		err := m.Pull(ctx, source.Name, stash)
		results = append(results, PullResult{Source: source.Name, Err: err})
	}

	return results, nil
}

func isLocalPath(value string) bool {
	if strings.HasPrefix(value, "./") || strings.HasPrefix(value, "../") || strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~") {
		return true
	}
	// Windows absolute paths like C:\ or D:/
	if len(value) >= 3 && value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		return true
	}
	_, err := os.Stat(value)
	return err == nil
}

func expandUserHome(value string) (string, error) {
	if value == "~" {
		return os.UserHomeDir()
	}
	if strings.HasPrefix(value, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimPrefix(value, "~/")), nil
	}
	return value, nil
}
