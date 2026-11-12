# csaw

Keep your AI coding context in git repos you own, and mount it into any project for **Claude Code** and **Codex**.

[![CI](https://github.com/NicholasCullenCooper/csaw/actions/workflows/ci.yml/badge.svg)](https://github.com/NicholasCullenCooper/csaw/actions)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](https://opensource.org/licenses/MIT)
[![Version](https://img.shields.io/github/v/release/NicholasCullenCooper/csaw?include_prereleases&label=version)](https://github.com/NicholasCullenCooper/csaw/releases)
[![PyPI](https://img.shields.io/pypi/v/csaw)](https://pypi.org/project/csaw/)

Instructions, rules, skills, subagents, hooks, and MCP servers live in a **source**: a plain git repo or directory. `csaw use` copies the files you pick into a project, in the places Claude Code and Codex read them, and hides them from the project's git. `csaw unmount` takes them back out and restores anything they displaced.

## Is it for you?

csaw helps when AI context has to cross a repo boundary:

- the same rules and skills should apply in many repos;
- context comes from several owners (company, team, you, a client) and some of it must not be overridden;
- personal or client context must never be committed to someone else's repo;
- you want one copy of your context for both Claude Code and Codex.

If your context belongs to one repo and is safe to commit there, commit it and skip csaw.

## Install

```bash
uv tool install csaw                                  # or: pipx install csaw
brew install --cask NicholasCullenCooper/tap/csaw     # macOS, Linux
go install github.com/NicholasCullenCooper/csaw/cmd/csaw@latest
```

On Windows: `scoop bucket add csaw https://github.com/NicholasCullenCooper/scoop-bucket`, then `scoop install csaw`. If macOS reports that it cannot verify a Homebrew install, run `xattr -d com.apple.quarantine "$(which csaw)"`.

## Quickstart

**1. Create a source** and commit it. When `csaw init` asks whether to register the source, say yes; otherwise run `csaw source add ai-config ~/ai-config`.

```bash
csaw init ~/ai-config
cd ~/ai-config && git add -A && git commit -m "Initial AI config"
```

**2. Tell csaw which tools you use.** This is saved once per machine.

```bash
csaw config set tools claude,codex
```

**3. Mount into a project.**

```bash
cd ~/code/my-app
csaw use ai-config/default
```

```
my-app/
├── AGENTS.md                               ← Codex reads this
├── CLAUDE.md                               ← generated: "@AGENTS.md", so Claude Code reads the same text
├── .claude/skills/code-review/SKILL.md     ← Claude Code
├── .claude/skills/commit-message/SKILL.md
├── .agents/skills/code-review/SKILL.md     ← Codex
├── .agents/skills/commit-message/SKILL.md
└── .csaw/lock.yml                          ← record of what was mounted
```

Open Claude Code or Codex in `my-app` and they pick these up. `git status` doesn't list any of the mounted files. It does show `.csaw/`, which holds the [lockfile](docs/guide.md#lockfile): commit it to pin this project's context, or hide it with `csaw hide .csaw/lock.yml`.

**4. Take it back out.**

```bash
csaw unmount
```

Every file csaw placed is removed, except files you edited after mounting, which are moved to `.csaw-stash/modified/` instead of being deleted. The lockfile stays.

## How it works

```
source (a git repo you own)                project (any git repo)
  csaw.yml         ← profiles
  AGENTS.md        ──────────────────────▶  AGENTS.md  +  generated CLAUDE.md
  rules/*.md       ──────────────────────▶  .claude/rules/
  agents/*.md      ──────────────────────▶  .claude/agents/
  skills/<name>/   ──────────────────────▶  .claude/skills/<name>/  and  .agents/skills/<name>/
  hooks/hooks.json ── merged into ───────▶  .claude/settings.local.json  and  .codex/hooks.json
  mcp/claude-code.json ──────────────────▶  .mcp.json
```

- **Sources** are git repos or local directories, added once per machine. You can layer several, such as company, team, and personal, with priorities and protected files.
- **Profiles** in a source's `csaw.yml` name which files to mount. You mount one with `csaw use <source>/<profile>`.
- **Projection** puts each file where each tool looks for it. Claude Code doesn't read `AGENTS.md`, so csaw generates a `CLAUDE.md` that imports it.
- **Copies tracked by hash.** Mounted files are plain copies listed in `.git/info/exclude`, so git ignores them. csaw records each file's hash, which tells it when the source changed (`csaw update` refreshes the copy) and when you edited the copy (csaw never overwrites your edit).

## Everyday commands

| Command | What it does |
|---|---|
| `csaw use <source>/<profile>` | Mount a profile, replacing whatever was mounted before |
| `csaw unmount` | Remove what csaw mounted and restore displaced files |
| `csaw status` | Show what's mounted, what has drifted, and uncommitted edits in sources |
| `csaw check` | List stale, edited, or missing files |
| `csaw pull`, then `csaw update` | Fetch source changes, then refresh the mounted copies |
| `csaw diff <path>` | Compare a mounted file with its source |
| `csaw profile list` | List the profiles available across your sources |
| `csaw audit` | Check the mount against the project's `.csaw/policy.yml` |

## Documentation

- [Guide](docs/guide.md): every task, step by step, including layering sources, pinning, audit, hooks, MCP, vendoring, and publishing plugins.
- [Reference](docs/reference.md): every command and flag, every file csaw reads or writes, and where each kind of file lands.
- [Audit JSON](docs/reference/audit-json.md): the machine-readable audit contract.

## Compared with plugin marketplaces and package managers

Claude Code and Codex plugin marketplaces, skills.sh, and APM install *published packages*. csaw composes context that you and your organization own across several git repos, with priority, protected files, per-project pins, a lockfile, and a local audit. It works alongside those channels: `csaw export` publishes a source as a Claude Code or Agent Plugins plugin, and `csaw vendor` brings an external catalog in for review before any of it is mounted.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and [ARCHITECTURE.md](ARCHITECTURE.md).

## License

MIT
