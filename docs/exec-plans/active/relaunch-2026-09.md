# Relaunch plan: projection correctness, copy mode, hooks merge, export, team sync

Captured 2026-09-16 from the September audit; scope narrowed 2026-09-28; Phase 4 added 2026-12-06. Phase 0 is a bug-fix release; Phases 1 to 4 each change the product model in one deliberate way.

## Scope decision (2026-09-28)

**csaw designs for, tests, and documents two tools: Claude Code and Codex (OpenAI / ChatGPT).** The maintainer uses both and nothing else. Two verified surfaces keep every later phase small: two instruction files, two skills directories, two hooks targets, two plugin formats. Research on Cursor, Copilot, OpenCode, Gemini CLI, Antigravity, and goose stays in `docs/reference/tool-projection.json` with `csaw_in_code: false`; the reads-table model makes any of them one registry entry to add back, plus the filename-suffix feature that was removed with Cursor and Copilot.

What the two tools read (verified 2026-09-14/15):

| Kind | Claude Code | Codex |
|---|---|---|
| instructions | `CLAUDE.md` (not `AGENTS.md`); `@path` imports | `AGENTS.md`, nested, 32 KiB cap, `AGENTS.override.md` |
| rules | `.claude/rules/**/*.md`, optional `paths:` frontmatter; symlinks outside the working directory are external imports and do not load | none (use `AGENTS.md`) |
| agents | `.claude/agents/**/*.md` | `[agents.*]` tables in `config.toml`, not files |
| skills | `.claude/skills/<name>/` (symlinked folders read; does not read `.agents/`) | `.agents/skills/<name>/` from cwd up to repo root; `agents/openai.yaml` sidecar optional |
| hooks | settings JSON (`.claude/settings.json`, `.claude/settings.local.json`, user, managed); no directory scanned | `.codex/hooks.json` / `~/.codex/hooks.json`, same JSON shape; hooks trusted by hash |
| mcp | `.mcp.json` (whole file) | `[mcp_servers.*]` in `.codex/config.toml` (project, trusted) or `~/.codex/config.toml` |
| plugins | `.claude-plugin/plugin.json` + `marketplace.json` | Agent Plugins 1.0 `plugin.json` + `mcp.json` (+ legacy `.codex-plugin/plugin.json`); marketplaces at `.agents/plugins/marketplace.json` |

Evidence the plan rests on:

- Claude Code reads `CLAUDE.md`, not `AGENTS.md`. Before v0.11.0 csaw never wrote a `CLAUDE.md`, so mounted instructions never reached Claude Code.
- Claude Code treats a `.claude/rules/` symlink whose target is outside the working directory as an external import. It does not load until approval, approval is only prompted by an `@path` import, and path-scoped rules never load through such links. Every csaw rule symlink points into `~/.csaw`.
- Claude Code never scans `.claude/hooks/`; hooks live in settings files. Codex hooks live in `.codex/hooks.json` with the same shape.
- Codex reads skills from `.agents/skills`, not `.codex/skills`.
- Before v0.11.0 a skill's `references/` and `scripts/` files were mounted at `<project>/skills/<name>/`, not beside the projected `SKILL.md`.
- Agent Plugins 1.0 (Aug 2026) is the cross-vendor package format Codex and ChatGPT consume; Claude Code keeps its own plugin and marketplace format. Both are export targets.

## Summary

| Phase | Version | Change | Size |
|---|---|---|---|
| 0 | v0.11.0 | Projection correctness: reads table with minimal-set projection, `CLAUDE.md` bridge, whole-skill mounting, registry fixes, honest docs. No mount-model change. **Implemented in the working tree.** | done |
| 1 | v0.12.0 | Copy mode becomes the default mount mechanism, with per-file ownership hashes, a project lockfile, and a real `diff`. Symlink stays as opt-in. | 1 to 2 weeks |
| 2 | v0.13.0 | Hooks become a real kind: one `hooks/hooks.json` merged into Claude Code settings and Codex `.codex/hooks.json`, scripts copied beside them. Generalizes the Codex MCP merge engine to JSON. | 1 week |
| 3 | v0.14.0 | Export a registry as a Claude Code plugin/marketplace or an Agent Plugins directory. Vendor sync runs cheap content checks and an optional external scanner. Skill validation. | 1 week |
| 4 | v0.15.0 | The lock becomes something a team can reproduce: `csaw sync` mounts exactly what a committed lock describes, on any machine. Policy gains a repository allowlist and a lock-only audit for CI. `status` and `check` get JSON. **Code complete and passing CI on Linux, macOS, and Windows; not exercised in Codex, not released.** | code done |

Cross-cutting: retire the stale queue items, reposition the README around the contractor and multi-org persona, split `cmd/csaw/root.go`, and dogfood on this machine before tagging v0.12.0.

### Decisions

1. **Copy is the default mount mode from v0.12.0.** Reasons: Claude Code's external-import rule for rules, Windows without Developer Mode, a per-project lockfile, and alignment with every peer tool. The "reversible by design" promise is kept by ownership hashes: csaw removes only bytes it wrote, stashes anything the user modified, and restores displaced originals. Symlink mode remains via `mount_mode: symlink` for users who want live edits and accept the documented Claude Code rules limitation.
2. **Project each kind to the smallest set of directories that every configured tool reads.** With two tools this is simple and stays simple: `claude,codex` puts skills in both `.claude/skills/` and `.agents/skills/` and everything else under `.claude/`. The algorithm is generic and tested with synthetic specs so a third tool later costs one entry.
3. **Instructions get a generated bridge, not an alias.** `AGENTS.md` stays canonical for Codex. When Claude Code is targeted and the registry has no `CLAUDE.md`, csaw writes a generated `CLAUDE.md` containing `@AGENTS.md`, tracked in mount state like any other entry.
4. **Hooks become a merged kind, not a file drop.** One `hooks/hooks.json` in the shared Claude/Codex shape projects into Claude Code's `.claude/settings.local.json` and Codex's `.codex/hooks.json`, with scripts copied beside them and command paths rewritten.
5. **csaw feeds the two vendors' plugin channels instead of competing with them.** `csaw export` produces a Claude Code plugin and marketplace manifest, or an Agent Plugins directory for Codex and ChatGPT.
6. **No built-in prompt-injection scanner, but a scanner seam and cheap deterministic checks.** Hidden Unicode, `!`command`` injection, `allowed-tools`, embedded hooks, and skill name validity are checked by csaw; anything smarter is delegated to a configured external command.
7. **Retire** the `csaw://` scheme, the GUI, the context vocabulary refactor, continuity and handoff, and the "wait for a user to ask" gate. With zero users, dogfooding is the gate.
8. **The product is "AI context as a dependency".** Three uses, one mechanism: on your own (`csaw use`), with a team (`csaw sync` to a committed lock), under policy (`csaw audit`). The README, `csaw --help`, and the guide are organized around those three. This replaces "mount, not install" and the contractor persona as the lead; both remain true and are no longer the pitch.
9. **Two verbs, as in a package manager.** `sync` conforms the project to the lock and never rewrites it. `use` and `update` move the project forward and rewrite the lock. A pull of a source changes neither the mount nor the lock, so it is never a mismatch.
10. **A committed lock is the project's statement of what it uses.** While the mount matches it, a newer version in a source is an update on offer, not a fault. Without one, a stale file is a warning. The lock also fixes the project's tool list.
11. **Policy is about repositories, not names.** Source names are chosen per machine; `allowed_sources` and `required_sources.url` compare the repository recorded at mount time, by host and path. `csaw audit --lock` applies the policy to the lock with no sources and no network, so CI can gate every change to it.

## Success Criteria

Phase 0 (v0.11.0) — met in the working tree

- Fresh mount with `tools: claude,codex` produces `CLAUDE.md` (importing `AGENTS.md`), `AGENTS.md`, `.claude/rules/*.md`, `.claude/agents/*.md`, `.claude/skills/<name>/` and `.agents/skills/<name>/` with every file of the skill. Nothing is written under `.codex/`.
- A skill with `references/` and `scripts/` mounts as a complete directory under each projected skills path; nothing lands at `<project>/skills/`.
- Editing the generated `CLAUDE.md` and unmounting preserves the edit under `.csaw-stash/modified/`.
- `ToolRegistry` contains exactly `claude` and `codex`; the consistency test compares every Go read and write directory against the JSON research and logs research older than 120 days.
- `csaw inspect` labels hook scripts "scripts only; wire them in the tool's settings".

