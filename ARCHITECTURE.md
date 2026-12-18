# Architecture

csaw is a Go CLI. Command wiring lives in `cmd/csaw`; behavior lives in small packages under `internal/`. User-facing behavior is documented in [docs/guide.md](docs/guide.md) and [docs/reference.md](docs/reference.md).

## Packages

| Package | Responsibility |
|---|---|
| `cmd/csaw` | Cobra commands, one file per command group; flags and output only |
| `internal/runtime` | `~/.csaw` paths (`CSAW_HOME`), path normalization, repo discovery, atomic file writes, and the file lock behind one-command-at-a-time |
| `internal/git` | `git` execution behind an interface, for tests |
| `internal/sources` | `config.yml`, source registration, clone, pull, push, pin worktrees, reading a source at an exact commit, and comparing repository URLs |
| `internal/profiles` | `csaw.yml` parsing, profile inheritance across sources, protected paths |
| `internal/mount` | Source enumeration, selection, tool projection (`ToolSpec`, `PlanTargets`), priority and protection resolution, the personal layer (`layers.go`), placing files, unmount, repair |
| `internal/workspace` | Mount state (entries, tools, profiles, and the commit each source was mounted at), stash, `.git/info/exclude` including linked worktrees, file copy and hashing |
| `internal/drift` | Classifying each mounted file (stale, edited, missing, ...) |
| `internal/lock` | `.csaw/lock.yml`: build from mount state, read, write, compare, the digest (`Digest`), and a change between two locks in words (`Compare`, `Words`) |
| `internal/budget` | The context budget of a lock or a mount: a token for every four bytes, by kind |
| `internal/verify` | Checking a project's files against a lock by hash, with no source |
| `internal/bundle` | `csaw bundle`: writing, reading, and checking the one-file archive of a lock and its source files |
| `internal/reproduce` | `csaw sync`: resolve a lock's sources to the locked commits, plan the mount, and verify it against the lock |
| `internal/hooks` | Merging `hooks/hooks.json` into Claude Code and Codex hook files by owned matcher groups |
| `internal/mcpmerge` | Marked-section merge of MCP servers into Codex's `config.toml` |
| `internal/audit` | `.csaw/policy.yml` and audit findings, for the mounted context (`Run`) or for the lock alone (`RunLock`); organization policies checked beside the project's (`layers.go`) |
| `internal/skills` | Agent Skills name validation |
| `internal/catalog` | What the sources offer, listed and searched from their checkouts (`csaw find`) |
| `internal/lint` | Pass/fail rules for the skills of a source (`csaw lint`) |
| `internal/propose` | Putting an edit on a new branch of a source, in a temporary worktree (`csaw propose`) |
| `internal/vendor` | Vendoring external repos, lockfile, promote |
| `internal/scan` | Content checks on vendored files; external scanner hook |
| `internal/export` | Claude Code plugin and marketplace, Agent Plugins 1.0 export |
| `internal/pinning` | Per-project source pins |
| `internal/fork` | Copying a file between sources |
| `internal/registry` | `csaw init`, presets, `--adopt` |
| `internal/linkmode` | Symlink and hardlink handling for symlink mode |
| `internal/inspect` | The report behind `csaw status` and `csaw check` (`BuildReport`), and rendering |
| `internal/report` | The page `csaw report` writes: what status, audit, and the catalog give, turned into what the page shows (`Build`), local paths taken out (`scrub.go`), the fix for each finding (`fix.go`), the flow drawing (`flow.go`), what `csaw lock diff` found between two locks (`changes.go`), each policy's rules read off the audit's findings (`policy.go`), the embedded template, style, and script with the policy that names them (`Render`), and the system's opener (`Open`) |
| `internal/output`, `internal/tui` | Terminal styling and interactive prompts |
| `internal/docs` | Repository checks run in CI (links in AGENTS.md, exec plan headings, no leaked paths or secrets) |
| `cmd/tools-gen` | Generates `docs/reference/tool-projection.md` from `tool-projection.json` and the Go registry |

## How `csaw use` works

