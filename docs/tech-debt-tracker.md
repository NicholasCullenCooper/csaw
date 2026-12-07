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
- Hook merges read the existing hooks file through a symlink at that path before replacing it with a regular file, so content from outside the project can be copied in. Nothing is written outside.
- A git directory made with `git init --separate-git-dir` records nothing about the checkout it serves, so csaw cannot tell a real one from a `.git` file in an unpacked archive that names someone else's. It accepts one unless it is another checkout's `.git`, a bare repository, or not a git directory, and writes `info/exclude` there.
- A checkout whose `.git/info` is a symlink out of the git directory (some layouts of the Android `repo` tool) cannot be mounted into: csaw will not write the exclude file through the link, and has no flag to mount without hiding files.
- `hooks/hooks.json` and the `mcp/` fragments in a source are parsed where they are, through a symlink if the source holds one; only files csaw copies or links are checked with `mount.CheckSourceFile`. A link there could feed csaw a file from outside the source, which would have to parse as hooks or MCP configuration.
- A temporary file left by a killed csaw (`.<name>.csaw-tmp-<random>`) is not hidden from git or cleaned up.
- A vendor URL in a source's `csaw.yml` can be a path on the machine that runs `csaw vendor sync`. csaw clones it like any other, so a `vendors` entry someone else wrote could have files from a repository on that machine copied under `vendor/` and later pushed. Names, refs, and option-like URLs are refused; local paths are not, because vendoring from a local clone is a real use.
- `csaw vendor audit` hashes vendored and promoted files where they are, through a link if the source holds one. It only compares the hash, and writes nothing.
- The built-in content check for symlinks in vendored files can no longer fire: a link is vendored as a plain file or left out before the check runs.
- A project pin worktree that the user edited by hand is read as it is by `csaw sync`; only the shared checkout is worked around when it has uncommitted changes.
- `csaw mcp sync codex` is outside the lock: MCP servers merged into `.codex/config.toml` are not recorded, reproduced by `csaw sync`, or seen by `csaw audit`.
- `csaw source add <name> <path-to-a-bare-repo>` registers a local directory, and mounting then fails with an unknown profile; it should say the path is a bare repository and suggest a `file://` URL.
- `csaw update` refreshes files already mounted but doesn't notice files added to or removed from the profile; that takes `csaw use <profile>`.
- Temporary sync checkouts under `~/.csaw/state/sync/` are removed when sync ends, but a killed process leaves one behind along with its `git worktree` record; nothing prunes them.
- If a user sets Claude Code's project instructions to load `CLAUDE.md` and `AGENTS.md` together, the generated bridge's `@AGENTS.md` import may load the same text twice. Not checked.
- A change to generated content (the `CLAUDE.md` bridge text, hook command rewriting) changes lock hashes, so an older lock stops reproducing. Nothing versions generated content yet.
