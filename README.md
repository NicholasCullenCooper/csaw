# csaw

**AI context as a dependency: sourced from git, mounted per project, locked, and audited.**

[![CI](https://github.com/NicholasCullenCooper/csaw/actions/workflows/ci.yml/badge.svg)](https://github.com/NicholasCullenCooper/csaw/actions)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](https://opensource.org/licenses/MIT)
[![Version](https://img.shields.io/github/v/release/NicholasCullenCooper/csaw?include_prereleases&label=version)](https://github.com/NicholasCullenCooper/csaw/releases)
[![PyPI](https://img.shields.io/pypi/v/csaw)](https://pypi.org/project/csaw/)

The instructions, rules, skills, subagents, hooks, and MCP servers that **Claude Code** and **Codex** read decide what those agents do in your code. csaw treats them the way you treat any other dependency. They live in git repositories you control, called **sources**. `csaw use` copies the ones a project needs into the places each tool reads them, hides them from the project's git, and records exactly what it mounted in a lockfile. `csaw unmount` puts the project back as it was.

## What it's for

| | You run | You get |
|---|---|---|
| **On your own** | `csaw use <profile>` | The same context in every repository you work in, including ones you don't own, with none of it committed there. |
| **With a team** | `csaw sync` | Commit the lockfile. Every teammate, every git worktree, and CI mount the same files from the same source commits, and a change to the team's context arrives as a reviewable diff. |
| **Under policy** | `csaw audit` | The project says which repositories and kinds of context it allows. One command proves what is mounted, and CI can check the lockfile with no access to the sources. |

If your context belongs to one repository and is safe to commit there, commit it and skip csaw. csaw is for context that crosses a repository boundary: shared by many projects, owned by someone other than the project, or too private to commit.

## Install

```bash
uv tool install csaw                                  # or: pipx install csaw
brew install --cask NicholasCullenCooper/tap/csaw     # macOS, Linux
go install github.com/NicholasCullenCooper/csaw/cmd/csaw@latest
```

Upgrading from v0.10.0? A project it mounted keeps working. [Coming from v0.10.0](docs/guide.md#coming-from-v0100) says what is different: copies in place of links, a lockfile, and two tools, Claude Code and Codex.

On Windows: `scoop bucket add csaw https://github.com/NicholasCullenCooper/scoop-bucket`, then `scoop install csaw`.

On macOS, a Homebrew install will not run until you remove the mark Homebrew puts on downloaded files, because csaw's binaries are not notarized by Apple. Run this once after installing and again after each upgrade:

```bash
xattr -d com.apple.quarantine "$(brew --prefix)/bin/csaw"
```

If macOS has already shown a dialog saying it could not verify csaw, close it without moving csaw to the Trash: csaw will not start while the dialog is open.

From v0.11.0 on, every archive on the releases page comes with an SBOM and a signed record of the build that made it. `gh attestation verify <archive> --repo NicholasCullenCooper/csaw` checks one; [SECURITY.md](SECURITY.md#checking-a-download) says what that covers.

## Quickstart

**1. Create a source.** `csaw init` scaffolds a git repository with starter files and makes the first commit. When it asks whether to register the source, say yes; otherwise run `csaw source add ai-config ~/ai-config`.

```bash
csaw init ~/ai-config
```

If a project already has an `AGENTS.md` or a `.claude/` folder, run `csaw init ~/ai-config --adopt` inside it to start the source from those files.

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
├── .claude/skills/find-skills/SKILL.md
├── .agents/skills/code-review/SKILL.md     ← Codex
├── .agents/skills/commit-message/SKILL.md
├── .agents/skills/find-skills/SKILL.md
└── .csaw/lock.yml                          ← what was mounted, from which commit, with which hashes
```

Open Claude Code or Codex in `my-app` and they pick these up. `git status` lists none of these files.

A repository you don't own usually commits an `AGENTS.md` of its own. csaw stops there and changes nothing until you choose. `csaw use ai-config/default --skip-conflicts` keeps the project's instructions and mounts your skills, rules, and agents around them, and git has nothing to show. `--force` mounts your file over theirs until `csaw unmount` puts theirs back; git tracks that file, so it shows as changed in the meantime. See [In a repository you don't own](docs/guide.md#in-a-repository-you-dont-own).

**4. Take it back out.**

```bash
csaw unmount
```

Every file csaw placed is removed, including the lockfile unless you committed it. Files you edited after mounting are moved to `.csaw-stash/modified/` instead of being deleted, and files that were in the way come back.

## Share it with your team

Put the source somewhere your team can fetch it, mount from that remote, and commit the lockfile:

```bash
csaw source add team git@example.com:acme/ai-team.git
csaw use team/backend
git add -f .csaw/lock.yml && git commit -m "Pin AI context"
```

A teammate, or a CI job, then needs one command after cloning the project:

```bash
csaw sync
```

`csaw sync` reads the lock, offers to register and clone any source it names that this machine doesn't have, and mounts the locked files from the locked commits, for the tools the lock names. It verifies every file against the lock's hashes and never rewrites the lock. If the team's source has moved on since, the project still gets what it committed to. A private source needs nothing extra: csaw runs your own git, so whatever lets `git clone` reach the repository lets csaw, and csaw keeps no credentials.

Moving forward is a separate, visible step: `csaw pull && csaw update` refreshes the files and rewrites the lock, and that change goes through review like any other dependency bump. See [Share a project's context with a team](docs/guide.md#share-a-projects-context-with-a-team).

## Put it under policy

```bash
csaw audit --init      # writes .csaw/policy.yml with no rules set; fill it in and commit it
```

```yaml
# .csaw/policy.yml
allowed_sources:            # the only repositories context may come from
  - example.com/acme/*
blocked_kinds: [mcp]        # nobody mounts MCP servers into this repository
required_kinds: [instructions]
require_lock: true          # a committed lock that the mount matches
max_context_tokens: 20000   # a cap on how much the mount asks an agent to read
```

```bash
csaw audit                  # on a workstation: is what's mounted healthy, locked, and allowed?
csaw audit --lock --strict  # in CI: is the committed lock allowed? needs no sources and no network
csaw audit --lock --strict --policy <file>   # in CI: against a policy the pull request can't edit
```

`csaw sync` refuses a lock the project's own policy forbids, so a pull request can't quietly point the team at another repository. A pull request can change the policy as well as the lock, so put the policy file under review, and have CI pass `--policy` the base branch's copy or one your organization keeps. Audit is a check, not a sandbox: it tells you what context is in place, and it can't stop an agent from reading a file. See [Audit a project](docs/guide.md#audit-a-project) and [What csaw protects](docs/guide.md#what-csaw-protects).

An organization can hold every project to one policy no project can loosen (`/etc/csaw/policy.yml`, or the file `CSAW_ORG_POLICY` names), and a pipeline can hold a project to the exact lock that was approved: `csaw lock digest` prints one value for everything the lock mounts, and `csaw audit --lock --expect-digest <value>` and `csaw sync --expect-digest <value>` refuse any other.

## Agents and pipelines

csaw is made to be run by a program as well as by you.

```bash
csaw use team/backend --dry-run --json   # the plan as one JSON document; nothing changes
csaw find deploy staging                 # search every source for a skill, offline
csaw which code-review --json            # the source, commit, and hash of a mounted skill
csaw propose                             # an edit to a mounted file becomes a branch on its source
csaw hook install                        # sync to the lock at the start of every Claude Code and Codex session
```

- **One JSON document, and no questions.** Every command takes `--json`. Every command that changes something takes `--dry-run` and gives a result with a stable error code. Where csaw would ask a person, a run with nobody there stops, changes nothing, and says which flag gives each answer.
- **Exit statuses that mean something.** 1 could not do it, 2 wrong command line, 3 needs a decision, 4 a check found something.
- **No network needed at the far end.** `csaw bundle` packs a lock and the files it needs into one file; `csaw sync --from` mounts from it and `csaw verify` checks the result, with no source and no fetch.
- **Skills held to rules.** `csaw lint` passes or fails every skill in a source, and `csaw export --check` tells a pipeline when a published plugin is behind its source.

See [Let an agent use csaw](docs/guide.md#let-an-agent-use-csaw) and [Use csaw in CI and scripts](docs/guide.md#use-csaw-in-ci-and-scripts).

## How it works

```
source (a git repo you control)            project (any git repo)
  csaw.yml         ← profiles
  AGENTS.md        ──────────────────────▶  AGENTS.md  +  generated CLAUDE.md
  rules/**/*.md    ──────────────────────▶  .claude/rules/   (folders kept)
  agents/**/*.md   ──────────────────────▶  .claude/agents/  (folders kept)
  skills/<name>/   ──────────────────────▶  .claude/skills/<name>/  and  .agents/skills/<name>/
  hooks/hooks.json ── merged into ───────▶  .claude/settings.local.json  and  .codex/hooks.json
  mcp/claude-code.json ──────────────────▶  .mcp.json
                                            .csaw/lock.yml   ← sources, commits, tools, file hashes
```

- **Sources** are git repositories or local directories, registered once per machine. Layer several, such as company, team, and personal, with priorities and protected files. A source marked personal goes over a team's files on your machine and stays out of the lock the team shares.
- **Profiles** in a source's `csaw.yml` name which files to mount. Mount one with `csaw use <source>/<profile>`.
- **Projection** puts each file where each tool looks for it. Claude Code reads `CLAUDE.md` in preference to `AGENTS.md`, so csaw generates a `CLAUDE.md` that imports it, as Claude Code's own docs recommend, and both tools get the same text.
- **Copies tracked by hash.** Mounted files are plain copies listed in `.git/info/exclude`, so git ignores them. The hashes tell csaw when a source has a newer version (`csaw update` takes it) and when you edited a copy (csaw never overwrites your edit).
- **The lock** records each source's URL and commit, the tools written for, and every file's hash. Private until you commit it; once committed, it is what `csaw sync` reproduces and what `csaw audit` checks against.
- **One command at a time.** Commands that change a mount take turns within a repository, its worktrees included, so agents that each work in their own worktree can run `csaw sync` at the same moment.

## Everyday commands

| Command | What it does |
|---|---|
| `csaw use <source>/<profile>` | Mount a profile, replacing whatever was mounted before |
| `csaw sync` | Mount exactly what the project's lock describes |
| `csaw unmount` | Remove what csaw mounted and restore displaced files |
| `csaw status` | What's mounted, from where, whether it matches the lock, and about how many tokens it asks an agent to read |
| `csaw report` | Write one HTML page that shows all of it, and open it: the verdict, what changed in the lock, the context budget, where each file comes from, each rule of the policy, the audit's findings, every file, and what is not mounted |
| `csaw check` | List files that are missing, edited, or behind their source |
| `csaw pull`, then `csaw update` | Fetch source changes, then refresh the mounted copies and the lock |
| `csaw diff <path>` | Compare a mounted file with its source |
| `csaw audit` | Check the mount, or with `--lock` the lockfile, against `.csaw/policy.yml` |
| `csaw find <words>` | Search what your sources offer, mounted or not |
| `csaw propose` | Send an edit made to a mounted file back to its source as a branch |
| `csaw lock diff` | Say in words what a change to the lock does |

`csaw --help` lists every command, grouped by what you're doing.

## Documentation

- [Guide](docs/guide.md): every task, step by step, including teams, CI, agents, git worktrees, layering sources, pinning, audit, hooks, MCP, vendoring, and publishing plugins.
- [Reference](docs/reference.md): every command and flag, every file csaw reads or writes, where each kind of file lands, and the JSON, error codes, and exit statuses a script can rely on.
- [Audit JSON](docs/reference/audit-json.md): the machine-readable audit contract.

## Compared with plugin marketplaces and package managers

Claude Code and Codex plugin marketplaces, skills.sh, and APM install *published packages* for one person on one machine. csaw composes context that you and your organization own across several git repositories, with priority, protected files, per-project pins, a lockfile a team can reproduce, and a policy a project can enforce in review. It works alongside those channels: `csaw export` publishes a source as a Claude Code or Agent Plugins plugin, and `csaw vendor` brings an external catalog in for review before any of it is mounted.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) and [ARCHITECTURE.md](ARCHITECTURE.md).

## Security

What you can rely on, each point covered by tests:

- **It comes back out.** `csaw unmount` removes what csaw placed and restores what was in the way. A copy you edited is kept, not deleted.
- **The same lock gives the same files.** `csaw sync` checks every file against the hash in the lock, and the lock for a given source is the same bytes on Linux, macOS, and Windows.
- **It stays where you pointed it.** csaw writes inside the project, source, or output folder it is working in. A link, or a path in a lock or a source someone else wrote, can't lead it out.
- **Nothing leaves your machine through it.** No telemetry, no update check, no account. The binary has no HTTP client: your own `git` does the fetching with your credentials, and csaw keeps none.
- **It can be stopped, and run from many places.** A mount or unmount that is stopped part-way is finished by running it again. Commands in one repository take turns, so agents in separate worktrees can run csaw at the same moment.
- **A project can say no.** `.csaw/policy.yml` names the repositories and kinds of context a project allows. `csaw sync` refuses a lock that breaks it, and CI checks the lock with no access to the sources.
- **Nothing is decided while you are away.** A run with nobody to answer never registers a source or moves a file of yours unless the flag for it is on the command line, and the session-start hook mounts only from sources you registered yourself.

[SECURITY.md](SECURITY.md) has the full list, what csaw leaves to you, and how to report a vulnerability.

## License

MIT
