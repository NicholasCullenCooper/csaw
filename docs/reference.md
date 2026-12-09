# csaw reference

Exact commands, files, and rules. For task-by-task instructions see the [guide](guide.md). Every command also has `--help`.

## Commands

### Sources

| Command | Does |
|---|---|
| `csaw init [dir]` | Create a source: `csaw.yml`, `.csawignore`, `AGENTS.md`, two starter skills, `git init`, and a first commit when it created the repository. Never overwrites files, and commits only the files it wrote: anything else in the folder is left for you to add. With no `dir`, works in the current folder only when it is empty; a folder that has files is made the source by naming it (`csaw init .`). Does not make a source of the home folder. Flags: `--preset <name>`, `--list-presets`, `--adopt` (start from the AI files in the current project: they are copied in with their permissions, the starter `AGENTS.md` and skills are left out, a file already in the directory is kept and the project's is listed as left out, and a `csaw.yml` already there is kept), `--name`. |
| `csaw source add <name> <path-or-url>` | Register a source. Accepts a local path, a git URL, or `gh:`/`gl:`/`bb:org/repo[#ref]`. A local path is used in place, so a path to a bare repository is refused, with the `file://` URL to add instead (a space in the path is written `%20` there, so the command can be pasted as it is). Remote sources are cloned immediately; when the clone fails the source stays registered and `csaw pull <name>` clones it later. Where a source of that name was removed earlier, the folder it left under `~/.csaw/sources` may be a clone of another repository: it is replaced by a clone of this one when everything in it is on its own remote, and when it holds a commit, an edit, or a stash that is nowhere else the source is not registered and the command says what the folder holds. A URL that holds a password is refused. Flag: `--priority <n>`. |
| `csaw source list` | List registered sources. One with nothing on this machine to read, because its local folder is gone or it was never cloned, is marked, with what puts it right. |
| `csaw source remove <name>` | Unregister a source. csaw's checkout of it stays on disk, and files mounted from it stay in each project until `csaw unmount`; the command says so. Adding the name again from the same repository takes the checkout up where it was; adding it from another repository does not use it (see `csaw source add`). |
| `csaw source clone <name> <dir>` | Clone a remote source to `<dir>` and switch the source to that working copy. csaw's own checkout is removed, so the command stops before cloning when that checkout, or the worktree of a project's pin under it, holds what exists nowhere else: a commit not pushed, a file not committed, a stash. Afterwards a project with files mounted from the source runs `csaw use` again to mount from the clone, and a pin on the source no longer holds (`csaw status` says so; `csaw unpin` drops it). |
| `csaw pull [source]` | Update remote sources. A local source has nothing to fetch; one whose folder is gone is an error that says so. Flag: `--stash` to stash uncommitted changes in the checkout first. A checkout that holds commits its remote lacks while the remote holds commits it lacks has diverged: csaw moves nothing and prints the command for each way out. A checkout that is a clone of another repository than the source is registered as (its `remote.origin.url`, compared as host and path, so two spellings of one repository are the same) is never pulled into: when it holds nothing of its own a clone of the registered repository takes its place, and otherwise csaw leaves it and says what it holds. `csaw use`, `csaw mount`, `csaw update`, and `csaw sync` read nothing from such a checkout, since the lock would give the registered URL beside a commit of the other repository. |
| `csaw push [source]` | Commit and push changes in a source. Flag: `-m <message>`. With no source, pushes the only one with changes. A commit already made in the checkout and not pushed counts as a change and is sent, with no new commit. When the remote refuses the push, the change stays as a commit in the checkout and the command says where. |
| `csaw fork <source/path>` / `csaw fork <mounted file>` | Copy a file into another source. Named as `<source>/<path>` it takes the source's version; named as a file mounted in this project (`.claude/rules/go.md`) it takes the mounted copy, with the edits made to it here. Flag: `--into <source>` (default: `default_fork_target`). Refuses protected files, a file that is a link out of its source, and a file csaw writes itself (the `CLAUDE.md` bridge, merged hooks). Never writes over a file the target source already has: the same file is left as it is, a different one stops the fork. A mounted file is forked only to the path this csaw places it from. |
| `csaw promote <source>/skills/experimental/<name>` | Move a skill from `skills/experimental/` to `skills/`. The source comes first. Refused when the source has no such experimental skill (the ones it has are listed) or already has a stable skill of that name. |

### Profiles and mounting

| Command | Does |
|---|---|
| `csaw profile list` | List profiles across all sources. A profile that cannot be resolved, because it extends a profile that is not there or extends itself, is listed after the others with the reason, and does not hide them. A registered source that cannot be read on this machine is named too, with what to do about it. |
| `csaw profile show <profile>` | Show a profile's resolved includes and excludes. |
| `csaw use <profile>` | Mount a profile, replacing the current mount. |
| `csaw mount` | Pick a profile interactively. |
| `csaw mount profile <name>` | Same as `csaw use <name>`. |
| `csaw mount paths <pattern>...` | Mount paths or globs without a profile, e.g. `'team/rules/**'`. |
| `csaw mount --restore` | Mount the previous selection again. |
| `csaw sync` | Mount exactly what `.csaw/lock.yml` describes: the locked files, from the locked source commits, for the locked tools. Verifies every file against the lock and never rewrites it. Flags: `--yes` (register and clone sources the lock names without asking), `--force` (move files that are in the way aside; they come back on unmount). See [How sync resolves sources](#how-sync-resolves-sources). |
| `csaw unmount [pattern...]` | Remove mounted files (all, or those matching project paths) and put back the originals they displaced. A partial unmount rewrites the lock; a full unmount deletes it unless it is committed. When nothing is left mounted and `.csaw-stash/modified/` still holds edits kept earlier, unmount names them. Safe to run again after a mount or unmount that was cut short; see [Rules](#rules). |
| `csaw pin <source>@<ref>` / `csaw unpin <source>` | Hold a remote source at a branch, tag, or commit for this project, in a git worktree of its own; run `csaw use` again to mount the pinned files. Files already mounted from the source stay as they are until then, and `pin` and `csaw status` say so. `unpin` goes back to the default checkout: it takes each copy you have not edited, and the merged hooks, from there, and rewrites the lock. It moves only what was mounted from the pin and adds nothing: a file the default checkout has and the pinned version did not is named, with the `csaw use` that mounts it. If the default checkout lacks a file that is mounted from the pin, it stops before it changes anything and names the file. |
| `csaw show <path>...` / `csaw hide <path>...` | Remove a path from, or add it to, `.git/info/exclude`. `hide` adds nothing for a path git tracks, which git shows whatever is excluded, and says so. It adds nothing either for a path where there is no file and nothing is mounted: the entry would hide the next file written there. A pattern (`*.log`) is taken as written. |

Flags shared by `use` and `mount`:

| Flag | Effect |
|---|---|
| `--tools claude,codex` | Tools to write for, overriding config. A name csaw does not mount for is refused before anything changes, and so is a value that names no tool (`--tools ""`, as a script with an empty variable gives it). |
| `--kind <kinds>` | Only these kinds: `instructions`, `rules`, `agents`, `skills`, `hooks`, `mcp`, `ignore`. |
| `--mode copy\|symlink` | Placement mode, overriding config. Default `copy`. |
| `--keep` | Add to the current mount instead of replacing it. |
| `--force` | Mount over files that are in the way. They are kept in `.csaw-stash/`, no more readable there than they were, and come back on unmount. Not needed for a file that already holds what would be mounted; see [Rules](#rules). |
| `--skip-conflicts` | Leave files that are in the way as they are and mount the rest. csaw names the paths it left. When the file left is `AGENTS.md`, the generated `CLAUDE.md` is not written either, and csaw says so: all that file does is load `AGENTS.md`. The choice for a repository you don't own, where the file in the way is one git tracks. |
| `--exclude <glob>` | Leave out matching files (repeatable). |
| `--include-experimental` | Include paths under an `experimental/` folder. |
| `--include-ignored` | Include paths matched by `.csawignore`. |
| `--frozen` | Refuse to mount anything that differs from `.csaw/lock.yml`. |
| `--profile <name>`, `--restore` | `csaw mount` only. |

### Health

| Command | Does |
|---|---|
| `csaw status` | Sources (a pinned one as `name@ref`), what is mounted and for which tools, how the mount relates to the lock, drift counts, the commit mounted files came from next to each checkout's current commit, and uncommitted edits in source checkouts. It also names a registered source that cannot be read on this machine, and the edits kept in `.csaw-stash/modified/`, which stay after unmount. Flag: `--json`. |
| `csaw inspect` | Sources, pins, and every mounted file grouped by source and kind. Flag: `--source <name>`. |
| `csaw check` | List mounted files that are edited, missing, broken, or behind their source. Exits non-zero if any needs attention; a file that is only behind does not when a committed lock matches the mount. When every file is healthy and the lock describes a different mount (a branch with an older lock was checked out, say) it says so and still exits zero; `csaw audit` is the command that fails on that. It also exits non-zero, saying whose clone it is, when csaw's checkout of a source with files mounted here is a clone of another repository than the source's: the files are compared with that checkout. Flag: `--json` (same exit status; a source in that state carries `foreign_origin`, as it does in `csaw status --json`). |
| `csaw update` | Refresh missing and stale files, re-merge missing hooks, and merge again the hooks of a source whose `hooks/hooks.json` changed; never overwrites edits. A copy that already holds what its source holds is recorded as current. Rewrites the lock when it changes anything, also when it fails part-way. When the hooks it takes out were the last thing mounted, it leaves the project as `csaw unmount` does: its records go, and so does a lock that is not committed. For a mount of links, which has nothing to refresh, it moves the lock and the commit on record to what the sources hold now. It adds no file and removes none: it names the files that are new in a source since the mount and that a mounted profile covers, and the files whose source file is gone, and gives the command for both (`csaw use <profile>`). It fetches nothing to find them, and a source with no commit on record (a plain folder) is not asked. |
| `csaw diff <path>` | Unified diff of a mounted file against its source. Lines marked `-` are the mounted file's and lines marked `+` the source's, so it reads as what taking the source's version would change; an edit of yours shows as the `-` lines. A file csaw writes itself, such as the `CLAUDE.md` that imports `AGENTS.md`, has no source file to compare with, and the command says so. |
| `csaw audit [path]` | Check the mounted context against `.csaw/policy.yml`. Flags: `--lock` (check `.csaw/lock.yml` against the policy instead, without looking at any mount, sources, or network), `--strict` (fail on warnings), `--json`, `--init` (write a starter policy), `--force` (with `--init`, overwrite), `--policy <file>` (check against that policy file in place of the project's own; for CI, a copy the pull request cannot change). With or without a policy, the audit of a mount fails when csaw's checkout of a source in use is a clone of another repository than the one the source is registered at (`source.checkout.foreign`), and lists MCP servers that `csaw mcp sync` merged into Codex's settings (`mcp.merged`), which the policy's rules cover as `mcp` from their source. |

### MCP, vendoring, and export

| Command | Does |
|---|---|
| `csaw mcp sync codex --from <source>` | Preview merging `<source>/mcp/codex.toml` into `.codex/config.toml`. Flags: `--apply` (write), `--remove` (delete csaw's section), `--force` (with `--apply` or `--remove`, go ahead although the section was edited by hand). The section carries a checksum of what csaw wrote; when the section no longer matches it, `--apply` and `--remove` change nothing and say so. `--apply` also changes nothing when the file would not parse with the servers added, which is the case when it writes `mcp_servers` as one inline table: write each of your servers as its own `[mcp_servers.<name>]` table first. `csaw status` and `csaw audit` list the merged servers, and a full `csaw unmount` says they are still there. |
| `csaw vendor add <name> <url>` | Declare a vendor in the current source's `csaw.yml`. Flags: `--ref` (a branch, tag, or commit; the remote's default branch without it), `--include <glob>`, `--exclude <glob>`. Run inside the source directory, like all `vendor` commands: each one refuses a folder that has no `csaw.yml` and is not a registered source. |
| `csaw vendor sync [name]` | Bring `vendor/<name>/` to what the vendor's ref names upstream now, record the commit, hashes, and content findings in `vendor.lock.yaml`, and run the configured scanner. A vendor that moved is printed with the commit it was at; one whose ref is a tag or a commit stays where it is. With no name every vendor is synced, in name order, and one that fails does not stop the others: the command names those at the end and exits non-zero. Links that lead out of the fetched repository are left out and listed. A sync empties the folder first, so it stops when a vendored file was edited or the folder holds a file csaw did not put there (a folder of that name the source already had, included). Flag: `--force` to overwrite the edits and delete those files. |
| `csaw vendor list` | Declared vendors and their sync state. |
| `csaw vendor audit` | Content findings and drift. Flag: `--no-network` to skip the upstream check. |
| `csaw vendor promote <vendor>/<path> --into <dest>` | Copy a vendored file into the source. Refuses a file the last sync flagged (or any file of a vendor the scanner failed) unless `--accept-findings`, and a destination that already exists unless `--force`; neither flag stands in for the other, and the command says which findings were accepted. Always refuses a file that changed since the sync. |
| `csaw vendor remove <name>` | Remove the declaration and `vendor/<name>/`. Stops, changing nothing, when the folder holds a vendored file edited since the last sync or a file csaw did not put there; `--force` deletes it anyway. A name that is not one plain folder name loses its declaration and no folder. |
| `csaw export plugin <source>[/<profile>] --out <dir>` | Write a plugin. Flags: `--format claude-code\|agent-plugins` (default `claude-code`), `--name`, `--version`, `--description`, `--author` (Claude Code format), `--force`. `--out` must be new or empty; `--force` replaces an earlier export there and refuses a folder that is not one, so a mistyped `--out` is not emptied. A `.git` in `--out` is kept and does not count as content: a plugin can live in a repository of its own. |
| `csaw export marketplace <source> --out <dir>` | Write a Claude Code marketplace with one plugin per profile. Flags: `--name`, `--owner` (also recorded as each plugin's author), `--description`, `--version`, `--force`. |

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
| `tools` | `claude`, `codex`, or both. `csaw config set tools` refuses any other name. A `config.yml` saved by v0.10.0 can name a tool csaw no longer mounts for (`antigravity`, `copilot`, `cursor`, `goose`, `opencode`): the name is left out, and `use` and `mount` say so each time. |
| `mount_mode` | `copy` (default) or `symlink`. Symlink mode links each file to the source. Codex passes over a skill whose `SKILL.md` is a link, so skills mounted this way do not load in Codex; `mount`, `use`, and `sync` name them when they place them. Claude Code's documentation says a rule that links outside the project loads only once external imports are approved for that project, and not at all when it has a `paths` field; csaw does not name those. `csaw update` moves the lock and the commit on record to what the links show now. |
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

A profile needs `include` or `extends`. A profile that extends a name no profile has, or that extends itself through others, cannot be used: csaw names the profile that holds the line (`profile team/typo extends team/bse, and there is no profile of that name`, `profile cycle: team/a extends team/b extends team/a`), and the other profiles are not affected. A field in a profile, or a key in the `csaw` block, that csaw does not read is ignored, and every command that loads profiles says so: it may be one a later csaw added, or one that is misspelled. `protected` is a list of paths; one path may be written without the list. Any other shape is an error that stops the source being read, because read loosely it would protect nothing. `protected` written at the top of the file, outside the `csaw` block, is a profile of that name and protects nothing; that gets a warning too.

### In a project

| Path | Contents | Commit it? |
|---|---|---|
| `.csaw/policy.yml` | What context the project requires, allows, and forbids. See [Policy file](#policy-file) | Yes |
| `.csaw/lock.yml` | Sources, commits, tools, and file hashes of the current mount. See [Lock file](#lock-file) | To share the project's context; hidden and removed on unmount until you do |
| `.csaw-stash/` | `mount-state.json`, displaced originals, and `modified/` (edited files kept on unmount) | No; excluded from git |
| `.git/info/exclude` | One entry per mounted path, plus `.csaw-stash` and an uncommitted lock, under `# csaw-managed` | Not tracked by git |
| `.claude/settings.local.json`, `.codex/hooks.json` | Your hooks plus csaw's merged hooks | Per your own practice |
| `.codex/config.toml` | Your settings plus a marked csaw MCP section, after `csaw mcp sync` | Per your own practice |

### Lock file

`.csaw/lock.yml` is written by csaw; don't edit it by hand.

```yaml
version: 1
generated_at: "2026-01-01T00:00:00Z"
tools: [claude, codex]
profiles: [team/backend]
sources:
  - name: team
    kind: remote
    url: git@example.com:acme/ai-team.git
    ref_requested: v1.2.0
    ref_resolved: 4f0c1e9a…
entries:
  - path: .claude/rules/go.md
    source: team
    source_path: rules/go.md
    mode: copy
    content_sha256: 6bbdcf57…
```

| Field | Meaning |
|---|---|
| `generated_at` | When the content last changed. Rewriting an identical lock leaves the file untouched. |
| `tools` | The tools the files were written for. Once the lock is committed, `use` and `mount` write for these unless `--tools` is passed. |
| `profiles` | The profile that was mounted, when one was. |
| `sources[].kind` | `remote` when the source has a URL others can fetch, `local` when it is a directory with no remote. |
| `sources[].url` | The source's remote URL, as written on the machine that created the lock. Compared by repository, so SSH and HTTPS forms are equal. |
| `sources[].ref_requested` | The branch or tag followed: a project pin, or the `#ref` the source was added with. Omitted when the default branch is used. |
| `sources[].ref_resolved` | The commit the mounted files came from. |
| `entries[].path` | Where the file is in the project. |
| `entries[].source`, `source_path` | The source and the file in it that this entry came from. |
| `entries[].mode` | `copy`, `symlink`, `generated` (written by csaw, such as the `CLAUDE.md` bridge), or `merge-hooks` (hooks merged into a tool's hooks file). |
| `entries[].content_sha256` | Hash of the bytes csaw wrote. |

Two locks are the same when everything but `generated_at` matches.

### Policy file

`.csaw/policy.yml`, written by `csaw audit --init`. Every key is optional. The file `--init` writes has every list empty, and a policy that sets no rules is reported as `policy.empty`, a warning: it fails `--strict` until one key asks for something.

| Key | Value | Rule |
|---|---|---|
| `required_sources` | List of names, or of `{name, url, ref}` | Each source must have a file mounted that is still as csaw mounted it; a newer version in the source does not change that, an edit in the project does. A generated `CLAUDE.md` counts only when the source's `AGENTS.md` is mounted beside it and unedited: by itself it holds nothing of the source. `url` must name the same repository the source was mounted from. `ref` must equal the project pin. |
| `allowed_sources` | List of repository URLs or `host/path` globs; `local:<name>` for a source with no remote | When not empty, every mounted source must match an entry. |
| `blocked_sources` | List of source names or globs | No mounted source may match. |
| `required_kinds` | List of kinds | Each kind must have a file mounted that is still as csaw mounted it, counted as for `required_sources`. |
| `blocked_kinds` | List of kinds | No mounted file may be of these kinds. A file counts for as long as it is in the project: edited since, or behind its source, it is still there. |
| `blocked_paths` | List of project paths, directories, or globs | No mounted file may match, counted as for `blocked_kinds`. Paths are where files are mounted (`.claude/rules/**`), not where they sit in a source (`rules/**`); an entry that only matches the latter is reported as `path.blocked.source_form`. |
| `require_lock` | `true` or `false` | The lock must exist, be tracked by git, and match the mount. |

Unknown keys are reported as `policy.unknown_key` warnings. Findings are listed in [audit-json.md](reference/audit-json.md).

## Status and check JSON

`csaw status --json` and `csaw check --json` print one report. Field names are stable.

```json
{
  "project_root": "/path/to/project",
  "csaw_home": "/path/to/.csaw",
  "tools": ["claude", "codex"],
  "profiles": ["team/backend"],
  "sources": [
    {
      "name": "team",
      "kind": "remote",
      "url": "git@example.com:acme/ai-team.git",
      "registered": true,
      "mounted": 7,
      "commit": "30424f48…",
      "mounted_commit": "deac7e9c…",
      "uncommitted": 0
    }
  ],
  "files": [
    { "path": ".claude/rules/go.md", "source": "team", "kind": "rule", "needs": "behind", "detail": "stale" }
  ],
  "summary": { "mounted": 7, "ok": 6, "behind": 1, "edited": 0, "repairable": 0, "broken": 0, "stashed": 0 },
  "lock": { "path": ".csaw/lock.yml", "present": true, "committed": true, "state": "match" }
}
```

| Field | Values |
|---|---|
| `sources[].registered` | `false` when files from the source are mounted here but the source has been removed from this machine. |
| `sources[].pin` | The ref this project pins the source to, when it does. |
| `sources[].pin_ignored` | `true` when the project has a pin for the source and the source is a local folder. csaw mounts a local source as the folder stands, so the pin is on record and not in force. Omitted otherwise. |
| `sources[].commit`, `mounted_commit` | Where the source's checkout is now, and the commit the mounted files came from. They differ after `csaw pull` until `csaw update`, and after `csaw sync` to an older lock. |
| `sources[].foreign_origin` | Present when csaw's checkout of the source is a clone of another repository than the one the source is registered at: the URL that checkout was cloned from. |
| `sources[].uncommitted` | Files with uncommitted changes in the source's checkout. |
| `sources[].unreadable` | Present when csaw has nothing on this machine to read for a registered source, with the reason: its local folder is gone, or it was never cloned. No profile of such a source can be mounted. |
| `files[].kind` | `instruction`, `rule`, `agent`, `skill`, `hook`, `mcp`, `ignore`, or `other`. |
| `files[].needs` | `ok`; `behind` (the source has a newer version, which `csaw update` takes, or no longer has the file: `detail` is then `missing-source`, and `csaw use <profile>` mounts without it); `edited` (changed in the project, csaw won't overwrite it); `repairable` (missing or unlinked, `csaw update` restores it); `broken` (anything else). |
| `files[].detail` | The exact [mount state](#mount-states) when `needs` is not `ok`. |
| `files[].tracked_by_git` | `true` when git tracks the path in the project, so csaw can't hide it and git shows a change whenever the mounted copy differs from the commit. Left out otherwise. |
| `summary.stashed` | Project files csaw moved aside to mount over them. |
| `summary.kept_edits` | Edited files csaw set aside in `.csaw-stash/modified/`. They stay after unmount until you move or delete them. |
| `lock.state` | `none` (no lock), `unmounted` (a lock and nothing mounted), `match`, or `differs`. `lock.differences` lists each difference when it differs. |

## Where files land

| Source path | Kind | Claude Code | Codex |
|---|---|---|---|
| `AGENTS.md` | instructions | `CLAUDE.md` containing `@AGENTS.md`, generated unless the source has a `CLAUDE.md` | `AGENTS.md` |
| `CLAUDE.md`, `GEMINI.md`, `AGENT.md`, `QWEN.md`, `.goosehints` | instructions | same path | same path |
| `rules/**/*.md` | rules | `.claude/rules/`, with the folders below `rules/` kept | not read |
| `agents/**/*.md` | agents | `.claude/agents/`, with the folders below `agents/` kept | not read |
| `skills/<name>/**` | skills | `.claude/skills/<name>/` | `.agents/skills/<name>/` |
| `hooks/hooks.json` | hooks | merged into `.claude/settings.local.json` | merged into `.codex/hooks.json` |
| `hooks/<other>` | hooks | `.claude/hooks/<other>` | `.codex/hooks/<other>` |
| `mcp/claude-code.json` | mcp | `.mcp.json` | not read; use `csaw mcp sync codex` |
| `mcp/codex.toml` | mcp | not read | not mounted as a file; `csaw mcp sync codex` merges it into `.codex/config.toml` |

A skill is the first folder under `skills/` (or under `skills/experimental/`), and everything in that folder is mounted with it. A `SKILL.md` further down, as in `skills/<group>/<name>/SKILL.md`, is mounted where it is: `.claude/skills/<group>/<name>/SKILL.md`. Claude Code takes a skill only from `.claude/skills/<name>/SKILL.md` and does not load that one, so `mount`, `use`, and `sync` name each such skill.

When both tools are configured, each file goes to every place either tool reads. When no tool in use reads a kind, its files are skipped and the mount says how many. When no tool is configured or detected, skills go to `.agents/skills/` and nothing tool-specific is written.

Written regardless of tools, for other agents a source may serve:

- `mcp/vscode.json` → `.vscode/mcp.json`, and `mcp/cursor.json` → `.cursor/mcp.json`.
- `ignore/cursor`, `ignore/cody`, `ignore/aider`, `ignore/lingma`, and `ignore/gemini` → `.cursorignore`, `.cody/ignore`, `.aiderignore`, `.tongyiignore`, and `.geminiignore`.
- Any other file → the same path as in the source. [tool-projection.md](reference/tool-projection.md) is generated from the code and lists the research behind each path, including tools csaw doesn't target.

## Mount states

Reported by `csaw check`, as `files[].detail` in the JSON report, and by `csaw audit` as the `detail` of `mount.unhealthy` or `mount.stale`.

| State | Meaning | `csaw update` |
|---|---|---|
| `stale` | Source has a newer version, copy untouched. For a tool's hooks file: the source's `hooks/hooks.json` now gives that tool other hooks than the ones merged | Refreshes. For hooks: takes out the entries it merged and merges the new ones, or only takes them out when the source has none left the tool can run. A `hooks/hooks.json` that does not parse, or that is a link out of its source, changes nothing: the hooks stay, and update says what is wrong with the file |
| `missing-file` | Copy deleted | Rewrites |
| `hooks-missing` | A merged hook was removed | Re-merges |
| `modified-locally` | Copy edited | Leaves alone |
| `stale-and-modified` | Both changed | Leaves alone, unless both now hold the same content: then it only brings its record up to date |
| `protected-content-drift` | A protected file was edited | Leaves alone |
| `replaced-file` | Path is no longer a regular file | Leaves alone |
| `missing-source` | The source file is gone, or the source is no longer on this machine. For a tool's hooks file: the source's `hooks/hooks.json` is gone and every merged hook is still in place | Leaves alone; `csaw use <profile>` mounts the profile as it is now, without it |
| `missing-link`, `drifted-link`, `replaced-link` | Symlink mode only | Recreates missing and drifted links |

A file that is `stale`, or `missing-source` with its copy intact, is exactly what csaw put there; only its source has changed. When a committed lock matches the mount, such a file is not a fault: `csaw check` lists it as `newer in source` and exits zero, and `csaw audit` counts it as healthy. Otherwise `csaw check` exits non-zero and `csaw audit` reports the warning `mount.stale`. In symlink mode a file that is gone from its source leaves a link to nothing: `csaw status`, `csaw check`, and `csaw audit` report it (`missing-source`, and `lock.mismatch` with `its source file is gone`), and a command that would write the lock says it cannot describe that link and how to take it out.

## Rules

- **Tools.** `--tools`, else the tools named in a committed lock, else `tools` from config plus any tool whose folder (`.claude/`, `.codex/`) exists in the project and holds something csaw didn't mount. `csaw sync` always uses the lock's tools.
- **Who writes the lock.** `use`, `mount`, `update`, and a partial `unmount` rewrite it to describe the mount. `sync` never does.
- **Line endings.** Sources and vendored repositories csaw clones are checked out with git's line-ending conversion off, so a file has the same bytes and the same hash on Windows, macOS, and Linux. A source that is your own directory is read as it is on disk; when git checked its files out with converted line endings and the lock is committed, csaw warns that other machines will not get the same content.
- **The project boundary.** Every path csaw acts on in a project is checked first: it must be relative with no `..`, and no folder on the way may be a symlink that leads outside the project. A symlink at the path itself is replaced or removed, never followed, and csaw writes through a temporary file with a random name, so a link planted beside the target is not followed either. This holds for mounted files, merged hooks and MCP files, the stash, `.csaw/lock.yml`, `.csaw/policy.yml`, and the files under `.csaw-stash/`. Only csaw's own config under `~/.csaw` is written through a symlink, so it can live in a dotfiles repository.
- **Git's own directory.** csaw places, changes, and removes nothing in `.git`. A path is refused when any part of it is `.git` (in any case, with trailing dots or spaces, with a `:stream` suffix, or as the short name `GIT~1`), and when a folder on the way is `.git` on disk under any other name or through a link. When `.git` is a file, the directory it names is covered the same way.
- **The exclude file.** csaw hides mounted paths in git's `info/exclude`. In an ordinary clone that is inside the project. In a linked worktree it is in the main checkout's git directory, and in a submodule in the parent's; csaw writes there only when that directory names this checkout back, which git records for both. A git directory made with `git init --separate-git-dir` records nothing about its checkout, so it is accepted unless it is another checkout's `.git`, a bare repository, or not a git directory. Anything else is refused before a file is mounted. Each entry is two lines, `# csaw-managed` and the path, set off from what is above it by a blank line. A path at the project root is written with a leading slash (`/AGENTS.md`): git reads a bare name as that name in every folder, so `AGENTS.md` on a line of its own would hide `packages/api/AGENTS.md` too. Releases up to v0.10.0 wrote the bare name; the next command that changes mounts rewrites those entries and says so once, and a file of the same name in a subfolder then shows in `git status` again. An older csaw run in the same checkout afterwards does not know the entries with the slash and leaves them when it unmounts. Taking an entry out takes out the blank lines directly above it too. That clears the blank lines that releases up to v0.10.0 left at the end of the file when they took their entries out, and it means blank lines of your own at the end of the file are not kept. The lock file that makes commands take turns (see "One command at a time") sits beside the exclude file, under the same rule. A worktree that is removed with files still mounted (`git worktree remove` does not object, because the files are ignored) leaves its entries behind, and such an entry would hide a file you later write at that path, in every checkout. So each command that changes mounts ends by taking out the `# csaw-managed` entries that no checkout of the repository has mounted and where no checkout has a file, and says which. It takes out nothing while git records a worktree whose folder is missing (deleted by hand and not pruned, or on a drive that is not attached) or while a checkout's mount state cannot be read, and it never touches an entry that is a pattern or a line of your own.
- **Local state.** `.csaw-stash/` (mount state, stash, pins) belongs to one machine. csaw refuses to run in a project where git tracks anything under it. The test is the folder, not its name: a tracked name is refused when it matches without regard to case, and when it is the same folder on disk as `.csaw-stash` (a filesystem that folds case or Unicode opens several spellings as one folder). csaw also refuses a state file that lists a path outside the project or inside `.git`, and restores only plain files, and links it recorded, from the stash.
- **Where a record says a file came from.** `.csaw-stash/mount-state.json` records the source file each mounted path was taken from, and it is a file in the project folder, which can come from another machine with the folder. `csaw update`, `csaw unpin`, `csaw diff`, `csaw mount --restore`, and `csaw sync` in a linked worktree copy, link, merge, or show the file a record names only when it is a plain file inside a source registered on this machine: its checkout, or your own folder for a local source, and not its `.git`. Anything else stops the command with nothing copied, linked, merged, or shown. `csaw status`, `check`, `audit`, and `update` first compare a hash of the named file and show nothing of it; a record that names something other than a plain file (a device, a folder) is not opened at all, and counts as a source that is gone.
- **csaw's own files in a project.** `.csaw/lock.yml`, `.csaw/policy.yml`, and the records in `.csaw-stash/` (`mount-state.json`, `pins.json`, `manifest.json`) are read only as plain files. Git can carry a link in place of the first two, and a folder can arrive with one in place of the others; csaw does not read through it, to a file outside the project or to a device that never ends. The command that needs the file stops and names it. `csaw use` writes the lock again as a file, and `csaw audit --init` takes a link that leads nowhere for a policy that is there. Pins that are there and cannot be read stop every command that describes or changes the mount (`status`, `check`, `audit`, `inspect`, `use`, `mount`, `update`, `sync`, `pin`, `unpin`) before it changes anything: csaw does not take a source's default branch in place of a version the project pinned, in what it mounts or in what it reports. `csaw unmount` runs without them.
- **Files in a source.** A file csaw mounts, refreshes, forks, or exports must be a plain file inside its source. So must the files csaw reads as a source's configuration: `csaw.yml`, `.csawignore`, `vendor.lock.yaml`, `hooks/hooks.json`, and the fragments under `mcp/`. A symlink in a source is read as the file it points at when that file is inside the same source, and refused when it leads outside or points at a folder. A `hooks/hooks.json` larger than 8 MiB is refused. The folder a local source is registered as may itself be a link; its files are read from where the link leads. `csaw init --adopt` applies the same test to the project it copies from, and leaves such a file out.
- **Writing into a source.** `csaw vendor`, `csaw fork`, and `csaw promote` write into a source, and a source's `csaw.yml` and `vendor.lock.yaml` are written by whoever can push to it. A vendor name must be one plain folder name: no separator, not `.` or `..`, no leading dot or dash. A vendor URL and ref are checked like a lock's before they reach git. Every path is held to the rule a project's paths are: no `..`, no folder on the way that is a link out of the source, nothing in `.git`, and a link at the path itself is replaced, not followed. A `vendor.lock.yaml` that lists a name or path outside those rules is refused.
- **Files csaw merges into.** Hooks are merged into a tool's hooks file and MCP servers into `.codex/config.toml`, and the result is written as a real file. If the file there is a symlink, csaw refuses instead of reading through it, so the content of whatever the link points at is not copied into the project. On unmount a link found where csaw's merged file was is left alone. csaw records which hooks it added before it adds them, and which of the source's hooks the file already held; unmount takes out the first and leaves the second. One of the second kind that you delete, and `csaw update` then puts back for the source, is csaw's from then on. A hooks file that was there before the mount is never deleted, and one that holds none of csaw's hooks is not rewritten. A hook the file already holds stays where it is: csaw adds only the missing ones, at the end of their event, and leaves a file that already holds them all untouched. A hooks file holds one source's hooks at a time. When `csaw mount --keep` brings another source's hooks for the same file, the earlier source's are taken out and csaw says so; to run both sets, keep them in one source's `hooks/hooks.json`. When the source's `hooks/hooks.json` changes, `csaw update` does for hooks what it does for a stale copy: it takes out the hooks it merged, records the new ones, and merges them; when the file no longer gives the tool a hook it can run, it only takes them out and drops its record of the file.
- **What goes into Codex's hooks file.** Codex loads no hook at all from a `hooks.json` that holds one handler it cannot read, so csaw writes only what Codex reads and leaves the rest out with a note. Events: `PreModelRequest`, `PostModelRequest`, `PreToolUse`, `PermissionRequest`, `PostToolUse`, `PreCompact`, `PostCompact`, `SessionStart`, `SessionEnd`, `UserPromptSubmit`, `SubagentStart`, `SubagentStop`, `Stop`, `Interrupt`. Handler types: `command` and `mcp_tool`; `type` is written out when the source left it to default. A `command` handler needs a `command` that is text, and `commandWindows` and `async` of the right kind when present; `commandWindows` and `command_windows` are one field to Codex, so a handler with both is left out. An `mcp_tool` handler needs `server` and `tool`, and an `input` that is a table without nulls when present. For both, `timeout` and `additionalContextLimit` are whole numbers from 0 to 2^53, `statusMessage` is text, and `onFailure` is `continue` or `block`. This is read from Codex's source at `rust-v0.174.0`, on 2026-12-07. On 2026-12-08 it was checked in a running Codex 0.174.0-alpha.17 with no model: Codex ran what csaw wrote from a source file that held a handler with no `type`, a `prompt` handler, an `http` handler, a `timeout` given as text, and a `Notification` event. Given the same shapes in a file written by hand, it loaded no hook at all for the unknown type, the text `timeout`, a missing `command`, and a missing `type`; the `prompt` handler and the unknown event it skipped by itself. Codex runs a hook from this file only after its user has trusted it, and in a linked worktree reads the main checkout's file; see [Hooks](guide.md#hooks) in the guide.
- **Files in the way.** A file at a path csaw would write is csaw's own only when csaw has a record of placing it. Anything else is the project's: csaw moves it into `.csaw-stash/`, records it in `manifest.json`, and puts it back when the path is unmounted. It does that without asking when the file already holds exactly what would be mounted; otherwise it asks, or in a non-interactive run stops before changing anything unless `--force` or `--skip-conflicts` is given. When git tracks a file in the way, csaw says so before the choice is made: its exclude entry does nothing for a tracked path, so a copy mounted over one shows in `git status` as changed for as long as it is mounted. An original stays aside while its path is mounted, so replacing a mount never asks again and never puts a mounted copy in the original's place. Restoring an original removes it from the stash, and only what the manifest records is ever restored. An original comes back with the permissions it had (`mode` in `manifest.json`). When mounting over a file that csaw placed from another source and nobody has changed, that file is replaced and nothing is set aside. In symlink mode a link at a mounted path is csaw's only when it points at the source file csaw recorded; any other link there is yours and is treated like any file in the way. On a disk that does not tell upper case from lower (the usual macOS and Windows disks), csaw refuses to mount two files whose paths differ only by case, and an original comes back under the spelling it had (`name` in `manifest.json`).
- **Kept edits.** A mounted copy you changed is never deleted: unmount, and a mount that replaces it, move it to `.csaw-stash/modified/<path>`. So is a plain file found where csaw placed a link in symlink mode, which is what an editor leaves when it saves by writing a new file. A copy already kept under that name is not overwritten: the next one is `<path>.1`, then `<path>.2`, unless a kept copy already holds the same bytes.
- **Interrupted runs.** csaw writes its record of a file to `.csaw-stash/mount-state.json` before it writes the file, and takes a path out of that record before it puts the original back there. A mount or unmount stopped at any point can be run again and ends in the same place: no file of yours is taken for csaw's. A record written ahead of its file is marked `pending` until the file is there. The next command that changes the mount settles each one first: a path that holds exactly what csaw was about to write is csaw's; a path that holds anything else is yours, and its record is dropped; an empty path keeps its record so the mount can be finished. For hooks, a hooks file that holds none of the hooks on record counts as the empty path: the record stays, `csaw check` shows the hooks as missing, and `csaw update` puts them in, so an update stopped between taking the old hooks out and putting the new ones in is finished by running it again. Such a record no longer says csaw made the file, and the file is not hidden from git. One case cannot be told apart: a file you put at such a path yourself, with exactly the bytes csaw would have written, is taken for csaw's copy and removed on unmount. The same bytes are still in the source. Merged hooks follow the same order, and the line that hides a path from git is taken out of `.git/info/exclude` while csaw still has the path on record, so no line outlives its file. `csaw update` saves what it refreshed when it fails part-way, and takes a copy that already holds its source's content as refreshed, so a second run finishes the first; `csaw unpin` saves its progress the same way. On unmount, a copy that differs from csaw's record but holds exactly what its source file holds is removed, not kept as an edit. An original that is still in place after a stopped mount, with its copy or record already in the stash, is recognised as the original: the next mount does not keep it as an edit, and unmount leaves it where it is and drops the copy. A stopped csaw can leave a temporary file beside the file it was writing, named `.<name>.csaw-tmp-<pid>-<random>`. The next csaw command that writes that file, unmounts that path, or settles a record a stopped mount made ahead for that path, removes it once the process that made it has ended; until then git shows it. This is about csaw being stopped (Ctrl-C, a closed terminal, a kill, an error part-way); csaw does not force its writes to the disk, so the order is not guaranteed across a power cut or a system crash. Before it removes anything, `csaw unmount` checks that every hooks file it has to edit still parses, and `csaw use` and `csaw sync` check that the new mount can be placed; when a check fails, nothing is changed. The check sees links and names csaw will not write to. It does not see a folder that cannot be written: a `csaw use` or `csaw sync` that fails for such a reason while placing files has already removed the mount that was there, says so, and keeps on record what it placed. Run the same command again once the cause is fixed, or `csaw unmount`. An original found set aside with nothing mounted at its path goes back on the next `csaw unmount`. When something csaw did not place is in the way, the original stays in the stash and `csaw unmount` says so.
- **Compatibility.** The lock format, the audit finding IDs, and the JSON of `status`, `check`, and `audit` only grow: a later csaw adds fields and findings, and does not rename one or give it another meaning. A lock an earlier csaw wrote still loads, and a field a later csaw added is ignored by one that predates it. A lock in a later format (a higher `version`) is refused with a message that says to upgrade: `use`, `mount`, `update`, `sync`, `pin`, `unpin`, `status`, `check`, and `audit` all stop, so csaw neither mounts beside such a lock nor writes over it. `csaw unmount` still works and leaves the lock as it is. A key in `.csaw/policy.yml` that this csaw does not know is reported as `policy.unknown_key`, a warning that `--strict` fails on, so a policy written for a later csaw is not silently weaker on an earlier one. A source's `csaw.yml` is read the same way: a field this csaw does not know is ignored with a warning.
- **One command at a time.** Commands that change what is mounted (`use`, `mount`, `sync`, `update`, `unmount`, `pin`, `unpin`, `show`, `hide`, and `mcp sync` when it writes) take turns within one repository. Linked worktrees are included, because they share one exclude file. A command that finds another at work says it is waiting, and goes on when the other has finished; after five minutes it stops with an error, having changed nothing. Commands that only read (`status`, `check`, `audit`, `inspect`, `diff`) never wait. The lock is the operating system's, on a file named `csaw.lock` beside git's `info/exclude`. The file is removed when the command ends. A csaw that is killed lets go of the lock at that moment and leaves the file behind, empty; the next command takes it and removes it. So a stopped command never keeps the next one out, and there is nothing to clean up by hand. A command keeps the lock while it waits for your answer to a question. The lock is for one machine: where a file system cannot lock (some network shares), csaw runs without one.
- **What csaw has no record of.** A file in `.csaw-stash/` that `manifest.json` does not list is never restored, deleted, or overwritten; `csaw unmount` reports it. One kind is removed: a copy with exactly the bytes of the project's file at the same path, which a stopped run leaves and which has nothing to add. Empty folders and csaw's own temporary files in the stash are removed with it. The top-level names `manifest.json`, `mount-state.json`, `pins.json`, and `modified/` are csaw's own there, so a project file at one of those paths cannot be set aside and the mount stops with an error. If `.csaw-stash/` is deleted by hand, csaw no longer knows which files it placed and leaves them where they are.
- **Tracked paths.** `info/exclude` has no effect on a path git already tracks. csaw mounts over one all the same, reports it when it mounts, and lists it in `csaw status` and as `files[].tracked_by_git`.
- **Displaced links.** When the file csaw moves aside to mount over is a symlink, it records what the link points at in `.csaw-stash/manifest.json` (`link_target`) and copies nothing; unmount makes the link again.
- **Export output.** `csaw export` writes only inside `--out`. When the folder already exists, a folder in it that is a link out of it (`plugins`, `.claude-plugin`, one plugin's folder) is refused, and a link where a file goes is replaced, not written through.
- **Vendored links.** A link in a vendored repository is copied as the file it points at when that file is in the same repository, and left out otherwise. `csaw vendor sync` lists what it left out.
- **What a lock records about a source.** A remote source, or your own clone registered by path, is recorded by its origin URL and commit. Credentials in a URL are left out: an HTTPS URL loses its user part, any other URL its password. A directory that is not a git repository, or that is a folder inside a larger repository, is recorded by name only, because there is no URL and commit that describe it.
- **Credentials.** csaw runs the user's own `git` and has no credentials of its own. `csaw source add`, a vendor declaration, and a lock are each refused when a URL holds a password (`scheme://name:password@host/...`); the refusal does not repeat the URL. A config written by an earlier csaw that holds one is still loaded, with a warning on every command. An HTTPS URL with a name and no password is kept in `~/.csaw/config.yml` as typed, since csaw cannot tell a token from a name there; it is left out of the lock, of `csaw inspect --source`, and of the message for a source registered under the lock's name for another repository. When git's failure says the host refused it (no user name or password to read, authentication failed, access denied, a public key refused, HTTP 401 or 403, or a repository the host says it cannot find), `csaw source add`, `csaw pull`, and `csaw sync` add a line that names the URL to check with `git ls-remote`.
- **Repositories.** Wherever csaw compares source URLs (the lock, `required_sources`, `allowed_sources`, sync), it compares host and path: scheme, user, port, and a trailing `.git` are ignored.
- **Mode.** `--mode`, else `mount_mode` from config, else `copy`.
- **Conflicts between sources.** A protected file wins. Otherwise the higher priority wins. Equal priorities, or two sources protecting the same path, are errors.
- **Patterns.** A plain path matches that file or everything under that directory. `*` and `**` are globs. Mount and unmount patterns may be prefixed with a source name (`team/rules/**`). Profile patterns are relative to their own source.
- **Experimental.** Any path with a folder named `experimental` is skipped unless included explicitly.
- **Skill names.** Lowercase letters, digits, and single hyphens, at most 64 characters, matching the frontmatter `name` if set. Other skills are skipped at mount and export, and reported by audit.
- **Profile names.** `<source>/<profile>`, or `<profile>` alone when only one source defines it.

### How sync resolves sources

For each source the lock names, `csaw sync` does the first of these that applies:

| Situation on this machine | What sync does |
|---|---|
| Not registered, and the lock has a URL | Asks (or takes `--yes`), then registers the source and clones it. Without consent it prints the `csaw source add` command and stops. |
| Not registered, and the lock has no URL | Stops: the source was a directory on another machine. |
| Registered for a different repository | Stops and names both repositories. |
| A local directory | Reads it as it is and never moves it. |
| The lock follows a ref this machine's source doesn't track | Sets a project pin to that ref, at the locked commit, in a worktree for this project. |
| Checkout is at the locked commit, with no uncommitted changes | Reads the checkout. |
| Checkout is behind the locked commit on the branch it tracks, and that branch has the commit on the remote | Fast-forwards the checkout to the locked commit: the move `git pull` would make, stopped at that commit. |
| Checkout is ahead, has diverged, has uncommitted changes, or sits on another ref (a tag, another branch) | Leaves the checkout alone and reads the locked commit from a temporary checkout beside it. In symlink mode a checkout at another commit is an error, because links point into the checkout. |

Before any of that, sync checks the lock itself and stops if it holds a value csaw will not act on: a source name that is not a plain name, a `ref_resolved` that is not a full commit id, a URL or ref that begins with a dash, a URL that runs a command instead of naming a repository (`ext::...`), a password in a URL, a path that leaves its directory, or a source no file comes from. Nothing is fetched for such a lock, and `csaw audit` reports it as `lock.invalid`.

Sync then plans the mount from those files and compares it with the lock entry by entry. Any missing file or different hash stops it before the project is touched, and so does a file the lock has at a path this csaw would not put it: that lock was written by a csaw that lays files out differently, and sync says where this one places the file and to mount again with the newer version. In a linked git worktree with no lock, sync mounts what the main checkout has mounted instead, after checking that git does not track the main checkout's `.csaw-stash/` on the branch it has checked out.
