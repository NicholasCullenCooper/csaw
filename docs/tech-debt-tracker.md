# Technical Debt Tracker

Debt that should not block the current change. Backlog-sized work belongs in GitHub Issues.

- `csaw config set tools ""` is rejected, so the tool list can't be cleared from the CLI.
- `inspect` shows which source won for each file, but not which candidates lost or why.
- Collisions between equal-priority sources fail fast; there's no interactive way to resolve them.
- Test coverage is low in `internal/runtime` and `internal/workspace`.
- Release artifacts are not signed and carry no SBOM or provenance attestation; `csaw` asks users to trust its own binary more than it lets them verify it.
- Everything csaw clones (sources and the vendor cache) has line-ending conversion turned off, so files hash the same on every platform. A source that is the user's own directory, or a checkout cloned by v0.10.0 or earlier, can still hold converted files on Windows with `core.autocrlf` set. csaw warns when a committed lock is written from such files, but it does not hash the committed content instead, so the lock is still wrong until the checkout is fixed. The vendor cache has no such warning.
- `csaw sync --yes` clones whatever URLs the lock names, once the lock passes validation. A project policy with `allowed_sources` limits that; a machine has no allowlist of its own.
- `lock.Validate` checks refs and URLs only for what would make git read them as something else (a leading dash, whitespace, git's `ext::` and `fd::` helpers). It does not apply git's full ref rules or restrict URL schemes.
- An untracked `.csaw-stash/mount-state.json` is trusted for where source files are: `csaw update` copies from the `source_path` it records. A state file that arrived outside git (an unpacked archive) could name any readable file and have it copied into the project. Paths it writes to are contained; paths it reads from are not checked against the registered sources.
- When csaw refuses to run because git tracks `.csaw-stash/`, `csaw audit --json` exits with an error and no JSON. A finding would serve CI better.
- A git directory made with `git init --separate-git-dir` records nothing about the checkout it serves, so csaw cannot tell a real one from a `.git` file in an unpacked archive that names someone else's. It accepts one unless it is another checkout's `.git`, a bare repository, or not a git directory, and writes `info/exclude` there.
- A checkout whose `.git/info` is a symlink out of the git directory (some layouts of the Android `repo` tool) cannot be mounted into: csaw will not write the exclude file through the link, and has no flag to mount without hiding files.
- A temporary file left by a killed csaw (`.<name>.csaw-tmp-<random>`) is not hidden from git or cleaned up.
- Deleting `.csaw-stash/` or its `mount-state.json` by hand removes csaw's only record of which files it placed. It then treats them as the project's and leaves them in place. The guide says so; csaw does not try to recognise its own copies by content, because that is what once made it delete a project file that matched the source.
- A file git itself brings to a mounted path (a merge or checkout that adds a tracked file where csaw's ignored copy was) is taken for csaw's copy: unmount removes it when it matches the recorded hash and moves it to `.csaw-stash/modified/` when it does not. `git checkout -- <path>` brings it back. csaw could leave alone any path git tracks that has no original set aside.
- Unmounting hooks rewrites the tool's settings file from parsed JSON, so key order and indentation change even when csaw's hooks were the only difference.
- Originals in `.csaw-stash/` share a folder with csaw's own files there. A project file at the top level named `manifest.json`, `mount-state.json`, `pins.json`, or under `modified/` cannot be set aside; the mount stops with an error, after placing the files before it. Originals need a folder of their own.
- Files in `.csaw-stash/` that the manifest does not record are reported by `csaw unmount` only; `csaw status` does not mention them.
- Mounting asks git about each file's ignore status one at a time, about 7 ms a file: a 1,500-file mount takes around 11 seconds.
- A mount killed between copying a project's file aside and removing it leaves that file with a kept-edits duplicate after the next forced mount; nothing is lost.
- A vendor URL in a source's `csaw.yml` can be a path on the machine that runs `csaw vendor sync`. csaw clones it like any other, so a `vendors` entry someone else wrote could have files from a repository on that machine copied under `vendor/` and later pushed. Names, refs, and option-like URLs are refused; local paths are not, because vendoring from a local clone is a real use.
- `csaw vendor audit` hashes vendored and promoted files where they are, through a link if the source holds one. It only compares the hash, and writes nothing.
- `.csaw/lock.yml` and `.csaw/policy.yml` are parsed through a link if the project holds one. Nothing read from them is written back: the lock is rewritten from the mount state, and a policy only by `csaw audit --init --force`.
- A project whose hooks file or `.codex/config.toml` is a link the user made on purpose cannot have hooks or MCP servers merged; csaw refuses and has no way to say "merge through this one".
- The built-in content check for symlinks in vendored files can no longer fire: a link is vendored as a plain file or left out before the check runs.
- A project pin worktree that the user edited by hand is read as it is by `csaw sync`; only the shared checkout is worked around when it has uncommitted changes.
- `csaw mcp sync codex` is outside the lock: MCP servers merged into `.codex/config.toml` are not recorded, reproduced by `csaw sync`, or seen by `csaw audit`.
- `csaw source add <name> <path-to-a-bare-repo>` registers a local directory, and mounting then fails with an unknown profile; it should say the path is a bare repository and suggest a `file://` URL.
- `csaw update` refreshes files already mounted but doesn't notice files added to or removed from the profile; that takes `csaw use <profile>`.
- Temporary sync checkouts under `~/.csaw/state/sync/` are removed when sync ends, but a killed process leaves one behind along with its `git worktree` record; nothing prunes them.
- If a user sets Claude Code's project instructions to load `CLAUDE.md` and `AGENTS.md` together, the generated bridge's `@AGENTS.md` import may load the same text twice. Not checked.
- A change to generated content (the `CLAUDE.md` bridge text, hook command rewriting) changes lock hashes, so an older lock stops reproducing. Nothing versions generated content yet.
