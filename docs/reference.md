# csaw reference

Exact commands, files, and rules. For task-by-task instructions see the [guide](guide.md). Every command also has `--help`, and takes `--json`; every command that changes something takes `--dry-run`. See [Scripts and agents](#scripts-and-agents).

## Commands

### Sources

| Command | Does |
|---|---|
| `csaw init [dir]` | Create a source: `csaw.yml`, `.csawignore`, `AGENTS.md`, three starter skills (`code-review`, `commit-message`, and `find-skills`, which tells an agent how to look for a skill with `csaw find` when it has none for the task), `git init`, and a first commit when it created the repository. Never overwrites files, and commits only the files it wrote: anything else in the folder is left for you to add. With no `dir`, works in the current folder only when it is empty; a folder that has files is made the source by naming it (`csaw init .`). Does not make a source of the home folder. Flags: `--preset <name>`, `--list-presets`, `--adopt` (start from the AI files in the current project: they are copied in with their permissions, the starter `AGENTS.md` and skills are left out, a file already in the directory is kept and the project's is listed as left out, and a `csaw.yml` already there is kept), `--name`. |
| `csaw source add <name> <path-or-url>` | Register a source. Accepts a local path, a git URL, or `gh:`/`gl:`/`bb:org/repo[#ref]`. A local path is used in place, so a path to a bare repository is refused, with the `file://` URL to add instead (a space in the path is written `%20` there, so the command can be pasted as it is). Remote sources are cloned immediately; when the clone fails the source stays registered and `csaw pull <name>` clones it later. Where a source of that name was removed earlier, the folder it left under `~/.csaw/sources` may be a clone of another repository: it is replaced by a clone of this one when everything in it is on its own remote, and when it holds a commit, an edit, or a stash that is nowhere else the source is not registered and the command says what the folder holds. A URL that holds a password is refused. Flags: `--priority <n>`; `--personal` (the source is your own: its files are mounted over the other sources' files and are never written into a project's lock; see [Personal sources](#personal-sources)). |
| `csaw source list` | List registered sources. One with nothing on this machine to read, because its local folder is gone or it was never cloned, is marked, with what puts it right. A [personal source](#personal-sources) is marked too, and has `personal: true` with `--json`. |
| `csaw source remove <name>` | Unregister a source. csaw's checkout of it stays on disk, and files mounted from it stay in each project until `csaw unmount`; the command says so. Adding the name again from the same repository takes the checkout up where it was; adding it from another repository does not use it (see `csaw source add`). |
| `csaw source clone <name> <dir>` | Clone a remote source to `<dir>` and switch the source to that working copy. csaw's own checkout is removed, so the command stops before cloning when that checkout, or the worktree of a project's pin under it, holds what exists nowhere else: a commit not pushed, a file not committed, a stash. Afterwards a project with files mounted from the source runs `csaw use` again to mount from the clone, and a pin on the source no longer holds (`csaw status` says so; `csaw unpin` drops it). |
| `csaw pull [source]` | Update remote sources. A local source has nothing to fetch; one whose folder is gone is an error that says so. Flag: `--stash` to stash uncommitted changes in the checkout first. A checkout that holds commits its remote lacks while the remote holds commits it lacks has diverged: csaw moves nothing and prints the command for each way out. A checkout that is a clone of another repository than the source is registered as (its `remote.origin.url`, compared as host and path, so two spellings of one repository are the same) is never pulled into: when it holds nothing of its own a clone of the registered repository takes its place, and otherwise csaw leaves it and says what it holds. `csaw use`, `csaw mount`, `csaw update`, and `csaw sync` read nothing from such a checkout, since the lock would give the registered URL beside a commit of the other repository. |
| `csaw push [source]` | Commit and push changes in a source. Flag: `-m <message>`. With no source, pushes the only one with changes. A commit already made in the checkout and not pushed counts as a change and is sent, with no new commit. When the remote refuses the push, the change stays as a commit in the checkout and the command says where. |
| `csaw fork <source/path>` / `csaw fork <mounted file>` | Copy a file into another source. Named as `<source>/<path>` it takes the source's version; named as a file mounted in this project (`.claude/rules/go.md`) it takes the mounted copy, with the edits made to it here. Flag: `--into <source>` (default: `default_fork_target`). Refuses protected files, a file that is a link out of its source, and a file csaw writes itself (the `CLAUDE.md` bridge, merged hooks). Never writes over a file the target source already has: the same file is left as it is, a different one stops the fork. A mounted file is forked only to the path this csaw places it from. |
| `csaw promote <source>/skills/experimental/<name>` | Move a skill from `skills/experimental/` to `skills/`. The source comes first. Refused when the source has no such experimental skill (the ones it has are listed) or already has a stable skill of that name. |
| `csaw find [words...]` | Search what your registered sources offer, mounted here or not: skills, agents, rules, instructions, hooks, and MCP fragments. It reads the checkouts as they stand on this machine (a project's pin where there is one) and fetches nothing, so it works offline; `csaw pull` first if you want the newest. Every word must be found in an item's name, description, path, or text. A word in the name counts most, then the description, the path, the text. With no words it lists everything. Each match gives the file to read as it is (`file`) and the pattern that mounts it (`mount`), as in `csaw mount paths "team/skills/code-review/**" --keep`. Flags: `--kind skills\|agents\|rules\|instructions\|hooks\|mcp`, `--source <name>`, `--experimental` (include items under an `experimental/` folder), `--limit <n>` (default 20; `0` for all). |
| `csaw lint [dir]` | Check every skill in a source against the [lint rules](#lint-rules): the source in the current folder, the folder named, or a registered source with `--source <name>`. It changes nothing. Exits 4 when a skill breaks an error rule, and with `--strict` when one breaks any rule. `--rules` lists the rules. A folder with no `csaw.yml` and no `skills/` is not a source and is refused. |
| `csaw propose [path...]` | Put the edits made to mounted copies in this project on a new branch of the source they came from, for its owners to review. With no path, every edited copy; with paths, those files or everything under those folders. For each source it makes one branch at the commit the copies were mounted from, holding one commit: the edited files and nothing else. It pushes the branch to the source's remote and prints its name. csaw opens no pull request, since it makes no connection of its own: open one for the branch where the source is hosted. The branch is made in a temporary worktree, so the source's checkout, the branch it is on, and any work in progress there are not touched, and the project keeps its edited copies. The default name is `csaw/propose-<id>`, worked out from the edit, so proposing the same edit again finds the same branch and only pushes it. Flags: `-m <message>` (default: names the files), `--branch <name>`, `--no-push` (make the branch in csaw's checkout of the source and send nothing). Only copies can be proposed: a link is already the source's own file (`csaw push`), and a file csaw writes itself (`CLAUDE.md` from `AGENTS.md`, merged hooks) has no file in the source. It stops, changing nothing, when the source is not registered on this machine (as after `csaw sync --from`), when the source is a plain folder with no repository of its own, when the source's commit does not hold what was mounted, when a branch of that name already holds something else, and when two copies of one source file were edited differently, until you name one. |

### Profiles and mounting

| Command | Does |
|---|---|
| `csaw profile list` | List profiles across all sources. A profile that cannot be resolved, because it extends a profile that is not there or extends itself, is listed after the others with the reason, and does not hide them. A registered source that cannot be read on this machine is named too, with what to do about it. |
| `csaw profile show <profile>` | Show a profile's resolved includes and excludes. |
| `csaw use <profile>` | Mount a profile, replacing the current mount, files from a [personal source](#personal-sources) included. |
| `csaw mount` | Pick a profile interactively. |
| `csaw mount profile <name>` | Same as `csaw use <name>`. |
| `csaw mount paths <pattern>...` | Mount paths or globs without a profile, e.g. `'team/rules/**'`. |
| `csaw mount --restore` | Mount the previous selection again. |
| `csaw sync` | Mount exactly what `.csaw/lock.yml` describes: the locked files, from the locked source commits, for the locked tools. Verifies every file against the lock and never rewrites it. Flags: `--yes` (register and clone sources the lock names without asking), `--force` (move files that are in the way aside; they come back on unmount), `--from <bundle>` (mount from a file `csaw bundle` wrote: no source is read, registered, or fetched; see [Bundle file](#bundle-file)), `--expect-digest <digest>` (mount nothing unless the lock has this [digest](#lock-digest)). It mounts nothing that the project's policy or an organization policy forbids. Files from a [personal source](#personal-sources) are not in a lock, and sync leaves them as they are. See [How sync resolves sources](#how-sync-resolves-sources). |
| `csaw bundle` | Pack what `.csaw/lock.yml` describes into one file: the lock, and every source file its entries are made from, at the commits it records. It is for a machine that has the project and cannot reach the sources: a build with no network, a sandbox, an image. It reads the sources as `csaw sync` does, so it runs where `csaw sync` works, and it checks the bundle against the lock before writing it. Flag: `-o <file>`, also `--out` (default `context.csawbundle`). A lock whose entries are links (symlink mode) is refused: a link has no content of its own to pack. A bundle holds your sources' files as they are, so hand it out as you would the sources. See [Bundle file](#bundle-file). |
| `csaw hook install` / `csaw hook remove` / `csaw hook status` | Add, take out, or report one `SessionStart` hook in your own settings for each tool: Claude Code's `~/.claude/settings.json` (or the folder `CLAUDE_CONFIG_DIR` names) and Codex's `~/.codex/hooks.json` (or the folder `CODEX_HOME` names). Each tool's hook says which tool runs it: `csaw hook session-start --tool claude` and `csaw hook session-start --tool codex`. `install` adds it beside the hooks the file already has and changes nothing else; run again, it adds nothing. `remove` takes out that hook and leaves the file and everything else in it. Both write the rest of the file back as it stands (the order of its keys, its indentation and line endings, and each value as it is written), so `remove` after `install` gives back the file there was. With no `--tool`, each tool whose folder is on this machine. A settings file that is a link is changed where it points. Where a dotfile manager owns the file, `csaw hook install --dry-run` prints each tool's hook as JSON to add to the managed copy. In the result of all three, `hooks[]` has one object for each tool: `tool`, `path`, `command` (what that tool's hook runs), `installed`, `changed`, and in a dry run of `install`, `hook` (the hook itself); `csaw_on_path` says whether a `csaw` is there for the hook to find. Codex runs a hook only after you have reviewed it: start Codex and run `/hooks` once after installing. `install` warns when `csaw` is not on the `PATH`, since the hook runs it by name. Flag: `--tool claude\|codex` (repeatable). |
| `csaw hook session-start` | What the hook runs; you do not run it yourself. It is `csaw sync` with nobody to answer. It mounts what the project's lock describes from sources this machine has already registered. It never registers a source, never moves a file that is in the way, and whatever the sync comes to it exits 0, so it cannot stop a session from starting. Outside a git repository, and in a project with no lock (unless it is a linked worktree of a checkout that has context mounted), it does nothing and prints nothing. It prints one line when it changed the project's files or could not, and nothing when the project was already in sync: the tool puts what it prints in front of the agent. A file edited in the project that the sync replaced is counted in that line, and the edited copy is kept in `.csaw-stash/modified/`. A session the hook mounts files in has already started, and Claude Code reads a project's instructions and looks for its skills before the hook has finished. `--tool` says whose hook this is, and what is printed is what that tool takes. With `--tool claude` it is one line of JSON as Claude Code reads it from a `SessionStart` hook (`hookSpecificOutput`, with `hookEventName`, `additionalContext`, and `reloadSkills`): the line; after it the text of the instruction file this run wrote (`AGENTS.md` where the project's `CLAUDE.md` is the one csaw generates to load it, and otherwise `CLAUDE.md`), when the file holds what the lock records and line and text are within 9,000 bytes, and otherwise a word to the agent to read that file; and a request to look for skills again. Instructions the session started with are not given again. Claude Code loads `.claude/rules` only as a session starts, so where this run wrote rule files the agent is told to tell you that a new session will have them. With `--tool codex`, and with no `--tool`, it is the line in plain words, which also tells the agent that the session may not have loaded the mounted files, to read `AGENTS.md` (or `CLAUDE.md` where that is the one mounted) now, and to tell you that a new session loads the rest. Another value for `--tool` is a usage error (exit 2), and nothing is mounted. Flag: `--tool claude\|codex`. |
| `csaw unmount [pattern...]` | Remove mounted files (all, or those matching project paths) and put back the originals they displaced. A partial unmount rewrites the lock; a full unmount deletes it unless it is committed. When nothing is left mounted and `.csaw-stash/modified/` still holds edits kept earlier, unmount names them. Unmounting a personal file brings back the file it was mounted over; see [Personal sources](#personal-sources). Safe to run again after a mount or unmount that was cut short; see [Rules](#rules). |
| `csaw pin <source>@<ref>` / `csaw unpin <source>` | Hold a remote source at a branch, tag, or commit for this project, in a git worktree of its own; run `csaw use` again to mount the pinned files. Files already mounted from the source stay as they are until then, and `pin` and `csaw status` say so. `unpin` goes back to the default checkout: it takes each copy you have not edited, and the merged hooks, from there, and rewrites the lock. It moves only what was mounted from the pin and adds nothing: a file the default checkout has and the pinned version did not is named, with the `csaw use` that mounts it. If the default checkout lacks a file that is mounted from the pin, it stops before it changes anything and names the file. |
| `csaw show <path>...` / `csaw hide <path>...` | Remove a path from, or add it to, `.git/info/exclude`. `hide` adds nothing for a path git tracks, which git shows whatever is excluded, and says so. It adds nothing either for a path where there is no file and nothing is mounted: the entry would hide the next file written there. A pattern (`*.log`) is taken as written. |

Flags shared by `use` and `mount`:

| Flag | Effect |
|---|---|
| `--tools claude,codex` | Tools to write for, overriding config. A name csaw does not mount for is refused before anything changes, and so is a value that names no tool (`--tools ""`, as a script with an empty variable gives it). |
| `--kind <kinds>` | Only these kinds: `instructions`, `rules`, `agents`, `skills`, `hooks`, `mcp`, `ignore`. |
| `--mode copy\|symlink` | Placement mode, overriding config. Default `copy`. |
| `--keep` | Add to the current mount instead of replacing it. Without `--tools` and without a committed lock, the files are written for the tools the mount already has, so adding one skill does not drop a tool. |
| `--force` | Mount over files that are in the way. They are kept in `.csaw-stash/`, no more readable there than they were, and come back on unmount. Not needed for a file that already holds what would be mounted; see [Rules](#rules). |
| `--skip-conflicts` | Leave files that are in the way as they are and mount the rest. csaw names the paths it left. When the file left is `AGENTS.md`, the generated `CLAUDE.md` is not written either, and csaw says so: all that file does is load `AGENTS.md`. The choice for a repository you don't own, where the file in the way is one git tracks. |
| `--exclude <glob>` | Leave out matching files (repeatable). |
| `--include-experimental` | Include paths under an `experimental/` folder. |
| `--include-ignored` | Include paths matched by `.csawignore`. |
| `--frozen` | Refuse to mount anything that differs from `.csaw/lock.yml`. Files from a [personal source](#personal-sources) are not in a lock and are not compared. |
| `--profile <name>`, `--restore` | `csaw mount` only. |

### Health

| Command | Does |
|---|---|
| `csaw status` | Sources (a pinned one as `name@ref`), what is mounted and for which tools, how the mount relates to the lock, drift counts, the commit mounted files came from next to each checkout's current commit, and uncommitted edits in source checkouts. It also names a registered source that cannot be read on this machine, and the edits kept in `.csaw-stash/modified/`, which stay after unmount. Where there is a lock it gives the lock's [digest](#lock-digest) and the [context budget](#context-budget): about how many tokens the mount asks an agent to read, and how many of those at the start of every session. Flag: `--json`. |
| `csaw report` | Write one HTML page that shows the project's context, and open it in the browser. The page has eight parts: whether the mount matches the lock, with the lock's [digest](#lock-digest), the tools, the profiles, and how many files are fine, behind, edited, missing, or broken; what changed in the lock, as `csaw lock diff` says it: the sources that moved and between which commits, the files that came, went, or changed, how the context moved, and the digest before and after; the [context budget](#context-budget) as a bar split by kind, against any limit a policy sets; a drawing of which source each file comes from and which tool reads it; each rule of the project's [policy](#policy-file) and of each [organization policy](#organization-policy), with the policy that set it, whether the project meets it, and a link to the finding where it does not; what `csaw audit` finds, with the command that fixes a finding where there is one; every mounted file, to search and filter, with its hash, its path in the source, the commit, and how it is mounted; and what the registered sources hold that is not mounted here, with the command that mounts each. It reads what `csaw status`, `csaw audit`, `csaw find`, and `csaw lock diff` read, and changes nothing in the project, in a source, or in a tool's settings. Flags: `--out <file>` (`-o`: write the page there; without it the page goes to one file for each project under `~/.csaw/reports/`, written over on each run), `--no-open` (write the page and leave the browser alone), `--compare <revision>` (count the lock's changes from that revision in place of the last commit: a branch, a tag, a commit, or the path of a lock file, as `csaw lock diff <revision>` takes them, so `--compare origin/main` shows what a pull request does; a revision git does not know is a usage error, exit 2, and no page is written). The browser is opened only for a person at a terminal, by the test under [Running with nobody to answer](#running-with-nobody-to-answer): never with `--json`, in CI, or when csaw's input is not a terminal. It exits zero when the page is written, whatever the page says; `csaw check` and `csaw audit` are the commands that fail on what they find. See [Report page](#report-page). |
| `csaw inspect` | Sources, pins, and every mounted file grouped by source and kind. Flag: `--source <name>`. |
| `csaw check` | List mounted files that are edited, missing, broken, or behind their source. Exits 4 if any needs attention; a file that is only behind does not when a committed lock matches the mount. When every file is healthy and the lock describes a different mount (a branch with an older lock was checked out, say) it says so and still exits zero; `csaw audit` is the command that fails on that. It also exits non-zero, saying whose clone it is, when csaw's checkout of a source with files mounted here is a clone of another repository than the source's: the files are compared with that checkout. Flag: `--json` (same exit status; a source in that state carries `foreign_origin`, as it does in `csaw status --json`). |
| `csaw update` | Refresh missing and stale files, re-merge missing hooks, and merge again the hooks of a source whose `hooks/hooks.json` changed; never overwrites edits. A copy that already holds what its source holds is recorded as current. Rewrites the lock when it changes anything, also when it fails part-way. With nothing to refresh, it writes the size of each file into a lock that describes this mount and has no sizes (one written by v0.11.0 or earlier), and says so. When the hooks it takes out were the last thing mounted, it leaves the project as `csaw unmount` does: its records go, and so does a lock that is not committed. For a mount of links, which has nothing to refresh, it moves the lock and the commit on record to what the sources hold now. It adds no file and removes none: it names the files that are new in a source since the mount and that a mounted profile covers, and the files whose source file is gone, and gives the command for both (`csaw use <profile>`). It fetches nothing to find them, and a source with no commit on record (a plain folder) is not asked. It copies only from a checkout that holds the commit the mount came from: when that commit is on the source's remote and the checkout does not include it (it is behind, or has commits of its own beside it), the update stops with `source.behind_mount` before changing anything, since the checkout's files are not a newer version; `csaw pull <source>` brings the checkout up to date. A pinned source is not checked. |
| `csaw diff <path>` | Unified diff of a mounted file against its source. Lines marked `-` are the mounted file's and lines marked `+` the source's, so it reads as what taking the source's version would change; an edit of yours shows as the `-` lines. A file csaw writes itself, such as the `CLAUDE.md` that imports `AGENTS.md`, has no source file to compare with, and the command says so. |
| `csaw verify` | Check that every file `.csaw/lock.yml` lists is in the project and holds exactly what the lock says, by content hash. It reads the lock and the project's files and nothing else: no source has to be registered, nothing is fetched, nothing is changed. It is the check for a place that has the files and not the sources. Flags: `--expect-digest <digest>` (also fail unless the lock has this [digest](#lock-digest)), `--bundle <file>` (check a file `csaw bundle` wrote in place of the project: that it holds every source file its lock needs, each with the content the lock records), `--strict`. Hooks csaw merged into a tool's own hooks file are recorded in the lock by a hash of the hooks, not of the file, so only the machine that merged them can check them; elsewhere they are listed as unchecked, which `--strict` makes a failure. Exits 4 when a file is missing, changed, or replaced, or the digest is not the expected one. A file from a [personal source](#personal-sources) mounted over a locked one is not the locked file, so verify reports the path as changed; it names the personal source (`personal` in the JSON), since `csaw sync` leaves such a file where it is and `csaw unmount` is what brings the locked one back. |
| `csaw which <path-or-skill>` | Say where one mounted file came from: its source and URL, the file's path in the source, the commit, and the content hash. Give a file in the project, a skill's folder, or a skill's name (`csaw which code-review`). It reads this machine's record of the mount, or `.csaw/lock.yml` where there is no such record, and nothing else. It is made to be called by something else: a hook that fires when an agent uses a skill can record the answer, and so keep the skill's version with every use. A path csaw did not mount is an error (`which.not_mounted`), and so is a name that two different skills share (`which.ambiguous`). |
| `csaw lock digest` | Print the lock's [digest](#lock-digest): one value that stands for everything the lock commits the project to. Flag: `--file <path>` (read that lock file in place of the project's). |
| `csaw lock diff [<from> [<to>]]` | Say in words what a change to the lock does: which sources move to which commits, which files come, go, or change, how much the context grows or shrinks, and the digest before and after. `<from>` and `<to>` are git revisions (a branch, a tag, a commit) or paths of lock files. With none, the lock in the working tree is compared with the one last committed; with one, the working tree's with that revision's. A revision that has no lock is read as an empty one. It changes nothing. |
| `csaw audit [path]` | Check the mounted context against `.csaw/policy.yml`. Flags: `--lock` (check `.csaw/lock.yml` against the policy instead, without looking at any mount, sources, or network), `--strict` (fail on warnings), `--json`, `--init` (write a starter policy), `--force` (with `--init`, overwrite), `--policy <file>` (check against that policy file in place of the project's own; for CI, a copy the pull request cannot change), `--expect-digest <digest>` (fail unless the lock has this [digest](#lock-digest): `lock.digest.mismatch`). An [organization policy](#organization-policy) is checked as well as the project's, and `--policy` does not stand in for it. Exits 4 when a finding is an error, and with `--strict` when one is a warning. With or without a policy, the audit of a mount fails when csaw's checkout of a source in use is a clone of another repository than the one the source is registered at (`source.checkout.foreign`), and lists MCP servers that `csaw mcp sync` merged into Codex's settings (`mcp.merged`), which the policy's rules cover as `mcp` from their source. |

### MCP, vendoring, and export

| Command | Does |
|---|---|
| `csaw mcp sync codex --from <source>` | Preview merging `<source>/mcp/codex.toml` into `.codex/config.toml`. Flags: `--apply` (write), `--remove` (delete csaw's section), `--dry-run` (with `--apply` or `--remove`, write nothing and list the steps), `--force` (with `--apply` or `--remove`, go ahead although the section was edited by hand). The section carries a checksum of what csaw wrote; when the section no longer matches it, `--apply` and `--remove` change nothing and say so. `--apply` also changes nothing when the file would not parse with the servers added, which is the case when it writes `mcp_servers` as one inline table: write each of your servers as its own `[mcp_servers.<name>]` table first. `csaw status` and `csaw audit` list the merged servers, and a full `csaw unmount` says they are still there. csaw does not hide `.codex/config.toml` from git as it hides mounted files, since it is the tool's own settings file, and `--apply` says so when it creates the file. `--remove` also removes the file when nothing else is left in it and git does not track it, and the `.codex` folder when that is then empty; its result has `file_removed`. |
| `csaw vendor add <name> <url>` | Declare a vendor in the current source's `csaw.yml`. Flags: `--ref` (a branch, tag, or commit; the remote's default branch without it), `--include <glob>`, `--exclude <glob>`. Run inside the source directory, like all `vendor` commands: each one refuses a folder that has no `csaw.yml` and is not a registered source. |
| `csaw vendor sync [name]` | Bring `vendor/<name>/` to what the vendor's ref names upstream now, record the commit, hashes, and content findings in `vendor.lock.yaml`, and run the configured scanner. A file that is executable upstream is vendored executable, and `csaw vendor promote` keeps the bit; no other part of a file's mode is carried over. A vendor that moved is printed with the commit it was at; one whose ref is a tag or a commit stays where it is. With no name every vendor is synced, in name order, and one that fails does not stop the others: the command names those at the end and exits non-zero. Links that lead out of the fetched repository are left out and listed. A sync empties the folder first, so it stops when a vendored file was edited or the folder holds a file csaw did not put there (a folder of that name the source already had, included). Flag: `--force` to overwrite the edits and delete those files. |
| `csaw vendor list` | Declared vendors and their sync state. |
| `csaw vendor audit` | Content findings and drift. Flag: `--no-network` to skip the upstream check. |
| `csaw vendor promote <vendor>/<path> --into <dest>` | Copy a vendored file into the source. Refuses a file the last sync flagged (or any file of a vendor the scanner failed) unless `--accept-findings`, and a destination that already exists unless `--force`; neither flag stands in for the other, and the command says which findings were accepted. Always refuses a file that changed since the sync. |
| `csaw vendor remove <name>` | Remove the declaration and `vendor/<name>/`. Stops, changing nothing, when the folder holds a vendored file edited since the last sync or a file csaw did not put there; `--force` deletes it anyway. A name that is not one plain folder name loses its declaration and no folder. |
| `csaw export plugin <source>[/<profile>] --out <dir>` | Write a plugin. Flags: `--format claude-code\|agent-plugins` (default `claude-code`), `--name`, `--version`, `--description`, `--author` (Claude Code format), `--force`, `--no-mcp` (leave the source's MCP servers out of the plugin, where servers are handed out some other way), `--check` (write nothing, and exit 4 when `--out` is not what an export would write now: each file that is missing, changed, or extra is named; for a pipeline that publishes the plugin from the source). The same source at the same commit, with the same flags, exports to the same bytes. `--out` must be new or empty; `--force` replaces an earlier export there and refuses a folder that is not one, so a mistyped `--out` is not emptied. A `.git` in `--out` is kept and does not count as content: a plugin can live in a repository of its own. |
| `csaw export marketplace <source> --out <dir>` | Write a Claude Code marketplace with one plugin per profile. Flags: `--name`, `--owner` (also recorded as each plugin's author), `--description`, `--version`, `--force`, `--no-mcp`, `--check` (as for `csaw export plugin`, over `marketplace.json` and every plugin, and over anything else in the two folders an export writes into, `.claude-plugin/` and `plugins/`: the folder of a plugin whose profile the source no longer has is extra, and so is a file there that no export wrote). `--force` also removes the folder of a plugin the source no longer has, when that folder holds an earlier export; the result's `removed` names those plugins. A file in the two folders that no export wrote is named and left. Other files at the top of `--out` (a README, a licence) are the repository's: an export neither reads nor removes them. |

### Configuration

| Command | Does |
|---|---|
| `csaw config set <key> <value>` | Set `tools`, `mount_mode`, `default_fork_target`, or `scanner`. |
| `csaw config get <key>` / `csaw config list` | Show configuration. |
| `csaw version` | Print the version. With `--json`: `version`, `lock_version` (the lock format this csaw writes), and `contract` (a number that goes up when the [`--json` contract](#scripts-and-agents) gains something). |
| `csaw completion <shell>` | Print a shell completion script. |

## Scripts and agents

What csaw promises a program that runs it: an agent, a script, a pipeline. Like the lock format, this only grows. A later csaw adds fields, codes, and commands, and does not rename one or give it another meaning.

### One JSON document

Every command takes `--json`. With it, standard output holds exactly one JSON document and nothing else, and csaw asks no question. The text of an error is still written to standard error.

A command that reports prints its own report: `status`, `check`, `inspect`, `diff`, `audit`, `verify`, `which`, `find`, `lint`, `lock digest`, `lock diff`, `config get`, `config list`, `source list`, `profile list`, `profile show`, `vendor list`, `vendor audit`, `hook status`, and `version`. Every other command prints a result document, and so does a reporting command that failed before it had a report:

```json
{
  "ok": true,
  "command": "csaw use",
  "dry_run": false,
  "result": {
    "profiles": ["team/backend"],
    "tools": ["claude"],
    "files": [".claude/rules/go.md", "AGENTS.md", "CLAUDE.md"],
    "sources": ["team"],
    "placed": 3,
    "unchanged": 0,
    "removed": 0,
    "restored": 0,
    "stashed": 0,
    "skipped": [],
    "kept_edits": [],
    "shadowed": [],
    "lock": { "path": ".csaw/lock.yml", "present": true, "digest": "sha256:ea94cb9f…" }
  },
  "messages": []
}
```

| Field | Meaning |
|---|---|
| `ok` | `true` when the command did what it was asked. |
| `command` | The command that ran, as `csaw <name>`. |
| `dry_run` | `true` when `--dry-run` was given. |
| `result` | What the command did. Its fields depend on the command. Left out when the command failed, with three exceptions: a dry run keeps its plan, a check that found something keeps what it found, and a command that can fail with part of its work done says which part (`pull`, `update`, `vendor sync`, and a `propose` whose push failed). |
| `error` | Present when `ok` is `false`. See [Errors and exit status](#errors-and-exit-status). |
| `messages` | What csaw would have printed for a person, in order. Each has a `level` (`text`, `info`, `ok`, `warn`, or `error`) and a `text`. |

`use`, `mount`, and `sync` give the result above. `placed`, `unchanged`, `removed`, and `restored` count files; `stashed` counts the project's own files moved aside; `skipped` lists the paths left alone under `--skip-conflicts`; `kept_edits` lists edited copies set aside. `shadowed` lists each path that more than one source had a file for: `path`, `from` (the source whose file is mounted there), `over` (the sources whose file was left out), and `why`: `priority`, `protected`, `personal` (`from` is a [personal source](#personal-sources), whose files go over the others'), or `hooks` (a personal source's hooks were left out for another source's). A person who runs the command is told the same in a line of text.

`report` reports with a page, so what it prints is a result document that names the file: `report` (the full path of the page it wrote), `bytes` (the page's size), `opened` (whether csaw handed the page to the browser, which it never does with `--json`), and `compared_with` (what the page counts the lock's changes from: the revision `--compare` named, as it was given, or `HEAD`). The page is for people and what is inside it is not a contract; see [Report page](#report-page).

### Dry run

Every command that changes something takes `--dry-run`: `use`, `mount`, `sync`, `update`, `unmount`, `pin`, `unpin`, `bundle`, `init`, `source add`, `source remove`, `source clone`, `pull`, `push`, `fork`, `promote`, `propose`, `vendor add`, `vendor sync`, `vendor promote`, `vendor remove`, `export plugin`, `export marketplace`, `mcp sync`, `show`, `hide`, `config set`, `hook install`, `hook remove`, `hook session-start`, and `audit` (for `--init`).

With it the command changes nothing in the project, in a source, in the folder it was told to write, or in a tool's settings, and fetches nothing: it plans from what is on this machine and lists the steps. The one thing it may still do is make csaw's own empty folders under `~/.csaw`, as every command does the first time csaw runs. `csaw report` takes no `--dry-run`: the one file it writes is the page it reports with, and it changes nothing in a project, a source, or a tool's settings. With `--json` the steps are `result.plan`:

```json
{ "action": "add", "path": ".claude/rules/go.md", "source": "team", "detail": "…" }
```

`action` is a short verb: `add`, `replace`, `update`, `remove`, `keep`, `leave`, `write`, `merge`, `clone`, `fetch`, `push`, `ask`, and others as a command needs them. `path`, `source`, and `detail` are there when they apply. A dry run ends as the command would where it can tell: one that would stop to ask ends with the same error and exit status, with the plan beside it, and the step it would ask about has the action `ask`.

### Errors and exit status

```json
{
  "ok": false,
  "command": "csaw sync",
  "dry_run": false,
  "error": {
    "code": "sync.sources_unregistered",
    "class": "decision",
    "exit": 3,
    "message": "the lock uses 1 source not registered on this machine. …",
    "decision": {
      "question": "Register and clone the sources this project's lock names?",
      "sources": ["team"],
      "options": [
        { "flag": "--yes", "does": "registers and clones them, then mounts what the lock describes" }
      ]
    }
  },
  "messages": []
}
```

The exit status says what kind of failure it was, with or without `--json`:

| Exit | `class` | Meaning |
|---|---|---|
| 0 | | Done. |
| 1 | `failed` | csaw could not do it. |
| 2 | `usage` | The command line is wrong: an unknown command or flag, a missing argument, flags that do not go together. |
| 3 | `decision` | csaw stopped where it would have asked a person. Nothing was changed. `error.decision` holds the `question`, the `paths` or `sources` it is about, and `options`: each answer as the `flag` (or argument) that gives it and what it `does`. Run the command again with one of them. |
| 4 | `findings` | A check ran and found something: `check`, `audit`, `verify`, `lint`, `export --check`, a mount with `--frozen`, a sync the policy forbids, a lock that does not have the expected digest. |

Up to v0.11.0, `csaw check` and `csaw audit` exited 1 when they found something. A script that tests for non-zero is not affected; one that tests for exactly 1 is.

`error.code` does not change between releases:

| Code | Class | When |
|---|---|---|
| `usage` | usage | The command line is wrong. |
| `failed` | failed | A failure with no code of its own; `message` says what. |
| `busy` | failed | Another csaw command was changing mounts in this repository, and still was after five minutes. |
| `source.none` | failed | No source is registered on this machine. |
| `source.sign_in` | failed | The source's host refused git: no credentials, or not the right ones. |
| `source.unreachable` | failed | git could not clone or fetch a source, and the host did not refuse the sign-in: the address is wrong, the repository is gone, or the network is down. `message` is git's. From `csaw sync`, `csaw pull <source>`, and `csaw source add`. |
| `source.dirty` | failed | A source's checkout has uncommitted changes that the command would have to move. |
| `source.diverged` | failed | A source's checkout and its remote each hold commits the other lacks. |
| `source.behind_mount` | failed | `csaw update` would copy from a checkout that does not include the commit the project's files came from, though the source's remote has that commit. `csaw pull <source>` brings the checkout up to date. |
| `source.foreign_checkout` | failed | csaw's checkout of a source is a clone of another repository than the one the source is registered at. |
| `source.push_failed` | failed | The remote refused a push, from `csaw push` or `csaw propose`. The commit or branch stays on this machine. |
| `lock.missing` | failed | The command needs `.csaw/lock.yml` and there is none. |
| `lock.newer` | failed | The lock is in a later format than this csaw reads. |
| `lock.invalid` | failed | The lock cannot be read as a lock, or holds a value csaw will not act on (a source name, URL, ref, or commit that is not one, or a path that leaves the project). Nothing was fetched or mounted. |
| `lock.conflict` | failed | The lock holds git's merge conflict markers: two branches changed it. No command reads it or writes over it until one side is taken (`git checkout --theirs .csaw/lock.yml` or `--ours`, then `git add`). |
| `lock.digest_mismatch` | findings | `--expect-digest` was given and the lock has another digest. |
| `mount.conflict` | decision | Files csaw did not place are in the way. Options: `--force`, and `--skip-conflicts` where it applies. |
| `mount.profile_needed` | decision | `csaw mount` was given nothing to mount and there is nobody to pick. Options: each profile, as the argument that mounts it. |
| `mount.nothing_matched` | failed | The patterns, profile, or kinds match no file in any source. |
| `mount.frozen` | findings | `--frozen` was given and the mount would differ from the lock. |
| `sync.sources_unregistered` | decision | The lock names sources this machine has not registered. Option: `--yes`. |
| `sync.sources_unfetchable` | failed | The lock names a source it has no URL for: a folder on the machine that wrote it. |
| `sync.source_conflict` | failed | A source of the lock's name is registered here for another repository. |
| `sync.mismatch` | failed | The sources do not give what the lock records: a file is missing, has another hash, is placed at another path by this csaw, or has another size than the lock says. Nothing was changed. |
| `sync.forbidden` | findings | The project's policy or an organization policy forbids what the lock would mount. |
| `check.attention` | findings | A mounted file is edited, missing, or broken. |
| `check.foreign_checkout` | findings | Files are mounted from a source whose checkout is a clone of another repository. |
| `audit.failed` | findings | The audit has a finding that is an error, or with `--strict` a warning. |
| `verify.failed` | findings | A file the lock lists is missing, changed, or replaced. |
| `verify.unchecked` | findings | `--strict` was given and an entry could not be checked from the lock alone. |
| `lint.failed` | findings | A skill breaks an error rule, or with `--strict` any rule. |
| `export.stale` | findings | `--check` was given and `--out` is not what an export would write now. |
| `which.not_mounted` | failed | csaw did not mount that path or skill in this project. |
| `which.ambiguous` | failed | Two different skills of that name are mounted here; name the file. |
| `bundle.sources_missing` | failed | `csaw bundle` needs a source the lock names and this machine has not registered. |
| `bundle.symlink_mode` | failed | The lock's entries are links, which a bundle cannot hold. |
| `bundle.invalid` | failed | The file is not a bundle csaw wrote, or holds something a bundle never holds. |
| `bundle.unreadable` | failed | The bundle file cannot be read. |
| `bundle.other_lock` | failed | The bundle was made for another lock than the project's. |
| `bundle.damaged` | failed | The bundle's files are not what its lock records. |
| `propose.nothing_mounted` | failed | Nothing is mounted in this project. |
| `propose.nothing_edited` | failed | No mounted copy was edited, or the path named is a link or a file csaw writes itself. |
| `propose.not_mounted` | failed | csaw did not mount the path named. |
| `propose.two_edits` | failed | Two copies of one source file were edited differently; name one. |
| `propose.source_unknown` | failed | The edited files came from a source that is not registered on this machine. |
| `propose.not_a_repository` | failed | The source is a plain folder with no repository of its own. |
| `propose.base_moved` | failed | The source, at the commit on record, does not hold what was mounted. |
| `propose.branch_taken` | failed | A branch of that name is already in the source and holds something else. |

### Running with nobody to answer

csaw asks a question only when its input is a terminal, `CI` is not set in the environment, and `--json` was not given. Everywhere else (a pipe, a pipeline, an agent's shell) it stops with a `decision` error in place of the question, having changed nothing. So a run with nobody there never registers a source, and never moves a file that is in the way, unless the flag that says so is on the command line: `--yes`, `--force`, `--skip-conflicts`. `csaw hook session-start` goes one step further and takes no such flag: it uses only sources that are already registered.

## Files

### Per machine: `~/.csaw/`

Set `CSAW_HOME` to use a different directory.

| Path | Contents |
|---|---|
| `config.yml` | Registered sources, plus the keys below. A source added with `--personal` has `personal: true`; see [Personal sources](#personal-sources). |
| `sources/<name>/` | Checkouts of remote sources; `.worktrees/` inside holds per-project pins. |
| `state/` | Restore snapshots, the vendor cache and scanner logs (`vendor-cache/`), records of MCP merges (`mcpmerge/`), and the files of the bundle each project was last synced from (`bundles/<project>/`; see [Bundle file](#bundle-file)). |
| `reports/` | The page `csaw report` writes when `--out` does not say where: one file for each project, `<folder name>-<12 characters>.html`, written over on each run. Nothing reads them back, so they can be deleted at any time. See [Report page](#report-page). |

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
| `context.csawbundle` | Written by `csaw bundle` where you ask for it; this is the default name. See [Bundle file](#bundle-file) | No: it is built from the lock, and holds your sources' files |
| `.csaw/lock.yml` | Sources, commits, tools, and file hashes of the current mount, without the files of a [personal source](#personal-sources). See [Lock file](#lock-file) | To share the project's context; hidden and removed on unmount until you do |
| `.csaw-stash/` | `mount-state.json`, displaced originals, and `modified/` (edited files kept on unmount) | No; excluded from git |
| `.git/info/exclude` | One entry per mounted path, plus `.csaw-stash` and an uncommitted lock, under `# csaw-managed` | Not tracked by git |
| `.claude/settings.local.json`, `.codex/hooks.json` | Your hooks plus csaw's merged hooks | Per your own practice |
| `.codex/config.toml` | Your settings plus a marked csaw MCP section, after `csaw mcp sync` | Per your own practice |

### Lock file

`.csaw/lock.yml` is written by csaw; don't edit it by hand.

```yaml
version: 1
generated_at: "2026-01-01T00:00:00Z"
written_by:
  csaw: 0.12.0
  content_hash: sha256
  token_estimate: bytes/4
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
    bytes: 412
```

| Field | Meaning |
|---|---|
| `generated_at` | When the content last changed. Rewriting an identical lock leaves the file untouched. |
| `written_by.csaw` | The version of csaw that wrote the lock. |
| `written_by.content_hash` | The hash `content_sha256` is made with: `sha256`. |
| `written_by.token_estimate` | The rule the [context budget](#context-budget) is worked out by: `bytes/4`. A lock written by v0.11.0 or earlier has no `written_by`, and is read as before. |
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
| `entries[].bytes` | The size of those bytes. Left out for an empty file, and in a lock written by v0.11.0 or earlier. csaw writes it with the hash, and holds it to the content: `csaw sync` mounts nothing from a lock that records another size for a file than its content has, `csaw verify` and `csaw check` report one, and `csaw update` writes the sizes again. |

Two locks are the same when everything but `generated_at`, `written_by`, and the sizes matches. A lock is rewritten only when what it describes changes, with one exception: a lock that has no sizes gains them, once, the next time `use`, `mount`, or `update` records the same mount. `csaw sync` never rewrites a lock.

#### Lock digest

`csaw lock digest` prints one value for everything the lock commits the project to: `sha256:` and 64 hex digits. It covers the tools; each source's name, kind, URL, requested ref, and commit; and each entry's path, source, source path, mode, and content hash. It leaves out `generated_at`, `written_by`, `profiles`, and `bytes`, none of which changes what is mounted. So two locks with the same digest mount the same files from the same commits, and a digest changes only when the mount does. The URL is taken as the lock writes it: the same repository written as SSH in one lock and as HTTPS in another gives two digests.

The digest is for holding a project to a lock that was approved, from somewhere a pull request cannot write: a CI variable, an approval record, a deployment's configuration. A pull request can change the lock and the policy together; it cannot change a digest kept elsewhere.

```bash
csaw audit --lock --expect-digest "$APPROVED_DIGEST"   # fails with lock.digest.mismatch
csaw sync --expect-digest "$APPROVED_DIGEST"           # mounts nothing on a mismatch
csaw verify --expect-digest "$APPROVED_DIGEST"         # and the files are the lock's
```

`--expect-digest` takes the value with or without `sha256:` in front. The digest is also `lock.digest` in `csaw status --json`, `lock_digest` in `csaw audit --json` and `csaw which --json`, and `result.lock.digest` after a mount.

It is computed as the SHA-256 of this JSON, written with no spaces, `sources` sorted by name and `entries` by path, `tools` sorted, and an absent value written as an empty string:

```json
{"format":"csaw-lock-digest-1","tools":["claude"],"sources":[["<name>","<kind>","<url>","<ref_requested>","<ref_resolved>"]],"entries":[["<path>","<source>","<source_path>","<mode>","<content_sha256>"]]}
```

#### Context budget

csaw estimates how much a mount asks an agent to read by one fixed rule: a token for every four bytes, rounded up for each file. It is not what any model's tokenizer would count, and it does not change when the model does. That is what makes it fit to write in a lock and to hold a project to: the same files give the same number on every machine and in every release.

A file mounted for two tools is counted once, since each tool reads its own copy. `always_tokens` is the part a tool reads at the start of every session, instructions and rules; skills and agents are read when they are used, apart from their descriptions.

`csaw status` shows the budget as one line, `csaw lock diff` says how a change moves it, and `csaw find` gives the estimate for each item before it is mounted. In `csaw status --json`, `csaw check --json`, and `csaw audit --json` it is `budget`:

```json
{
  "estimate": "bytes/4",
  "files": 4,
  "bytes": 4767,
  "tokens": 1193,
  "always_tokens": 108,
  "by_kind": [
    { "kind": "instruction", "files": 1, "bytes": 431, "tokens": 108 },
    { "kind": "skill", "files": 3, "bytes": 4336, "tokens": 1085 }
  ],
  "unsized": 0
}
```

`unsized` counts files whose size is not on record, which are then in none of the numbers: the entries of a lock written by v0.11.0 or earlier, read with nothing mounted. A [policy](#policy-file) can cap the budget with `max_context_tokens` and `max_always_tokens`.

### Bundle file

`csaw bundle` writes one file, `context.csawbundle` unless `-o` says otherwise: a gzip-compressed tar archive that holds a project's lock and every source file the lock's entries are made from.

| In the archive | Contents |
|---|---|
| `csaw-bundle.json` | The manifest: `bundle` (the format, `1`), `csaw` (the version that wrote it), `lock_digest`, `sources` (each `name`, `url`, `ref`, `commit`, as the lock has them), and `files` (each `source`, `path`, `sha256`, `bytes`, and `executable`). |
| `lock.yml` | The project's `.csaw/lock.yml`, byte for byte. |
| `sources/<source>/<path>` | Each source file, at the commit the lock records, with each source's `csaw.yml`. |

The same lock gives the same bytes from the same csaw: entries are sorted, and nothing in the file says when, where, or by whom it was made. So the file's own hash, which `csaw bundle` prints, can be recorded beside it.

A bundle is read as untrusted input. csaw takes only plain files from it, under the names above; a link, a device, a path that leaves its folder, a name it does not expect, two names that differ only by case, or a file from a source the lock does not name stops the read, and so does an archive over 512 MiB unpacked, a file over 32 MiB, or more than 20,000 files. A bundle in a later format is refused with a message that says to upgrade.

`csaw sync --from <bundle>` mounts from it:

1. The bundle's lock must have the same [digest](#lock-digest) as the project's `.csaw/lock.yml` (`bundle.other_lock`). The project's committed lock decides what is mounted; the bundle only supplies the files.
2. Every file must have the hash the manifest gives, and the files together must reproduce the lock entry by entry (`bundle.damaged`). This is checked in a temporary folder before anything is changed.
3. The files are unpacked under `~/.csaw/state/bundles/<project>/`, where earlier bundles of the same project are removed, and mounted from there as `csaw sync` mounts from a source: the same placement, the same checks against the lock, the same policy.

No source is read, registered, cloned, or fetched, and a project's pins are not touched. `csaw status`, `csaw check`, `csaw verify`, `csaw which`, and `csaw unmount` work afterwards as after any sync. `csaw update` has nothing newer to take, and `csaw propose` needs the source itself and says so. In symlink mode there is nothing to bundle: `csaw bundle` refuses a lock whose entries are links.

`csaw verify --bundle <file>` runs the second check on a bundle by itself, with no project, and prints its lock's digest.

### Report page

`csaw report` writes one HTML file. It is made to be opened from disk, attached to a CI run, or sent to someone, so it stands by itself.

- **It loads nothing.** The style and the script are inside the file, the drawings are inline SVG, and there is no font, image, or address to fetch. A Content-Security-Policy in the page forbids every load (`default-src 'none'`) and allows only its own style and script, each by its hash, so a browser refuses anything else that found its way in. csaw serves nothing: the browser opens the file.
- **What it shows is text.** File names, source and profile names, skill names and descriptions, and what a finding says all come from the project and its sources. Each is written into the page as text, never as markup, and the page works with its script turned off: the script adds search, filters, sorting, and the copy buttons.
- **It does not say where things are on this machine.** The project is shown by its folder's name. A path under the project is shown from the project's root, csaw's home as `<csaw home>`, your home folder as `~`, a source that is a folder on this machine as `<a local folder>`, and an organization policy as `<organization policy>`, and a lock file given to `--compare` by its file name. A source's URL is shown as the lock records it, without credentials, and so is a repository a policy names; one a policy names by a path on a machine is shown as `<a local folder>`. Text a source wrote, such as a skill's description, has the same paths taken out and is otherwise shown as written.
- **What it does show.** The names of the project's folder, its sources, profiles, and tools; each source's URL and commit; every mounted file's path, hash, and size; what changed in the lock, with the commits a source moved between and the paths of files that are gone; every rule of the project's policy and of each organization policy, with the names, patterns, and limits it holds; the audit's findings; and the names and descriptions of what the sources hold that is not mounted. Send it where you would send the lock, the policy, and a list of the sources' files.
- **A command is offered only when it can be pasted as it is.** The command beside a finding, the one that mounts an item, and the `csaw lock diff` that repeats the page's comparison are built by csaw from the finding and the names in it. A name that would not mean the same thing in every shell gets no command, only its text: a revision such as `HEAD~1` is shown and not offered for copying.
- **The numbers are the ones the other commands give.** The counts are `csaw status`'s, the budget is the [context budget](#context-budget), a file's size is the one on record for it, in the lock or in this machine's record of the mount, and the findings are `csaw audit`'s, against the same project and organization policies. With a lock and nothing mounted, the page describes the lock and says so.
- **What changed in the lock is what `csaw lock diff` says.** The page compares the lock in the working tree with the one last committed, as `csaw lock diff` does with no arguments, or with the revision `--compare` names. Each change is the line `csaw lock diff` prints for it, and the context and the two digests are the ones it gives. The page says so in words when there is nothing to list: the two locks are the same, no lock is committed yet, the project is not a git repository, or the revision that was named has no lock, which is then read as an empty one.
- **Whether a rule is met is what `csaw audit` found.** The page lists each rule of each policy, one for every value under every key of the [policy file](#policy-file), and reads off the audit's findings whether the project meets it; it checks nothing a second time. A rule that is not met links to its finding. Where a project and an organization both set a limit, each is checked, and the page marks the tighter one as the limit in force. A key csaw does not know is listed as one it does not check. With no policy at all, the page says what a policy can hold and gives the command that writes one, `csaw audit --init`.
- **The page is not a contract.** Its markup, its wording, and the attributes its own script reads can change in any release. A program should read `csaw status --json`, `csaw audit --json`, and `csaw find --json`, which only grow. The one thing a program can rely on from `csaw report` is the [result document](#one-json-document) that names the file.

The browser is opened by the system's own program for opening a file: `open` on macOS, `xdg-open` on Linux and other Unix systems, and the file handler of `rundll32` on Windows, each given the path of the page and nothing else. When it cannot be run, csaw says so, names the file, and still exits zero.

### Lint rules

`csaw lint` checks each skill folder under `skills/` and `skills/experimental/` of a source. An error is a rule a tool enforces, or csaw enforces when it mounts; a warning is about how well an agent can follow the skill. `csaw lint --rules` prints this list.

| Rule | Severity | The skill passes when |
|---|---|---|
| `skill.name.invalid` | error | The folder's name is 1 to 64 lowercase letters, digits, and single hyphens. |
| `skill.file.missing` | error | The folder has a `SKILL.md`. |
| `skill.frontmatter.missing` | error | `SKILL.md` starts with frontmatter between two `---` lines. |
| `skill.name.mismatch` | error | The `name` in the frontmatter is the folder's name. |
| `skill.description.missing` | error | The frontmatter has a `description`: it is how a tool decides to use the skill. |
| `skill.description.over_limit` | error | The description is at most 1024 characters. |
| `skill.mcp.inside` | error | The skill carries no MCP server configuration: no `.mcp.json`, `mcp.json`, `mcp.toml`, `mcp.yml`, `mcp.yaml`, or `*.mcp.json` file, no `mcp` folder, and no `mcpServers`, `mcp_servers`, `mcp-servers`, or `mcp` key in the frontmatter. Servers are handed out where they can be reviewed, from the source's `mcp/` folder, not from inside a skill. |
| `skill.name.missing` | warn | The frontmatter has a `name`. |
| `skill.description.long` | warn | The description is at most 300 characters: it is read at the start of every session. |
| `skill.body.long` | warn | `SKILL.md` is at most 500 lines; longer material goes in files beside it. |
| `skill.steps.missing` | warn | The work is set out as numbered steps. |
| `skill.commands.missing` | warn | At least one command or file is given exactly, in code formatting. |
| `skill.verify.missing` | warn | It says how to check that the work is done. |
| `skill.recovery.missing` | warn | A section says what to do when a step fails. |

Steps, commands, and headings inside a fenced example do not count. `csaw lint --json` prints `root`, `skills`, `errors`, `warnings`, and `findings`, each with `rule`, `severity`, `skill`, `path`, and `message`. The skills `csaw init` writes pass every rule.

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
| `max_context_tokens` | A whole number | The [context budget](#context-budget) of the mount, or of the lock with `--lock`, must not be over it (`budget.exceeded`). `0` or absent sets no limit. |
| `max_always_tokens` | A whole number | The part read at the start of every session, instructions and rules, must not be over it (`budget.always.exceeded`). |

Unknown keys are reported as `policy.unknown_key` warnings. Findings are listed in [audit-json.md](reference/audit-json.md).

A limit is checked against sizes on record. A lock written by v0.11.0 or earlier has none, so under a limit `csaw audit --lock` fails with `budget.unknown` until it has them: `csaw update`, run where the lock's context is mounted, writes the size of each file into the lock and changes nothing else in it, and its digest stays the same.

`csaw sync` reads the policy too, and mounts nothing when the lock would bring in what the policy forbids: a blocked or unlisted source, a required source from the wrong repository, a blocked kind or path, or a context over a limit (`sync.forbidden`, exit 4). Rules about what must be present are left to `csaw audit`.

#### Organization policy

A policy above every project's own, in the same format, kept where a project cannot write it:

| Where | Read when |
|---|---|
| `/etc/csaw/policy.yml` (on Windows, `%ProgramData%\csaw\policy.yml`) | It exists. For a file an administrator puts on every machine. |
| The file `CSAW_ORG_POLICY` names | The variable is set. Read as well as the file above, not in its place. For a pipeline, which sets it to a file from a repository the organization owns. A file that is named and cannot be read stops the command. |

It is checked as well as the project's policy, never in its place, and each is checked on its own: what either forbids is forbidden, and what either requires is required. So a project's policy can add to the organization's and can take nothing away, and neither can `--policy <file>`, which stands in for the project's own policy only. `csaw audit`, `csaw audit --lock`, and `csaw sync` all hold to it. A finding from an organization policy carries `"policy": "org"` in `csaw audit --json`, and the report lists the files in `org_policies`.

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
  "lock": { "path": ".csaw/lock.yml", "present": true, "committed": true, "state": "match", "digest": "sha256:5c96c688…" },
  "budget": { "estimate": "bytes/4", "files": 4, "bytes": 4767, "tokens": 1193, "always_tokens": 108, "by_kind": [], "unsized": 0 }
}
```

| Field | Values |
|---|---|
| `sources[].registered` | `false` when files from the source are mounted here but the source has been removed from this machine. |
| `sources[].pin` | The ref this project pins the source to, when it does. |
| `sources[].pin_ignored` | `true` when the project has a pin for the source and the source is a local folder. csaw mounts a local source as the folder stands, so the pin is on record and not in force. Omitted otherwise. |
| `sources[].commit`, `mounted_commit` | Where the source's checkout is now, and the commit the mounted files came from. They differ after `csaw pull` until `csaw update`, and after `csaw sync` to an older lock. |
| `sources[].lacks_mounted_commit` | `true` when the source's checkout does not include `mounted_commit` though the source's remote has it: the checkout is behind that commit or has commits of its own beside it. A file that differs from the checkout's is then not behind it, `csaw update` refuses to copy from it, and `csaw pull <source>` brings it up to date. Omitted otherwise, and for a pinned source. |
| `sources[].foreign_origin` | Present when csaw's checkout of the source is a clone of another repository than the one the source is registered at: the URL that checkout was cloned from. |
| `sources[].uncommitted` | Files with uncommitted changes in the source's checkout. |
| `sources[].unreadable` | Present when csaw has nothing on this machine to read for a registered source, with the reason: its local folder is gone, or it was never cloned. No profile of such a source can be mounted. |
| `files[].kind` | `instruction`, `rule`, `agent`, `skill`, `hook`, `mcp`, `ignore`, or `other`. |
| `files[].needs` | `ok`; `behind` (the source has a newer version, which `csaw update` takes, or no longer has the file: `detail` is then `missing-source`, and `csaw use <profile>` mounts without it); `edited` (changed in the project, csaw won't overwrite it); `repairable` (missing or unlinked, `csaw update` restores it); `broken` (anything else). |
| `files[].detail` | The exact [mount state](#mount-states) when `needs` is not `ok`. |
| `files[].tracked_by_git` | `true` when git tracks the path in the project, so csaw can't hide it and git shows a change whenever the mounted copy differs from the commit. Left out otherwise. |
| `files[].personal` | `true` for a file from a [personal source](#personal-sources). Left out otherwise. |
| `files[].covers` | For a personal file mounted over another source's file: the name of that source, whose file the lock goes on describing. Left out otherwise. |
| `summary.personal`, `summary.covering` | How many mounted files are personal, and how many of those are mounted over a file the lock describes. They are counted in `summary.mounted` and are not in the lock. |
| `summary.stashed` | Project files csaw moved aside to mount over them. |
| `summary.kept_edits` | Edited files csaw set aside in `.csaw-stash/modified/`. They stay after unmount until you move or delete them. |
| `lock.state` | `none` (no lock), `unmounted` (a lock and nothing mounted), `match`, or `differs`. `lock.differences` lists each difference when it differs. |
| `lock.digest` | The lock's [digest](#lock-digest), when there is a lock. |
| `budget` | The [context budget](#context-budget) of what is mounted, personal files included, or of the lock where nothing is mounted. Left out when there is neither. |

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

- **Tools.** `--tools`, else the tools named in a committed lock, else with `--keep` the tools the current mount was written for, else `tools` from config plus any tool whose folder (`.claude/`, `.codex/`) exists in the project and holds something csaw didn't mount. `csaw sync` always uses the lock's tools.
- **Who writes the lock.** `use`, `mount`, `update`, and a partial `unmount` rewrite it to describe the mount. `sync` never does, from sources or from a bundle, and neither do `bundle`, `verify`, `which`, `lock digest`, `lock diff`, and `propose`.
- **What csaw connects to.** Nothing, itself. Every fetch, clone, and push is your own `git`, with your credentials. `csaw report` writes a file and hands it to the browser; it serves nothing and the page fetches nothing. `find`, `lint`, `which`, `verify`, `lock digest`, `lock diff`, `bundle`, and `sync --from` run no network command at all; `propose` pushes one branch with `git push` and opens no pull request.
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
- **Compatibility.** The lock format, the audit finding IDs, the JSON of `status`, `check`, and `audit`, and everything under [Scripts and agents](#scripts-and-agents) (the result document, the error codes, the exit statuses) only grow: a later csaw adds fields and findings, and does not rename one or give it another meaning. A lock an earlier csaw wrote still loads, and a field a later csaw added is ignored by one that predates it. A lock in a later format (a higher `version`) is refused with a message that says to upgrade: `use`, `mount`, `update`, `sync`, `pin`, `unpin`, `status`, `check`, and `audit` all stop, so csaw neither mounts beside such a lock nor writes over it. `csaw unmount` still works and leaves the lock as it is. A key in `.csaw/policy.yml` that this csaw does not know is reported as `policy.unknown_key`, a warning that `--strict` fails on, so a policy written for a later csaw is not silently weaker on an earlier one. A source's `csaw.yml` is read the same way: a field this csaw does not know is ignored with a warning.
- **One command at a time.** Commands that change what is mounted (`use`, `mount`, `sync`, `update`, `unmount`, `pin`, `unpin`, `show`, `hide`, and `mcp sync` when it writes) take turns within one repository, and so do `bundle` and `propose`, which read the mount while they work. A `--dry-run` of any of them does not wait. Linked worktrees are included, because they share one exclude file. A command that finds another at work says it is waiting, and goes on when the other has finished; after five minutes it stops with an error, having changed nothing. Commands that only read (`status`, `check`, `audit`, `inspect`, `diff`, `verify`, `which`, `find`, `lint`, `lock digest`, `lock diff`) never wait. The lock is the operating system's, on a file named `csaw.lock` beside git's `info/exclude`. The file is removed when the command ends. A csaw that is killed lets go of the lock at that moment and leaves the file behind, empty; the next command takes it and removes it. So a stopped command never keeps the next one out, and there is nothing to clean up by hand. A command keeps the lock while it waits for your answer to a question. The lock is for one machine: where a file system cannot lock (some network shares), csaw runs without one.
- **What csaw has no record of.** A file in `.csaw-stash/` that `manifest.json` does not list is never restored, deleted, or overwritten; `csaw unmount` reports it. One kind is removed: a copy with exactly the bytes of the project's file at the same path, which a stopped run leaves and which has nothing to add. Empty folders and csaw's own temporary files in the stash are removed with it. The top-level names `manifest.json`, `mount-state.json`, `pins.json`, and `modified/` are csaw's own there, so a project file at one of those paths cannot be set aside and the mount stops with an error. If `.csaw-stash/` is deleted by hand, csaw no longer knows which files it placed and leaves them where they are.
- **Tracked paths.** `info/exclude` has no effect on a path git already tracks. csaw mounts over one all the same, reports it when it mounts, and lists it in `csaw status` and as `files[].tracked_by_git`.
- **Displaced links.** When the file csaw moves aside to mount over is a symlink, it records what the link points at in `.csaw-stash/manifest.json` (`link_target`) and copies nothing; unmount makes the link again.
- **Export output.** `csaw export` writes only inside `--out`. When the folder already exists, a folder in it that is a link out of it (`plugins`, `.claude-plugin`, one plugin's folder) is refused, and a link where a file goes is replaced, not written through.
- **Vendored links.** A link in a vendored repository is copied as the file it points at when that file is in the same repository, and left out otherwise. `csaw vendor sync` lists what it left out.
- **What a lock records about a source.** A remote source, or your own clone registered by path, is recorded by its origin URL and commit. Credentials in a URL are left out: an HTTPS URL loses its user part, any other URL its password. A directory that is not a git repository, or that is a folder inside a larger repository, is recorded by name only, because there is no URL and commit that describe it.
- **Credentials.** csaw runs the user's own `git` and has no credentials of its own. `csaw source add`, a vendor declaration, and a lock are each refused when a URL holds a password (`scheme://name:password@host/...`); the refusal does not repeat the URL. A config written by an earlier csaw that holds one is still loaded, with a warning on every command. An HTTPS URL with a name and no password is kept in `~/.csaw/config.yml` as typed, since csaw cannot tell a token from a name there; it is left out of the lock, of `csaw inspect --source`, and of the message for a source registered under the lock's name for another repository. When git's failure says the host refused it (no user name or password to read, authentication failed, access denied, a public key refused, HTTP 401 or 403, or a repository the host says it cannot find), `csaw source add`, `csaw pull`, and `csaw sync` add a line that names the URL to check with `git ls-remote`.
- **Repositories.** Wherever csaw compares source URLs (the lock, `required_sources`, `allowed_sources`, sync), it compares host and path: scheme, user, port, and a trailing `.git` are ignored.
- **Mode.** `--mode`, else `mount_mode` from config, else `copy`.
- **Conflicts between sources.** A protected file wins. Otherwise a file from a [personal source](#personal-sources) wins over one from a source that is not, and between two of the same sort the higher priority wins. Equal priorities, or two sources protecting the same path, are errors. When one source's file is mounted over another's, `use`, `mount`, and `sync` say so: the path, the source that won, the sources left out, and why. With `--json` that is `result.shadowed`.
- **Patterns.** A plain path matches that file or everything under that directory. `*` and `**` are globs. Mount and unmount patterns may be prefixed with a source name (`team/rules/**`). Profile patterns are relative to their own source.
- **Experimental.** Any path with a folder named `experimental` is skipped unless included explicitly.
- **Skill names.** Lowercase letters, digits, and single hyphens, at most 64 characters, matching the frontmatter `name` if set. Other skills are skipped at mount and export, and reported by audit.
- **Profile names.** `<source>/<profile>`, or `<profile>` alone when only one source defines it.

### Personal sources

A source registered with `csaw source add <name> <path-or-url> --personal` is marked `personal: true` in `~/.csaw/config.yml`. The mark is this machine's: a lock never carries it, and a source `csaw sync` registers from a lock is never personal. Every file mounted from a personal source is a personal file.

- **The lock.** A lock describes the mount without its personal files. A personal file, its source, and a profile of a personal source are never written into `.csaw/lock.yml`, and are left out when the mount is compared with the lock (`csaw status`, `csaw check`, `csaw audit`, `csaw sync`). Mounting or unmounting personal files leaves a lock byte for byte as it was. With only personal files mounted csaw writes no lock, removes one that is not committed, and leaves a committed one alone. A mount made through a personal profile that extends other sources' profiles is locked like any other for those sources' files; the lock names no profile for it, unless the lock already there describes the same files, whose profile names are then kept.
- **Over another source's file.** Where a personal source and another source both have a file for a path, the personal file is mounted, whatever the priorities. The other source's file is kept on record as the one the lock describes (`covers` in the status report). Among personal sources, and among the others, priority and protection decide as before, and a tie is still an error.
- **Protected files and hooks.** A file its source protects is mounted and the personal one is left out. A tool's hooks file holds one source's hooks, so where a personal source and another both declare hooks for a tool, the other source's are merged and the personal source's are left out. Both are said by the mount (`why` is `protected` or `hooks`).
- **Adding to a mount.** `csaw use <profile> --keep` with a personal file for a path another source's file is mounted at replaces that file without asking: it is csaw's own copy, and a copy edited in the project is kept in `.csaw-stash/modified/`. A file arriving from another source at a path a personal file holds leaves the personal file in place and is recorded as the one the lock describes.
- **`csaw use` without `--keep`** replaces the whole mount, personal files included.
- **`csaw sync`**, `csaw sync --from <bundle>`, and `csaw hook session-start` remove and mount only what the lock describes. Personal files stay as they are, edited or not, and are not counted in what the sync reports. At a path a personal file holds, the locked file is recorded and not written, unless its source protects it. In a linked worktree with no lock, `csaw sync` copies the main checkout's mount, personal files included.
- **`csaw update`** refreshes personal files from their source like any others. For a file a personal file is mounted over, it moves the record, and so the lock, to what that file's source holds now, and changes nothing in the project.
- **`csaw unmount`** of a personal file that is mounted over another source's file brings that file back when its source still holds the version the lock describes. When the source has moved on, the path is left empty and the command says so: `csaw sync` mounts the locked version and `csaw update` the newer one. Unmounting by the path alone (`csaw unmount .claude/rules/go.md`) takes both files; by the source (`csaw unmount 'me/**'`) takes the personal one.
- **Policy.** `csaw audit` applies the project's policy and each organization policy to every mounted file, personal ones included: `allowed_sources` (a personal folder is `local:<name>`), `blocked_sources`, `blocked_kinds`, `blocked_paths`, and the context budget, which counts what is in the project. It reports `personal.mounted` for each personal source and `personal.covers` for the files mounted over one the lock describes. `csaw audit --lock` reads the lock and reports nothing about personal files.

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