Phase 1 (v0.12.0)

- Default mount writes real files. `mount-state.json` records a SHA-256 for every entry. Unmount removes unmodified files, stashes modified ones with a warning, and restores originals. `csaw update` refreshes stale-and-unmodified files and reports modified ones.
- `.csaw/lock.yml` records resolved source commits and per-file hashes; `csaw audit` emits `lock.match` or `lock.mismatch`; `csaw use --frozen` refuses to mount a state that differs from the lock.
- Windows CI runs the full e2e suite in copy mode with no symlink privilege.
- `csaw diff <path>` shows a unified diff between the project copy and the source.
- `cmd/csaw/root.go` is split into per-command files, none over 500 lines.
- Manual pass: in a real Claude Code session, `/context` lists `CLAUDE.md` and every mounted rule, including a path-scoped one, with no external-import prompt.

Phase 2 (v0.13.0)

- `hooks/hooks.json` in a registry projects to Claude Code `.claude/settings.local.json` and Codex `.codex/hooks.json`, with scripts copied and command paths rewritten per tool. `csaw unmount` removes only csaw-owned hook entries and leaves user hooks byte-identical.
- Manual pass: Claude Code lists the hook under `/hooks`; Codex shows it in its hooks view and prompts to trust it once.

Phase 3 (v0.14.0)

- `csaw export plugin <source>/<profile> --format claude-code --out <dir>` produces `.claude-plugin/plugin.json` with skills, agents, hooks, and `.mcp.json`; `--format agent-plugins` produces a directory that validates against the Agent Plugins 1.0 schema with `skills/` and `mcp.json`. `csaw export marketplace <source> --out <dir>` produces a Claude Code `marketplace.json` listing each profile as a plugin.
- `csaw vendor sync` records check findings per file in `vendor.lock.yaml`; `csaw vendor promote` refuses files with findings unless `--force`. A configured scanner command runs when present and its exit status and report path are recorded.
- Skill directories that violate the Agent Skills name rules produce a `skill.invalid` audit finding and are skipped at mount with a warning.

Phase 4 (v0.15.0) — met, with CI passing on Linux, macOS, and Windows; see the verification record under Validation for what has and has not been run

- On a machine with no csaw configuration, cloning a project with a committed lock and running `csaw sync --yes` registers and clones the lock's sources and mounts the locked files from the locked commits, for the lock's tools. `git status` is clean afterwards and a second `csaw sync` reports nothing to do.
- When the machine's checkout of a source is ahead of the lock, `csaw sync` mounts the locked commit and leaves the checkout where it was. When it is behind, the checkout is fast-forwarded.
- `csaw sync` changes nothing when any locked file can't be reproduced with the locked hash, and says which files and why.
- `csaw sync` refuses a lock that `.csaw/policy.yml` forbids. `csaw audit --lock --strict` gives the same answer with no sources registered.
- `csaw pull` alone leaves `csaw audit` at `lock.match`; `csaw update` then shows as a change to the committed lock.
- Two teammates with different `tools` settings produce the same lock.
- A pinned source no longer makes `csaw pull` report uncommitted changes, and files from `.worktrees/` or a worktree's `.git` file are never offered for mounting.
- `csaw status --json` and `csaw check --json` emit the report documented in `docs/reference.md`.

## Workstreams

### Phase 0: projection correctness (v0.11.0) — implemented

Landed in the working tree on 2026-09-28: `ToolSpec` reads/writes table with `PlanTargets` set cover (`internal/mount/tools.go`); whole-skill projection; generated `CLAUDE.md` bridge tracked with a content hash, edits preserved under `.csaw-stash/modified/` on unmount, rewritten by `csaw update` when missing; `.codex/skills` dropped in favour of `.agents/skills`; JSON schema 8 with `checked_at` and per-kind path checks; `tool-projection.md` renders "What csaw writes" from the Go registry; docs, curriculum, walkthrough, cheatsheet, and README updated; registry trimmed to `claude` and `codex` with the Cursor/Copilot suffix and frontmatter machinery removed. Remaining before tagging: the manual pass in a real Claude Code and Codex session.

### Phase 1: copy mode, ownership, lock (v0.12.0) — implemented

**Status (2026-09-28): implemented in the working tree, not yet tagged.** `mount_mode` config and `--mode` flag with copy as the default; `MountedStateEntry.Mode` plus content and source hashes; atomic copy writer preserving the executable bit; drift statuses `stale`, `modified-locally`, `stale-and-modified`, `missing-file`, `replaced-file`, `unreadable`; `csaw update` refreshes what it can and rewrites the lock; `csaw status` shows drift counts; unmount and unpin keep edits; `internal/lock` with `.csaw/lock.yml`, `csaw use --frozen`, `lock.missing|match|mismatch` findings and `require_lock` policy; `cmd/csaw/root.go` split into per-command files; end-to-end tests run in copy mode without a symlink privilege. Remaining: the manual pass in a real Claude Code session and the dogfood week.


**1.1 Mount modes.** `internal/mount/engine.go`, `internal/sources/config.go`

- `Config.MountMode` (`copy` default, `symlink` opt-in), settable with `csaw config set mount_mode symlink`. Per-mount override `--mode`. The mode used is recorded per entry in mount state so mixed states are handled on unmount and update.
- `MountedStateEntry` gains `Mode`, `ContentSHA256` (bytes written), `SourceSHA256` (for all entries, not only protected). `Generated` entries already carry `ContentSHA256`; copy mode generalizes that path to every entry.
- Copy writer: write to a temp file in the target directory and rename (atomic), preserve the executable bit (skill `scripts/`), never follow an existing symlink at the target.
- Conflict semantics unchanged: an existing unmanaged file is stashed or skipped. An existing file that matches the recorded content hash is "already mounted".

**1.2 Unmount and update semantics.** `internal/mount/engine.go`, `internal/drift/drift.go`

- Drift statuses for copy mode: `healthy` (project hash == recorded), `modified-locally`, `stale` (source hash != recorded, project unmodified), `stale-and-modified`, `missing`, `source-missing`. The `generated-modified` status from Phase 0 folds into `modified-locally`.
- Unmount: healthy or stale → remove; modified → move to `.csaw-stash/modified/<path>` (the Phase 0 mechanism) and print the path; then restore any stashed original.
- `csaw update`: refresh stale entries; for stale-and-modified print a three-way hint (`csaw diff`, `csaw fork`, `csaw unmount <path>`). `csaw status` counts each status. `csaw check` reports the same statuses. `csaw diff <path>` runs a unified diff of project copy vs source (stdlib line diff; no new dependency).

**1.3 Lockfile.** New `internal/lock`

- `.csaw/lock.yml`: version, generated timestamp, per source `{name, url, ref_requested, ref_resolved (commit), mode}`, per entry `{path, source, registry_path, source_sha256, content_sha256, generated}`. Written on every successful mount and update. Committed by choice; `.csaw/policy.yml` gains `require_lock: true` so audit fails when the lock is missing or mismatched.
- Audit findings: `lock.missing` (warn, error if required), `lock.match`, `lock.mismatch` (error) with the differing paths in `detail`.
- `csaw use --frozen`: resolve sources at the locked commits via the existing worktree checkout and fail if the planned entry set or hashes differ from the lock.

**1.4 Windows.** `internal/linkmode`, CI

- Copy mode needs no privilege. The hardlink fallback is used only in symlink mode. Add an e2e run on Windows CI with `mount_mode: copy` and, separately, symlink mode marked `t.Skip` when the privilege is missing.

**1.5 Command split.** `cmd/csaw`

- Move commands out of `root.go` into per-command files. Behavior-preserving; do it before 1.1 so the engine diff is reviewable.

**1.6 Docs for Phase 1.** README rewritten around copies and ownership hashes; `docs/reference/audit-json.md` gains the lock findings; `ARCHITECTURE.md` package map adds `lock`.

### Phase 2: hooks as a merged kind (v0.13.0) — implemented