1. **Resolve sources.** `sources.Manager` reads `config.yml`; pinned remote sources resolve to per-project git worktrees.
2. **Resolve the profile.** `profiles.CatalogResolver` loads every source's `csaw.yml`, qualifies names and patterns by source, and follows `extends`.
3. **Select files.** `mount.EnumerateSourceEntries` lists each source (never `vendor/`), then `.csawignore`, the `experimental/` convention, include and exclude patterns, and `--kind` narrow it.
4. **Project.** `mount.ExpandToolTargets` maps each file to the paths the configured tools read. `PlanTargets` picks the smallest set of directories that serves every tool. It also adds the generated `CLAUDE.md`, plans hook merges, drops skills with invalid names, and skips kinds no tool in use reads.
5. **Place.** `mount.ApplyWithOptions` resolves conflicts between sources (protected first, then priority), stashes or skips existing files, writes copies, generated files, links, or hook merges, adds `.git/info/exclude` entries, and records everything in `.csaw-stash/mount-state.json`.
6. **Record.** The command stores, in the mount state, the URL, ref, and commit of every source it mounted from, then writes `.csaw/lock.yml` from the mount state. Until the project commits the lock, it is hidden from git and a full unmount deletes it.

`check`, `update`, `unmount`, `status`, and `audit` all start from the mount state and `drift.InspectMountState`.

## What a program that runs csaw can rely on

`cmd/csaw/contract.go` holds it. Every command runs through `begin` and `finish` (`wireContract`), which give it `--json`, one document on standard output, and an exit status by class of error: 1 failed, 2 usage, 3 needs a decision, 4 a check found something. A command is listed in `writes` or in `reads`, and a test holds every command to one of the two: one in `writes` gets `--dry-run` and must change nothing with it (`isDryRun`, `showPlan`), and one in `reads` prints its own report (`emitJSON`). An error gets its code from `coded`, `findingsError`, `needsDecision`, or `usageError`, or in `classify` from the typed errors of the packages below. Where a command would ask a person and `isInteractive` says nobody is there, it returns `needsDecision` with the flags that answer. The codes are listed in the reference and, like the lock format, only grow.

## How `csaw sync` works

`use` goes from a selection to a lock. `sync` goes the other way, from a lock to a mount, and changes nothing unless the result is exactly the lock.

1. **Read and vet the lock.** `reproduce.Validate` rejects a lock csaw must not act on (`lock.Validate`: a source name that is not a plain name, a commit that is not a full id, an option-like URL or ref, a password in a URL, a path that leaves its directory, a source no file comes from) and one that can't be reproduced (no tools, mixed modes, entries without a source path). `audit.RunLock` applies the project policy to the lock, and a lock the policy forbids is refused before any source is fetched.
2. **Resolve sources.** `reproduce.Resolver` registers and clones sources the lock names, after consent, and finds a directory holding each source at its locked commit: the checkout itself when it is clean and at that commit, the checkout fast-forwarded along the branch it tracks, a project pin worktree, or a temporary detached worktree when the shared checkout is ahead, has diverged, has uncommitted changes, or sits on another ref.
3. **Plan and verify.** `reproduce.Plan` enumerates those directories, keeps the files the lock names, projects them for the lock's tools, and compares the planned state with the lock entry by entry. A difference is a `Mismatch` error, raised before the project is touched.
4. **Place.** The same `mount.ApplyWithOptions` as `use`. `reproduce.Settle` then rewrites recorded source paths from temporary checkouts to the lasting one and records the lock's commits as provenance.

## The personal layer

A source can be marked personal on a machine (`sources.Source.Personal`). Its files are mounted like any others and recorded with `Personal` set; nothing about them is ever written into a lock.

- **One record, two views.** The mount state holds everything in the project. `MountState.LockView` is the mount as a lock describes it: the personal entries left out, and in the place of each one that is mounted over another source's file, that file's record, which the state keeps in `Covered`. `lock.FromState` builds every lock, and every comparison with one, from that view. `lock.OfEverythingMounted` describes the whole mount, and is used only where the question is what an agent on this machine reads: the context budget and `csaw which`.
- **One rule for who has a path** (`resolveLayers`, and `settleLayers` for a mount that adds to what is there). A personal file goes over another source's file whatever the priorities. A protected file stays, and so do another source's hooks, since a hooks file holds one source's. Within each layer priority and protection decide as before.
- **Sync and the lock's side move without the personal one.** `UnmountKeepingPersonal` is the first half of a sync; the mount that follows records, at a path a personal file holds, the locked file as covered and writes nothing there. `repair` brings a covered record up to its source so that the lock `csaw update` writes names a commit and content that go together. Unmounting a personal file makes the covered record the mounted one again, and `BringBack` writes the file only when that gives exactly what the record says.

## What decides "current"

Three things can disagree: the lock, the mount, and the source checkout.

- **Lock against mount** is compared from mount state alone (`lock.FromState` and `lock.Diff`), using the commits recorded at mount time. Pulling a source changes neither, so it is not a mismatch. Personal files are not part of the comparison.
- **Mount against source** is drift (`drift.InspectMountState`). A file whose copy is intact while its source has moved on is `SourceOnly`.
- **Which one is wanted** is settled by a lock that git tracks and the mount matches. Then source-only drift is an update on offer. Without one it is a warning (`mount.stale`), because nothing says which version the project wants.

