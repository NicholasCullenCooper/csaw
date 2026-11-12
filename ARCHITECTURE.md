# Architecture

csaw is a Go CLI. Command wiring lives in `cmd/csaw`; behavior lives in small packages under `internal/`. User-facing behavior is documented in [docs/guide.md](docs/guide.md) and [docs/reference.md](docs/reference.md).

## Packages

| Package | Responsibility |
|---|---|
| `cmd/csaw` | Cobra commands, one file per command group; flags and output only |
| `internal/runtime` | `~/.csaw` paths (`CSAW_HOME`), path normalization, repo discovery |
| `internal/git` | `git` execution behind an interface, for tests |
| `internal/sources` | `config.yml`, source registration, clone, pull, push, pin worktrees |
| `internal/profiles` | `csaw.yml` parsing, profile inheritance across sources, protected paths |
| `internal/mount` | Source enumeration, selection, tool projection (`ToolSpec`, `PlanTargets`), priority and protection resolution, placing files, unmount, repair |
| `internal/workspace` | Mount state, stash, `.git/info/exclude`, file copy and hashing |
| `internal/drift` | Classifying each mounted file (stale, edited, missing, ...) |
| `internal/lock` | `.csaw/lock.yml`: build, read, write, compare |
| `internal/hooks` | Merging `hooks/hooks.json` into Claude Code and Codex hook files by owned matcher groups |
| `internal/mcpmerge` | Marked-section merge of MCP servers into Codex's `config.toml` |
| `internal/audit` | `.csaw/policy.yml` and audit findings |
| `internal/skills` | Agent Skills name validation |
| `internal/vendor` | Vendoring external repos, lockfile, promote |
| `internal/scan` | Content checks on vendored files; external scanner hook |
| `internal/export` | Claude Code plugin and marketplace, Agent Plugins 1.0 export |
| `internal/pinning` | Per-project source pins |
| `internal/fork` | Copying a file between sources |
| `internal/registry` | `csaw init`, presets, `--adopt` |
| `internal/linkmode` | Symlink and hardlink handling for symlink mode |
| `internal/inspect`, `internal/output`, `internal/tui` | Rendering and interactive prompts |
| `internal/docs` | Repository checks run in CI (links in AGENTS.md, exec plan headings, no leaked paths or secrets) |
| `cmd/tools-gen` | Generates `docs/reference/tool-projection.md` from `tool-projection.json` and the Go registry |

## How `csaw use` works

1. **Resolve sources.** `sources.Manager` reads `config.yml`; pinned remote sources resolve to per-project git worktrees.
2. **Resolve the profile.** `profiles.CatalogResolver` loads every source's `csaw.yml`, qualifies names and patterns by source, and follows `extends`.
3. **Select files.** `mount.EnumerateSourceEntries` lists each source (never `vendor/`), then `.csawignore`, the `experimental/` convention, include and exclude patterns, and `--kind` narrow it.
4. **Project.** `mount.ExpandToolTargets` maps each file to the paths the configured tools read. `PlanTargets` picks the smallest set of directories that serves every tool. It also adds the generated `CLAUDE.md`, plans hook merges, drops skills with invalid names, and skips kinds no tool in use reads.
5. **Place.** `mount.ApplyWithOptions` resolves conflicts between sources (protected first, then priority), stashes or skips existing files, writes copies, generated files, links, or hook merges, adds `.git/info/exclude` entries, and records everything in `.csaw-stash/mount-state.json`.
6. **Record.** The command writes `.csaw/lock.yml` from the mount state. Until the project commits the lock, it is hidden from git and a full unmount deletes it.

`check`, `update`, `unmount`, `status`, and `audit` all start from the mount state and `drift.InspectMountState`.

## Invariants

- csaw removes only what it placed, and never overwrites or deletes a file the user edited; edited copies move to `.csaw-stash/modified/` on unmount.
- Files displaced by a mount are stashed and restored on unmount.
- Nothing under a source's `vendor/` directory is ever mounted.
- Hook and MCP merges touch only entries csaw owns; user content in the same file is left intact.
- Copy mode needs no symlink privilege on any platform.

## Seams kept for testing

`git.Git`, `profiles.Resolver`, `mount.Planner`, `workspace.StateStore`, and `runtime.PathNormalizer` are interfaces so tests can run against real files without the network.

## Design rules

- Prefer real filesystem behavior in tests over in-memory abstractions.
- Treat external registries as explicit sources; nothing is injected silently.
- Keep docs and agent materials versioned with the code they describe.

Known gaps are in [docs/tech-debt-tracker.md](docs/tech-debt-tracker.md).