**Status (2026-09-28): implemented in the working tree, not yet tagged.** `internal/hooks` parses a registry `hooks/hooks.json`, plans per-tool owned groups (unsupported events and handler types dropped with notes; `scripts/...` commands rewritten to `${CLAUDE_PROJECT_DIR}/.claude/hooks/...` and `"$(git rev-parse --show-toplevel)"/.codex/hooks/...`), and merges them into `.claude/settings.local.json` and `.codex/hooks.json` by canonical-JSON identity. The mount engine treats these as `merge-hooks` entries: idempotent on re-mount, `hooks-missing` drift when a group is removed by hand, re-merged by `csaw update`, removed on unmount without touching user groups, file deleted only when csaw created it and nothing remains. Scripts project with their `scripts/` subpath to `.claude/hooks/` and `.codex/hooks/`. The generalized `configmerge` package in 2.1 was not needed: TOML sections stay in `mcpmerge`, and hook merging has its own identity-based JSON strategy. `hook.unmanaged` was not added; `blocked_kinds: [hooks]` already covers merged entries because the hooks files classify as the hooks kind.


**2.1 Generalize the merge engine.** `internal/mcpmerge` → `internal/configmerge` (keep `mcpmerge` as a thin wrapper for the existing CLI)

- Two strategies: `section` (TOML, text markers, exists today for Codex MCP) and `owned-keys` (plain JSON: parse, insert csaw-owned entries under the natural key, record owned key paths and their hashes in a per-target manifest under `~/.csaw/state/`, remove only owned keys on rollback, refuse to overwrite a key that exists and is not owned unless `--force`). JSON is re-serialized with two-space indent; the manifest records the pre-write hash so `csaw check` can flag hand edits to owned entries.
- Targets: `claude-settings` (`.claude/settings.local.json`, owned keys under `hooks`) and `codex-hooks` (`.codex/hooks.json`, whole-file if absent else owned keys). Both files use the same event and matcher vocabulary, so one registry hooks file needs no translation table.

**2.2 Hooks kind.** `internal/mount/tools.go`, new `internal/hooks`

- Registry layout: `hooks/hooks.json` (Claude/Codex shape) and `hooks/scripts/*`. Old `hooks/*.sh` still mounts as scripts with the Phase 0 label.
- Projection per configured tool: scripts copied to `.claude/hooks/scripts/` and `.codex/hooks/scripts/`; `hooks.json` entries rewritten so `command` points at the copied script through the tool's project-root variable (`${CLAUDE_PROJECT_DIR}` for Claude Code, a documented relative path for Codex), then merged via 2.1.
- Unmount removes owned hook entries and scripts. `csaw audit` gains `hook.unmanaged` (warn) when a hooks file contains entries csaw does not own but the policy blocks the `hooks` kind.
- Codex trusts non-managed hooks by hash and re-prompts when they change; document that a remount of a changed hook triggers one prompt.

**2.3 Docs for Phase 2.** Walkthrough "Lifecycle Hooks" rewritten with the `hooks.json` example; `mcp-merge-design.md` updated to describe both strategies; curriculum kinds table.

### Phase 3: export and trust (v0.14.0) — implemented

**Status (2026-09-28): implemented in the working tree, not yet tagged.** `csaw export plugin <source>[/<profile>] --format claude-code|agent-plugins --out <dir>` and `csaw export marketplace <source> --out <dir>` (`internal/export`): Claude Code plugins carry skills, agents, `hooks/hooks.json` (scripts rewritten to `${CLAUDE_PLUGIN_ROOT}/scripts/...`), and `.mcp.json`; Agent Plugins directories carry skills and an `mcp.json` normalized from `mcp/codex.toml` (preferred) or `mcp/claude-code.json`; rules and instructions are reported as omitted; literal secrets refused via the existing validator; names validated per format; versions default to the source commit. `internal/scan` runs deterministic checks on every `vendor sync` (recorded in `vendor.lock.yaml`), an optional external scanner is configured with `csaw config set scanner`, `csaw vendor audit` lists findings, and `csaw vendor promote` refuses flagged files without `--force`. `internal/skills` validates skill names at mount (skipped with a note), at export (skipped and reported), and in audit (`skill.invalid`). Remaining: the manual passes (install an exported marketplace in Claude Code; load an Agent Plugins directory in Codex).


**3.1 Export.** New `internal/export`, `cmd/csaw/export_cmd.go`

