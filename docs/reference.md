# csaw reference

Exact commands, files, and rules. For task-by-task instructions see the [guide](guide.md). Every command also has `--help`.

## Commands

### Sources

| Command | Does |
|---|---|
| `csaw init [dir]` | Create a source: `csaw.yml`, `.csawignore`, `AGENTS.md`, two starter skills, `git init`, and a first commit when it created the repository. Never overwrites files. Flags: `--preset <name>`, `--list-presets`, `--adopt` (import AI files from the current project), `--name`. |
| `csaw source add <name> <path-or-url>` | Register a source. Accepts a local path, a git URL, or `gh:`/`gl:`/`bb:org/repo[#ref]`. Remote sources are cloned immediately. Flag: `--priority <n>`. |
| `csaw source list` | List registered sources. |
| `csaw source remove <name>` | Unregister a source. |
| `csaw source clone <name> <dir>` | Clone a remote source to `<dir>` and switch the source to that working copy. |
| `csaw pull [source]` | Update remote sources. Flag: `--stash` to stash uncommitted changes in the checkout first. |
| `csaw push [source]` | Commit and push changes in a source. Flag: `-m <message>`. With no source, pushes the only one with changes. |
| `csaw fork <source/path>` | Copy a file into another source. Flag: `--into <source>` (default: `default_fork_target`). Refuses protected files. |
| `csaw promote <source>/skills/experimental/<name>` | Move a skill from `skills/experimental/` to `skills/`. |

### Profiles and mounting

| Command | Does |
|---|---|
| `csaw profile list` | List profiles across all sources. |
| `csaw profile show <profile>` | Show a profile's resolved includes and excludes. |
| `csaw use <profile>` | Mount a profile, replacing the current mount. |
| `csaw mount` | Pick a profile interactively. |
| `csaw mount profile <name>` | Same as `csaw use <name>`. |
| `csaw mount paths <pattern>...` | Mount paths or globs without a profile, e.g. `'team/rules/**'`. |
| `csaw mount --restore` | Mount the previous selection again. |
| `csaw unmount [pattern...]` | Remove mounted files (all, or those matching project paths). A full unmount also deletes an uncommitted lock. |
| `csaw show <path>...` / `csaw hide <path>...` | Remove a path from, or add it to, `.git/info/exclude`. |

Flags shared by `use` and `mount`:

| Flag | Effect |
|---|---|
| `--tools claude,codex` | Tools to write for, overriding config. |
| `--kind <kinds>` | Only these kinds: `instructions`, `rules`, `agents`, `skills`, `hooks`, `mcp`, `ignore`. |
| `--mode copy\|symlink` | Placement mode, overriding config. Default `copy`. |
| `--keep` | Add to the current mount instead of replacing it. |
| `--force` | Stash conflicting existing files and mount over them. |
| `--skip-conflicts` | Leave conflicting existing files alone. |
| `--exclude <glob>` | Leave out matching files (repeatable). |
| `--include-experimental` | Include paths under an `experimental/` folder. |
| `--include-ignored` | Include paths matched by `.csawignore`. |
| `--frozen` | Refuse to mount anything that differs from `.csaw/lock.yml`. |
| `--profile <name>`, `--restore` | `csaw mount` only. |

### Health

| Command | Does |
|---|---|
| `csaw status` | Sources, mount count, drift counts, uncommitted edits in source checkouts. |
| `csaw inspect` | Sources, pins, and every mounted file grouped by source and kind. Flag: `--source <name>`. |
| `csaw check` | List mounted files that aren't in the recorded state; exits non-zero if any. |
| `csaw update` | Refresh missing and stale files and re-merge missing hooks; never overwrites edits. Rewrites the lock when it changes anything. |
| `csaw diff <path>` | Unified diff of a mounted file against its source. |
| `csaw audit [path]` | Check the mount against `.csaw/policy.yml`. Flags: `--init` (write a starter policy), `--force` (with `--init`, overwrite), `--strict` (fail on warnings), `--json`. |

