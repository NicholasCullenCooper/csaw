# AGENTS.md

## Purpose

`csaw` is a Go CLI that treats AI context (instructions, rules, skills, agents, hooks, MCP) as a dependency of a project: sourced from git repositories, mounted for Claude Code and Codex as hash-tracked copies hidden from git, recorded in a lockfile a team can reproduce with `csaw sync`, checked against a project policy with `csaw audit`, and reversible with `csaw unmount`.

It serves three uses, and changes should keep all three working: one person carrying context across repositories (`csaw use`), a team sharing one locked context (`csaw sync`), and a project that restricts what context is allowed (`csaw audit`, `csaw audit --lock`).

This file is the agent map, not the whole manual. Read the linked docs before making non-trivial changes.

## Current Milestone

Supported tools are Claude Code and Codex only. The relaunch (projection rework, copy mode and lockfile, merged hooks, plugin export and vendor checks, then team sync and policy) shipped as v0.11.0 on 2026-12-10 (UTC). Still open after it: a Codex session that talks to a model, a period of ordinary use, and a second person's machine. See [`docs/exec-plans/active/relaunch-2026-09.md`](docs/exec-plans/active/relaunch-2026-09.md).

## Read First

1. [`README.md`](README.md)
2. [`ARCHITECTURE.md`](ARCHITECTURE.md)
3. [`docs/guide.md`](docs/guide.md) and [`docs/reference.md`](docs/reference.md)
4. [`docs/reference/project-management.md`](docs/reference/project-management.md)
5. [`docs/reference/public-repo-policy.md`](docs/reference/public-repo-policy.md)

Read these next when relevant:

- `dotghost` parity work: [`docs/reference/dotghost-reference.md`](docs/reference/dotghost-reference.md)
- repo decisions: [`docs/decisions/0001-repo-as-system-of-record.md`](docs/decisions/0001-repo-as-system-of-record.md)
- contributor workflow: [`CONTRIBUTING.md`](CONTRIBUTING.md)

## Source Of Truth

- User documentation: [`README.md`](README.md), [`docs/guide.md`](docs/guide.md), [`docs/reference.md`](docs/reference.md)
- Active multi-step implementation work: [`docs/exec-plans/active/`](docs/exec-plans/active/)
- Completed plans and historical context: [`docs/exec-plans/completed/`](docs/exec-plans/completed/)
- Architectural direction and package layout: [`ARCHITECTURE.md`](ARCHITECTURE.md)
- Technical debt that should not block current delivery: [`docs/tech-debt-tracker.md`](docs/tech-debt-tracker.md)
- Backlog and roadmap: GitHub Issues and the GitHub Project described in [`docs/reference/project-management.md`](docs/reference/project-management.md)

Do not create a repo-root `TODO.md` backlog.

## Repo Layout

- `cmd/csaw/`: CLI entrypoint and command wiring
- `internal/runtime/`: shared constants, paths, normalization helpers
- `internal/git/`: git execution interface
- `internal/sources/`: source config, catalog, push, pull, worktree checkout
- `internal/profiles/`: `csaw.yml` parsing and inheritance
- `internal/mount/`: mount selection, glob planning, priority resolution, tool projection
- `internal/workspace/`: stash state, exclude file management, mounted-link discovery
- `internal/drift/`: mounted file health inspection (stale, edited, missing, drifted)
- `internal/linkmode/`: cross-platform linking for symlink mode (symlinks with hardlink fallback on Windows)
- `internal/lock/`: `.csaw/lock.yml` writing, reading, and comparison
- `internal/reproduce/`: reproducing a lock for `csaw sync`: resolving its sources to the locked commits and planning the mount
- `internal/audit/`: `.csaw/policy.yml` and audit findings, for the mount or for the lock alone
- `internal/hooks/`: hook declaration merging into Claude Code settings and Codex `hooks.json`
- `internal/export/`: plugin and marketplace export (Claude Code, Agent Plugins 1.0)
- `internal/scan/`: vendored-content checks and external scanner seam
- `internal/skills/`: Agent Skills name validation
- `internal/registry/`: registry scaffolding (`csaw init`, `--adopt`)
- `internal/pinning/`: per-project source pinning to branches/tags
- `internal/fork/`: file forking between sources
- `internal/tui/`: bubbletea wizard, profile picker, multi-select, styled panels
- `internal/inspect/`: the status report behind `status --json` and `check --json`, summaries, and markdown preview rendering
- `internal/report/`: the HTML page behind `csaw report`: its data, template, style, script, and the system opener
- `internal/output/`: terminal styling helpers
- `internal/docs/`: repository validation helpers and tests
- `docs/`: user guide and reference, plus plans, design records, decisions, and release notes for maintainers
- `skills/`: repo-local skills using the `SKILL.md` convention

