# csaw guide

Task-by-task instructions. Start with the [README quickstart](../README.md#quickstart) if you haven't mounted anything yet. For exact flags and file formats, see the [reference](reference.md).

- [Concepts](#concepts)
- [Create a source](#create-a-source)
- [Write profiles](#write-profiles)
- [Mount into a project](#mount-into-a-project)
- [Keep mounted files current](#keep-mounted-files-current)
- [Change a source and share it](#change-a-source-and-share-it)
- [Layer several sources](#layer-several-sources)
- [Pin a source version](#pin-a-source-version)
- [Lockfile](#lockfile)
- [Audit a project](#audit-a-project)
- [Hooks](#hooks)
- [MCP servers](#mcp-servers)
- [Bring in an external catalog safely](#bring-in-an-external-catalog-safely)
- [Publish a source as a plugin](#publish-a-source-as-a-plugin)
- [Symlink mode](#symlink-mode)
- [Troubleshooting](#troubleshooting)

## Concepts

- **Source.** A git repo or local directory of AI context. You register sources once per machine; they are listed in `~/.csaw/config.yml`. Remote sources are cloned to `~/.csaw/sources/<name>`.
- **Profile.** A named selection of files in a source's `csaw.yml`. You refer to it as `<source>/<profile>`, or as just `<profile>` when the name is unique.
- **Project.** Any git repo you mount into. csaw finds it from the current directory.
- **Mount.** The files csaw placed in a project. They are recorded in `.csaw-stash/mount-state.json` and summarized in `.csaw/lock.yml`.
- **Tools.** The agents csaw writes for: `claude` (Claude Code) and `codex` (Codex).

## Create a source

```bash
csaw init ~/ai-config                       # starter: AGENTS.md, two skills, a default profile
csaw init ~/team-config --preset team-go    # curated starter; list them with --list-presets
cd ~/code/my-app && csaw init ~/ai-config --adopt   # import the AI files this project already has
```

`csaw init` creates the directory, runs `git init`, and commits the starter files. It never overwrites existing files. Inside a directory that is already a git repository, it leaves committing to you.

`--adopt` copies files from the current project into the new source and writes a profile for them. It picks up `AGENTS.md`, `CLAUDE.md`, skills from `.claude/skills/` and `.agents/skills/`, rules from `.claude/rules/`, agents from `.claude/agents/`, and MCP files such as `.mcp.json`.

Register a source you didn't create with `init`:

```bash
csaw source add personal ~/ai-config                 # local directory, used in place
csaw source add team gh:acme/ai-team                 # GitHub shorthand; also gl: and bb:
csaw source add team gh:acme/ai-team#v1.2.0          # track a branch, tag, or commit
csaw source add team git@example.com:acme/ai-team.git --priority 50
```

A source is laid out like this. Every directory is optional:

```
ai-config/
├── csaw.yml                  profiles (and protected files, vendors)
├── .csawignore               paths never to mount
├── AGENTS.md                 instructions
├── CLAUDE.md                 optional; replaces the generated bridge
├── rules/*.md                always-on rules
├── agents/*.md               subagent definitions
├── skills/<name>/SKILL.md    skills, with any references/, scripts/, assets/
├── hooks/hooks.json          hook declarations, plus hooks/scripts/
├── mcp/claude-code.json      MCP servers for Claude Code
├── mcp/codex.toml            MCP servers for Codex
└── ignore/<tool>             ignore files for other tools (cursor, aider, ...)
```

Skill directory names must be lowercase letters, digits, and single hyphens, and must match the `name` in the skill's frontmatter. Claude Code and Codex skip skills that break this rule, so csaw doesn't mount them and prints why.

## Write profiles

```yaml
# csaw.yml
backend:
  description: Go backend work
  include:
    - AGENTS.md
    - rules/**
    - skills/code-review/**
  exclude:
    - rules/frontend-*.md

frontend:
  extends: backend
  include:
    - skills/react-testing/**
```

- `include` and `exclude` are paths relative to the source. A plain path matches that file or everything under that directory. `*` and `**` work as globs.
- `extends` takes one profile name or a list. Use `<source>/<profile>` to extend a profile in another source.
- Every profile needs `include` or `extends`.
- The starter `default` profile doesn't include `hooks/**`, `mcp/**`, or `ignore/**`. Add them to mount those kinds.

Two ways to keep work in progress out of mounts:

- **`experimental/` folders.** Any path containing a folder named `experimental` is skipped unless you pass `--include-experimental` or set `includeExperimental: true` on the profile. When a skill is ready, `csaw promote <source>/skills/experimental/<name>` moves it to `skills/<name>`.
- **`.csawignore`.** One pattern per line, matched against paths in the source; lines starting with `#` are comments. Matching files are skipped unless you pass `--include-ignored` or set `includeIgnored: true`.

Preview a profile with `csaw profile show <source>/<profile>`; list them all with `csaw profile list`.

## Mount into a project

Tell csaw which tools to write for, once per machine:

```bash
csaw config set tools claude,codex
```

csaw also writes for any tool whose folder, `.claude/` or `.codex/`, already exists in the project, even one you didn't list. When no tool is configured or detected, an interactive run asks. A non-interactive run puts skills in the shared `.agents/skills/` folder and skips everything tool-specific (no `CLAUDE.md`, rules, agents, or hooks), so set your tools first. Override per mount with `--tools claude`.

```bash
csaw use team/backend                    # replace the current mount with this profile
csaw use team/backend --keep             # add to the current mount instead
csaw use team/backend --kind skills      # only some kinds
csaw mount paths 'team/rules/**'         # mount arbitrary paths, without a profile
csaw mount                               # pick a profile interactively
```

Where files land:

| Source path | Claude Code | Codex |
|---|---|---|
| `AGENTS.md` | `CLAUDE.md`, generated to import `AGENTS.md` | `AGENTS.md` |
| `rules/*.md` | `.claude/rules/` | none; put Codex rules in `AGENTS.md` |
| `agents/*.md` | `.claude/agents/` | none |
| `skills/<name>/` | `.claude/skills/<name>/` | `.agents/skills/<name>/` |
| `hooks/hooks.json` | merged into `.claude/settings.local.json` | merged into `.codex/hooks.json` |
| `hooks/scripts/*` | `.claude/hooks/scripts/` | `.codex/hooks/scripts/` |
| `mcp/claude-code.json` | `.mcp.json` | none; see [MCP servers](#mcp-servers) |

Codex has no folder for rules or agents. If Claude Code isn't among your tools, csaw skips `rules/` and `agents/` files and prints how many it skipped. Put anything Codex must follow in `AGENTS.md`.

**If a file already exists** where csaw wants to write, an interactive run asks what to do. A non-interactive run stops unless you pass `--force` or `--skip-conflicts`. `--force` moves the original into `.csaw-stash/` and restores it on unmount. `--skip-conflicts` leaves the existing file alone.

**Git.** Each mounted path is added to `.git/info/exclude` under a `# csaw-managed` marker, so git ignores it. Run `csaw show <path>` to let git see a file, for example to commit it; `csaw hide <path>` reverses that.

**Unmounting.** `csaw unmount` removes everything; `csaw unmount .claude/rules` removes only matching paths. Files you edited after mounting are moved to `.csaw-stash/modified/` rather than deleted. Displaced originals are restored. `csaw mount --restore` brings back the last mount.

## Keep mounted files current

Mounted files are copies, so they don't change when the source does. csaw notices and tells you.

```bash
csaw pull            # update remote sources (local sources need nothing)
csaw check           # list what is stale, edited, or missing
csaw update          # refresh stale and missing files; never touches your edits
csaw diff AGENTS.md  # see how a mounted file differs from its source
```

| `csaw check` says | Meaning | What to do |
|---|---|---|
| `stale` | The source changed; your copy is untouched | `csaw update` |
| `modified-locally` | You edited the copy | Keep it, or delete it and run `csaw update` |
| `stale-and-modified` | Both changed | Review with `csaw diff`; delete the copy and `csaw update` to take the source version |
| `missing-file` | The copy was deleted | `csaw update` |
| `protected-content-drift` | A protected file was edited | Delete it and `csaw update` |
| `hooks-missing` | A hook csaw merged was removed | `csaw update` |

`csaw update` refreshes files that are already mounted. If the profile now includes new files, or a file was removed from the source, run `csaw use <profile>` again. `csaw status` gives the summary, including uncommitted edits in your source checkouts.

## Change a source and share it

Edit context in the source, not in the project: edits to mounted copies stay local to that project.

- **Local source:** edit files in its directory. Projects see the change as `stale`; run `csaw update` in each.
- **Remote source:** `csaw source clone team ~/src/ai-team` makes a working copy and switches the source to it. You can also edit the checkout under `~/.csaw/sources/team` directly.

```bash
csaw push team -m "Tighten Go error-handling rule"   # commit and push the source
```

With no source named, `csaw push` pushes the one source that has changes.

To make your own variant of someone else's file, copy it into a source you own:

```bash
csaw fork team/rules/go.md --into personal
```

Give `personal` a higher priority than `team` and your copy wins. Protected files can't be forked. Set a default with `csaw config set default_fork_target personal`.

## Layer several sources

```bash
csaw source add company gh:acme/ai-company --priority 100
csaw source add team    gh:acme/ai-team    --priority 50
csaw source add personal ~/ai-config       --priority 10
```

When two sources provide the same file, the higher priority wins. Equal priorities are an error that names the file.

**Protected files** can't be overridden by any other source, whatever its priority. A source declares them in its `csaw.yml`:

```yaml
csaw:
  protected:
    - AGENTS.md
    - rules/security.md
```

csaw records a protected file's hash at mount time, and `csaw check` and `csaw audit` report it if the copy is edited. Two sources protecting the same path is an error.

**Composing profiles across sources.** A profile in your personal source can build on the team's:

```yaml
# personal/csaw.yml
work:
  extends:
    - team/backend
  include:
    - skills/debugging/**
```

`csaw use personal/work` mounts the team's backend set plus your debugging skill. Sources that cut across the org chart, such as a client or an on-call rotation, work the same way: add them with a priority and extend or mount them where they apply.

## Pin a source version

```bash
csaw pin team@v1.2.0     # branch, tag, or commit; this project only
csaw use team/backend    # remount to pick up the pinned files
csaw unpin team          # back to the default branch; mounted files are refreshed
```

Pinning applies to remote sources and uses a separate git worktree per project, so other projects are unaffected. To pin a source everywhere, add it with `#ref`, as in `gh:acme/ai-team#v1.2.0`.

## Lockfile

`csaw use`, `csaw mount`, and `csaw update` write `.csaw/lock.yml` whenever they change the mount: the commit each source was at and the hash of every file csaw placed.

Until you commit it, the lock is private like the mounted files: git doesn't see it, and `csaw unmount` deletes it. To pin a project's AI context, commit it. The `-f` is needed because csaw hid the file:

```bash
git add -f .csaw/lock.yml && git commit -m "Pin AI context"
```

Once git tracks the lock, csaw stops hiding it, keeps it current, and leaves it in place on unmount, so changes to it show up in review. With a committed lock:

- `csaw use team/backend --frozen` refuses to mount anything that differs from the lock, and names each difference;
- `csaw audit` reports `lock.match` or `lock.mismatch`;
- `require_lock: true` in `.csaw/policy.yml` makes a missing lock an error.

The lock records each source's name, remote URL, and commit, but not a local source's path. A committed lock works on any machine that registers sources under the same names.

## Audit a project

A project can declare what AI context it requires and forbids:

```bash
csaw audit --init      # writes .csaw/policy.yml; commit it
csaw audit             # check the current mount against it
csaw audit --strict    # fail on warnings too
csaw audit --json      # machine-readable report
```

```yaml
# .csaw/policy.yml
required_sources:
  - name: client-acme
    url: git@example.com:acme/ai-context.git
    ref: main
blocked_sources: [other-client-*]
required_kinds: [instructions]
blocked_kinds: [mcp]
blocked_paths: [".claude/agents/**"]
require_lock: false
```

Audit checks the context that is mounted on this machine, so run it where the work happens, for example before starting on a client repo. It also reports unhealthy mounts and skills that break the naming rules. It is a check, not enforcement: it can't stop an agent from reading a file. Finding IDs and the JSON format are listed in [audit-json.md](reference/audit-json.md).

## Hooks

Put hook declarations in `hooks/hooks.json`, in the format Claude Code and Codex share, and the scripts they call in `hooks/scripts/`:

```json
{
  "hooks": {
    "PreToolUse": [
      { "matcher": "Bash", "hooks": [{ "type": "command", "command": "scripts/guard.sh --strict" }] }
    ]
  }
}
```

Include `hooks/**` in the profile. On mount, csaw:

- merges these entries into `.claude/settings.local.json` and `.codex/hooks.json`, leaving your own entries untouched;
- copies the scripts to `.claude/hooks/scripts/` and `.codex/hooks/scripts/`;
- rewrites commands that start with `scripts/` to point at the copied scripts for each tool.

Events or hook types a tool doesn't support are skipped, with a note. Codex supports fewer events than Claude Code and only `command` and `mcp_tool` hooks. Unmount removes only the entries csaw added. Codex asks you to trust each new or changed hook once, and loads project hooks only in trusted projects.

## MCP servers

**Claude Code** reads `.mcp.json`. Put that file's content in `mcp/claude-code.json`, include `mcp/**` in the profile, and it is mounted like any other file.

**Codex** keeps MCP servers in `.codex/config.toml`, alongside your own settings, so csaw merges entries into it rather than replacing the file. Put `[mcp_servers.<name>]` tables in `mcp/codex.toml`, then:

```bash
csaw mcp sync codex --from team            # preview
csaw mcp sync codex --from team --apply    # write a marked section at the end of the file
csaw mcp sync codex --remove               # remove that section
```

`csaw mcp sync` runs separately from `csaw use` and `unmount`. It refuses literal secrets in token, key, or password fields; reference environment variables instead. Codex reads a project's `.codex/config.toml` only in trusted projects.

## Bring in an external catalog safely

`csaw vendor` copies an outside repo, such as a skills collection, into your source for review. Nothing under `vendor/` is ever mounted until you promote it. Run these commands inside the source directory:

```bash
csaw vendor add community gh:example/skills --include "skills/**"
csaw vendor sync community      # fetch into vendor/community/, pinned and hashed
csaw vendor audit               # findings and drift
csaw vendor promote community/skills/pdf/SKILL.md --into skills/pdf/SKILL.md
```

Every sync checks the fetched files for things a reviewer should look at: invisible or right-to-left characters, `allowed-tools` grants and embedded hooks in skills, inline shell commands in markdown, executables outside `scripts/`, symlinks, and binaries in skills. `promote` refuses a flagged file until you pass `--force`. To add a real scanner, `csaw config set scanner "<command> {dir}"`; if it exits non-zero, `promote` refuses files from that vendor. `csaw vendor audit --no-network` skips the upstream check.

## Publish a source as a plugin

Claude Code and Codex can install plugins themselves. `csaw export` turns a source or profile into one:

```bash
csaw export plugin team/backend --format claude-code --out dist/team-backend
csaw export marketplace team --out dist/team-marketplace      # one plugin per profile
csaw export plugin team --format agent-plugins --out dist/team-agent   # Codex and ChatGPT
```

Register the marketplace with `claude plugin marketplace add dist/team-marketplace`, then `claude plugin install team-backend@team`.

| Format | Carries |
|---|---|
| `claude-code` | skills, agents, hooks, `.mcp.json` |
| `agent-plugins` | skills, `mcp.json` (built from `mcp/codex.toml`, or else `mcp/claude-code.json`) |

Rules and `AGENTS.md` aren't plugin components in either format; keep mounting them with csaw. Everything left out is listed when you export. Versions default to `0.0.0+<commit>` of the source; pass `--version` to set your own.

## Symlink mode

By default csaw copies files. Symlink mode links each mounted file to the source instead, so edits flow both ways instantly:

```bash
csaw config set mount_mode symlink     # always
csaw use team/backend --mode symlink   # once
```

The cost: Claude Code doesn't load a rule file that links outside the project, and on Windows symlinks need Developer Mode, without which csaw falls back to hardlinks. Edits to a linked file change the source checkout; `csaw status` lists them so you can `csaw push` or `csaw fork`.

## Troubleshooting

| Problem | Fix |
|---|---|
| `no sources configured` | `csaw source add <name> <path-or-url>` |
| `conflict requires interaction` | Rerun with `--force` (stash the existing file) or `--skip-conflicts` |
| `ambiguous mount selection` | Two sources provide the same file at the same priority; change one with `csaw source remove` and `csaw source add ... --priority` |
| Claude Code ignores the instructions | Check that `claude` is in `csaw config get tools` and that `CLAUDE.md` was mounted (`csaw inspect`) |
| A skill wasn't mounted | Its folder name breaks the naming rule or doesn't match its frontmatter `name`; the mount output says which |
| `csaw init` warns that it couldn't commit | git has no name and email set; set them with `git config --global user.name` and `user.email`, then commit the source |
| Rules or agents weren't mounted | No tool in use reads them; Codex has no folder for either. Add `claude` with `csaw config set tools claude,codex` |
| `csaw check` keeps reporting an edited file | `csaw update` never overwrites edits; delete the copy and run `csaw update` |
