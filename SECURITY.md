# Security Policy

csaw places files that steer an AI agent, and an agent can read your code and run commands. csaw does that on the say-so of files other people can change: a project's lock, a source repository, a catalog you vendor. This page says what csaw promises about those files, what it leaves to you, and how to report a problem.

## What csaw defends against

csaw treats all of the following as input it cannot trust:

- **A project you check out.** Every file in it may have been written by someone else, on a branch you were asked to look at. That includes `.csaw/lock.yml`, `.csaw/policy.yml`, and a `.csaw-stash/` that git tracks.
- **A source you registered.** Its `csaw.yml`, `.csawignore`, `vendor.lock.yaml`, hooks and MCP files, its file names, and any link committed in it.
- **A repository you vendor.**
- **A folder you export into or run `csaw init` in.**
- **A bundle you were handed.** A file `csaw bundle` wrote, or one made to look like it: its manifest, its copy of a lock, its file names, and every file in it.

Against those, csaw makes these promises. A way around any of them is a vulnerability, and we want to hear about it.

- **Writes stay where you pointed csaw.** It writes, replaces, deletes, and restores files only inside the project, source, or output folder it is working in. It does not follow a link out of that folder. In a `.git` directory it writes two files of its own and nothing else: git's `info/exclude`, to hide what it mounts, and `info/csaw.lock` while a command runs. No mounted file, and no path named by a lock or a source, can land there.
- **Files come from where they claim to.** csaw copies a file into a project, a source, or a plugin only from inside the source it belongs to. A link can't make csaw carry a file from elsewhere on your machine into something you commit or push.
- **A lock is checked before it is obeyed.** `csaw sync` validates the lock before it fetches anything, clones a repository it hasn't seen only after you agree or pass `--yes`, checks every file against the hash in the lock, and refuses a lock the project's policy forbids.
- **A bundle supplies files and decides nothing.** `csaw sync --from` mounts what the project's own lock describes. A bundle made for another lock is refused, every file in it is checked against the lock's hashes before the project is touched, and csaw takes only plain files at the paths it expects from the archive: no link, no device, no path that leaves its folder.
- **Nothing is agreed to while you are away.** Where csaw would ask you something, a run with nobody to answer (a pipeline, an agent's shell, `--json`, the session-start hook) stops and changes nothing. It registers no source and moves no file of yours unless the flag for it is on the command line, and the session-start hook takes no such flag: it mounts only from sources you registered yourself.
- **A project cannot loosen what is set above it.** An organization policy, on the machine or named by `CSAW_ORG_POLICY`, is checked as well as the project's own, and `--policy` does not replace it. A lock digest you kept elsewhere and pass as `--expect-digest` is one no file in the project can change.
- **Audit reports what the policy rules out.** `csaw audit` and `csaw audit --lock` report every source, kind, and path that `.csaw/policy.yml` does not allow, and a lock that is missing, uncommitted, or out of step when the policy requires one.
- **Credentials are not kept.** csaw has none of its own: your git signs in. It refuses a source or vendor URL that holds a password, refuses a lock that holds one, and writes a URL into a lock, and prints it, without its credentials.
- **Your work is not lost.** csaw removes only what it placed, keeps a copy you edited, and restores what it displaced.
- **No network connection of its own.** csaw has no telemetry, no update check, and no account. The binary contains no HTTP or TLS client, and a test keeps it that way. What reaches the network is the `git` csaw runs, against the repositories you named.
- **Three programs, and no others.** csaw runs `git`, the scanner command in your own `~/.csaw/config.yml` if you set one, and for `csaw report` your system's program for opening a file (`open`, `xdg-open`, or on Windows the file handler of `rundll32`). That last one is given the path of the page csaw has just written and nothing else, with no shell in between, and only when a person is at a terminal: never with `--json`, with `--no-open`, in CI, or when csaw's input is not a terminal. csaw never runs a hook, a script, or an MCP server from a source; the tools you mount them for do that.
- **The report page runs nothing a project wrote and loads nothing.** `csaw report` writes one HTML file from a project's files and its sources: file names, source and profile names, skill names and descriptions, what a finding says, the values a policy holds, the name of a revision it was told to compare with. Every one of them is written into the page as text, never as markup, and none can close the page's script or add an attribute. The page holds one style and one script, both csaw's own, and a Content-Security-Policy that allows those two by their hashes and forbids everything else: no other script, no style attribute, no image, font, frame, form, or request to any address. csaw serves nothing; the browser opens the file. A command the page offers to copy is built by csaw, and a name that would not mean the same thing in every shell gets no command.
- **The report page does not say where things are on your machine.** It shows the project by its folder's name, a path in the project from the project's root, and in place of csaw's home, your home folder, a source that is a folder on your machine, and an organization policy's file, a stand-in. A source's URL is shown without credentials, as a lock records it. Text a source wrote, such as a skill's description, is shown as written with those same paths taken out; csaw does not know any other path in it for one of yours. Tests plant those paths in what the page is built from and fail if one reaches it.

[What csaw protects](docs/guide.md#what-csaw-protects) in the guide says the same at more length, and [Rules](docs/reference.md#rules) in the reference lists each rule.

## What csaw leaves to you

These are limits of the design, not vulnerabilities:

- **What a source says.** csaw does not read your own sources for prompt injection. Review a change to a source as you would review code. Hooks and MCP servers in a source run commands on your machine, which is what they are for; a project that doesn't need them can set `blocked_kinds: [hooks, mcp]`.
- **What an agent does.** Audit is a check, not a sandbox. It can't stop an agent from reading a file, and it doesn't see context a tool loads from outside the project.
- **Who can read a source.** That is decided by the git host. csaw adds no authentication of its own.
- **`--yes`.** It trusts the URLs in the lock. In CI, pair it with a policy that sets `allowed_sources`.
- **Who you send a report to.** The page `csaw report` writes says what context a project mounts: the names of its sources with their URLs and commits, the path, hash, and size of every mounted file, what changed in the lock, the rules of the project's policy and of each organization policy, the audit's findings, and the names and descriptions of what the sources hold that is not mounted. That is the point of it. Send it where you would send the lock and a listing of the sources. Without `--out` it is written under `~/.csaw/reports/`, readable as your other files are.
- **What you propose and what you bundle.** `csaw propose` pushes the edits you made to mounted files to a branch on their source's remote, and a bundle holds your sources' files as they are. Both go where you send them: look at `csaw propose --dry-run` first, and hand a bundle out as you would the sources.
- **The hook in your own settings.** `csaw hook install` adds one line to your Claude Code and Codex settings that runs `csaw hook session-start --tool claude` (`--tool codex` in Codex's), the `csaw` found on your `PATH`, in whatever project a session starts in. What it prints is put in front of the agent: its own line, and for Claude Code the text of the instruction file it has just written (`AGENTS.md` or `CLAUDE.md`). That text is given only when the file holds exactly what the lock records, which sync has just mounted from a source you registered, so it is what the next session would load by itself.
- **Files that did not arrive through git.** A `.csaw-stash/` that git does not track is taken as this machine's own record of a mount: which files in the project csaw placed, and what to put back when they are unmounted. It cannot name a file elsewhere on your machine as a source: csaw copies, links, merges, or shows the file a record names only when it is a plain file inside a source registered on this machine. And csaw's own files in a project (the lock, the policy, the records in `.csaw-stash/`) are read only as plain files: a link in their place, which git can carry for the lock and the policy, is refused by name and not followed. Treat a project unpacked from an archive with the care you would give any archive.

## Checking a download

Every release is built by this repository's release workflow on GitHub's runners. The workflow names every action it runs by commit and the build tool by exact version, so what builds a release is what was reviewed here. From the first release after v0.10.0, each one is published with three things you can check.

- **A signed record of the build.** GitHub signs a statement that names the commit, the workflow, and the SHA-256 of every archive and SBOM in the release. To check a file you downloaded against it:

  ```bash
  gh attestation verify csaw_1.2.3_linux_amd64.tar.gz --repo NicholasCullenCooper/csaw
  ```

  It passes only for a file a workflow in this repository built. Add `--signer-workflow NicholasCullenCooper/csaw/.github/workflows/release.yml` to accept the release workflow and no other. The repository's attestation list holds one record that is not a release: a snapshot built on 2026-12-08 to try the signing (`csaw_0.10.0-SNAPSHOT-011cf29_*`). Those files were never published, and only the command with `--signer-workflow` sets a release apart from them.
- **An SBOM for each archive.** `<archive>.sbom.json` is an SPDX list of the Go modules compiled into the binary. The signed record covers it too.
- **Nothing of the build machine.** Binaries are built with `-trimpath`, and every file in an archive carries the commit's time and `root` as its owner. No path, account, or clock of the machine that built a release is recorded in an archive. (An SBOM carries the time it was written.)

`checksums.txt` lists the SHA-256 of every archive and SBOM, for a quick check that a download arrived whole. It proves nothing about where the file came from; the signed record does.

What this leaves out:

- **Homebrew and Scoop** install the same archives and check each against the SHA-256 in the cask or manifest, which the release workflow writes. They do not check the signed record.
- **PyPI** wheels are built by a separate job of the same workflow, and the signed record above does not name them. PyPI publishes its own signed record for each wheel, shown on the file's page there. The binary inside a wheel is built with the same flags as the one in the archive for that system and is meant to be the same file, byte for byte: CI builds both on every push and fails when they differ. The release itself does not compare them, so to be sure of a published wheel, unpack it and the archive you have checked, and compare `csaw/bin/csaw` in the wheel with `csaw` in the archive (`cmp`). This holds for releases after v0.10.0, whose wheels were built another way.
- **`go install`** builds from source on your machine. Go's checksum database checks the source.
- **macOS and Windows** do not know csaw's publisher: the binaries carry no Apple notarization and no Authenticode signature. macOS therefore refuses to run a Homebrew install until you remove the mark Homebrew puts on the download. The [README](README.md#install) gives the command, and from the release after v0.13.1 the cask prints it when it installs. The cask does not remove the mark for you.

## Supported versions

csaw is pre-1.0. Fixes land on `main` and ship in the next release. Earlier releases are not patched, so upgrade to the latest one.

## Reporting a vulnerability

Please keep the details of a suspected vulnerability out of public issues.

If the repository's Security tab offers "Report a vulnerability", use it. If it does not, open an issue that asks for a private contact and says nothing about the problem, and a maintainer will reply with one.

A useful report has the output of `csaw version`, your operating system, the smallest project or source that shows the problem, and what csaw did that it should not have.

## Secrets in this repository

- Never commit credentials, API tokens, passwords, private keys, or internal URLs.
- Keep local runtime configuration in ignored files such as `.env` or tool-specific local config directories.
- If a secret is committed by accident, rotate it first and then remove it from the repository history.