## Working Rules

- Keep `AGENTS.md` short. Put durable detail in linked docs.
- Prefer behavior-level changes over tool-specific hacks.
- Treat `dotghost` as behavioral reference only.
- Keep cross-tool compatibility. `AGENTS.md` is the primary instruction surface.
- Use issue templates, exec plans, and the tech debt tracker instead of ad hoc notes.
- If you change workflows, architecture, or validation commands, update the docs in the same change.
- If you change user-facing commands, config, audit findings, kinds, projections, or workflows, update [`docs/guide.md`](docs/guide.md) and [`docs/reference.md`](docs/reference.md), and the README if the quickstart or everyday commands change.
- Treat the lock format, the lock digest, the audit finding IDs, the lint rule IDs, the JSON of `status`, `check`, and `audit`, and what a program that runs csaw relies on (the `--json` result document, the error codes, the exit statuses 1 to 4) as contracts: add fields, don't rename or repurpose them, and document every change in [`docs/reference.md`](docs/reference.md) or [`docs/reference/audit-json.md`](docs/reference/audit-json.md). A new command goes in `writes` or `reads` in `cmd/csaw/contract.go`: one that changes anything takes `--dry-run` and changes nothing with it, and one that would ask a question returns `needsDecision` where nobody is there to answer. `cmd/csaw/testdata/lock-golden.yml` is the lock csaw writes for one fixed source on every system; a test compares against it. A change that alters it stops committed locks from reproducing, so regenerate it only on purpose (`CSAW_UPDATE_GOLDEN=1 go test ./cmd/csaw -run TestE2ETheSameSourceGivesTheSameLockOnEverySystem`) and say so in the release notes.
- Treat every file in a project as untrusted input, the lock and `.csaw-stash/` included: they can arrive on someone else's branch. Validate a lock with `lock.Validate` before acting on it, turn a recorded path into a file operation only through `workspace.ProjectPath`, and never follow a symlink when writing inside a project: write with `runtime.WriteFileAtomic` or `runtime.ReplaceFileAtomic`, never `os.WriteFile`. Read a source file only after `mount.CheckSourceFile`, and one a mount record names only after `mount.CheckRecordedSource` as well; read a source's own configuration with `workspace.ReadFileInside`, and a project file you will merge into and write back with `runtime.ReadFileNoLink`. Read csaw's own files in a project only through `lock.Read`, `audit.LoadPolicy`, and `workspace.ReadRecord`, which take a plain file and refuse a link; never `os.ReadFile` on a path in a project or on one a record names. Write into a source only through `workspace.SourcePath`.
- A command that writes the mount state, the pins, the lock, a merged tool file, or git's exclude file calls `holdMounts` first and keeps it to the end, so commands in one repository take turns. A command that only reads does not take it.
- `csaw sync` never rewrites the lock and never moves a shared source checkout backwards. `use`, `mount`, and `update` are the only commands that move a project to newer content.
- Do not commit secrets, credentials, private keys, or local workstation paths.
- Use generic examples in docs and issues. Prefer placeholders like `git@example.com:org/repo.git` over personal or machine-specific paths.