## Invariants

- csaw removes only what it placed, and never overwrites or deletes a file the user edited; edited copies move to `.csaw-stash/modified/` on unmount, and so does a plain file saved over a link csaw placed in symlink mode.
- Files displaced by a mount are stashed and restored on unmount, with their permission bits (`ManifestEntry.Mode`).
- A record reaches the disk before the file it describes, and leaves it before the original that file displaced comes back. `placeEntries` writes the mount state for every path that is empty in one write, and for a path it had to clear, or whose record is about to describe another file, just before it places the file there; `Unmount` drops a path from the mount state before it restores that path's original. A mount or unmount stopped at any point can therefore be run again: csaw never takes a restored original for its own copy, and never loses track of a file it wrote. An original left aside with nothing mounted at its path is put back by the next unmount (`restoreStranded`).
- A record written ahead of its file is marked `Pending`. Before anything reads the mount state to change the mount, `settlePending` decides each one: the path holds exactly what was recorded, so the record stands; the path holds anything else, so it is the user's and the record goes; the path is empty, so the record waits for the mount to be finished. A file the user creates at a path a stopped mount had recorded is therefore not taken for csaw's.
- In symlink mode a link at a mounted path is csaw's only when it points at the recorded source file (`IsMountedLink`). Any other link there is the user's.
- On a disk that does not tell upper case from lower, two paths that differ only by case are one file. `checkSpellings` refuses to mount both, and an original comes back under the spelling it had (`ManifestEntry.Name`), which is trusted only as another spelling of the same name.
- Temporary files are named `.<name>.csaw-tmp-<pid>-<random>`. `runtime.RemoveStaleTemps` removes one whose process has ended, before the next write to the same path, when the path is unmounted, and when a pending record for the path is settled; one a running csaw is still writing is left alone.
- `Unmount` and the commands that replace a mount check what can be known to fail before they remove anything: `mount.Check` for the new mount, and every hooks file csaw has to edit.
- Nothing in the stash is overwritten. A second kept edit of one file takes a numbered name. A copy the manifest does not record is moved to a numbered name before an original is stashed in its place; it is never restored or deleted, and `csaw unmount` reports it. The one exception is a copy with exactly the bytes of the project's file at the same path, which is what a run stopped between copying and recording leaves: it has nothing to add and is removed. Empty folders and csaw's own temporary files do not keep the stash alive.
- A file at a mounted path is csaw's own only when csaw has a record of placing it: an entry in the mount state, or an original already in the stash manifest. Anything else is the project's and is stashed before it is replaced, even when it holds the same bytes as the source. An original stays stashed while its path is mounted, so re-mounting never stashes a mounted copy in its place; a restore removes the stashed copy, and only what the manifest records is restored.
- Nothing under a source's `vendor/` directory is ever mounted.
- Hook and MCP merges touch only entries csaw owns; user content in the same file is left intact. For hooks, what csaw owns is what it added: a group the file already held is recorded as the project's (`MountedStateEntry.AlreadyThere`) and left on unmount, and the record is written before the merge. A merge adds only the groups that are missing and leaves the others where they are; a file that already holds them all is not rewritten.
- Copy mode needs no symlink privilege on any platform.
- Only `use`, `mount`, `update`, and a partial `unmount` rewrite the lock. `sync` never does.
- `sync` never moves a shared source checkout backwards, never moves it off the ref it tracks, and never discards local changes in one. The only move it makes is the one `git pull` would, stopped at the locked commit.
- A lock is someone else's file until checked. Nothing in it reaches git or names a directory before `lock.Validate` has passed, and the functions that take a commit or a source name (`EnsureCommit`, `WorktreeAt`, `FastForwardTo`, `Manager.Add`) check again.
- Everything in a project is input until checked, including `.csaw-stash/`. Paths recorded there or in the lock become file operations only through `workspace.ProjectPath`, which refuses `..`, absolute paths, a directory that is a symlink out of the project, and anything in git's own directory, matched by name (`workspace.TouchesGitDir`) and by what is on disk. `runtime.WriteFileAtomic` and `runtime.ReplaceFileAtomic` replace a symlink at their path and write through a temporary file with a random name; only `WriteFileAtomicThroughLink`, used for the user's config under the csaw home, follows one. No code writes a project file with `os.WriteFile`.
- Commands refuse to run where git tracks `.csaw-stash/`. The check compares directories on disk (`os.SameFile`), not names, because a filesystem that folds case or Unicode opens more than one name as that directory.
- The only writes outside a project are git's `info/exclude` for a worktree or submodule, and `csaw.lock` beside it while a command runs. `workspace.ExcludePath` returns that place only for a git directory that names this checkout back, or one that records no checkout and is not plainly another's; `mount.ValidateTargets` asks before anything is placed.
- Commands that change mounts take turns. Each holds `workspace.HoldRepository` from start to end: an operating-system lock (`runtime.AcquireLock`: `flock`, or `LockFileEx` on Windows) on `csaw.lock` beside the exclude file, so one lock covers a repository and all its worktrees, and a killed process holds nothing. `cmd/csaw` takes it through `holdMounts`. A new command that writes the mount state, the pins, the lock, a merged tool file, or the exclude file must take it too; a command that only reads must not.
- A source file a mount record names is read into a project only after `mount.CheckRecordedSource`: it must be inside a source registered on this machine. The record is a file in the project, and `CheckSourceFile` takes the source's folder from that same record. `workspace.FileSHA256` and `hooks.Load` open only a plain file, so a record that names a device costs a failed check and not a read that never ends.
- csaw's own files in a project are read only as plain files: the lock by `lock.Read`, the policy by `audit.LoadPolicy`, and the mount state, the pins, and the manifest by `workspace.ReadRecord`. All three go through `runtime.ReadFileNoLink`. Git can carry a link where the lock or the policy is.
- A source file is read only after `mount.CheckSourceFile`: a plain file, or a link that resolves inside the same source. It is built on `workspace.RegularFileInside`, which fork, plugin export, vendoring (for links in the fetched repository), and `init --adopt` (for links in the project) use directly.
- A source is input too. Its `csaw.yml` and `vendor.lock.yaml` are written by whoever can push to it. A vendor declaration reaches git or names a directory only after `vendor.Declaration.Validate`, a lockfile only after `LoadLockfile` has checked its names and paths, and a write into a source goes through `workspace.SourcePath` (the same rule as `ProjectPath`) and the atomic writers. Export writes go through `workspace.OutputPath`, the same rule for the output folder.
- No file is read through a link and written back as a real file. A source's own configuration (`csaw.yml`, `.csawignore`, `vendor.lock.yaml`) is read with `workspace.ReadFileInside`; a project file csaw merges into (a hooks file, Codex's `config.toml`) with `runtime.ReadFileNoLink`, which refuses a link; a displaced file that is a link is stashed as its target string (`ManifestEntry.LinkTarget`) and restored with `os.Symlink`. The user's own `csaw.yml` under the csaw home is the exception, like the config beside it.
- State read from another checkout gets the checks this checkout's does. `csaw sync` in a linked worktree runs `refuseTrackedLocalState` on the main checkout before reading its mount state.
- A lock from a newer csaw (`lock.NewerError`) is never read in part and never written over. `lock.Read` refuses it, `lock.Save` will not replace it, and commands that change the mount call `refuseNewerLock` before they touch anything. `csaw unmount` goes ahead and leaves the lock alone.
- A lock never records a path on the machine that wrote it, except a source URL the user gave as a path, and never a credential: URLs pass through `sources.ShareableURL` first. `sources.Manager.Add` and `vendor.Declaration.Validate` refuse a URL that holds a password, so none reaches `config.yml` or a source's `csaw.yml`, and a URL read from the config or from a clone's origin is printed only through `ShareableURL`. A git failure that is the host refusing git is returned as a `sources.SignInError`, which names the URL to check.
- csaw opens no network connection of its own. The binary links no HTTP or TLS client (`internal/docs` has the test), and the only programs it runs are `git` and the user's configured scanner.
- A local source is recorded by URL and commit only when its directory is the top of its own git repository.
- Source URLs are compared by repository (`sources.SameRepo`), never as strings.
- What csaw generates is part of the lock. The text of the `CLAUDE.md` bridge and the way hook commands are rewritten are hashed into lock entries, so changing either makes locks written by an earlier csaw fail to reproduce. Treat such a change like a lock format change.

## Seams kept for testing

`git.Git`, `profiles.Resolver`, `mount.Planner`, `workspace.StateStore`, and `runtime.PathNormalizer` are interfaces so tests can run against real files without the network.

## Design rules

- Prefer real filesystem behavior in tests over in-memory abstractions.
- Treat external registries as explicit sources; nothing is injected silently.
- Keep docs and agent materials versioned with the code they describe.

Known gaps are in [docs/tech-debt-tracker.md](docs/tech-debt-tracker.md).