### MCP, vendoring, and export

| Command | Does |
|---|---|
| `csaw mcp sync codex --from <source>` | Preview merging `<source>/mcp/codex.toml` into `.codex/config.toml`. Flags: `--apply` (write), `--remove` (delete csaw's section), `--force` (with `--remove`, ignore edits inside the section). |
| `csaw vendor add <name> <url>` | Declare a vendor in the current source's `csaw.yml`. Flags: `--ref`, `--include <glob>`, `--exclude <glob>`. Run inside the source directory, like all `vendor` commands. |
| `csaw vendor sync [name]` | Fetch into `vendor/<name>/`, record hashes and content findings in `vendor.lock.yaml`, run the configured scanner. Flag: `--force` to overwrite local edits under `vendor/`. |
| `csaw vendor list` | Declared vendors and their sync state. |
| `csaw vendor audit` | Content findings and drift. Flag: `--no-network` to skip the upstream check. |
| `csaw vendor promote <vendor>/<path> --into <dest>` | Copy a vendored file into the source. Refuses flagged files and existing destinations unless `--force`. |
| `csaw vendor remove <name>` | Remove the declaration and `vendor/<name>/`. |
| `csaw export plugin <source>[/<profile>] --out <dir>` | Write a plugin. Flags: `--format claude-code\|agent-plugins` (default `claude-code`), `--name`, `--version`, `--description`, `--force`. |
| `csaw export marketplace <source> --out <dir>` | Write a Claude Code marketplace with one plugin per profile. Flags: `--name`, `--owner`, `--version`, `--force`. |

### Configuration

| Command | Does |
|---|---|
| `csaw config set <key> <value>` | Set `tools`, `mount_mode`, `default_fork_target`, or `scanner`. |
| `csaw config get <key>` / `csaw config list` | Show configuration. |
| `csaw version` | Print the version. |
| `csaw completion <shell>` | Print a shell completion script. |

## Files

### Per machine: `~/.csaw/`

Set `CSAW_HOME` to use a different directory.

| Path | Contents |
|---|---|
| `config.yml` | Registered sources, plus the keys below. |
| `sources/<name>/` | Checkouts of remote sources; `.worktrees/` inside holds per-project pins. |
| `state/` | Restore snapshots, the vendor cache and scanner logs (`vendor-cache/`), and records of MCP merges (`mcpmerge/`). |

| `config.yml` key | Values |
|---|---|
| `tools` | `claude`, `codex`, or both. |
| `mount_mode` | `copy` (default) or `symlink`. |
| `default_fork_target` | Source name used by `csaw fork` without `--into`. |
| `scanner` | Command run over vendored files on `csaw vendor sync`; `{dir}` is replaced by the directory. |

### In a source

| Path | Contents |
|---|---|
| `csaw.yml` | Profiles, plus the reserved keys `csaw` and `vendors`. |
| `.csawignore` | One pattern per line; matching paths are not mounted without `--include-ignored`. `#` starts a comment. |
| `vendor/<name>/`, `vendor.lock.yaml` | Vendored content and its hashes, findings, and promotion history. Never mounted. |

`csaw.yml`:

```yaml
csaw:
  protected:            # these files can't be overridden by other sources
    - AGENTS.md

vendors:                # written by csaw vendor add
  community:
    url: https://github.com/example/skills
    ref: main
    include: ["skills/**"]

backend:                # a profile
  description: Go backend work
  include: [AGENTS.md, rules/**, skills/**]
  exclude: [rules/frontend-*.md]
  extends: base               # a name, a list, or other-source/profile
  includeExperimental: false
  includeIgnored: false
```

A profile needs `include` or `extends`.

### In a project

| Path | Contents | Commit it? |
|---|---|---|
| `.csaw/policy.yml` | Audit policy | Yes |
| `.csaw/lock.yml` | Source commits and file hashes of the current mount | To pin the project's context; hidden and removed on unmount until you do. See [Lockfile](guide.md#lockfile) |
| `.csaw-stash/` | `mount-state.json`, displaced originals, and `modified/` (edited files kept on unmount) | No; excluded from git |
| `.git/info/exclude` | One entry per mounted path, plus `.csaw-stash` and an uncommitted lock, under `# csaw-managed` | Not tracked by git |
| `.claude/settings.local.json`, `.codex/hooks.json` | Your hooks plus csaw's merged hooks | Per your own practice |
| `.codex/config.toml` | Your settings plus a marked csaw MCP section, after `csaw mcp sync` | Per your own practice |

## Where files land

| Source path | Kind | Claude Code | Codex |
|---|---|---|---|
| `AGENTS.md` | instructions | `CLAUDE.md` containing `@AGENTS.md`, generated unless the source has a `CLAUDE.md` | `AGENTS.md` |
| `CLAUDE.md`, `GEMINI.md`, `AGENT.md`, `QWEN.md`, `.goosehints` | instructions | same path | same path |
| `rules/*.md` | rules | `.claude/rules/` | not read |
| `agents/*.md` | agents | `.claude/agents/` | not read |
| `skills/<name>/**` | skills | `.claude/skills/<name>/` | `.agents/skills/<name>/` |
| `hooks/hooks.json` | hooks | merged into `.claude/settings.local.json` | merged into `.codex/hooks.json` |
| `hooks/<other>` | hooks | `.claude/hooks/<other>` | `.codex/hooks/<other>` |
| `mcp/claude-code.json` | mcp | `.mcp.json` | not read; use `csaw mcp sync codex` |

When both tools are configured, each file goes to every place either tool reads. When no tool in use reads a kind, its files are skipped and the mount says how many. When no tool is configured or detected, skills go to `.agents/skills/` and nothing tool-specific is written.

Written regardless of tools, for other agents a source may serve:

- `mcp/vscode.json` → `.vscode/mcp.json`, and `mcp/cursor.json` → `.cursor/mcp.json`.
- `ignore/cursor`, `ignore/cody`, `ignore/aider`, `ignore/lingma`, and `ignore/gemini` → `.cursorignore`, `.cody/ignore`, `.aiderignore`, `.tongyiignore`, and `.geminiignore`.
- Any other file → the same path as in the source. [tool-projection.md](reference/tool-projection.md) is generated from the code and lists the research behind each path, including tools csaw doesn't target.

## Mount states

Reported by `csaw check`, and by `csaw audit` as the `detail` of `mount.unhealthy`.

| State | Meaning | `csaw update` |
|---|---|---|
| `stale` | Source changed, copy untouched | Refreshes |
| `missing-file` | Copy deleted | Rewrites |
| `hooks-missing` | A merged hook was removed | Re-merges |
| `modified-locally` | Copy edited | Leaves alone |
| `stale-and-modified` | Both changed | Leaves alone |
| `protected-content-drift` | A protected file was edited | Leaves alone |
| `replaced-file` | Path is no longer a regular file | Leaves alone |
| `missing-source` | The source file is gone | Leaves alone |
| `missing-link`, `drifted-link`, `replaced-link` | Symlink mode only | Recreates missing and drifted links |

## Rules

- **Tools.** `--tools`, else `tools` from config, plus any tool whose folder (`.claude/`, `.codex/`) exists in the project.
- **Mode.** `--mode`, else `mount_mode` from config, else `copy`.
- **Conflicts between sources.** A protected file wins. Otherwise the higher priority wins. Equal priorities, or two sources protecting the same path, are errors.
- **Patterns.** A plain path matches that file or everything under that directory. `*` and `**` are globs. Mount and unmount patterns may be prefixed with a source name (`team/rules/**`). Profile patterns are relative to their own source.
- **Experimental.** Any path with a folder named `experimental` is skipped unless included explicitly.
- **Skill names.** Lowercase letters, digits, and single hyphens, at most 64 characters, matching the frontmatter `name` if set. Other skills are skipped at mount and export, and reported by audit.
- **Profile names.** `<source>/<profile>`, or `<profile>` alone when only one source defines it.