## Git Workflow

Solo development commits directly to `main`. For collaborative work or risky changes, use feature branches with PRs.

### Before committing

1. `gofmt -w .` — fix formatting
2. `go test ./...` — all tests pass
3. `go vet ./...` — no warnings
4. Write a clear commit message explaining **why**, not just what


## Testing

### When to write tests

- **Every new function with logic** gets a test. If it has branching, error cases, or non-trivial behavior, test it.
- **Every bug fix** gets a regression test that fails before the fix and passes after.
- **New commands** need at least one test verifying the happy path. Interactive TUI flows are hard to test — at minimum, test the underlying logic functions they call.
- **Refactors** must not break existing tests. If you change a function signature, update its callers AND its tests.

### When tests must pass

- **Before every commit.** Run `go test ./...` and verify all tests pass. Do not commit with failing tests.
- **Before every tag/release.** Run the full validation suite below. Do not tag if anything fails.
- **In CI.** The CI workflow runs tests on Linux, macOS, and Windows. All three must pass.

### Test style

- Use real filesystems (`t.TempDir()`), not in-memory abstractions. Copies, hashes, and symlinks must be tested against real OS behavior; tests that need symlinks skip when the OS forbids them.
- Use `recordingGit` (in `internal/sources/catalog_test.go`) to mock git operations without hitting the network.
- Table-driven tests for functions with multiple input/output cases.
- No assertion libraries — use stdlib `testing` with `t.Fatalf`/`t.Errorf`.

## Validation Commands

Run the smallest relevant set first, then the full baseline before closing work:

```bash
gofmt -l .          # must produce no output
go vet ./...        # must pass
go test ./...       # must pass
go build ./...      # must compile
```

Package-level test targets for faster iteration:

```bash
go test ./internal/mount ./internal/sources ./internal/registry
```

## Skills

Use the repo-local skills when the task matches:

- [`skills/go-cli-bootstrap/SKILL.md`](skills/go-cli-bootstrap/SKILL.md)
- [`skills/mount-engine/SKILL.md`](skills/mount-engine/SKILL.md)
- [`skills/dotghost-parity/SKILL.md`](skills/dotghost-parity/SKILL.md)
- [`skills/exec-plan-maintenance/SKILL.md`](skills/exec-plan-maintenance/SKILL.md)
- [`skills/doc-gardening/SKILL.md`](skills/doc-gardening/SKILL.md)

## Releasing

Releases are cut by tagging main. See [`docs/reference/distribution.md`](docs/reference/distribution.md) for full details.

When the user asks to release, or when a meaningful set of changes has landed and the user
confirms they want a release:

1. Verify main is pushed and CI has passed.
2. Find the current version: `git describe --tags --abbrev=0`
3. Determine the next version using semver:
   - **Patch** (bug fixes, small non-breaking additions)
   - **Minor** (new features, new config surface, new commands)
   - **Major** (breaking changes to CLI, config format, or mount behavior)
4. Tag with an annotated tag and a short description:
   ```bash
   git tag -a v0.X.Y -m "v0.X.Y: short description"
   git push origin v0.X.Y
   ```
5. Confirm all three jobs of the GitHub Actions release workflow passed, and that `gh attestation verify` accepts one of the archives.

Do not tag without the user's approval. Do not skip the version bump rationale.

## Hard Constraints

- Preserve naming conventions: `~/.csaw`, `csaw.yml`, `.csawignore`, `.csaw-stash`, `# csaw-managed`.
- Prefer stdlib unless explicitly justified. Current approved deps: cobra, lipgloss, bubbletea, bubbles, glamour, doublestar, yaml.v3, go-toml/v2 (Codex `config.toml`).
- All new logic must have tests. All tests must pass before commit.
- Do not silently invent new configuration formats.
- Cross-platform: all code must work on Linux, macOS, and Windows. Copy mode must work without any symlink privilege; use `internal/linkmode` for the symlink/hardlink abstraction in symlink mode.