- `csaw export plugin <source>[/<profile>] --format claude-code|agent-plugins --out <dir>`.
  - Claude Code: `.claude-plugin/plugin.json`, `skills/`, `agents/`, `hooks/hooks.json` (from the Phase 2 layout), `.mcp.json`. Rules and instructions are not plugin components; print what was omitted.
  - Agent Plugins: `plugin.json` (`$schema`, `name`, `version` from the source's resolved commit or `--version`, `description` from the profile), `skills/<name>/`, `mcp.json` normalized from `mcp/codex.toml` or `mcp/*.json` (`mcpServers`, transports `stdio` and `streamable-http`, reject entries with literal secrets using the existing `ValidateNoLiteralSecrets`). Agents, rules, hooks, and instructions are outside the format; print what was omitted.
- `csaw export marketplace <source> --out <dir>`: `.claude-plugin/marketplace.json` with one plugin per profile, `source` pointing at the exported subdirectory. Fixture-based test, no network.

**3.2 Vendor checks and scanner seam.** `internal/vendor/sync.go`, new `internal/scan`

- Deterministic checks on every synced file: hidden or bidirectional Unicode controls, zero-width characters, `SKILL.md` frontmatter containing `allowed-tools` or `hooks`, backtick-bang command substitution in skill bodies, executable files outside `scripts/`, symlinks inside vendored trees. Findings are recorded per file in `vendor.lock.yaml` and printed by `csaw vendor audit`.
- `~/.csaw/config.yml` `scanner: {command: "...", args: [...]}`; when set, `vendor sync` runs it against the vendor directory, stores exit status and report path, and `promote` refuses on non-zero unless `--force`. No scanner ships with csaw.

**3.3 Skill validation.** `internal/mount/planner.go`, `internal/audit`

- Name rule from the Agent Skills spec: `^[a-z0-9]+(-[a-z0-9]+)*$`, 1 to 64 characters, and `name` in frontmatter must equal the directory name when present. Invalid skills are skipped at mount with a warning and produce `skill.invalid` in audit.

**3.4 Docs for Phase 3.** README section "Publishing to Claude Code and Codex plugin channels"; `vendors-design.md` updated with the check list; `audit-json.md` new IDs.

### Phase 4: team sync and policy (v0.15.0) — code complete, not yet released

**Status (2026-12-06): code complete, on a pull request, passing CI on Linux, macOS, and Windows. Not exercised in Codex, not used on real projects yet, not released.** Product review on 2026-12-06 found the gap between what the lock promised and what it could do: it recorded commits but nothing could reproduce them, it compared against the live checkout so a `csaw pull` read as a mismatch, and audit trusted source names that each machine chooses.

**4.1 Provenance.** `internal/workspace/mount_state.go`, `internal/lock`

- Mount state records, per source, the URL, ref, and commit the files were mounted from, plus the tools and profiles of the mount. The lock is built from that record, not from the checkout as it is now. Lock gains `tools`, `profiles`, and `entries[].source_path`; `kind` is `remote` when a URL exists. Rewriting an identical lock leaves the file untouched, and a URL keeps the spelling it was first written with.

**4.2 Sync.** New `internal/reproduce`, `cmd/csaw/sync_cmd.go` (the old `sync_cmd.go` with `pull` and `push` is now `pull_push_cmd.go`)

- `reproduce.Resolver` finds each source at its locked commit without moving a shared checkout backwards: fast-forward when behind, a project pin worktree when the lock follows another ref, a temporary detached worktree when ahead or dirty. `reproduce.Plan` verifies the planned mount against the lock before anything is placed. `--yes` for unattended registration, `--force` for files in the way. In a linked git worktree with no lock, sync copies the main checkout's mount.
- `internal/sources`: `WorktreeAt`, `EnsureCommit`, `FastForwardTo`, `CommitPublished`, `RemoteURL`, `NormalizeRepoURL`, `SameRepo`, `IsLocalURL`. Clones turn off line-ending conversion so hashes agree across platforms.

**4.3 Policy.** `internal/audit`

- `allowed_sources`; `require_lock` now means tracked by git, mounted, and matching; `csaw audit --lock`; report `subject`. New findings: `policy.unknown_key`, `mount.stale`, `lock.untracked`, `lock.tracking_unknown`, `lock.unmounted`, `lock.loaded`, `lock.tools_missing`, `lock.source.no_url`, `lock.source.local_url`, `source.allowed.unlisted`, `source.allowed.clear`. `stale` moved from `mount.unhealthy` (error) to `mount.stale` (warning), and is not reported when a committed lock matches the mount.

**4.4 Fixes found on the way.** A pin's `.worktrees/` directory made the source checkout look dirty, so `csaw pull` refused forever and `csaw push` would have committed it; it is now excluded in the checkout. Enumeration skips `.git` files and `.worktrees/`. Mounting works in linked git worktrees.

**4.5 Reading state.** `internal/inspect/report.go` builds one report for `csaw status`, `csaw status --json`, `csaw check`, and `csaw check --json`. `csaw --help` groups commands by task.

**4.6 Docs for Phase 4.** README, guide (team, CI, worktrees, what csaw protects), reference (sync, lock and policy formats, JSON report, sync source resolution), `audit-json.md`, `ARCHITECTURE.md`, `AGENTS.md`.

**4.7 Review fixes.** An independent review of the Phase 4 code, run against a binary built from it, reproduced eight defects. All are fixed, each with a test that fails without the fix:

- A lock's fields reached git and the filesystem unchecked: a `ref_resolved` written as a git option ran a command during sync from a path remote, and a source named `../../x` was cloned outside the sources folder. `lock.Validate` now refuses such a lock before anything is fetched, the functions that take a commit or a name check again, clones pass `--` before the URL, and `csaw audit` reports `lock.invalid`.
- Sync fast-forwarded a checkout that this machine keeps on a tag or another branch. It now moves a checkout only along the branch it tracks, to a commit that branch has on the remote.
- A lock source with no entries skipped the policy checks and was still cloned. Such a lock is now invalid.
- Credentials in a clone URL were written into the lock. URLs are recorded without them.
- A local source that is a folder inside a larger repository was recorded with that repository's URL and commit. It is now recorded by name only.
- A working copy checked out with converted line endings produced a lock nobody else could reproduce, silently. csaw now warns when a committed lock is written from such files.
- A shared checkout at the locked commit but with uncommitted edits made sync fail and blame the lock's author. Sync now reads the locked commit from a temporary checkout, or says the edits are this machine's.
- `WriteFileAtomic` replaced a symlinked config file with a regular one and reset its permissions. The user's config under the csaw home is now written through a link; every file keeps its existing permissions, and a rename is retried briefly on Windows.

A second review, of those fixes and of the code the first had not read, reproduced two more, both about files that arrive with a project being trusted too far:

- `.csaw-stash/mount-state.json` was read without checks. One committed with `git add -f` on a branch, listing `../other/file`, made `csaw unmount` delete that file and `csaw update` write attacker content outside the project. Recorded paths now go through `workspace.ProjectPath`, state files listing a path outside the project are refused, and csaw will not run in a project where git tracks `.csaw-stash/`.
- The first fix for `WriteFileAtomic` followed symlinks everywhere, so a project that committed `.csaw/lock.yml` as a link had `csaw use` overwrite the file it pointed at. Writes inside a project now replace a link, and refuse a directory that is a link out of the project (a committed `.claude` pointing elsewhere).

A third review tried to get around those fixes and did, in five places:

- A recorded path could point into `.git`. A state file listing `.git/hooks/pre-commit` made `csaw update` install a program git runs on the next commit. `workspace.ProjectPath` now refuses git's own directory, by every name a filesystem opens as `.git` and by what a path leads to on disk, so a committed link to `.git` is refused too. Before this fix a project with `.claude/skills` committed as a link to `.git`, mounting a source with a skill named `hooks`, wrote that skill's files into `.git/hooks`.
- The check for a tracked `.csaw-stash/` compared names. On macOS a folder committed as `.cſaw-stash` (a long s) is opened as `.csaw-stash`, and git's case-insensitive match is ASCII only, so the state arrived through a plain clone; with the defect above that was code execution from `git clone` and `csaw update`. The check now compares the folders on disk.
- Stash, restore, and the copy, hooks, and MCP writers wrote with `os.WriteFile` or through a temporary file with a fixed name, both of which follow a link planted there. All now write through a randomly named temporary file and replace what is at the path.
- `csaw mcp sync` joined its target path without the containment check, so a committed `.codex` link sent `config.toml` elsewhere. It and `csaw audit --init` now use `workspace.ProjectPath`.
- A `.git` file naming any directory had csaw write `info/exclude` there. `workspace.ExcludePath` now accepts a git directory outside the project only when it names this checkout back (a worktree, a submodule) or records no checkout and is not plainly another's, and the mount checks this before placing a file.

Checking those fixes turned up one more of the same kind, fixed with them: a symlink inside a source was read through, so a source could have any file the user can read copied into a project as context. `mount.CheckSourceFile` now refuses a source file that resolves outside its source, on mount, update, repin, and export.

A fourth review, of the third round's fixes and of the commands the earlier rounds had not reached, could not break `use`, `update`, lock-driven `sync`, or `mcp sync` in a clone it controlled. It reproduced six defects, one in the worktree path of `sync` and five where csaw writes into a source:

- `csaw sync` in a linked worktree with no lock copies the main checkout's mount. It read the main checkout's `.csaw-stash/mount-state.json` without the check every other command makes, so a branch with a committed state file, checked out in the main checkout, had `sync` in another worktree write any file with any content and hide it from git. The main checkout's state now gets the same check.
- A vendor's `ref` in a source's `csaw.yml` reached `git fetch` unchecked, and one beginning with `--upload-pack=` ran a command. Declarations are now validated (name, URL, ref) when read and again before sync, and git gets `--` before them.
- A vendor named `../../x` had `csaw vendor sync` empty and refill a directory outside the source. A vendor name must now be one plain folder name, and the vendor folder is found through `workspace.SourcePath`.
- Vendoring copied through links in the fetched repository, so a stranger's repository could have a file from the user's home copied into the source as vendored content. A link is now vendored only when it leads to a file in the same repository.
- `vendor.lock.yaml` and `csaw.yml` were written through a temporary file with a fixed name, which follows a link committed under that name. They now go through the atomic writer.
- `csaw fork` read a source file through a link out of the source. It now applies the check mounting does, and writes the copy inside the target source.

Going through the rest of the code that writes into a source or copies out of a project found three more of the same kind, fixed with them: `csaw init --adopt` copied a project file that was a link to something outside the project into the new source; `csaw promote` took a skill name with `..` in it and moved a folder outside the source; and `csaw vendor promote` wrote the destination before checking the vendored file against its recorded hash, and wrote through a link at the destination.

A fifth review, of the fourth round's fixes only, found the fork, promote, adopt, vendor-folder, and worktree fixes held, and reproduced two defects:

- `csaw vendor add` and `csaw vendor remove` read the source's `csaw.yml` through a link committed in its place, then wrote the parsed content back as a real file. A source with `csaw.yml` linked to a credentials file at a known depth under the user's home had that file's content saved into the source, and `csaw push` published it. A source's own configuration is now read only when it is a file of that source.
- `csaw init`, with or without `--preset` or `--adopt`, wrote its starter files through a folder that was a link, so a clone with `skills` linked to `~/.claude/skills` got csaw's starter skills written there. Every starter path is now checked before anything is written.

The first of those is one case of a pattern: a file read through a link, changed, and written back as a real file where a commit or push picks it up. Three more cases of it were in code the review did not reach, and are fixed with it. Hook merges and `csaw mcp sync` read the project's hooks file or `.codex/config.toml` through a link; they now refuse a link. A file displaced by a mount was copied into the stash through a link and restored as a real file, so a project with `AGENTS.md` committed as a link to a file elsewhere had that file's content at a tracked path after `csaw use` and `csaw unmount`; a displaced link is now recorded and restored as the link. And a source's `hooks/hooks.json` and `mcp/` fragments, which were listed as debt, are now checked like any other source file before they are parsed.

After that, every remaining direct file write, rename, and delete in the code was read once more against the same rule. One did not meet it: `csaw export marketplace` wrote `plugins/<name>/` and `marketplace.json` into an existing output folder without the containment check, so a folder with `plugins` linked elsewhere had plugins written there, and emptied with `--force`. Export now holds its output folder to the rule projects and sources are held to. The others were already contained or are under csaw's own home.

A sixth review, of those commits and of the whole command surface for the same pattern, reproduced no defect in csaw's own file operations: the linked-file refusals, the stash round trip for links in both modes, the export and init containment, and the tracked-state check all held, and its own sweep of every write, delete, and rename agreed with the one above. It reproduced one low-severity edge, fixed: `csaw init` in a folder whose `.git` was a link to nothing ran `git init`, and git created the repository where the link pointed. It also noted, without a way to cause it, that if placing a file fails after its original was moved aside and putting the original back fails too, the original stays in `.csaw-stash/` with nothing to restore it; that is recorded as debt.

**4.8 First use on a real repository.** The reviews above attacked csaw; none of them used it the way a new user would. On 2026-12-07 the built binary was run on a clone of this repository, following the README: adopt the project's own `AGENTS.md` into a source, mount it back, update, unmount, then hand the file over and reproduce the mount from a second home. That found four defects in the promise that unmount puts a project back as it was, none of them reachable by an attacker and all of them reachable by an ordinary first week:

- A file that was in the project before the mount and held the same bytes as the source was taken for csaw's own. Nothing was set aside, and `csaw unmount` deleted it. The first mount after `csaw init --adopt` is exactly this case, for every adopted file. A file at a mounted path is now csaw's only when csaw has a record of placing it; anything else is set aside and restored.
- Mounting again with `--keep --force` after the source moved on set csaw's own older copy aside in place of the user's original, so unmount gave back csaw's copy and the user's file was gone. csaw's own copy is now replaced, edits to it are kept under `modified/`, and an original already aside is never replaced.
- Restoring an original left its copy in `.csaw-stash/`, and restore went by the copy, not the manifest. A project that later removed the file and mounted again got the old copy back on unmount, as a file it no longer had. Restore now goes by the manifest and removes the copy, and the stash folder goes away when it is empty.
- `csaw init --adopt` into a directory that already had a `csaw.yml` replaced it with a generated one, though init says it never overwrites a file.

Fixed with them, because they made the same first week harder than it should be: an unattended mount stopped on any file in the way, including one identical to what it was about to write, with a message that named two flags and explained neither; it now mounts over an identical file without asking, keeps an original aside across `csaw use` and `csaw sync` without asking again, and says what each flag does. csaw mounted over files git tracks without a word, and git then showed changes the user had not made; the mount now says so, `csaw status` lists the paths, and the status report carries `files[].tracked_by_git`. `--adopt` left csaw's sample skills in a source made from the user's own files. `csaw status` with nothing set up, `csaw init`, and `csaw init --help` now name the next command. `unknown profile` lists the profiles that exist, or says no source is registered. An unattended mount with no tools set says that it wrote only the layout Codex reads, where before a Claude Code user found nothing and no reason. The guide has a section on moving a project's own files into a source. `SECURITY.md` states what csaw defends against and what it leaves to the user, and the README links to it.

A seventh review, of the 4.8 change, ran 1,300 random command sequences and a set of hand-built ones against the built binary. Sequences in which no command failed or was interrupted lost nothing. It reproduced seven defects, two of them made by the 4.8 change and one made worse by it:

- An unmount that stopped part-way (a settings file that no longer parsed, a folder it could not write to, a kill) had already put originals back, but wrote the mount state only at the end. Run again, it took the restored originals for csaw's copies: one with the source's bytes was deleted, one that differed was moved to `modified/`. 4.8 made this worse by deleting the stashed copy on restore. Unmount now checks every hooks file before it removes anything, takes a path out of the mount state before it restores that path's original, and saves how far it got when it fails.
- A mount stopped part-way had no record of the files it had written, for the same reason. Under the 4.8 rule the next mount took them for the project's and unmount left them behind. A record now reaches the disk before the file it describes.
- With `manifest.json` gone, unmount left an original in the stash and said nothing, and the next mount over that path overwrote it. A copy the manifest does not record is now never overwritten, and unmount reports it.
- In symlink mode, a plain file saved over a mounted link was overwritten by the restored original. It is now kept like an edited copy.
- Edits kept under `modified/` were overwritten by the next edits kept for the same file. A later copy now takes a numbered name.
- An original came back from the stash with mode 0644 whatever it had been, and `init --adopt` copied scripts without their executable bit.
- `init --adopt` replaced a link to nothing in the directory it was filling.

Fixed with them: `csaw use` and `csaw sync` validated the new mount only after removing the old one, so a mount that could not be placed left nothing mounted; on a disk that ignores case, a source renaming a file by case alone got past the check that is meant to stop an unattended mount before it changes anything; the prompt and error for a file in the way promised it "comes back on unmount" when it was another source's file or an edited copy; each prompt read standard input through its own buffer and could swallow the answers to later prompts; `init --adopt` did not say which files it left out because the directory had them; and the list of sources a mount wrote was dropped on the way out of `placeEntries`, so an additive mount kept the old commit on record for a source it had just taken newer files from. An original left aside by a stopped run, which the sixth review had noted as debt, is now put back by the next unmount. What the review found and was left alone is in the debt list: deleting `.csaw-stash/` by hand, a tracked file git brings to a mounted path, the reserved names inside the stash, and the reformatting of a settings file hooks were merged into.

Reading that fix again afterwards found the same faults in the hooks path, which the review's sequences had not reached, and one fault the fix itself had made:

- Hooks were merged into a tool's settings file before anything recorded them. A mount stopped after the merge left csaw's hooks in the file, and unmount had no record to take them out by. The record is now written before the merge.
- Unmount deleted a hooks file that was left with nothing in it, whether or not csaw had made the file. A project's own empty `.codex/hooks.json` went with the mount. Only a file csaw created is deleted now.
- A hook the project already had, the same as one the source brings, was taken for csaw's and removed on unmount: the files fault of 4.8 again, one level down. csaw now records which of the source's hooks the file held before the merge and leaves those.
- A second mount added with `--keep` replaced the record of the first one's hooks with its own and left the first one's in the file for good. The earlier mount's hooks now come out when a later one's replace them, as an earlier mount's file does.
- The check that the seventh review's fix added to unmount refused a project whose hooks file had since been replaced by a link, where unmount before had left the link alone and gone ahead. It goes ahead again.
- Unmount took a path out of the mount state before it took the path's line out of `.git/info/exclude`. Stopped in between, nothing remembered the line, and it went on hiding the user's own file, restored to that path, from git. The line now goes first.
- `csaw update` wrote the mount state once, after the last file. When it failed part-way (one file it could not replace), the files it had already refreshed kept their old hashes on record and the lock kept the old commit, so csaw took its own new copies for the user's edits and would not update them again. Update now saves what it refreshed and brings the lock up to date before it reports the error, and takes a copy that already holds its source's content as refreshed, which also covers an update that was killed. `csaw unpin`, which copies each mounted file again from the default checkout, had the same fault and saves its progress the same way. Unmount, for its part, kept such a copy under `modified/` as the user's edit; it now removes a copy that holds exactly what its source file holds.

An eighth review, of the record-before-file change and the commits after it, killed the built binary before each disk operation in turn and then ran recovery sequences against what was left: 15,735 runs on the commit that made the change, 11,159 on the second commit after it, 5,172 on the fifth, and 117 mounts stopped by a real signal. On the last two builds no file of the user's was lost, changed, or left with other permission bits in any run where the user did nothing in between. What it found was beside that:

- A file the user made at a path a stopped mount had already recorded was taken for csaw's, and unmount moved it out of the project. The record-before-file change made this. A record written ahead of its file is now marked pending, and settled before the mount is changed again: a path that holds anything but what csaw was about to write is the user's.
- In symlink mode any link at a mounted path counted as csaw's, so a link the user put there was deleted by unmount and by the next mount. A link is now csaw's only when it points at the recorded source file.
- On a disk that does not tell upper case from lower, two sources with files whose names differ only by case mounted one over the other, and the project's own file at that path did not come back. csaw now refuses to mount both. An original was also restored under the source's spelling of its name where the project had spelled it another way; it comes back under its own.
- A stopped run left things that no later command cleared: an untouched original kept under `modified/` as the user's edits; a link of the project's that was recorded as set aside and still in place, which made every unmount warn and the next mount fail; a copy in the stash that the manifest did not record, identical to the file in place; empty folders that kept `.csaw-stash/` and its exclude line for good; temporary files (`.<name>.csaw-tmp-...`) in the project, in the stash, and beside git's exclude file; and the lock's line in the exclude file with an empty `.csaw/`. Each is now recognised for what it is and removed, by the next mount of that path or by unmount.
- A mount added with `--keep` that replaced another source's file wrote the new record only at the end. Stopped before that, unmount kept csaw's own new file under `modified/` as an edit. A record that is about to describe another file is now written before the file, as a new one is.
- Messages that were wrong or missing: a `csaw use` that failed while placing files did not say it had already removed the earlier mount; `--skip-conflicts` printed "all requested files were already mounted" when it had skipped them; the warning for an original that could not go back named a file in the stash that did not exist when the original was a link; `csaw init --adopt` took one of two differing copies of a file kept under two tools' folders and said nothing; `csaw mount --keep` took an earlier source's hooks out of a hooks file for a later source's and said nothing.
- Merging hooks moved a hook the file already had to the end of its event. It now stays where it is, and a file that already holds every hook is not rewritten.

Left as they are, and listed in the debt tracker: two csaw commands at once in one project are not kept apart (closed since, see below); a file the user makes at a pending path with exactly the bytes csaw would have written is taken for csaw's; hooks from two sources cannot share one hooks file; a `csaw use` that fails while placing has already removed the earlier mount (it now says so); a tracked hooks file is rewritten in another layout; on Windows without the symlink privilege, symlink mode cannot tell a rewritten source from an edited copy; and `csaw status`, `check`, and `audit` read a record a stopped mount made ahead as it stands until the next command that changes the mount.

After the fixes the review's own harness was run again against the fixed binary. Its fifteen reproduction scripts each end with the project as it was, apart from the identical-bytes case above. Sixty of sixty mounts of 401 files stopped by a real signal (thirty with SIGTERM, thirty with SIGKILL) left no temporary file and no difference. Its sweep (each kill point of a mount, an unmount, an update, a sync, and a switch of profile, in copy and symlink mode, followed by each of eight to ten recovery sequences) was run again after each round of fixes, and the earlier runs found three leftovers the review had not: csaw's own new file kept as an edit when a `--keep` mount was stopped after replacing another source's file, a temporary file beside git's exclude file, and a temporary file beside a hooks file the project already had, when the merge into it was stopped between writing its copy and renaming it (5 of 14,152 runs on 53ff1b9, one kill point; settling a pending record now clears what was left beside its path). The last run, on the build with all of them fixed, was 15,927 runs over 23 scenarios. None ended with the project different from what it was before the mount, apart from the edits csaw keeps under `.csaw-stash/modified/` in the scenarios that edit a mounted copy.

After the eighth review, seven things were taken off the list of what had not been tried or kept apart (2026-12-07):

- **A source that needs a sign-in.** The team flow was run against a source served over HTTP behind a password, by hand with the built binary and as a test in the suite. csaw has no credentials of its own and git's supplied them, so the flow worked. What was wrong was beside it: a password typed into a source URL was saved in `config.yml` in plain text, and `csaw inspect --source` and the `csaw sync` message for a source registered under another URL printed it. `csaw source add` and a vendor declaration now refuse such a URL, a config that already holds one is warned about once per command, and every URL is printed without its credentials. A sign-in that git refuses is now explained (csaw adds no credentials; make `git ls-remote <url>` work first) instead of passing on git's last line alone. The lock-only audit makes no request to the host.
- **The same lock on every system.** A test mounts one fixed source and compares the lock csaw writes, byte for byte, with one kept in the repository, then syncs a second project from the kept lock. It passes on Linux, macOS, and Windows in CI, which is the nearest thing to a second machine that was run.
- **No network connection of csaw's own.** The binary links no HTTP or TLS client, a test keeps it so, and the security page says it.
- **A team on two versions of csaw.** A lock whose `version` is higher than this csaw reads was refused by `sync`, `status`, `check`, and `audit`, with a message that did not say what to do, and was not refused by `use`, `mount`, or `update`: they mounted regardless and wrote the lock again in the old format, over the one a teammate had committed. All of them now stop and say to upgrade, nothing writes over such a lock, and `csaw unmount` still works under it. The reference states what stays compatible between versions.
- **A source's `csaw.yml` read loosely.** A field csaw did not know was ignored without a word, so `exclud` for `exclude` mounted the files its author meant to leave out, and `protect` for `protected`, or `protected` given as anything but a list, protected nothing. csaw now says which field it ignored whenever it loads profiles, reads one path written without a list as that path, and refuses any other shape.
- **Two commands at once.** The eighth review left this on the debt list. Tried with the built binary it was worse than the entry said: five mounts started together in one checkout left files in the project that the mount state did not name, so unmount did not remove them; and worktrees unmounting together left csaw's lines in the exclude file they share, in 12 of 12 rounds with 12 worktrees. Commands that change mounts now hold one lock for the repository from start to end: the operating system's, on `csaw.lock` beside the exclude file, so it covers every worktree and a killed csaw holds nothing. A command that finds another at work says it is waiting and goes on after it; after five minutes it stops, having changed nothing. Both cases are tests that start real processes together, and each fails with the lock taken out. The kill-point sweep was run again on this build: 15,927 runs over the same 23 scenarios, none ending with the project different from what it was, each killed while holding the lock, and none of the commands run after a kill was kept waiting.
- **A release nobody could check.** A release was six archives and a list of hashes: nothing said which commit or which run built them, and nothing listed what was compiled in. The release workflow now writes an SBOM for each archive and has GitHub sign a build record covering every archive and SBOM, which `gh attestation verify` checks. The signing is a job of its own: it holds the signing permission alone, and the release and PyPI do not wait for it. Binaries are built with `-trimpath`, and every file in an archive carries the commit's time and `root` as its owner; before this each archive recorded the build account's name and the time of the checkout. Because the release workflow runs only for a tag, CI now builds the release on every pull request without publishing it and tests what came out, and a test holds the workflow's jobs to each other. The signing step itself cannot run before a tag, and has not run.

Changes in behavior to call out in release notes: `require_lock: true` now fails on an uncommitted lock; `stale` is a warning rather than an error in audit; `csaw check` exits zero for files that are only behind when a committed lock matches; with a committed lock, `csaw use` writes for the lock's tools unless `--tools` is passed.

The review fixes changed behavior too, each a refusal where csaw used to go ahead: csaw stops in a project where git tracks `.csaw-stash/`; it refuses a folder it writes into that is a link out of the project or into `.git`, and a `.git` file naming a git directory that is not the checkout's; a file in a source that is a link out of the source is not mounted, forked, or exported, and `init --adopt` and `vendor sync` leave such links out with a warning; a vendor name must be one plain folder name, and a `vendors` entry with any other name stops the `vendor` commands until it is removed; `vendor promote` no longer touches the destination when the vendored file has changed since the sync; a source whose `csaw.yml` or `.csawignore` is a link out of the source is not read, which stops commands that load profiles until the source is fixed or removed; hooks and MCP servers are not merged into a hooks file or `config.toml` that is a link; `csaw init` refuses a directory where `skills`, `rules`, or `agents` is a link out of it. One change is not a refusal: a file displaced by a mount that was a symlink now comes back from `csaw unmount` as that symlink, where before it came back as a regular file holding a copy.

From 4.8: a file in the way that already holds what would be mounted no longer stops an unattended mount, and is put back on unmount where before it was removed; `csaw use`, `csaw mount`, and `csaw sync` no longer ask again, or need `--force` again, for a file that was already moved aside; a mounted copy that is behind its source is replaced by an additive mount without a question; a copy left in `.csaw-stash/` with no record in the manifest is no longer restored; `csaw unmount` removes `.csaw-stash/` when nothing is left in it; `csaw init --adopt` writes no sample `AGENTS.md` or skills when it adopts files, and keeps a `csaw.yml` that was already there; the message for a file in the way changed, so a script that matched `conflict requires interaction` needs the new wording.

From the seventh review: `csaw unmount` fails before changing anything when a settings file it merged hooks into does not parse, where before it failed part-way; `csaw use` and `csaw sync` fail before removing the old mount when the new one cannot be placed; a second kept edit of a file goes to `modified/<path>.1` and leaves the first alone; a restored original has the permissions it had; in symlink mode a plain file found where a link was mounted is moved to `modified/` by unmount and by the next mount; `csaw unmount` with nothing mounted puts back an original a stopped run left aside, and says when the stash holds a file it has no record of or when an original could not go back; a project file at the top-level path `manifest.json`, `mount-state.json`, `pins.json`, or `modified/` cannot be mounted over; an empty `manifest.json` is no longer left in the stash; `.csaw-stash/manifest.json` gains `mode`.

From the hooks fixes after it: `csaw unmount` no longer deletes a hooks file that was in the project before the mount, leaves a hook the file already had, and does not rewrite a hooks file that holds none of csaw's hooks; mounting with `--keep` takes an earlier mount's hooks out of a hooks file when the later mount brings its own; `.csaw-stash/mount-state.json` gains `already_there`; `csaw update` rewrites the lock for the files it refreshed even when it then fails, and clears `stale-and-modified` for a copy whose content is the same as its source's.

From the eighth review: `.csaw-stash/mount-state.json` gains `pending` and `manifest.json` gains `name`; a file found at a path a stopped mount had recorded is left alone unless it holds exactly what csaw was about to write; in symlink mode a link at a mounted path that does not point at the recorded source is the user's, set aside by a mount and left by unmount, where before it was removed; csaw refuses a mount in which two paths differ only by case on a disk that ignores case, and an original comes back under its own spelling; temporary files are named `.<name>.csaw-tmp-<pid>-<random>` and are removed by the next write to the same path, by unmount, and when a record a stopped mount made for the path is settled; `csaw unmount` removes an unrecorded stash copy that is identical to the file in place, a stash that holds only empty folders, and the lock's exclude line when no lock is left; merging hooks no longer moves a hook the file already held, and does not rewrite a file that holds them all; `csaw mount --keep` says when it replaces another source's hooks; a mount names the paths it skipped and no longer calls skipped files already mounted; a `csaw use` or `csaw sync` that fails while placing says that the earlier mount is gone; `csaw init --adopt` warns when two copies of one file differ.

From the work after the eighth review: `csaw source add` refuses a URL that holds a password, and so does a vendor declaration; a `config.yml` that already holds one loads with a warning; a failed sign-in ends with a line saying that csaw adds no credentials and which `git ls-remote` to make work; `csaw source add` that cannot clone says the source is registered and how to clone it or take it back; commands that change mounts wait for another one in the same repository or its worktrees, print `waiting for another csaw command in this repository to finish` to standard error while they do, and fail after five minutes; a file named `csaw.lock` appears in the repository's `.git/info/` while such a command runs; a lock in a later format than this csaw reads is refused with a message that says to upgrade, where `csaw use`, `csaw mount`, and `csaw update` used to mount regardless and write the lock again in the old format, and a partial `csaw unmount` used to rewrite it; a field csaw does not read in a source's `csaw.yml` is reported as a warning, `protected: AGENTS.md` now protects that file where it used to protect nothing, and a `protected` or `csaw` entry of any other wrong shape is an error that stops profiles loading where it used to be ignored.

Remaining before this phase can be called done: every item under "Not run" in the verification record, then the dogfood period.

### Cross-cutting

- **Retired:** `csaw://` scheme, GUI, context vocabulary refactor, continuity and handoff, community preset marketplace. Packaging channels stay deferred.
- **Docs consolidated (2026-11-11).** README, `docs/guide.md`, and `docs/reference.md` replace the walkthrough, curriculum, cheatsheet, product overview, roadmap, readiness matrix, and next-up queue.
- **First-run fixes (2026-11-12).** `csaw init` commits the scaffold when it creates the repository. The lock is hidden from git and removed on full unmount until the project commits it, and it no longer records local source paths. Kinds no tool in use reads (rules and agents with Codex alone) are skipped with a note instead of being copied to the project root. Follow-ups: unmount no longer leaves blank lines in `.git/info/exclude`, a partial unmount rewrites the lock, and a tool folder holding only csaw's own files no longer keeps that tool selected.
- **Dogfood gate.** Before tagging v0.12.0: install the built binary on PATH, register the real personal registry, mount it into at least three repos on this machine in copy mode, use Claude Code and Codex against them for a week, and record friction in this plan under Validation.
- **JSON freshness.** `tool-projection.json` carries `checked_at` per tool; the release checklist in `AGENTS.md` adds "re-verify claude and codex if older than 120 days".
- **Tech debt tracker.** Add: `internal/runtime` and `internal/workspace` coverage below 35 percent; raise with Phase 1 tests.

## Risks

- **Copy mode loses live edits.** Mitigation: `csaw status` and `check` report stale entries; `update` refreshes in one command; symlink mode remains available.
- **A `CLAUDE.md` that is itself a symlink outside the working directory may not load.** Unverified; the bridge is a real file in both modes, and copy mode removes the question for every other file.
- **Owned-keys JSON merge re-serializes `.claude/settings.local.json`.** Key order and indentation may change once. Documented; the TOML target keeps the text-preserving section strategy.
- **Codex re-trust prompts** on every changed hook. Documented; unavoidable by design of Codex.
- **Scope.** Each phase is a release on its own. If Phase 2 or 3 stall, Phases 0 and 1 already make the tool correct on both supported tools.
- **Zero users.** No external signal will arrive. The dogfood gate is the only feedback loop; treat its friction list as the backlog.
- **Sync is only as reproducible as the bytes.** Copies are compared by hash. Sources csaw clones have line-ending conversion off; a user's own directory used as a source, and checkouts cloned by v0.10.0 or earlier, do not. Tracked in the tech debt list.
- **`csaw sync --yes` clones URLs taken from a file in the repository.** Mitigation: it is refused when the project policy forbids the lock, and the guide says to pair `--yes` with `allowed_sources`. A machine-level allowlist is not built.
- **The lock format grew** (`tools`, `profiles`, `source_path`). Locks written before Phase 4 load, and audit reports `lock.tools_missing` for one that is committed; `csaw sync` asks for it to be rewritten with `csaw use`.

## Validation

Per phase, before tagging:

```bash
gofmt -l .
go vet ./...
go test ./...
go build ./...
go run ./cmd/tools-gen   # tool-projection.md regenerated, no diff
```

Manual passes:

- Phase 0: mount `tools: claude,codex` into a scratch repo; open Claude Code and confirm `/context` lists `CLAUDE.md` and each rule (expect the external-import limitation on rules until Phase 1); open Codex and confirm `AGENTS.md` loads and the skill appears under `$`; confirm no `.codex/` directory exists.
- Phase 1: repeat in copy mode on macOS and Windows; confirm rules load in Claude Code with no prompt; edit a mounted file, run `check`, `update`, `unmount`, and confirm the edit is stashed, not lost; commit `.csaw/lock.yml`, change a source and `csaw pull`, confirm `audit` still reports `lock.match` and `status` shows the newer commit; check out an older commit of the lock and confirm `audit` reports `lock.mismatch`.
- Phase 2: mount a `hooks/hooks.json` with a `PreToolUse` command; confirm Claude Code lists it under `/hooks` and Codex under its hooks view; unmount and confirm both files are clean.
- Phase 3: export a preset registry as a Claude Code marketplace and install it from a local path; export the same as an Agent Plugins directory and load it in Codex; vendor a skill containing a zero-width character and confirm `promote` refuses.

- Phase 4: with the source on a real git host, commit a lock on one machine; on a second machine with no csaw configuration (one of them Windows), clone the project, run `csaw sync`, and confirm the prompt names the source, the mount matches, and Claude Code and Codex load it; push a change to the source, confirm the second machine's `csaw sync` still mounts the locked commit, then `csaw update` on the first and `git pull && csaw sync` on the second; add `allowed_sources` to the policy, point the lock at another repository, and confirm `csaw audit --lock` fails in CI and `csaw sync` refuses.

Verification record for Phase 4 (2026-12-06, macOS arm64, go 1.27, git 2.54, Claude Code 2.1.195):

Run and passing:

- The baseline above: `gofmt -l .`, `go vet ./...`, `go test ./...`, `go build ./...`, the docs check, and regenerated docs with no diff.
- The whole suite again with git's global `core.autocrlf=true`, which is how Git for Windows sets itself up. This failed in `internal/vendor` until every clone csaw makes turned line-ending conversion off.
- `GOOS=windows go vet ./...` and `GOOS=linux go vet ./...`, which compile the code and the tests for those platforms. Nothing was executed there.
- The team flow against a source served over smart HTTP (`git http-backend` behind a local server), as a test in the suite: the lock records a URL with a host, the policy allows that host, and strict audits pass on both machines with nothing to report.
- The built binary between two isolated homes (a clean environment, separate `HOME` and `CSAW_HOME` for each), with the source and the project served by `git daemon` on localhost: strict audit passes for the author, the lock-only audit passes for the second home before any source exists there, sync mounts the locked commit while the source is one commit ahead, `git status` stays clean, and no temporary checkout is left behind.
- The same sync with `CSAW_HOME` reached through a symlink.
- Sync of a lock that includes merged hooks, hook scripts, and an MCP file; unmount leaves the project as cloned.
- `claude plugin validate` on an exported plugin and marketplace: passes with no warnings once `--author`, `--owner`, and `--description` are given.
- In a live Claude Code session, a directory holding what csaw mounts for Claude Code loaded the generated `CLAUDE.md`, loaded `AGENTS.md` once through its import, and loaded a path-scoped rule copy when a matching file was read. Claude Code's docs say the same: `AGENTS.md` is read on its own only when there is no `CLAUDE.md`, and an `@AGENTS.md` import is the recommended bridge.
- Claude Code started in a project csaw had mounted into, with a fresh configuration directory and no model reachable (the API address pointed at a closed local port, so nothing was sent or billed). Its startup report listed the mounted skill, the mounted agent, and the server from the mounted `.mcp.json`, and the `SessionStart` hook csaw merged into `.claude/settings.local.json` ran its script through the rewritten path. After `csaw unmount`, the same start listed none of them and no hook ran.
- On Linux arm64 (a Debian 12 container with no git and no network), the test binaries cross-compiled from this tree: every test that does not need git passes, including all of `internal/audit`, `internal/mount`, `internal/reproduce`, `internal/hooks`, and `internal/export`. The tests that need git were skipped there, so this is a partial run.
- The Linux binary in that container, against a project synced earlier: `csaw audit --lock` runs with no git, no sources, and no network. That project's policy sets `require_lock`, and nothing in the container can say whether the lock is committed, so the audit warns `lock.tracking_unknown` (exit 0) and `--strict` fails on it (exit 1). Before this check the audit skipped the question without saying so. In the git checkout on the host the same strict audit passes with nothing to report.
- `goreleaser check` accepts `.goreleaser.yml`, and `go build` succeeds for linux, darwin, and windows on amd64 and arm64. A snapshot release built here with GoReleaser 2.18.3 (2026-12-07, without the SBOMs: syft is not installed on this machine) passes `TestReleaseBuildArchives`, and the same commit built in a second folder gives the same six archives byte for byte. The archives the configuration before it built fail that test on owner and time.
- The release build in CI (2026-12-07, run 47845286254): on `ubuntu-latest` with GoReleaser 2.20.5 and Go 1.26.11, the `release-build` job built a snapshot of the release, syft wrote an SBOM for each of the six archives, and `TestReleaseBuildArchives` and `TestReleaseBuildSBOMs` passed on what came out: every archive and SBOM is in `checksums.txt` with the right hash, and each SBOM lists csaw's modules. The run warned that `goreleaser/goreleaser-action@v6` targets a Node version GitHub is retiring; both workflows now use v7, which changes only that.
- CI on the pull request: formatting, the whole suite, vet, the docs check, and the generated-docs check on `ubuntu-latest`, `macos-latest`, and `windows-latest`. The Phase 4 commit and the seven commits of review fixes after it each passed all three (runs 47740346994, 47743476045, 47745632139, 47749795226, 47753396974, 47756608436, 47757045855, and 47757291286). The commit after those failed on Windows only (run 47759779489), in the test it added: the test made a link before the folder it points at existed, and Windows never resolves such a link to a folder made later. The product was right and the test was fixed; the 4.8 commit passed all three (run 47763894406), and so did the seventh review's fix and the five commits after it (runs 47772211882, 47774777575, 47775154691, 47776021678, 47776386941, and 47776970429). The eighth review's four commits were pushed together and failed on Windows in one new test (run 47786221621), which expected to read a link's target back with forward slashes; the link was right, and the test was fixed in the next commit. That commit and the fix after it passed on all three (run 47789126095), and so did the plan update, the credentials change, and the kept-lock test (runs 47792200883, 47794531651, and 47794889349). The no-network test and the repository lock were pushed together and passed on all three (run 47799077485), which is the only place the lock's Windows code has run. The checks on the pull request are the record for commits after that. `go test` runs without `-v` there, so tests that skip themselves (no symlink privilege, no `git http-backend`) are not listed.
- The team flow against a source behind a sign-in (2026-12-07): `git http-backend` behind HTTP Basic auth on localhost, with the built binary in isolated homes (a lead and a teammate with a credential helper, a teammate with no credentials, one with a wrong saved password, a lead who puts the password in the URL, a password revoked before an update, and two CI jobs that hand git a token from the environment, by a helper and by `url.insteadOf`) and as a test in the suite. With credentials the flow works and nothing of them reaches `config.yml`, the lock, or the output; without them, or with wrong ones, the error says what to do.
- The team flow against a private repository on a hosted service (2026-12-07): one temporary private repository on GitHub, the built binary, and a csaw home and a git configuration of its own for each person. A lead over SSH with a real key: `source add`, `use`, a policy allowing that account's repositories, strict audit. A teammate over SSH: lock-only strict audit, `sync --yes`, strict audit, clean `git status`. A teammate with no SSH key whose git reaches the same address over HTTPS (`insteadOf`, with a token from a credential helper): the same lock syncs, and no token is in the csaw home or the project. A lead who registers the HTTPS address: the lock records it and strict audit passes. Someone with no key: the lock-only audit still passes, `sync` exits 1 with git's words and the line saying which `git ls-remote` to make work, and nothing is registered or left behind. The same over HTTPS with no credentials. Then the source moved on: `pull` and `update` for the lead, `sync` for both teammates, all three holding the same lock, and `unmount` leaving each project as cloned. This machine's own git configuration rewrites GitHub's HTTPS addresses to SSH, so each person's git read a configuration written for the test, and each was denied the other protocol to show which one carried it.
- The same lock on Linux, macOS, and Windows: the kept-lock test above, in CI on all three.
- Commands at the same moment (2026-12-07): the built binary in 12 worktrees of one repository, mounting together and then unmounting together, 18 rounds with no leftover and a clean `git status` in every worktree; before the lock, 12 of 12 rounds left lines in the exclude file.
- The README's own path on a clone of this repository (2026-12-07), with the built binary and an isolated home: adopt, mount, update, unmount; then the hand-over (`git rm` the project's files, mount them from the source, commit the lock), a policy, and a second home that audits the lock, syncs, audits the mount, and unmounts, with the source served by `git daemon`. `git status` is clean at every step and nothing is left behind. This is what found the 4.8 defects, and it was run again after each round of fixes.
- Eight independent reviews that built the binary and tried to break it: the first of the Phase 4 code, the second of the fixes and of the code the first had not read, the third of the second round's fixes, the fourth of the third round's fixes and of vendoring, fork, and worktrees, the fifth of the fourth round's fixes, the sixth of the fifth round's fixes and of every command for the same pattern, the seventh of the 4.8 change, the eighth of the record-before-file change and the commits after it. The first seven reproduced thirty-one defects (8, 2, 5, 6, 2, 1, 7), listed under 4.7 and 4.8, and reading the seventh's fix again found nine more. The eighth, which killed the binary before each disk operation in turn, found three ways a file of the user's was taken for csaw's (one made by the fix before it, one only in symlink mode, one only on a disk that ignores case), seven kinds of leftover after a stopped run, five wrong or missing messages, and a merge that moved a hook the file already held. All are fixed and covered by tests that fail without the fix, except what the debt tracker lists, and the reproduction scripts of the third review onward were run again against the fixed binary. The sixth found nothing above low severity and no way through any earlier fix; the seventh then found seven in code the sixth had not been pointed at. The later reviews found no way around the lock validation, the fast-forward rule, or the temporary checkout cleanup, and the fourth found none around the project boundary in `use`, `update`, lock-driven `sync`, or `mcp sync`. Every round but the sixth found something the one before had missed, the eighth included, so this is a record of what was looked for, not a claim that nothing is left.

Not run:

- Any pass in Codex. No Codex CLI is installed on the machine this was built on.
- A Claude Code session that talks to a model with the mounted context: whether a skill triggers, an agent is picked, or an MCP tool is called. Loading was observed; use was not.
- A second physical machine: the lock was compared across three operating systems in CI, and synced between isolated homes on one machine, over local servers and over a hosted service. A hosted service other than GitHub, and a deploy key or a CI token as the way in.
- The repository lock on Windows by hand, and on a network share. Its tests run on Windows in CI; a file system that cannot lock was not tried.
- A release. The latest tag is v0.10.0, so the `attest` job of the release workflow has never run: the next tag makes the first signed build record, and step 4 of the release steps in `docs/reference/distribution.md` checks it. The archives were compared between two folders on one machine, not between machines.

Dogfood log:

- 2026-12-07: first use on a real repository, a clone of this one with an isolated home. The friction is the list under 4.8. Not yet done: a week of ordinary work with the binary on PATH and a personal source, in Claude Code and Codex.
