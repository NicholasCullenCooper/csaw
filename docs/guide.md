# csaw guide

Task-by-task instructions. Start with the [README quickstart](../README.md#quickstart) if you haven't mounted anything yet. For exact flags and file formats, see the [reference](reference.md).

- [Concepts](#concepts)
- [Create a source](#create-a-source)
- [Write profiles](#write-profiles)
- [Mount into a project](#mount-into-a-project)
- [Keep mounted files current](#keep-mounted-files-current)
- [See a project's context as a page](#see-a-projects-context-as-a-page)
- [Change a source and share it](#change-a-source-and-share-it)
- [Layer several sources](#layer-several-sources)
- [Pin a source version](#pin-a-source-version)
- [Lockfile](#lockfile)
- [Share a project's context with a team](#share-a-projects-context-with-a-team)
- [Use csaw in CI and scripts](#use-csaw-in-ci-and-scripts)
- [Git worktrees](#git-worktrees)
- [Audit a project](#audit-a-project)
- [Hooks](#hooks)
- [MCP servers](#mcp-servers)
- [Bring in an external catalog safely](#bring-in-an-external-catalog-safely)
- [Publish a source as a plugin](#publish-a-source-as-a-plugin)
- [Symlink mode](#symlink-mode)
- [What csaw protects](#what-csaw-protects)
- [Coming from v0.10.0](#coming-from-v0100)
- [Troubleshooting](#troubleshooting)

## Concepts

- **Source.** A git repo or local directory of AI context. You register sources once per machine; they are listed in `~/.csaw/config.yml`. Remote sources are cloned to `~/.csaw/sources/<name>`.
- **Profile.** A named selection of files in a source's `csaw.yml`. You refer to it as `<source>/<profile>`, or as just `<profile>` when the name is unique.
- **Project.** Any git repo you mount into. csaw finds it from the current directory.
- **Mount.** The files csaw placed in a project, recorded in `.csaw-stash/mount-state.json` along with the source commit each came from.
- **Lock.** `.csaw/lock.yml`: the sources, commits, tools, and file hashes of the mount. It is private until you commit it. Once committed, it is what the project uses: `csaw sync` reproduces it and `csaw audit` checks against it.
- **Policy.** `.csaw/policy.yml`: the context this project requires, allows, and forbids.
- **Tools.** The agents csaw writes for: `claude` (Claude Code) and `codex` (Codex).

## Create a source

```bash
csaw init ~/ai-config                       # starter: AGENTS.md, three skills, a default profile
csaw init ~/team-config --preset team-go    # curated starter; list them with --list-presets
cd ~/code/my-app && csaw init ~/ai-config --adopt   # import the AI files this project already has
```

`csaw init` creates the directory, runs `git init`, and commits the starter files. It never overwrites existing files, and it commits none but its own: what the folder already held stays out of the commit until you add it. Inside a directory that is already a git repository, it leaves committing to you. A source is a repository of its own, apart from the projects that mount it, so `csaw init` with no folder named runs only in an empty folder; in a project, or a folder of documents, it stops and says how to name one.

`--adopt` copies files from the current project into the new source and writes a profile for them. It picks up `AGENTS.md`, `CLAUDE.md`, skills from `.claude/skills/` and `.agents/skills/`, rules from `.claude/rules/` and agents from `.claude/agents/` with the folders below them, and MCP files such as `.mcp.json`. The source then holds your files and not the starter ones, and a script that was executable stays executable. A file the directory already has is never replaced: csaw lists the project files it left out for that reason. A `csaw.yml` already in the directory is kept, and csaw tells you to add the adopted paths to it. A file that is a link to something outside the project is left out and named in a warning, because a source is meant to be shared; copy it in yourself if it belongs there. When the project keeps the same file under two tools' folders (`.claude/skills/review/` and `.agents/skills/review/`) and the two differ, the source has one place for it: csaw adopts one copy and names the other in a warning, so you can compare them.

### Move a project's own files into a source

A project that already commits its `AGENTS.md` or `.claude/` folder can hand them to a source, so other projects and teammates get the same files from one place.

```bash
cd ~/code/my-app
csaw init ~/ai-config --adopt             # copy the project's AI files into a new source
csaw source add ai-config ~/ai-config
git rm -r AGENTS.md .claude/skills        # the project's copies; the source holds them now
csaw use ai-config/default                # the same files, mounted from the source
git add -f .csaw/lock.yml
git commit -m "Take AI context from ai-config"
```

For a team, push the source somewhere your teammates can fetch it and register it by that URL before `csaw use`; see [Share a project's context with a team](#share-a-projects-context-with-a-team).

You can skip the `git rm` and try it first. The files in the way hold exactly what the source holds, so `csaw use` mounts over them without asking, and `csaw unmount` puts them back. While git still tracks them, csaw can't hide them: git shows a change whenever the source's copy differs from the commit, and csaw says so when it mounts.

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

Skill directory names must be lowercase letters, digits, and single hyphens, and must match the `name` in the skill's frontmatter. That is the Agent Skills format, and csaw holds a source to it: it doesn't mount a skill that breaks the rule, and prints why. The tools are looser, and not alike. Put in place by hand, such a skill was listed by both Claude Code 2.1.195 and Codex 0.174.0-alpha.17, and where the folder and the `name` differed, Claude Code listed it under the folder's name and Codex under the `name`. Held to the rule, a skill has one name in both.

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

- **`experimental/` folders.** Any path containing a folder named `experimental` is skipped unless you pass `--include-experimental` or set `includeExperimental: true` on the profile. When a skill is ready, `csaw promote <source>/skills/experimental/<name>` moves it to `skills/<name>`. Give a skill you are trying out a name no stable skill has: `skills/experimental/review` is mounted where `skills/review` is, so a profile that includes experimental files cannot mount both, and says so.
- **`.csawignore`.** One pattern per line, matched against paths in the source; lines starting with `#` are comments. Matching files are skipped unless you pass `--include-ignored` or set `includeIgnored: true`.

Preview a profile with `csaw profile show <source>/<profile>`; list them all with `csaw profile list`.

## Mount into a project

Tell csaw which tools to write for, once per machine:

```bash
csaw config set tools claude,codex
```

csaw also writes for any tool whose folder, `.claude/` or `.codex/`, already exists in the project, even one you didn't list. A folder holding only files csaw mounted doesn't count. When no tool is configured or detected, an interactive run asks. A non-interactive run puts skills in the shared `.agents/skills/` folder and skips everything tool-specific (no `CLAUDE.md`, rules, agents, or hooks), so set your tools first. Override per mount with `--tools claude`.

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
| `rules/**/*.md` | `.claude/rules/`, in the same folders | none; put Codex rules in `AGENTS.md` |
| `agents/**/*.md` | `.claude/agents/`, in the same folders | none |
| `skills/<name>/` | `.claude/skills/<name>/` | `.agents/skills/<name>/` |
| `hooks/hooks.json` | merged into `.claude/settings.local.json` | merged into `.codex/hooks.json` |
| `hooks/scripts/*` | `.claude/hooks/scripts/` | `.codex/hooks/scripts/` |
| `mcp/claude-code.json` | `.mcp.json` | none; see [MCP servers](#mcp-servers) |
| `mcp/codex.toml` | none | merged into `.codex/config.toml` by `csaw mcp sync codex`; see [MCP servers](#mcp-servers) |

Folders below `rules/` and `agents/` are kept: `rules/backend/style.md` lands at `.claude/rules/backend/style.md`, so a source can sort its rules by area and have a `style.md` in each. Claude Code reads both folders through their subfolders.

Codex has no folder for rules or agents. If Claude Code isn't among your tools, csaw skips `rules/` and `agents/` files and prints how many it skipped. Put anything Codex must follow in `AGENTS.md`. Codex reads at most 32 KiB of project instructions unless its `project_doc_max_bytes` is raised, and where an `AGENTS.override.md` sits beside `AGENTS.md` it reads that one instead.

**If a file is already there** where csaw wants to write, and csaw did not put it there, csaw never deletes it:

- When it holds exactly what would be mounted, there is nothing to decide. csaw moves it into `.csaw-stash/` and `csaw unmount` puts it back.
- When it differs, an interactive run asks. A non-interactive run stops before changing anything unless you pass `--force` (move it aside in the same way) or `--skip-conflicts` (leave it and mount the rest).
- Once a file has been moved aside it stays aside for as long as its path is mounted. Running `csaw use` again, or syncing to a newer lock, doesn't ask a second time, and the file that comes back on unmount is always the one the project had before csaw.

**Git.** Each mounted path is added to `.git/info/exclude` under a `# csaw-managed` marker, so git ignores it. The entry names that one path: an `AGENTS.md` mounted at the project root does not hide a `packages/api/AGENTS.md` of your own. Run `csaw show <path>` to let git see a file, for example to commit it; `csaw hide <path>` reverses that. `hide` needs something to hide: a file at the path, or a mount that puts one there.

The exclude file does nothing for a path git already tracks. When csaw mounts over a tracked file, git shows it as changed whenever the mounted copy differs from the commit; csaw says so when it mounts, and `csaw status` lists those paths. In a project that is moving the file into a source, stop tracking it ([Move a project's own files into a source](#move-a-projects-own-files-into-a-source)). In a repository you don't own, see below.

### In a repository you don't own

The project's `AGENTS.md` is usually committed there, and it is the file in the way of yours. A non-interactive `csaw use` stops before changing anything and says that git tracks the file; an interactive one says the same and asks. Keep the project's:

```bash
csaw use me/default --skip-conflicts        # their AGENTS.md stays; the rest of your profile mounts around it
csaw use me/default --kind skills,rules,agents   # the same, by not asking for instructions at all
```

Their instructions stay where they are, your skills, rules, agents, and hooks are mounted beside them, and git has nothing to show. csaw does not write a `CLAUDE.md` there either, and says so: the one it generates only imports `AGENTS.md`, and the `AGENTS.md` is the project's, so Claude Code reads the project as it did before. A policy that requires instructions fails there, as it should: yours are not mounted. The flag is needed each time you run `csaw use` there. A profile of your own that leaves `AGENTS.md` out needs no flag.

What you give up is your own `AGENTS.md` in that repository. Claude Code still reads your `rules/` beside the project's instructions, so put what must follow you there. Codex has no second instructions file inside a project (`AGENTS.override.md` replaces `AGENTS.md`, it doesn't add to it), so instructions of yours that Codex must follow everywhere belong in Codex's own user-level instructions, which csaw doesn't manage.

`--force` is the other choice: your file replaces theirs until `csaw unmount` puts the committed one back. Git tracks that file, so it shows as changed the whole time, and a `git commit -a` would take your instructions into their repository. `csaw status` lists the tracked paths a mount is sitting on.

**Unmounting.** `csaw unmount` removes everything; `csaw unmount .claude/rules` removes only matching paths. Files you edited after mounting are moved to `.csaw-stash/modified/` rather than deleted, and a copy kept there earlier is never overwritten: a later one gets a number (`AGENTS.md.1`). Displaced originals are restored, with their permissions. The kept edits are the one thing csaw leaves in a project: an unmount that leaves nothing mounted names any that are there, and `csaw status` lists them until you move or delete them. `csaw mount --restore` brings back the last mount.

**If a mount, an update, or an unmount is interrupted** (the terminal closed, the machine slept, a folder turned out to be read-only), run the same command again, or `csaw unmount`. csaw records a file before it writes it and forgets a path before it puts your original back there, so a second run finishes the job without taking one of your files for its own or leaving its own behind. The [reference](reference.md#rules) says what this does not cover: a file you make at a path csaw was about to write, with exactly the bytes it would have written, and a power cut.

**If two csaw commands run at the same moment** in one repository (two terminals, or agents in several worktrees), they take turns. The one that has to wait says so and carries on when the other is done.

## Keep mounted files current

Mounted files are copies, so they don't change when the source does. csaw notices and tells you.

```bash
csaw pull            # update remote sources (local sources need nothing)
csaw status          # where the project stands
csaw check           # list what is behind, edited, or missing
csaw update          # refresh stale and missing files; never touches your edits
csaw diff AGENTS.md  # how a mounted file differs from its source (- mounted, + source)
```

| `csaw check` says | Meaning | What to do |
|---|---|---|
| `stale` | The source has a newer version; your copy is untouched | `csaw update` |
| `modified-locally` | You edited the copy | Keep it here; `csaw fork <path> --into <your source>` to keep it as your own variant everywhere; or delete it and run `csaw update` |
| `stale-and-modified` | Both changed | Review with `csaw diff`; delete the copy and `csaw update` to take the source version. If both changed to the same content, `csaw update` clears it |
| `missing-file` | The copy was deleted | `csaw update` |
| `protected-content-drift` | A protected file was edited | Delete it and `csaw update` |
| `hooks-missing` | A hook csaw merged was removed | `csaw update` |
| `missing-source` | The file is no longer in its source, or the source is no longer on this machine | `csaw use <profile>` mounts the profile as it is now, without the file; `csaw unmount <path>` takes out one |

`csaw update` refreshes files that are already mounted and rewrites the lock. It reads each source as this machine has it and fetches nothing, so `csaw pull` comes first; with nothing to refresh, it says the files are up to date with the sources as this machine has them. Merged hooks count as files here: when the source's `hooks/hooks.json` changes, the tool's hooks file is `stale` and `csaw update` merges the new hooks. It adds nothing and takes nothing out. When a source has a new file that the mounted profile covers, `csaw update` names it and gives the command that mounts it, `csaw use <profile>`; a file that is gone from its source is listed as `missing-source` with the same command. A file you left out when you mounted (`--exclude`, `--skip-conflicts`, `csaw unmount <path>`) is not called new.

**With a committed lock, a newer version in the source is not a fault.** The lock says which version the project uses, so when the mount matches it, `csaw check` lists such files as `newer in source` and still exits zero, and `csaw audit` reports them inside `mount.healthy`. Taking the newer version is a decision someone makes with `csaw update`, and it shows up as a change to the lock. Without a committed lock nothing says which version is wanted, so `csaw check` reports `stale` and exits non-zero.

**`csaw update` only moves forward.** It copies from the source's checkout on this machine, which is newer than the mount only when it holds the commit the mount came from. After `csaw sync` to a lock that is ahead of a checkout with commits of your own, it does not: `csaw sync` reads the locked commit beside that checkout and leaves the checkout where it is. `csaw status` then says the checkout `does not include` the mounted commit, `csaw check` lists the files as differing from the checkout rather than `newer in source`, and `csaw update` refuses, because copying from that checkout would put older files back and move the lock to it. `csaw pull <source>` brings the checkout up to date, and `csaw update` goes forward from there. A commit that is on no remote (one you amended away in your own source) is not held against the checkout, and neither is a pinned source, whose ref the project chose.

`csaw status` gives the summary: sources, what is mounted and for which tools, how the mount relates to the lock, the commit the files came from next to where each source's checkout is now, and uncommitted edits in your source checkouts. Its `context` line says about how many tokens the mount asks an agent to read, and how many of those at the start of every session; see [Lockfile](#lockfile).

**Sync when a session starts.** In a project with a committed lock, someone has to run `csaw sync` after each `git pull` that moves the lock. A hook in your own tool settings does it for you:

```bash
csaw hook install     # one SessionStart hook for Claude Code and one for Codex
csaw hook status
csaw hook remove
```

The hook goes in your settings, not in any project: `~/.claude/settings.json` and `~/.codex/hooks.json`. It runs `csaw hook session-start --tool claude` (`--tool codex` in Codex's), which is `csaw sync` with nobody there to answer. It mounts what the project's lock describes, from sources you have already registered. Where it can't, it leaves the project as it is and prints one line, which the tool puts in front of the agent: the lock names a source this machine has not registered, or a file of yours is in the way. Registering a source means trusting it, and that stays your decision, so run `csaw sync` yourself once in such a project. The hook never stops a session from starting, and in a project with no lock it does nothing and says nothing.

A session the hook mounts files in has already started. That is the first session after a clone, and after a pull that moves the lock; every other session starts in sync, and the hook says nothing. Claude Code reads a project's instructions and looks for its skills before the hook has finished, so for Claude Code the hook gives that session what it started without:

- **The instructions.** The text of the instruction file it just wrote (`AGENTS.md`, or the project's own `CLAUDE.md`) goes into the agent's context with the hook's line. Claude Code keeps 10,000 characters of what a hook adds, so where line and text come to more than 9,000 bytes the text is left out and the agent is told to read the file.
- **The skills.** The hook asks Claude Code to look for skills again, and the ones it just mounted are there for the first prompt.
- **Not the rules.** Claude Code loads `.claude/rules` only as a session starts. Where the hook wrote rule files, it tells the agent to tell you that a new session will have them.

This was tried on Claude Code 2.1.195, run with `-p`: a session started in a fresh clone had the instructions and the skill, and not the rule. For Codex the hook prints its line in plain words, which also tells the agent to read `AGENTS.md` now and that a new session loads the rest. What Codex does with a file written as a session starts has not been tried.

Codex runs a hook only after you have reviewed it: start Codex and run `/hooks` once after installing. `csaw hook install` adds its one hook and writes the rest of your settings file back as it stands, and `csaw hook remove` gives back the file there was. If a dotfile manager owns those settings files, `csaw hook install --dry-run` prints each tool's hook for you to add to the managed copy. Keep the `--tool` it names: without it Claude Code gets the plain line, and the first session after a clone starts without the project's instructions and skills.

## See a project's context as a page

`csaw status`, `csaw audit`, and `csaw find` each answer one question in text. `csaw report` puts their answers on one page and opens it in your browser:

```bash
csaw report                      # write the page and open it
csaw report --out context.html   # write it where you say
csaw report --no-open            # write it and leave the browser alone
csaw report --compare origin/main   # count the lock's changes from main, to review a pull request
```

The page reads from the top down:

1. **The verdict.** Whether the mount matches the lock, the lock's digest, the tools and profiles, and how many files are fine, behind, edited, missing, or broken. A count is a link to those files.
2. **What changed in the lock.** What `csaw lock diff` says, drawn: the sources that moved and the commits they moved between, the files that came, went, or changed, the context before and after, and the lock's digest before and after. It counts from the last commit, so it shows what you have not committed yet; `--compare <revision>` counts from a branch, a tag, or a commit instead. When nothing changed, or there is nothing to compare with, it says which.
3. **The context budget.** About how many tokens the mount asks an agent to read, how many of those at the start of every session, a bar split by kind of file, and the limit where a policy sets `max_context_tokens` or `max_always_tokens`.
4. **Where it comes from.** A drawing from each source, with its commit, through the kinds of file, to the tools that read them. A band is as thick as its tokens. Point at a source, a kind, or a tool to follow it; click a source or a kind to list its files.
5. **Policy.** Each rule the project is held to, from its own `.csaw/policy.yml` and from each organization policy: what the rule says, which policy set it, and whether the project meets it. A rule that is not met links to its finding. Where both set a limit, the tighter one is marked as the limit in force. A project with no policy is shown what one can say and the command that starts one.
6. **Findings.** What `csaw audit` found, errors first, each with the command that fixes it where there is one and a button that copies it.
7. **Files.** Every mounted file with its source, kind, size, and state. Search by any of them, filter, sort by a column, and open a file for its hash, its path in the source, the commit, and how it is mounted.
8. **Not mounted here.** What your registered sources hold that this project does not mount, skills first, each with its description, its size, and the command that mounts it.

The page is one file that loads nothing, so it reads the same offline, as an artifact of a CI run, or sent to a teammate. It does not say where things are on your machine: the project appears by its folder's name, and a path on your machine by a stand-in such as `~` or `<a local folder>`. It does show the names of your sources, their URLs and commits, the paths of the mounted files, the rules of your policies, and the descriptions of skills you have not mounted, so send it where you would send the lock.

`csaw report` reads the project and changes nothing in it. Without `--out` the page goes under `~/.csaw/reports/`, one file for each project, written over on each run. The browser is opened only when a person is at a terminal: in CI, in an agent's shell, or with `--json`, the page is written and the command says where. In a pipeline, write it and keep it with the run:

```yaml
- run: csaw report --no-open --out context.html
# then upload context.html with your CI system's artifact step
```

For a pull request, count from the branch it will merge into, so whoever reviews it sees what it does to the context without reading the lock's hashes:

```yaml
- run: csaw report --no-open --compare origin/main --out context.html
```

The checkout has to hold that branch: a shallow clone of the pull request alone does not, and then `--compare` stops with a usage error, as `csaw lock diff origin/main` would.

The page follows your system's light or dark setting, prints on paper in light, and works by keyboard and with scripts turned off; the script adds the search, the filters, and the copy buttons. It is for reading. A script that wants the numbers should read `csaw status --json` and `csaw audit --json`; what is inside the page can change from one release to the next.

## Change a source and share it

Edit context in the source, not in the project: edits to mounted copies stay local to that project.

- **Local source:** edit files in its directory. Projects see the change as `stale`; run `csaw update` in each.
- **Remote source:** `csaw source clone team ~/src/ai-team` makes a working copy and switches the source to it. You can also edit the checkout under `~/.csaw/sources/team` directly. `source clone` removes that checkout, so it stops if the checkout holds a commit you have not pushed, an edit you have not committed, or a stash; afterwards run `csaw use` again in each project that mounts the source.

```bash
csaw push team -m "Tighten Go error-handling rule"   # commit and push the source
```

With no source named, `csaw push` pushes the one source that has changes. If the remote refuses the push because a teammate pushed first, your change is not lost: it is a commit in the checkout. `csaw pull team` gives the command that puts it on top of theirs, and `csaw push team` then sends it.

To make your own variant of someone else's file, copy it into a source you own:

```bash
csaw fork team/rules/go.md --into personal      # the team's version
csaw fork .claude/rules/go.md --into personal   # the copy mounted here, with your edits
```

Give `personal` a higher priority than `team` and your copy wins. `csaw fork` never writes over a file your source already has: when the two differ it stops and names the file to compare and remove. Protected files can't be forked, and neither can a file that is a link out of its source. Set a default with `csaw config set default_fork_target personal`.

**Send an edit back from a project.** An agent following a skill sometimes finds the skill wrong and fixes its mounted copy, and so do you. That edit stays in the one project. `csaw propose` puts it where the source's owners can review it:

```bash
csaw check                                   # lists the edited copies
csaw propose --dry-run                       # what would be sent, and where
csaw propose                                 # every edited copy
csaw propose .claude/skills/code-review -m "Say which tests to run"
```

For each source it makes one branch, at the commit your copies were mounted from, holding one commit: the edit and nothing else. It pushes that branch to the source's remote and prints its name; open a pull request for it where the source is hosted. csaw does not open one, because it makes no connection of its own. Your checkout of the source is not touched, and the project keeps its edited copy. Once the edit is merged, `csaw pull` and `csaw update` bring the project back in line with the source. Proposing the same edit again finds the same branch, so it is safe to repeat after a push that failed. `--no-push` makes the branch on this machine and sends nothing.

**Hold a source's skills to rules.** `csaw lint` checks every skill in a source. An error is something a tool, or csaw at mount time, would refuse: a folder name that doesn't match the skill's `name`, no description, MCP server configuration inside a skill. A warning is something that makes a skill hard for an agent to follow: no numbered steps, no exact command, no way to check the result, nothing about what to do when a step fails, a body too long to be worth its context. Run it in the source's repository, and in its CI:

```bash
csaw lint            # the source in this folder; exits 4 on an error
csaw lint --strict   # warnings fail too
csaw lint --rules    # the rules
```

The rules are listed in the [reference](reference.md#lint-rules). MCP servers belong in the source's `mcp/` folder, where a policy can block them by kind and a reviewer can see them; a skill that carries its own is an error.

## Layer several sources

```bash
csaw source add company gh:acme/ai-company --priority 100
csaw source add team    gh:acme/ai-team    --priority 50
csaw source add personal ~/ai-config       --priority 10
```

When two sources provide the same file, the higher priority wins, and the mount says so: the path, the source whose file was mounted, and the sources whose file was left out. Equal priorities are an error that names the file. `csaw find` shows what every source offers before you mount anything.

**Protected files** can't be overridden by any other source, whatever its priority. A source declares them in its `csaw.yml`:

```yaml
csaw:
  protected:
    - AGENTS.md
    - rules/security.md
```

The list goes under the `csaw:` key. Written at the top of the file, `protected:` is a profile of that name and protects nothing; csaw warns when it sees one.

csaw records a protected file's hash at mount time, and `csaw check` and `csaw audit` report it if the copy is edited. Two sources protecting the same path is an error.

**Composing profiles across sources.** A profile in a source of your own can build on the team's:

```yaml
# personal/csaw.yml
work:
  extends:
    - team/backend
  include:
    - skills/debugging/**
```

`csaw use personal/work` mounts the team's backend set plus your debugging skill. Sources that cut across the org chart, such as a client or an on-call rotation, work the same way: add them with a priority and extend or mount them where they apply.

Registered as above, `personal` is a source like the others, and its files are written into the project's lock. To keep your own context out of a lock a team shares, register the source with `--personal` instead: see [A layer of your own over the team's](#a-layer-of-your-own-over-the-teams).

## Pin a source version

```bash
csaw pin team@v1.2.0     # branch, tag, or commit; this project only
csaw use team/backend    # mount the pinned files; until then what is mounted stays as it was
csaw unpin team          # back to the default branch; mounted files and merged hooks are refreshed
```

Pinning applies to remote sources and uses a separate git worktree per project, so other projects are unaffected. To pin a source everywhere, add it with `#ref`, as in `gh:acme/ai-team#v1.2.0`.

The lock records the pin (`ref_requested`) and the commit it resolved to. `csaw sync` on another machine sets up the same pin at the same commit, so a project pinned to a tag stays on that tag for everyone.

A pin decides where the next mount reads from. `csaw pin` under a mount changes no file; it says how many files were taken before the pin, and `csaw status` shows the source as `team@v1.2.0` with the command that mounts the pinned files.

`csaw unpin` moves what is mounted from the pinned version to the default checkout, and only that: files and hooks mounted before the pin stay as they are. It adds nothing, so when the default branch has files the pinned version did not, it names them and the `csaw use` that mounts them. It needs the default checkout to have every file that is mounted from the pin. When one is missing there it stops before changing anything and names the file; unmount, unpin, and mount again.

## Lockfile

csaw rewrites `.csaw/lock.yml` whenever it changes the mount, through `use`, `mount`, `update`, or a partial `unmount`. It records:

- each source's name, its remote URL, and the commit the mounted files came from, plus the branch or tag when the project pins the source;
- the tools the files were written for, and the profile that was mounted;
- every file csaw placed: its project path, the source file it came from, and its hash.

It doesn't record where a source sits on your disk. A local source that is a git checkout with a remote is recorded by that remote's URL; a plain directory is recorded by name only.

It also records which csaw wrote it and the size of each file. From the sizes csaw works out the **context budget**: about how many tokens the mount asks an agent to read, by one fixed rule, a token for every four bytes. That is not what a model's tokenizer would count. It is the same number on every machine and in every release, which is what lets a policy set a limit on it. `csaw status` shows it, with the part read at the start of every session (instructions and rules; skills and agents are read when they are used).

Two commands read a lock and change nothing:

```bash
csaw lock diff origin/main   # what this branch's change to the lock does, in words
csaw lock digest             # one value that stands for everything the lock mounts
```

`csaw lock diff` is for reviewing a change to the lock. Where `git diff` shows hashes, it names the sources that move and the commits they move between, the files that come, go, and change, and how much the context grows. `csaw report --compare origin/main` shows the same on [a page](#see-a-projects-context-as-a-page). The digest changes only when what is mounted changes, so it is the value to write down when a lock is approved; [Use csaw in CI and scripts](#use-csaw-in-ci-and-scripts) shows how a project is held to it.

Until you commit it, the lock is private like the mounted files: git doesn't see it, and `csaw unmount` deletes it. It is still useful on your own: `csaw audit` compares the mount against it, and `csaw use <profile> --frozen` refuses to mount anything that differs from it and names each difference.

Committing it is how a project says "this is the AI context we use". The next section covers that.

## Share a project's context with a team

A committed lock works the way a package manager's lockfile does: one person changes it, everyone else syncs to it.

**Set it up once.** The source has to be somewhere your teammates can fetch it, and the mount has to come from there.

```bash
csaw source add team git@example.com:acme/ai-team.git
csaw use team/backend
git add -f .csaw/lock.yml && git commit -m "Pin AI context"
```

The `-f` is needed because csaw hid the file. Once git tracks the lock, csaw stops hiding it, keeps it current, and leaves it in place on unmount. From then on the lock also fixes the project's tool list: `csaw use` writes for the tools the lock names rather than each person's `tools` setting, so two teammates don't rewrite it back and forth. Pass `--tools` to change the list on purpose.

Whenever csaw writes a lock that git tracks, it warns about anything that would stop a teammate from reproducing it: a source with no remote URL, a source checkout with uncommitted changes, or a commit that hasn't been pushed.

**Everyone else syncs.**

```bash
git clone git@example.com:acme/my-app.git && cd my-app
csaw sync
```

`csaw sync` mounts exactly what the lock describes:

- **Sources.** A source the lock names that this machine doesn't have is registered and cloned from the lock's URL, after asking; `--yes` answers for you. If that name is already registered for a different repository, sync stops and says which.
- **Commits.** The files come from the commits in the lock. A source checkout that is behind is fast-forwarded to the locked commit. A checkout that is ahead of the lock, or has local changes, is left alone and the locked commit is read beside it, so your other projects are unaffected.
- **Tools.** The lock's tool list is used, so everyone gets the same files.
- **Verification.** Every file is checked against the lock's hash before anything in the project changes. If the lock can't be reproduced, sync changes nothing and says why.
- **Your files.** Copies you edited are kept under `.csaw-stash/modified/`. A file csaw didn't place that is in the way and differs from the locked one stops sync; `--force` moves it aside and unmount brings it back. One that already matches the lock is moved aside without asking.
- **The lock.** Never rewritten by sync.

Run it as often as you like. When the mount already matches, it says so and does nothing.

**Move forward on purpose.** New source content reaches a project only when someone asks for it:

```bash
csaw pull                              # fetch the sources
csaw update                            # refresh the mounted files and rewrite the lock
git commit -am "Update AI context"     # the lock change goes through review
```

Teammates get it with `git pull` and `csaw sync`. To pick up files that were added to a profile, or to switch profiles, run `csaw use <profile>`, which also rewrites the lock.

**When two branches change the lock.** Git cannot merge two locks that both moved, and leaves both versions in `.csaw/lock.yml` between its conflict markers. Every csaw command that reads the lock then stops and says so, and none writes a new lock over it; `csaw unmount` still works. Take one side whole, then mount it:

```bash
git checkout --theirs .csaw/lock.yml   # or --ours
git add .csaw/lock.yml
csaw sync
```

If the other side's change is still wanted (a newer source, a file added to the profile), make it again with `csaw update` or `csaw use <profile>` and commit the lock.

`csaw status` shows where you stand on its `lock` line:

| `lock` line | Meaning | What to do |
|---|---|---|
| `committed · matches the mount` | You have what the project uses | Nothing |
| `committed · not mounted` | You haven't synced | `csaw sync` |
| `committed · differs from the mount` | The lock changed under you (after a `git pull`), or you mounted something else | `csaw sync` to get the lock's context; `csaw update` or `csaw use` if your mount is the one to keep |
| `private (not committed) · ...` | The lock is yours alone | Commit it to share it |

When a `drift` line follows saying files are `newer in source`, the project is where its lock says and the source has moved on.

**Local sources and a shared lock.** A source that is a plain directory with no git remote can't be fetched by anyone else, and csaw warns when you commit a lock that uses one. A teammate can sync to such a lock only if they have registered a directory of their own under the same name: csaw reads that directory as it is, never moves it, and checks every file against the lock.

**Your own context beside the team's.** Mount it from a source registered with `--personal`. Its files stay out of the lock, so the committed lock does not change and `csaw sync` leaves them where they are: see [A layer of your own over the team's](#a-layer-of-your-own-over-the-teams). A source not marked personal is part of the lock like any other: mounting it with `--keep` rewrites `.csaw/lock.yml` in your working tree, and csaw warns that teammates cannot fetch it.

**Private repositories.** csaw runs your own `git` for every clone and fetch, and has no credentials of its own. If `git ls-remote <url>` works in your shell, csaw can use that source: an SSH key, a credential helper, or your git host's command-line tool all do. When the host refuses git, csaw repeats git's message and names the URL to try.

Keep passwords and tokens out of URLs. `csaw source add` refuses a URL that holds one (`https://name:token@...`), because it would be saved in `~/.csaw/config.yml` in plain text; a vendor declaration is refused the same way, and a lock never carries one. A name alone, as in `https://alice@example.com/acme/ai-team.git`, is kept in your config as you typed it and left out of the lock and of what csaw prints.

## A layer of your own over the team's

A team's lock describes what everyone gets. Context that is yours alone (a debugging skill, a rule you like, your own wording of one of the team's rules) goes in a source you mark personal:

```bash
csaw source add me ~/ai-config --personal
csaw use me/extras --keep      # in a project that is synced to its lock
```

Files from a personal source are mounted like any others and hidden from git. What differs:

- **They are never in a lock.** The project's lock stays exactly as the team committed it, `git status` stays clean, and `csaw sync` on a teammate's machine gives them the team's context and nothing of yours. With only personal files mounted, csaw writes no lock.
- **They go over the other sources' files.** Where your source has a file for a path the team's also has, yours is the one in the project, whatever the two priorities are, and the mount says so. The lock goes on describing the team's file, and unmounting yours brings the team's back: `csaw unmount 'me/**'`.
- **Except where the team says no.** A file a source lists under `protected:` is not replaced: the mount leaves yours out and says why. A tool's hooks file holds one source's hooks at a time, so your source's hooks give way to another source's and never take them out.
- **`csaw sync` leaves them alone.** Sync, and the session-start hook, which is a sync, replace what the lock describes and do not touch your files, edited or not. After a `git pull` that moves the lock, the team's files move and yours stay. `csaw update` refreshes your files from your source like the rest.

`csaw status` has a `personal` line saying how many files are yours and which of them are mounted over a file the lock describes.

To mount both layers in one go, give your source a profile that extends the team's:

```yaml
# ~/ai-config/csaw.yml
work:
  extends: team/backend
  include:
    - rules/**
    - skills/debugging/**
```

`csaw use me/work` mounts the team's backend set with your files over and beside it. `csaw use <profile>` without `--keep` replaces the whole mount, your files included, so after `csaw use team/backend` add yours again with `csaw use me/extras --keep`. A new git worktree is the same: `csaw sync` there mounts the committed lock, and your files are one more command.

**What the team and the company can require.** Two things bound a personal layer. A source protects the files nobody may replace. And a policy applies to everything mounted in the project, whichever source it came from: `blocked_kinds`, `blocked_paths`, and the context budget hold for your files, and where `allowed_sources` is set a personal source is allowed only if the list names it (`local:me` for a plain folder). `csaw audit` on your machine checks all of that and lists what is personal: `personal.mounted` for each personal source, and `personal.covers`, a warning, for the files mounted over one the lock describes. `csaw audit --lock`, which is what CI runs, reads the lock alone, so it gives the same answer for everyone on the team whatever they have added.

An audit checks the machine it runs on. A rule that nobody adds context of their own is `allowed_sources` in the [organization policy](#audit-a-project), and it holds where `csaw audit` is run.

## Use csaw in CI and scripts

Two checks cover most needs.

**Is the committed context allowed?** `csaw audit --lock` reads only `.csaw/lock.yml` and `.csaw/policy.yml`. It needs no sources, no credentials, and no network, so it can run on every pull request:

```yaml
# a CI job, after installing csaw
- run: csaw audit --lock --strict
```

It fails when the lock names a repository the policy doesn't allow, a blocked source, kind, or path, or a wrong URL for a required source, when a required source or kind is absent, and when there is no committed lock to check. With `--strict` it also fails when the project has no `.csaw/policy.yml`, since nothing was checked: `csaw audit --init` writes a starter to edit and commit. That makes a change to `.csaw/lock.yml` safe to review: the diff shows which commit moved, and the check shows the result is still within policy.

The policy is a file in the same repository, so a pull request that adds a source to the lock can also take the rule against it out of the policy, and the check above then passes. Two things close that. Require review of `.csaw/policy.yml` from the people who own it (a code owners rule, where your host has them). And have CI check against a policy the pull request cannot write, with `--policy`, which reads the file you name in place of the project's own:

```yaml
# the policy as the base branch has it
- run: git show origin/main:.csaw/policy.yml > "$RUNNER_TEMP/policy.yml"
- run: csaw audit --lock --strict --policy "$RUNNER_TEMP/policy.yml"
```

The same flag holds every project to one policy kept in a repository your organization owns: check that repository out in the job and name its file.

When the policy sets `require_lock`, the check asks git whether the lock is committed, so run it in a git checkout with git installed. Where it can't ask (a job that downloads the project as an archive, or a container without git) it reports `lock.tracking_unknown` as a warning, which `--strict` treats as a failure.

**Does the context actually mount?** Where a job runs an agent, or you want proof the lock is reproducible, mount it and audit the result:

```bash
csaw sync --yes
csaw audit --strict
```

`--yes` registers and clones the sources the lock names without a prompt. `csaw sync` exits non-zero if it can't reproduce the lock exactly.

The job needs git credentials that can read those repositories. Give them to git, not to csaw. Where the token is in an environment variable, a credential helper hands it over without writing it anywhere (the user name depends on your host):

```bash
git config --global credential.helper '!f() { echo username=x-access-token; echo password=$SOURCE_TOKEN; }; f'
csaw sync --yes
```

The lock records the address its author used. If that is an SSH address (`git@example.com:acme/ai-team.git`) and the job signs in with a token, tell git to reach the host over HTTPS. The lock stays as it is, and the same line serves a teammate who has no SSH key:

```bash
git config --global url.https://example.com/.insteadOf git@example.com:
```

**Is this the lock that was approved?** The lock and the policy are both files a pull request can change. A value kept where a pull request cannot write closes that. `csaw lock digest` prints one value for everything the lock mounts; keep it in a CI variable or an approval record, and hold the project to it:

```bash
csaw lock digest                                                 # when the lock is approved
csaw audit --lock --strict --expect-digest "$APPROVED_DIGEST"    # on every pull request
csaw sync --yes --expect-digest "$APPROVED_DIGEST"               # mounts nothing when it differs
```

The digest changes only when what is mounted changes: a source, a commit, a file, a tool. `csaw lock diff origin/main` says in words what a pull request's change to the lock does, for whoever approves the new value.

**Where the sources can't be reached.** A build with no network, a sandbox an agent runs in, or an image can still get the project's context. Pack it where `csaw sync` works, and carry the file:

```bash
csaw bundle -o context.csawbundle       # the lock, and every source file it needs
csaw sync --from context.csawbundle     # on the other machine: nothing is registered or fetched
csaw verify                             # every file is what the lock says
```

`csaw sync --from` mounts only what the project's own committed lock describes. The bundle has to be for that lock, and each file in it is checked against the lock before the project is touched, so a bundle can't bring in a file the lock doesn't name. The policy holds as for any sync. A bundle is your sources' files in one archive: hand it out as you would the sources.

`csaw verify` needs neither the sources nor the bundle. It reads the lock and the project's files and checks every hash, so it is also the check for an image the context was copied into. `csaw verify --bundle <file>` checks a bundle by itself.

**Reading state from a script.** Every command takes `--json`, and then prints exactly one JSON document and asks no question. `csaw status --json` and `csaw check --json` print the same report: sources, the commit each mounted file came from, every file and what it needs, how the mount relates to the lock, the lock's digest, and the context budget. `csaw audit --json` prints findings with stable IDs. A command that changes something prints a result document: `ok`, what it did, and on failure an `error` with a code that does not change between releases. Each of those commands also takes `--dry-run`, which changes nothing and lists what would be done. Field names, codes, and exit statuses are listed in the [reference](reference.md#scripts-and-agents) and in [audit-json.md](reference/audit-json.md).

| Exit status | Meaning |
|---|---|
| 0 | Done |
| 1 | csaw could not do it |
| 2 | The command line is wrong |
| 3 | csaw stopped where it would have asked a person, and changed nothing. The error names the flag for each answer |
| 4 | A check ran and found something |

| Command | Exits 4 when |
|---|---|
| `csaw check` | A file is edited, missing, or broken, or is behind its source with no committed lock that the mount matches |
| `csaw audit` | Any finding is an error; with `--strict`, any warning too |
| `csaw verify` | A file the lock lists is missing or changed, or the lock is not the one expected |
| `csaw lint` | A skill breaks an error rule; with `--strict`, any rule |
| `csaw export ... --check` | The published plugin is not what the source exports now |
| `csaw sync` | The policy forbids the lock, or the lock is not the one expected. It exits 1 when the lock can't be reproduced, and 3 when it would have to ask before registering a source or moving a file |

## Let an agent use csaw

An agent can run csaw as you do. These are the things that make that safe to leave to it.

**It can look before it acts.** `--dry-run` on any command that changes something lists the steps and changes nothing, and `--json` gives one document to read in place of text.

```bash
csaw use team/backend --dry-run --json
```

**It is never asked a question it can't answer.** Where csaw would ask you, a run with no terminal stops, having changed nothing, with exit status 3 and the question as data: what it is about, and the flag for each answer. So an agent's run does not register a source or move a file of yours out of the way unless the flag that says so is on its command line.

**It can find a skill it doesn't have.** `csaw find` searches everything your sources offer, mounted or not, and fetches nothing:

```bash
csaw find deploy staging --kind skills
csaw mount paths "team/skills/deploy/**" --keep    # the line find prints for a match
```

Each match also gives the path of the skill's file in csaw's checkout, so an agent can read and follow it at once, and mount it if it will be needed again. `csaw init` puts a `find-skills` skill in a new source that tells an agent to do exactly that when it has no skill for a task. To add it to a source you already have, copy `skills/find-skills/` from a fresh `csaw init`.

**You can tell which version of a skill it used.** `csaw which` gives the source, the commit, and the content hash of any mounted file or skill, and reads nothing but csaw's own record:

```bash
csaw which code-review --json
```

Have whatever fires when a skill is used call it (a tool's own hook, your own wrapper) and record the answer, and every use carries the skill's version.

**It can send a fix back.** When an agent corrects a mounted skill while using it, `csaw propose` puts that edit on a branch of the source for its owners to review; see [Change a source and share it](#change-a-source-and-share-it).

**It keeps to the project's lock.** With `csaw hook install`, each session starts by syncing to the lock, from sources you have already registered and no others; see [Keep mounted files current](#keep-mounted-files-current).

## Git worktrees

Each git worktree is its own project directory, so each needs its own mount. csaw works the same in a linked worktree as in the main checkout: mounted files are hidden through the repository's shared exclude file, and mount state stays in the worktree.

```bash
git worktree add ../my-app-feature feature
cd ../my-app-feature
csaw sync
```

- If the project has a committed lock, the worktree has it too, and `csaw sync` mounts it. Files from a [personal source](#a-layer-of-your-own-over-the-teams) are not in a lock: `csaw use <profile> --keep` adds them in the new worktree.
- If it doesn't, `csaw sync` in a linked worktree mounts what the main checkout has mounted, personal files included, so a new worktree gets the same context with one command. This suits agents that work in a fresh worktree per task.

`csaw unmount` in a worktree removes only that worktree's files. You do not have to unmount before `git worktree remove`: git removes the worktree without complaint because the mounted files are ignored, and the next csaw command that changes mounts anywhere in the repository clears the entries that worktree left in the exclude file.

Codex is the exception for hooks: in a linked worktree it reads hook declarations from the main checkout, so hooks mounted only in the worktree do not run there. See [Hooks](#hooks).

Worktrees share one exclude file, so csaw commands that change mounts take turns across all the worktrees of a repository. Agents can run `csaw sync` and `csaw unmount` in many worktrees at once; each waits for the one before it.

## Audit a project

A project can declare what AI context it requires, allows, and forbids:

```bash
csaw audit --init      # writes .csaw/policy.yml with no rules set; fill it in and commit it
csaw audit             # check what is mounted on this machine
csaw audit --lock      # check the lockfile alone; for CI
csaw audit --strict    # fail on warnings too
csaw audit --json      # machine-readable report
```

```yaml
# .csaw/policy.yml
required_sources:
  - name: client-acme
    url: git@example.com:acme/ai-context.git
    ref: main
allowed_sources:
  - example.com/acme/*
  - local:personal
blocked_sources: [other-client-*]
required_kinds: [instructions]
blocked_kinds: [mcp]
blocked_paths: [".claude/agents/**"]
require_lock: true
max_context_tokens: 20000    # everything mounted, by csaw's estimate
max_always_tokens: 4000      # instructions and rules, read at the start of every session
```

| Key | Meaning |
|---|---|
| `required_sources` | Sources that must be mounted. A name alone checks the name. `url` also checks the repository, and `ref` the project pin (`csaw pin <source>@<ref>`). |
| `allowed_sources` | When not empty, the only repositories context may come from. Entries are repository URLs in any form, or `host/path` globs. A source with no remote is matched as `local:<name>`. |
| `blocked_sources` | Source names, or globs over names, that must not be mounted. |
| `required_kinds`, `blocked_kinds` | Kinds that must, or must not, be mounted: `instructions`, `rules`, `agents`, `skills`, `hooks`, `mcp`, `ignore`. |
| `blocked_paths` | Project paths, directories, or globs that must not be mounted. Write them as mounted (`.claude/agents/**`), not as the source has them (`agents/**`); audit warns about one that only matches the second way. Paths are counted from the project root, so one with a leading slash, or one that leads out of the project, is refused: it could match nothing. |
| `require_lock` | The project must have a lock that git tracks and that the mount matches. |
| `max_context_tokens`, `max_always_tokens` | The most context the project may ask an agent to read: in all, and at the start of every session. csaw counts a token for every four bytes, the same on every machine; `csaw status` shows where a project stands. |

Repositories are compared by host and path, so `git@example.com:acme/ai-context.git` and `https://example.com/acme/ai-context` are the same repository. A key csaw doesn't know is reported as a warning rather than ignored, so a misspelled rule can't pass silently.

`allowed_sources` is the rule that matters most for a team: source names are chosen on each machine, but the repository a file came from is recorded at mount time and in the lock.

**Two modes.** `csaw audit` checks the context mounted on this machine: that the files are healthy, that they match the lock, and that they obey the policy. Run it where the work happens, for example before starting on a client repository. `csaw audit --lock` checks the committed lock against the policy without looking at any mount; see [Use csaw in CI and scripts](#use-csaw-in-ci-and-scripts). Files from a [personal source](#a-layer-of-your-own-over-the-teams) are in the mount and never in the lock, so the first mode checks them and the second has none to check.

**A policy above the project's.** An organization can hold every project to one policy that no project can loosen. Put it at `/etc/csaw/policy.yml` on each machine, or name it in the `CSAW_ORG_POLICY` variable, as a pipeline does after checking out the repository that holds it. It is the same format, and it is checked as well as the project's own policy, never in its place: what either forbids is forbidden, and what either requires is required. `csaw audit`, `csaw audit --lock`, and `csaw sync` all hold to it, and `--policy` does not stand in for it.

Audit also reports skills that break the naming rules, and for a committed lock, anything that would stop a teammate from reproducing it. `csaw sync` runs the policy rules on the lock first and refuses to mount one the policy forbids: a source, kind, or path it blocks, or a context over a limit. Finding IDs and the JSON format are listed in [audit-json.md](reference/audit-json.md).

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

- merges these entries into `.claude/settings.local.json` and `.codex/hooks.json`, leaving your own entries untouched and the rest of the file as it is written (key order, indentation, every value);
- copies the scripts to `.claude/hooks/scripts/` and `.codex/hooks/scripts/`;
- rewrites commands that start with `scripts/` to point at the copied scripts for each tool.

Events or hook types a tool doesn't support are skipped, with a note. Codex supports fewer events than Claude Code and only `command` and `mcp_tool` hooks. Unmount removes only the entries csaw added, which gives back the file you had: a hook your file already had stays, even when the source brings the same one, and the file itself is deleted only if csaw created it. Mounting more with `--keep` replaces an earlier mount's hooks with the later one's, as it does for a file at the same path.

A hook is context like any other file of the source. When the source's `hooks/hooks.json` changes, `csaw check` shows each tool's hooks file as `stale`, and `csaw update` takes out the entries csaw merged before and puts in the new ones; your own entries stay. If the source no longer has a hook a tool can run, `csaw update` takes csaw's entries out of that tool's file and says so; should the source get hooks again later, `csaw use <profile>` brings them back, not `csaw update`. A `hooks/hooks.json` that cannot be read as hooks, because it does not parse or has become a link out of its source, is treated as a mistake and not as a source with no hooks: `csaw update` says what is wrong and leaves the hooks you have in place until the source is fixed. `csaw update` takes changed files, not new ones: when the changed hooks call a script that was added to the source with them, it says which, and `csaw use <profile>` mounts it.

**Codex and hooks.** Codex does three things with a project's hooks that csaw cannot do for you. They were read from Codex's source (`rust-v0.174.0`), and on 2026-12-08 seen in a running Codex (0.174.0-alpha.17, started with no model), all but the review prompt itself, which needs Codex's own screen:

- **It asks before it runs a hook.** Codex runs a project hook only after you have trusted it, and asks again when the hook changes or moves within `.codex/hooks.json`. So each teammate gets a review prompt after their first `csaw sync`, and everyone gets one after an update that changed a hook. csaw says so whenever a command leaves that file with different hooks. Codex has a `--dangerously-bypass-hook-trust` flag, meant for automation that already vets where its hooks come from. A committed lock and a policy with `allowed_sources` are what csaw offers toward that; whether they are enough for your CI is yours to decide. Codex loads project hooks only in trusted projects. In a run with nobody to ask (`codex exec`) it does not ask: it skipped hooks that were not trusted and said nothing, so a CI job that should run a team's hooks has to trust them or pass that flag.
- **One hook it cannot read stops all of them.** Codex reads `.codex/hooks.json` strictly: a handler with no `command` or no `type`, a `type` it does not know, a `timeout` that is not a whole number, or an `onFailure` other than `continue` or `block`, and it loads no hook from the file, yours included. csaw leaves such a hook out of Codex's file and names it in a note, and writes `type` where the source left it out. (A `prompt` handler and an event Codex does not know it skips by itself; csaw leaves those out too.) Claude Code still gets it.
- **A linked worktree uses the main checkout's hooks.** In a linked git worktree Codex takes hook declarations from the main checkout's `.codex/hooks.json`, not the worktree's. Mount in the main checkout too. csaw reminds you when it merges hooks in a linked worktree.

## MCP servers

**Claude Code** reads `.mcp.json`. Put that file's content in `mcp/claude-code.json`, include `mcp/**` in the profile, and it is mounted like any other file.

**Codex** keeps MCP servers in `.codex/config.toml`, alongside your own settings, so csaw merges entries into it rather than replacing the file. Put `[mcp_servers.<name>]` tables in `mcp/codex.toml`, then:

```bash
csaw mcp sync codex --from team            # preview
csaw mcp sync codex --from team --apply    # write a marked section at the end of the file
csaw mcp sync codex --remove               # remove that section
```

`csaw mcp sync` runs separately from `csaw use` and `unmount`: a mount does not write `mcp/codex.toml` into the project, and tells you to run the merge when Codex is among your tools; a full unmount leaves the section and says so. The lock does not list the merged servers, so `csaw sync` does not reproduce them and each person runs the merge. `csaw status` shows them, and `csaw audit` counts them as `mcp` from their source, so a policy's `blocked_kinds`, `required_kinds`, `allowed_sources`, and `blocked_sources` apply to them.

csaw does not hide `.codex/config.toml` from git as it hides mounted files: it is Codex's own settings file, and yours to commit or to keep out of your commits. Where `--apply` had to create the file it says so, and `--remove` takes the file away again once nothing else is in it (unless git tracks it).

The section is csaw's: the next `--apply` rewrites it and `--remove` deletes it. It carries a checksum of what csaw wrote, and if you have edited inside it both commands stop and leave the file alone; `--force` goes ahead. Put a server of your own outside the section, where csaw never writes. A server of yours with the name of one in the source wins, and csaw skips the source's.

It refuses literal secrets in token, key, or password fields. Give Codex the name of the environment variable instead: `env_vars = ["GITHUB_TOKEN"]` passes it to a command, and `bearer_token_env_var = "GITHUB_TOKEN"` gives an HTTP server its token. Codex hands an `env` value to the server exactly as written, so `"$GITHUB_TOKEN"` there is that text and not the variable; csaw warns when a fragment has one. Codex reads a project's `.codex/config.toml` only in trusted projects.

## Bring in an external catalog safely

`csaw vendor` copies an outside repo, such as a skills collection, into your source for review. Nothing under `vendor/` is ever mounted until you promote it. Run these commands inside the source directory:

```bash
csaw vendor add community gh:example/skills --include "skills/**"
csaw vendor sync community      # fetch into vendor/community/, with the commit and hashes recorded
csaw vendor audit               # findings and drift
csaw vendor promote community/skills/pdf/SKILL.md --into skills/pdf/SKILL.md
```

Every sync checks the fetched files for things a reviewer should look at: invisible or right-to-left characters, `allowed-tools` grants and embedded hooks in skills, inline shell commands in markdown, executables outside `scripts/`, and binaries in skills. A vendored file that is executable upstream stays executable, in `vendor/` and where you promote it, so a skill's scripts still run. `promote` refuses a flagged file until you pass `--accept-findings`, and refuses a file that changed since the sync whatever you pass. `--force` is a different thing: it replaces a file already at the destination, and does not accept findings, so promoting a skill again after upstream changed it stops on anything the new version gained.

To take upstream's changes, run `csaw vendor sync` again: it moves each vendor to what its ref names now (the default branch when you gave no `--ref`), says which commit it was at, and `csaw vendor audit` then lists the promoted files whose vendored copy changed. To hold a vendor still, give `--ref` a tag or a commit. `vendor/<name>/` is csaw's to empty and refill, so keep your own files out of it: `sync` and `remove` stop when they find an edit or a file they did not put there, and `--force` deletes them.

The outside repo and the `vendors` block are both written by other people, so csaw checks them before acting. A vendor's name must be one plain folder name, and its URL and ref must be ones git reads as a repository and a ref, not as an option. A link in the outside repo is vendored as the file it points at when that file is in the same repo; one that leads anywhere else is left out, and `sync` says which. Before you sync a source someone else changed, read its `vendors` block as you would a dependency list: csaw clones whatever URL it names, a folder on your machine included. To add a real scanner, `csaw config set scanner "<command> {dir}"`; if it exits non-zero, `promote` refuses files from that vendor. `csaw vendor audit --no-network` skips the upstream check.

## Publish a source as a plugin

Claude Code and Codex can install plugins themselves. `csaw export` turns a source or profile into one:

```bash
csaw export plugin team/backend --format claude-code --out dist/team-backend
csaw export marketplace team --out dist/team-marketplace --owner "Acme Platform" --description "Acme's shared AI context"   # one plugin per profile
csaw export plugin team --format agent-plugins --out dist/team-agent   # Codex and ChatGPT
```

Check the result with `claude plugin validate dist/team-marketplace`. Register the marketplace with `claude plugin marketplace add dist/team-marketplace`, then `claude plugin install team-backend@team`. `--owner` and `--description` (and `--author` on `export plugin`) fill the fields Claude Code's validator asks for.

| Format | Carries |
|---|---|
| `claude-code` | skills, agents, hooks, `.mcp.json` |
| `agent-plugins` | skills, `mcp.json` (built from `mcp/codex.toml`, or else `mcp/claude-code.json`) |

Rules and `AGENTS.md` aren't plugin components in either format; keep mounting them with csaw. Everything left out is listed when you export. Versions default to `0.0.0+<commit>` of the source; pass `--version` to set your own. `--no-mcp` leaves the source's MCP servers out of the plugin, for an organization that hands servers out some other way.

**Publish from a pipeline.** A marketplace built by hand falls behind its source. Build it in the source's own pipeline instead, so that what people install is always what was merged. An export of the same source at the same commit is the same bytes, so the pipeline can write over the last one and push only when something changed:

```yaml
# in the source's repository, on a push to its main branch, after installing csaw
- uses: actions/checkout@fbc6f3992d24b796d5a048ff273f7fcc4a7b6c09 # v5.1.0
  with:
    path: source
- uses: actions/checkout@fbc6f3992d24b796d5a048ff273f7fcc4a7b6c09 # v5.1.0
  with:
    repository: acme/ai-marketplace
    path: marketplace
    token: ${{ secrets.MARKETPLACE_TOKEN }}
- run: csaw lint source --strict
- run: csaw source add team "$GITHUB_WORKSPACE/source"
- run: csaw export marketplace team --out marketplace --owner "Acme Platform" --force
- run: |
    cd marketplace
    git add -A
    git diff --cached --quiet && exit 0
    git -c user.name="acme-ci" -c user.email="ci@example.com" commit -m "Publish $GITHUB_SHA"
    git push
```

`--force` replaces the earlier export and keeps the `.git` in `--out`, so the marketplace can live in a repository of its own. Run `csaw lint --strict` on pull requests to the source as well, so a skill that breaks a rule never reaches the main branch.

Where the published copy is committed some other way, `--check` tells a pipeline when it is behind. It writes nothing, names each file that is missing, changed, or extra, and exits 4:

```bash
csaw export marketplace team --out marketplace --owner "Acme Platform" --check
```

For a marketplace the check covers the two folders an export writes into, `.claude-plugin/` and `plugins/`. The folder of a plugin whose profile the source no longer has is extra, and `--force` removes it. A file there that no export wrote is extra too; csaw names it and leaves it for you to remove. Other files at the top of `--out`, such as a README or a licence, belong to the repository and are not looked at.

## Symlink mode

By default csaw copies files. Symlink mode links each mounted file to the source instead, so edits flow both ways instantly:

```bash
csaw config set mount_mode symlink     # always
csaw use team/backend --mode symlink   # once
```

The cost: Claude Code's documentation says it loads a rule that links outside the project only after you approve external imports for that project, which it asks once in an interactive session, and never when the rule has a `paths` field; Codex doesn't load a skill whose `SKILL.md` is a link; and on Windows symlinks need Developer Mode, without which csaw falls back to hardlinks. Symlink mode links every file, so where the links are symbolic ones Codex loads none of the skills mounted for it; csaw names them when it mounts them. If you use Codex and mount skills, stay with copy mode. Edits to a linked file change the source checkout; `csaw status` lists them so you can `csaw push` or `csaw fork`. Links always show what the source holds now, so nothing is ever stale: `csaw update` has no file to refresh and moves the lock, and the commit on record, to where the source stands.

## What csaw protects

Context files steer an agent that can read your code and run commands, so where they come from matters. This is what csaw does about that, and what it leaves to you.

**What csaw gives you**

- **Known origin.** Every mounted file is recorded with the repository and commit it came from, and the lock carries its hash. `csaw sync` verifies each file against the lock before it touches the project.
- **A lock is checked before it is obeyed.** A lock arrives with the project, perhaps on a branch someone else wrote, and it tells csaw what to clone and where. Before fetching anything, `csaw sync` refuses a lock whose source names, commits, URLs, or paths are not what csaw itself writes, and `csaw audit --lock` reports the same as `lock.invalid`. csaw also keeps credentials out of the lock: a token in a clone URL is not recorded.
- **No silent change.** Mounted files are copies. A change in a source reaches a project only through `csaw update`, `csaw use`, or `csaw sync` to a lock that changed, and with a committed lock it appears as a diff in review.
- **A policy that travels with the project.** `.csaw/policy.yml` is committed, so the project decides which repositories and kinds of context are acceptable. `csaw sync` refuses a lock the policy forbids, and `csaw audit --lock` checks every proposed change in CI. A change can touch the policy too, so CI can check against the base branch's copy, or an organization's, with `--policy`.
- **Writes stay inside the project.** csaw places, rewrites, removes, and restores files only inside the project. It refuses a recorded path that leaves the project, will not write through a directory that is a link to somewhere else (a `.claude` committed as a link into your home folder, say), and replaces a link sitting where it writes its own files instead of writing through it. The one place it writes elsewhere is the `info` folder of a git directory, for a linked worktree or a submodule, and only when that git directory is that checkout's: git's own `exclude` file, and beside it an empty lock file while a command runs.
- **Nothing goes into git's own directory.** A file under `.git/hooks` is a program git runs. csaw refuses any path into `.git`, under any spelling a filesystem would open as `.git`, and through any link that leads there.
- **Its own records are not taken on trust.** `.csaw-stash/` is one machine's record of a mount, and csaw hides it from git. If git tracks it in a project, under that name or any other name that opens the same folder on your disk, it came with the checkout, and csaw stops instead of deleting or rewriting files on its say-so.
- **A source's files come from inside the source.** A repository can hold a link to anywhere. csaw mounts a link that stays inside its source as the file it points at, and refuses one that leads outside, so a source can't have a file from elsewhere on your machine copied into a project. The same holds for `csaw fork`, for exporting a plugin, for a repo you vendor, and for a project you `--adopt`.
- **Writes into a source stay inside the source.** A source's `csaw.yml` and `vendor.lock.yaml` are files other people can push to. `csaw vendor`, `csaw fork`, `csaw promote`, and `csaw init` refuse a name or path that leaves the source, and don't write through a link committed there. `csaw export` holds the folder it writes into to the same rule.
- **No file is copied through a link into something you share.** csaw rewrites some files in place: a source's `csaw.yml`, a tool's hooks file, Codex's `config.toml`. If one of those is a link to a file elsewhere, rewriting it would leave a real file holding that other file's content where the next commit or push picks it up. csaw reads a source's own configuration only when it is a file of that source, merges hooks and MCP servers only into a real file, and when it moves a link aside to mount over it, brings back the link, not a copy of what it pointed at.
- **Asking before fetching.** `csaw sync` registers and clones a source it hasn't seen only after you agree, or when you pass `--yes`.
- **Nothing is decided for you while you are away.** Where csaw would ask you something, a run with nobody there (an agent's shell, a pipeline, the session-start hook) stops and changes nothing, and says which flag gives each answer. The session-start hook takes no such flag: it mounts only from sources you registered yourself.
- **A lock that was approved stays that lock.** `csaw lock digest` is one value for everything a lock mounts. Kept where a pull request can't write, and passed as `--expect-digest`, it stops `csaw sync` and fails `csaw audit` when the lock is any other.
- **A policy the project can't loosen.** An organization policy, in a file on the machine or one the pipeline names, is checked beside the project's own. What either forbids is forbidden.
- **A bundle is held to the lock.** `csaw sync --from` takes files from a bundle only for the project's own committed lock, checks each one against the lock's hashes before the project is touched, and reads the archive as it reads any file someone else wrote: plain files at expected paths, and nothing else.
- **An edit goes back as a proposal.** `csaw propose` makes a branch and pushes it. It merges nothing, opens nothing, and does not touch the source's own checkout.
- **Nothing leaves your machine through csaw.** It has no telemetry, no update check, and no account, and the binary contains no HTTP or TLS client. The only network traffic is the `git` it runs against the repositories you named. csaw itself runs `git`, your own scanner command if you set one, and for `csaw report` your system's program for opening a file, given the page it has just written; it never runs a hook, a script, or an MCP server from a source.
- **No credentials kept.** csaw has none of its own and saves none. It refuses a source or vendor URL that holds a password, a lock that holds one is refused before anything is fetched, and a URL is written to a lock and printed without its credentials.
- **Your work is never overwritten.** csaw removes only what it placed, keeps edited copies, and restores what it displaced. A file that was in the project before a mount is there after unmount, with the permissions it had, whether or not it held the same content as the source, and however many times the mount was replaced in between. This holds when a mount or unmount is cut short and run again. Nothing csaw keeps for you is overwritten by something it keeps later.
- **A review step for outside content.** `csaw vendor` keeps third-party files out of every mount until you promote them, and flags hidden characters, embedded hooks, and tool grants.

**What it leaves to you**

- **Audit is a check, not a sandbox.** It tells you what context is in place. It can't stop an agent from reading a file, and it doesn't see context that tools load from outside the project, such as your user-level settings.
- **A source is trusted as a whole.** csaw doesn't inspect the content of your own sources for prompt injection; review changes to a source as you would review code. Hooks and MCP servers in a source run commands on your machine, so `blocked_kinds: [hooks, mcp]` is a reasonable default for a project that doesn't need them.
- **`--yes` trusts the lock's URLs.** In CI, pair `csaw sync --yes` with a policy that sets `allowed_sources`, so a lock can only name repositories you chose.
- **Access is git's job.** Who can read a source is decided by the git host. csaw adds no authentication of its own.
- **A machine's own configuration is its owner's.** The policy governs what a project accepts, not what else a person mounts in other projects.
- **The context budget is an estimate.** A token for every four bytes is a yardstick that reads the same everywhere. Use it to compare mounts and to set a limit, not to predict what a model will count.
- **A hook in your settings is yours to review.** `csaw hook install` adds one line to your own Claude Code and Codex settings, and Codex asks you to approve it before it runs. Read what it runs: `csaw hook session-start --tool claude`, and `--tool codex` in Codex's. Where it has just written a project's instructions, it gives Claude Code's agent their text, and only when the file holds what the lock records, which is what a source you registered holds.

## Coming from v0.11.0

Projects, locks, and sources from v0.11.0 work as they are. What is different:

- **Exit statuses.** `csaw check` and `csaw audit` exit 4 when they find something, where they exited 1. A script that tests for non-zero needs no change; one that tests for exactly 1 does. A mistake on the command line exits 2, and a stop where csaw would have asked exits 3. See [Use csaw in CI and scripts](#use-csaw-in-ci-and-scripts).
- **The lock says more.** A lock written now records the csaw that wrote it and each file's size. A lock from v0.11.0 is read as before, and v0.11.0 reads a new one. csaw does not rewrite a lock just to add these; the sizes go in the next time `use`, `mount`, or `update` records the mount, and that changes no digest.
- **A third starter skill.** `csaw init` writes `find-skills` beside `code-review` and `commit-message`.
- **`--keep` keeps the tools.** `csaw mount paths <pattern> --keep` writes for the tools the mount already has, where it used to work them out again and could drop one.

## Coming from v0.10.0

A project that v0.10.0 mounted keeps working after you upgrade: `csaw status`, `check`, `update`, `unpin`, and `unmount` read what it left, and `unmount` puts back a file of the project's that v0.10.0 set aside. What is different:

- **Two tools.** csaw mounts for Claude Code and Codex. v0.10.0 also mounted for `antigravity`, `copilot`, `cursor`, `goose`, and `opencode`. A `tools` setting that names one of them still loads; each mount says which names it leaves out, until you run `csaw config set tools claude,codex`. What v0.10.0 mounted for those tools stays in a project until you unmount it or mount again.
- **Copies, not links.** v0.10.0 linked each mounted file to the source. Those links stay, and `csaw update` leaves them, until you run `csaw use` or `csaw mount` in the project again. That replaces them with copies, writes `.csaw/lock.yml`, and adds a `CLAUDE.md` that points Claude Code at `AGENTS.md`. To keep links, see [Symlink mode](#symlink-mode).
- **Skills for Codex.** v0.10.0 wrote each skill to `.codex/skills` as well as `.agents/skills`. csaw now writes `.agents/skills` only, and mounting again removes the other.
- **A skill inside a folder of skills.** v0.10.0 mounted `skills/<group>/<name>/SKILL.md` as `.claude/skills/<name>/SKILL.md`. csaw now takes the first folder under `skills/` as the skill and mounts everything in it, so that file lands at `.claude/skills/<group>/<name>/SKILL.md`, where Claude Code does not look. Each mount names such skills. In the source, move each one to `skills/<name>/`.
- **`csaw mount --restore`**, run before you have mounted anything with the new csaw, brings back what v0.10.0 last mounted, at the paths it used. Run `csaw use <profile>` instead to get the current layout.

## Troubleshooting

| Problem | Fix |
|---|---|
| macOS will not run csaw after a Homebrew install, or says it could not verify it | The binaries are not notarized by Apple, and Homebrew marks each download. Close the dialog without moving csaw to the Trash, then run `xattr -d com.apple.quarantine "$(brew --prefix)/bin/csaw"`. Run it again after each upgrade |
| `no sources configured` | `csaw source add <name> <path-or-url>` |
| `git was not let in to <url>` | The host refused git: no credentials, the wrong ones, or an account that can't see the repository. csaw uses your git's own credentials. Get `git ls-remote <url>` to work in the same shell, then run the command again |
| `the URL for source ... holds a password` | Leave the password or token out of the URL and let git supply it through a credential helper or an SSH key |
| A warning on every command that a source's URL in `config.yml` holds a password | An earlier csaw saved it. Edit `~/.csaw/config.yml` and take the password out of the URL; the clone keeps working, since git has its own copy of the URL. Then move to a credential helper and change the password |
| csaw says a path holds something csaw did not put there | A file of yours is where csaw would write, and it differs from the source's. `--force` moves it into `.csaw-stash/` until `csaw unmount` puts it back; `--skip-conflicts` keeps yours and mounts the rest. When the message adds that git tracks the file, a copy mounted over it shows in `git status`: in [a repository you don't own](#in-a-repository-you-dont-own), keep the project's |
| `git status` shows a mounted file as modified | Git tracks that path, so csaw can't hide it; `csaw status` lists such paths. If the project now takes the file from a source, `git rm --cached <path>` and commit. Otherwise leave it and keep the change out of your commits; `csaw unmount` puts the committed file back |
| A new `AGENTS.md` or `CLAUDE.md` in a subfolder does not show in `git status` | The project was mounted by csaw v0.10.0 or earlier, which hid a root file by its bare name, and git reads that as the name in every folder. Run any csaw command that changes mounts (`csaw use <source>/<profile>` again, say): it rewrites those entries to name the root file only and says so. `git check-ignore -v <path>` shows which line hides a file. |
| A `.csaw-stash/` folder is still there after `csaw unmount` | It holds mounted files you edited (`modified/`), or copies an earlier csaw left behind after restoring them. Nothing in it is mounted. `csaw unmount` and `csaw status` name the edits kept there. Look through it and delete it |
| csaw says a source cannot be read | The source is registered and nothing of it is on this machine: its local folder was moved or deleted, or a remote was never cloned. No profile of it can be mounted. Put the folder back or `csaw source remove <name>`; for a remote, `csaw pull <name>` clones it. `csaw source list` marks such sources |
| `csaw unmount` says `.csaw-stash` holds files csaw has no record of | A copy is in the stash and `manifest.json` doesn't list it: the manifest was deleted, or an earlier csaw left the copy behind. csaw can't tell whether it is a file you still want, so it neither puts it back nor deletes it, and never writes over it. If it is yours, move it back by hand; otherwise delete it |
| `csaw unmount` says it could not put a file back | Something csaw did not place is at that path now, such as a folder, or a file written there since. Your original is safe in `.csaw-stash/`. Move what is in the way and run `csaw unmount` again |
| A mount or unmount stopped half way | Run it again, or run `csaw unmount`. csaw picks up where it stopped. If it stopped because a settings file it merged hooks into no longer parses, fix that file first; nothing is changed until it parses. A file named `.<name>.csaw-tmp-...` left beside a mounted file is csaw's and goes with the next run |
| csaw says the mount that was here before had already been removed | A `csaw use` or `csaw sync` failed while placing the new files, after it had taken out the old ones; a folder it could not write to is the usual cause. What it did place is on record. Fix the cause and run the same command again, or run `csaw unmount` |
| csaw says two files are the same file on this disk | Two sources, or one source, hold files whose paths differ only by upper and lower case, and this disk does not tell those apart (the usual macOS and Windows disks). csaw will not mount both. Leave one out with the profile or `.csawignore`, or rename one in its source |
| csaw says the hooks from one source were taken out and another's put in | Both sources have hooks for the same tool, and you mounted the second with `--keep`. A hooks file holds one source's hooks at a time. To run both sets, put them in one source's `hooks/hooks.json` |
| csaw says paths were left as they are | You answered skip, or passed `--skip-conflicts`, and something csaw did not place is at those paths. The rest was mounted. When `AGENTS.md` is one of them, the generated `CLAUDE.md` was not written either, since it only loads `AGENTS.md`. `--force` mounts over them and keeps what was there in `.csaw-stash/` until unmount |
| `csaw init --adopt` says a file is in this project twice | The same skill, rule, or agent is under two tools' folders and the two copies differ. The source has one place for it, so csaw took one and named the other. Compare them and edit the copy in the source |
| csaw says it cannot set a file aside because `.csaw-stash` uses that name | The project has its own `manifest.json`, `mount-state.json`, `pins.json`, or `modified/` folder at its top level, and a source mounts a file to the same path. csaw keeps its records under those names and won't store your file there. Move your file yourself, or mount with `--skip-conflicts` |
| Mounted files were left behind after you deleted `.csaw-stash/` by hand | That folder held csaw's record of which files it placed. Without it csaw treats them as yours and will not remove them. Delete them yourself (`git clean -n` lists untracked files), then mount again |
| `unknown profile` | The source isn't registered on this machine, or the name is mistyped. The message lists the profiles there are; `csaw profile list` shows them with their sources |
| csaw says the `tools` setting names a tool nothing is mounted for | The setting was saved by v0.10.0, which mounted for more tools, or edited by hand. `csaw config set tools claude,codex` |
| csaw says no tools are set | An unattended mount with no `tools` configured writes only `AGENTS.md` and `.agents/skills`, which Codex reads. `csaw config set tools claude,codex`, then mount again |
| `ambiguous mount selection` | Two sources provide the same file at the same priority; change one with `csaw source remove` and `csaw source add ... --priority` |
| `two files of one source would be mounted at the same path` | One source holds two files that land on one path in the project, most often a skill under `skills/experimental/` with the name of a stable one. Rename one of them in the source, or mount without experimental files |
| `profile cycle`, or a profile `extends` one and `there is no profile of that name` | A mistake in the source's `csaw.yml`, in the profile the message names. `csaw profile list` shows every profile that can be used and, after them, each one that cannot with the reason |
| Claude Code ignores the instructions | Check that `claude` is in `csaw config get tools` and that `CLAUDE.md` was mounted (`csaw inspect`) |
| A skill wasn't mounted | Its folder name breaks the naming rule or doesn't match its frontmatter `name`; the mount output says which |
| csaw says Claude Code will not load a skill | Its `SKILL.md` is in a folder inside a folder under `skills/` (`skills/<group>/<name>/`), and Claude Code takes a skill only from the top of a folder in `.claude/skills`. In the source, move the skill to `skills/<name>/`, then mount again |
| `csaw init` says this folder already has files | You ran it with no folder named, somewhere that is not empty: a project, most often. A source is a repository of its own. `csaw init ~/ai-config` creates one (add `--adopt` to start it from the project's AI files); `csaw init .` makes the folder you are in the source |
| `csaw export --force` says the folder is not a plugin csaw exported | `--force` empties `--out` before writing, so it only does that to an earlier export. Name a new or empty folder |
| A command says git was not found | csaw runs git for everything it does with a source. Install git and run the command again |
| `csaw init` warns that it couldn't commit | git has no name and email set; set them with `git config --global user.name` and `user.email`, then commit the source |
| Rules or agents weren't mounted | No tool in use reads them; Codex has no folder for either. Add `claude` with `csaw config set tools claude,codex` |
| `csaw check` keeps reporting an edited file | `csaw update` never overwrites edits; delete the copy and run `csaw update` |
| `csaw sync` says the lock uses a source not registered on this machine | Run the `csaw source add` line it prints, or `csaw sync --yes` |
| A session starts with a line from csaw saying the context is not what the lock describes | The session-start hook could not sync by itself: the lock names a source this machine has not registered, or a file of yours is in the way. Run `csaw sync` in a terminal in that project; it asks what the hook would not decide |
| The first session after a clone, or after a pull that moved the lock, does not follow a rule the project mounts | The session-start hook wrote the rule while that session was starting, and Claude Code loads `.claude/rules` only as a session starts. Start a new session |
| That first session has neither the project's instructions nor its skills | In Claude Code, the hook in your settings does not say which tool runs it: change its command to `csaw hook session-start --tool claude`, which is what `csaw hook status` looks for and `csaw hook install` writes. In Codex, start a new session: what Codex does with files written as a session starts has not been tried |
| `csaw hook install` says neither tool's folder is on this machine | It adds the hook only for a tool it finds. Name one: `csaw hook install --tool claude` |
| Codex does not run the session-start hook | Codex runs a hook from your own settings only after you have reviewed it. Start Codex and run `/hooks` |
| A command exits 3 in a script or an agent's shell | csaw stopped where it would have asked a person, and changed nothing. The message names the flag for each answer (`--yes`, `--force`, `--skip-conflicts`, or the profile to mount); with `--json` they are in `error.decision` |
| `csaw sync --expect-digest` or `csaw audit --expect-digest` says the lock is not the one expected | The lock changed since the digest was written down. `csaw lock diff <the approved revision>` says what the change does. If it is wanted, record the new `csaw lock digest` where the old one is kept |
| `csaw sync --from` says the bundle was made for another lock | The bundle and the project's `.csaw/lock.yml` do not describe the same mount: the lock moved after the bundle was made, or the bundle is another project's. Run `csaw bundle` again where the sources can be reached, from a checkout that has this lock |
| `csaw bundle` says a source is not registered here | `csaw bundle` reads the sources as `csaw sync` does. Run `csaw sync` on this machine first |
| `csaw audit` reports `budget.exceeded` or `budget.always.exceeded` | The mount asks an agent to read more than the policy allows. `csaw status` shows the numbers and the finding's detail says which kinds they come from: mount a smaller profile, or move text out of instructions and rules, which are read every session, into skills, which are read when used |
| `csaw audit --lock` reports `budget.unknown` | The lock was written by v0.11.0 or earlier and has no file sizes, so a limit can't be checked against it. Run `csaw update` where the lock's context is mounted and commit the lock; nothing else in it changes |
| `csaw propose` says nothing was edited | No mounted copy differs from what was mounted; `csaw check` lists the ones that do. A link (symlink mode) is already the source's own file: `csaw push <source>` sends an edit to it |
| `csaw propose` says the source is not registered on this machine | The files were mounted from a bundle, or the source was removed. `csaw source add <name> <url>`, then propose again |
| `csaw propose` says a file was not mounted from the file the source's commit holds | The source, at the commit this mount recorded, holds something other than what was mounted, so csaw can't tell your edit from that difference. Move your edited copy aside, run `csaw update` to take the source's version, make the edit again on the fresh copy, and propose that |
| `csaw find` shows nothing for a skill you know is there | It reads the sources as they are on this machine. `csaw pull` fetches the newest; add `--experimental` for a skill under an `experimental/` folder |
| `csaw lint` reports `skill.mcp.inside` | A skill folder holds MCP server configuration. Move the servers to the source's `mcp/` folder, where a policy can block them and a reviewer sees them |
| `csaw sync` says a source name is registered for a different repository | Two repositories share a name on your machine. `csaw source remove <name>` and sync again, or ask the lock's author which repository is meant |
| `csaw sync` says the lock holds a value csaw will not act on, or `csaw audit` reports `lock.invalid` | The lock was edited by hand, or is not one csaw wrote. Restore it from git, or have its author run `csaw use <profile>` and commit the result. Treat an unexpected one as you would any suspicious change in review |
| `csaw sync` says `this csaw places <file> from source <name> at <path>` | The lock was written by another version of csaw, which put that file somewhere else (builds before rules and agents kept their folders, for one). `csaw version` on both machines says which is newer; whoever keeps the lock mounts again with that one (`csaw use <profile>`) and commits the lock |
| csaw says git tracks `.csaw-stash` in this project | That folder is one machine's record and should never be committed. If you committed it by mistake, run the `git rm -r --cached` line csaw prints and commit. If it came from someone else's branch, delete the folder and mount again; don't untrack it and carry on, because csaw would then act on what it says. csaw says the same of a folder git tracks under another name (`.CSAW-STASH`, or a look-alike spelling) when your disk opens it as `.csaw-stash` |
| csaw says a path goes through a link to somewhere outside the project | A folder csaw writes into (`.claude`, `.agents`, `.codex`, `.csaw`, `.csaw-stash`) is a symlink that leaves the project. csaw won't write through it. Replace the link with a real folder, or point it somewhere inside the project |
| csaw says a path is inside git's own directory | Something would have csaw write into `.git`: a folder csaw writes into is a link to `.git`, or a state file or lock lists a path there. Neither is anything csaw sets up. Remove the link, or delete `.csaw-stash` and mount again; treat one that arrived with a branch as you would any suspicious change in review |
| csaw says a file is on record as mounted from somewhere that is not a registered source | The project's record names a source file csaw will not read. If you removed the source with `csaw source remove`, or moved your own source folder, mount again with `csaw use <profile>`. If the folder came from another machine or an archive with its `.csaw-stash`, that record was not made here: `csaw unmount`, then mount what you want |
| csaw says `lock.yml`, `policy.yml`, or a file in `.csaw-stash` is a link or a folder | csaw reads its own files in a project only as plain files, and something put a link or a folder where one goes. For the lock: restore it from git, or run `csaw use <profile>`, which writes it again as a file. For the policy: put the file itself there. For a file in `.csaw-stash`: remove the link. Treat one that arrived with a branch as you would any suspicious change in review |
| A command says it cannot read this project's pins | `.csaw-stash/pins.json` is not one csaw can read, and csaw will not take a source's default branch in place of a version the project pinned, when it mounts or when it reports. Every command but `csaw unmount` stops until it is gone. Remove the file, then pin again with `csaw pin <source>@<ref>` |
| csaw says a state file lists a path outside the project | `.csaw-stash/mount-state.json` or `.csaw-stash/manifest.json` is not one csaw wrote. Delete `.csaw-stash` and mount again with `csaw use <profile>` |
| csaw says a vendor name is invalid, or a vendor's URL or ref is | The `vendors` block of this source's `csaw.yml` holds something csaw won't act on: a name that is not one plain folder name, or a URL or ref git would read as an option. If you didn't write it, look at who did. `csaw vendor remove <name>` deletes the entry and leaves every folder alone |
| `csaw vendor sync` says links were not vendored | The outside repo holds links that lead out of it or to a folder. csaw left them out; nothing else is needed unless you wanted those files, in which case ask upstream for real files |
| csaw says it reads a source's own files only | A source's `csaw.yml`, `.csawignore`, or `vendor.lock.yaml` is a link to a file outside the source. csaw won't read it. Replace the link with a real file; if you didn't put it there, look at who did, and `csaw source remove <name>` until you know |
| csaw says it merges hooks, or MCP servers, only into a real file | The tool's hooks file (`.claude/settings.local.json`, `.codex/hooks.json`) or `.codex/config.toml` in this project is a link. Merging would replace the link with a copy of what it points at. Replace the link with the file itself, or remove it, then mount again |
| `csaw init` says it cannot set up a source because a path goes through a link | A folder in the directory you are turning into a source (`skills`, `rules`, `agents`) is a link to somewhere else, or `.git` there is a link to something that does not exist. Remove the link or make it a real folder |
| csaw says a source file is a link to somewhere outside its source | The source holds a symlink that leaves it, and csaw mounts only files inside a source. Copy the file into the source, or register the folder it lives in as a source of its own. If you didn't put the link there, look at who did |
| `has a field csaw does not read` or `has a key csaw does not read` | A source's `csaw.yml` has a profile field, or a key under `csaw:`, that this csaw ignores. Check the spelling against the [reference](reference.md#in-a-source): `exclud` for `exclude` mounts the files you meant to leave out, and `protect` for `protected` protects nothing. If the spelling is right, the source was written for a newer csaw |
| `csaw.protected in csaw.yml must be a list of paths` | The source named in the message has a `protected` entry csaw cannot read as paths. Fix it in that source; until then csaw will not load profiles, since guessing would leave the files unprotected |
| csaw says `.csaw/lock.yml` holds the markers git leaves in a file it could not merge | Two branches changed the lock. Take one side whole with `git checkout --theirs .csaw/lock.yml` (or `--ours`), `git add` it, and run `csaw sync`; then `csaw update` or `csaw use <profile>` if the other side's change is still wanted. Until then csaw will not mount, update, or sync, and will not change the lock; `csaw unmount` still works |
| `csaw use` says the lock could not be read, so it was written again | The lock was not one csaw could read (edited by hand, say), and `csaw use` replaced it from the new mount, as it is meant to. If the lock is committed, look at `git diff .csaw/lock.yml` before committing: the tools and profiles the old lock named are not carried over |
| `csaw update` says a checkout does not include the commit the project was mounted from | csaw's checkout of that source on this machine is behind the mounted commit, or has commits of its own beside it, so its files are not a newer version. `csaw pull <source>` brings it up to date; then `csaw update`. To mount what the checkout holds all the same, `csaw use <profile>` |
| `this lock was written by a newer csaw` | A teammate's csaw is newer than yours and wrote `.csaw/lock.yml` in a format yours cannot read. Upgrade csaw. Until then csaw will not mount, update, or sync in this project and will not change the lock; `csaw unmount` still works |
| `waiting for another csaw command in this repository to finish` | Another csaw command is changing mounts in this repository or one of its worktrees. This one goes on by itself when that one is done |
| `another csaw command in this repository had not finished` | The other command was still running after five minutes, most often because it is waiting for an answer in another terminal. Answer it or stop it, then run this again. Nothing was changed |
| csaw says `.git` names a git directory that is not this checkout's | `.git` here is a file pointing at a git directory that belongs to another checkout, is a bare repository, or is not a git directory. csaw won't write git's exclude file there. For a worktree you moved by hand, run `git worktree repair`; for a folder unpacked from an archive, check where its `.git` file points before trusting it |
| `csaw sync` says a source has uncommitted changes on this machine | Your edits in that source's directory are in the way of reading the locked files. Commit them or set them aside with `git stash` there, then sync again. In copy mode a csaw-managed checkout is worked around for you, and this is only a note |
| csaw warns that a source is checked out with Windows line endings | Git converted line endings in a directory you registered by path, so the lock records content other machines won't get. In that directory run `git config core.autocrlf false` and check the files out again, or register the source by URL so csaw makes its own clone |
| `csaw sync` says the lock was written from files that were not committed | The author mounted from a source checkout with uncommitted edits. They should `csaw push` the source, run `csaw update`, and commit the lock |
| `csaw audit` reports `lock.untracked` | The policy requires a committed lock: `git add -f .csaw/lock.yml` and commit |
| `csaw audit` reports `lock.tracking_unknown` | The policy requires a committed lock and git couldn't be asked. Run the audit in a git checkout of the project, with git installed |
| `csaw audit` reports `lock.unmounted` | Nothing is mounted yet: `csaw sync` |
| `csaw push` is refused by the remote | The remote has commits the checkout does not. The change is committed in the checkout and has gone nowhere: run `csaw pull <source>`, follow the command it gives for commits of your own, then `csaw push <source>` |
| `csaw status` says a pin is not in force | The source is a local folder (after `csaw source clone`, or a source added by path), and csaw mounts a local source as the folder stands. `csaw unpin <source>` drops the pin; to hold a version, check that version out in the folder |
| csaw says its checkout of a source is a clone of one repository and the source is registered as another | The folder under `~/.csaw/sources` was left by a source of the same name that was removed, or the URL in `~/.csaw/config.yml` or the checkout's origin was changed by hand. csaw mounts nothing from it, and `csaw audit` and `csaw check` fail and `csaw status` shows a `checkout:` line while files mounted earlier are still in the project. If the repository only moved, point the checkout at it with the `git remote set-url` command the message gives. If it holds nothing of its own, `csaw pull <source>` puts the right clone in its place. If it holds work, push that to where it came from or drop it, delete the folder, then `csaw pull <source>` |
| `csaw pull` says a source has diverged | The checkout has commits its remote does not, and the remote has commits the checkout does not. csaw moves nothing, because one way out drops commits. If you committed in the checkout, put your commits on top of the remote's: `git pull --rebase` there, then `csaw push <source>`. If you did not, the remote's history was rewritten (someone force-pushed), and the commits in your checkout are the ones it dropped: `git reset --hard origin/<branch>` there takes the remote's. `csaw pull` prints both commands with the directory filled in |
| `csaw pull` says a source has uncommitted changes | You edited the checkout: `csaw push <source>` to share the edit, or `csaw pull --stash` to set it aside |
