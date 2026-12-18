# Audit JSON

`csaw audit --json` emits a stable machine-readable report for scripts and tooling. It has two subjects:

```bash
csaw audit --strict --json          # the context mounted on this machine
csaw audit --lock --strict --json   # .csaw/lock.yml alone: no mount, no sources, no network
```

Default mode exits with status 4 when any finding has severity `error`. `--strict` also exits 4 when any finding has severity `warn`. (Up to v0.11.0 the status was 1.) The report is printed either way, as the one document on standard output.

## Report Shape

```json
{
  "project_root": "/path/to/project",
  "subject": "mount",
  "policy_path": "/path/to/project/.csaw/policy.yml",
  "policy_found": true,
  "org_policies": ["/etc/csaw/policy.yml"],
  "mounted": 3,
  "lock_digest": "sha256:5c96c688…",
  "budget": { "estimate": "bytes/4", "files": 4, "bytes": 4767, "tokens": 1193, "always_tokens": 108, "by_kind": [], "unsized": 0 },
  "findings": [
    {
      "id": "source.required.present",
      "severity": "ok",
      "message": "required source \"client-acme\" is active",
      "source": "client-acme"
    }
  ]
}
```

| Field | Type | Notes |
|---|---|---|
| `project_root` | string | Absolute path to the audited git project. |
| `subject` | string | `mount` when the mounted context was inspected, `lock` when `--lock` inspected `.csaw/lock.yml` alone. |
| `policy_path` | string | Absolute path to `.csaw/policy.yml` or `.csaw/policy.yaml`. Omitted when no policy is found. |
| `policy_found` | boolean | Whether a project policy was loaded. |
| `policy_given` | boolean | Present and `true` when the policy was named with `--policy` and read in place of the project's own; `policy_path` is then that file. |
| `org_policies` | array | The organization policy files that were checked as well as the project's: the machine's own and the one `CSAW_ORG_POLICY` names. Omitted when there is none. |
| `mounted` | number | Count of mounted entries inspected. With `--lock`, the number of entries in the lock. |
| `lock_digest` | string | The digest of `.csaw/lock.yml`, as `csaw lock digest` prints it. Omitted when there is no lock. |
| `budget` | object | The context budget of what was audited: `estimate` (the rule, `bytes/4`), `files`, `bytes`, `tokens`, `always_tokens` (instructions and rules, read at the start of every session), `by_kind`, and `unsized` (files with no size on record, which are in none of the numbers). See the [reference](../reference.md#context-budget). Omitted when nothing is mounted and there is no lock. |
| `findings` | array | Ordered findings produced by mount health, lock, and policy checks. |

## Finding Shape

```json
{
  "id": "source.required.ref_mismatch",
  "severity": "error",
  "message": "required source \"client-acme\" pin does not match policy",
  "source": "client-acme",
  "detail": "expected main, actual unpinned"
}
```

| Field | Type | Notes |
|---|---|---|
| `id` | string | Stable finding identifier. |
| `severity` | string | One of `ok`, `warn`, or `error`. |
| `message` | string | Human-readable summary. |
| `source` | string | Source name when the finding is source-specific. |
| `kind` | string | Artifact kind when the finding is kind-specific: `instruction`, `rule`, `agent`, `skill`, `hook`, `mcp`, or `ignore`. |
| `path` | string | Project-relative path when the finding is path-specific. |
| `detail` | string | Extra diagnostic context. |
| `policy` | string | `org` when the finding comes from an organization policy. Omitted for the project's own policy and for findings that come from no policy. |

Optional fields are omitted when empty.

## Finding IDs

| ID | Severity | Meaning |
|---|---|---|
| `policy.loaded` | `ok` | A project policy was loaded. Reported once more for each organization policy, with `"policy": "org"` and the file as `path`. |
| `policy.missing` | `warn` | No `.csaw/policy.yml` or `.csaw/policy.yaml` was found. |
| `policy.empty` | `warn` | A policy was loaded and sets no rules: every list is empty and `require_lock` is off, as in the file `csaw audit --init` writes. Nothing is checked against it. |
| `policy.unknown_key` | `warn` | The policy has a top-level key csaw does not check, usually a misspelling or a key from a newer csaw. `detail` lists the known keys. |
| `mount.none` | `warn` | No active csaw context was found. |
| `mount.healthy` | `ok` | Every mounted file is what csaw put there. When a committed lock matches the mount, files whose source has a newer version are counted here and `detail` says how many. |
| `mount.stale` | `warn` | A mounted file is intact but its source has a newer version, or the source file is gone, and no committed lock that the mount matches says which version is wanted. `detail` is `stale` or `missing-source`. |
| `mount.unhealthy` | `error` | A mounted file is not in the state csaw recorded: missing, replaced, edited, or unreadable. `detail` names the issue; see [Mount health details](#mount-health-details). |
| `lock.missing` | `warn` (`error` when the policy sets `require_lock: true`, and always with `--lock`) | `.csaw/lock.yml` does not exist. Not reported when nothing is mounted and the policy does not require a lock. |
| `lock.untracked` | `error` | The policy sets `require_lock: true` and the lock exists but is not tracked by git. |
| `lock.tracking_unknown` | `warn` | The policy sets `require_lock: true` and git could not say whether the lock is tracked: the project is not a git checkout, or git is not installed. The check did not run. |
| `lock.unmounted` | `warn` (`error` when the policy sets `require_lock: true`) | The project has a lock and nothing is mounted; `csaw sync` mounts it. |
| `lock.match` | `ok` | The mounted files, the tools they were written for, and the source commits they came from match `.csaw/lock.yml`. Files from a personal source are never in a lock and are left out of the comparison; `detail` says so when there are any. |
| `lock.mismatch` | `error` | The mounted context differs from `.csaw/lock.yml`; `detail` lists each difference. |
| `personal.mounted` | `ok` | Files from a personal source (one registered with `csaw source add --personal`) are mounted. One finding for each such source: `source` names it, the message gives the count, and `detail` lists up to three of the paths. They are part of the mount on this machine and not of the lock. |
| `personal.covers` | `warn` | Files from a personal source are mounted over files the lock describes, so an agent on this machine reads the personal file where a teammate's reads the locked one. One finding for each personal source: `detail` lists up to three of the paths, each with the source whose file it is mounted over. |
| `lock.loaded` | `ok` | With `--lock`: the lock was read. The message gives its file and source counts. |
| `lock.digest.match` | `ok` | `--expect-digest` was given and the lock has that digest. |
| `lock.digest.mismatch` | `error` | `--expect-digest` was given and the lock has another digest, or there is no lock. `detail` gives both values. |
| `budget.within` | `ok` | The policy sets `max_context_tokens` and the context is within it. With `--lock` the sizes are the ones the lock records, and nothing is read to check them; `csaw sync` and `csaw verify` hold them to the files, and stop at a lock that records another size for a file than its content has. |
| `budget.exceeded` | `error` | The context is over `max_context_tokens`. `detail` gives the tokens by kind, largest first. |
| `budget.always.within` | `ok` | The policy sets `max_always_tokens` and the instructions and rules are within it. |
| `budget.always.exceeded` | `error` | The instructions and rules are over `max_always_tokens`. |
| `budget.unknown` | `error` | The policy sets a limit and the size of some files is not on record, so the limit cannot be checked: a lock written by v0.11.0 or earlier, audited with `--lock`. `csaw update`, where that lock's context is mounted, writes the sizes into it. |
| `lock.invalid` | `error` | The lock holds a value `csaw sync` refuses to act on: a source name that is not a plain name, a `ref_resolved` that is not a full commit id, a URL or ref that begins with a dash, a password in a URL, a path that leaves its directory, or a source no file comes from. `detail` says which. csaw never writes such a lock, so this means it was edited by hand. |
| `lock.tools_missing` | `warn` | A committed lock does not record which tools it was written for, so `csaw sync` cannot reproduce it. It was written by an earlier csaw. |
| `lock.source.no_url` | `warn` | A committed lock uses a source with no remote URL, which other machines cannot fetch. |
| `lock.source.local_url` | `warn` | A committed lock uses a source whose URL is a path or `file://` URL, which only works on machines that share that filesystem. |
| `skill.invalid` | `warn` | A mounted skill's directory name or SKILL.md frontmatter name breaks the Agent Skills rules, so Claude Code and Codex will skip it. |
| `source.required.present` | `ok` | A required source is active and healthy. |
| `source.required.missing` | `error` | A required source is not active and healthy. |
| `source.required.metadata_missing` | `error` | A required source is active, but no URL is known for it, so the required `url` cannot be verified. |
| `source.required.url_match` | `ok` | A required source comes from the repository the policy names. |
| `source.required.url_mismatch` | `error` | A required source comes from a different repository than the policy names. |
| `source.required.ref_match` | `ok` | A required source's project pin matches policy. |
| `source.required.ref_mismatch` | `error` | A required source's project pin does not match policy. |
| `source.allowed.clear` | `ok` | Every active source is on the `allowed_sources` list. |
| `source.allowed.unlisted` | `error` | An active source's repository matches no `allowed_sources` entry. `detail` gives the identity that was compared. |
| `source.blocked.clear` | `ok` | No blocked sources are active. |
| `source.blocked.active` | `error` | A blocked source is active. |
| `kind.blocked.clear` | `ok` | No blocked artifact kinds are active. |
| `kind.blocked.active` | `error` | A blocked artifact kind is active. `detail` lists up to three of the project paths that have it. |
| `path.blocked.clear` | `ok` | No blocked mounted paths are active. |
| `path.blocked.active` | `error` | A blocked mounted path is active. |
| `path.blocked.source_form` | `warn` | A `blocked_paths` entry matches no mounted path, and would match a mounted file by its path in the source (`rules/*.md` for a file mounted at `.claude/rules/`). It blocks nothing as written; `detail` gives where the file is mounted, every place when there is more than one. |
| `kind.required.present` | `ok` | A required artifact kind is active and healthy. |
| `kind.required.missing` | `error` | A required artifact kind is not active and healthy. |
| `mcp.merged` | `ok` | `csaw mcp sync` has merged MCP servers into a tool's settings file (`.codex/config.toml`). `path` is the file, `source` the source the section names, `detail` the server names. The policy rules count the section as kind `mcp` from that source. Not reported with `--lock`: the lock does not list merged servers. |
| `mcp.merged.edited` | `warn` | The csaw-managed section in that file was edited by hand since csaw wrote it, or has lost its end marker, so it is not what the source gave. |
| `source.checkout.foreign` | `error` | csaw's checkout of a source in use is a clone of another repository than the one the source is registered at, so what is mounted from it cannot be traced to that repository. Not reported with `--lock`, which reads no checkout. |

The lock findings `lock.tools_missing`, `lock.source.no_url`, and `lock.source.local_url` are reported only for a lock git tracks, or with `--lock`: a private lock has nobody else to reproduce it.

With `--lock`, the policy rules are applied to what the lock describes instead of what is mounted: "active" then means "named by the lock", and the mount findings (`mount.*`, `lock.match`, `lock.mismatch`, `lock.unmounted`, `personal.*`, `skill.invalid`) are not produced.

Without `--lock`, a file from a personal source is a mounted file like any other: the policy rules and the context budget count it, and its source is an active source. A lock never holds one, so with `--lock` there is none to count.

## Policy Fields

Create a starter policy with:

```bash
csaw audit --init
```

Overwrite an existing policy with:

```bash
csaw audit --init --force
```

`required_sources` supports source names or objects:

```yaml
required_sources:
  - team
  - name: client-acme
    url: git@example.com:org/client-acme-ai.git
    ref: main
```

`url` checks the repository the source's files were mounted from, as recorded at mount time (or, with `--lock`, the URL in the lock). URLs are compared by host and path, so `git@example.com:org/client-acme-ai.git` and `https://example.com/org/client-acme-ai` are the same repository. `ref` checks the project pin set by `csaw pin client-acme@main`; audit does not infer refs from the current branch of the source checkout.

`allowed_sources` lists the only repositories context may come from. When it is not empty, every active source must match an entry:

```yaml
allowed_sources:
  - git@example.com:org/client-acme-ai.git   # a repository, in any URL form
  - example.com/org/*                        # a host/path glob
  - local:personal                           # a source with no remote URL, by name
```

Each source is reduced to `host/path` before matching, with scheme, user, port, and a trailing `.git` dropped. A source with no remote URL has the identity `local:<source name>`.

`blocked_sources` supports exact names and glob patterns:

```yaml
blocked_sources:
  - personal-experimental
  - other-client-*
```

`blocked_kinds` uses the same kind names as `required_kinds`:

```yaml
blocked_kinds:
  - mcp
  - agents
```

`blocked_paths` supports exact project-relative paths, directory prefixes, and
glob patterns. A path with a leading slash, or one that leads out of the project, is refused when the policy is loaded:

```yaml
blocked_paths:
  - .mcp.json
  - .claude/agents/**
```

`required_kinds` and `blocked_kinds` accept `instructions`, `rules`, `agents`, `skills`, `hooks`, `mcp`, and `ignore`:

```yaml
required_kinds:
  - instructions
  - skills
```

`require_lock` requires a `.csaw/lock.yml` that git tracks and that the mounted context matches. A missing lock, a lock that is not committed, a lock with nothing mounted, and a mount that differs from the lock are all errors:

```yaml
require_lock: true
```

When git cannot say whether the lock is committed, the audit warns with `lock.tracking_unknown` instead of passing over the check.

`max_context_tokens` and `max_always_tokens` cap the context budget: everything mounted, and the part read at the start of every session (instructions and rules). The count is csaw's fixed estimate, a token for every four bytes, rounded up for each file, with a file mounted for two tools counted once:

```yaml
max_context_tokens: 20000
max_always_tokens: 4000
```

## Organization Policy

A policy in the same format, kept where a project cannot write it, is checked as well as the project's own:

- `/etc/csaw/policy.yml` (on Windows, `%ProgramData%\csaw\policy.yml`), when it exists;
- the file the `CSAW_ORG_POLICY` variable names, when it is set. It is read as well as the file above, and a file that is named and cannot be read stops the audit.

Each policy is checked on its own and every finding is kept, so what either forbids is forbidden: a project's policy adds to the organization's and takes nothing away. `--policy <file>` stands in for the project's own policy only. Findings from an organization policy carry `"policy": "org"`, and the files are listed in `org_policies`.

## Expected Digest

`--expect-digest <digest>` adds one check: that `.csaw/lock.yml` has the digest given, with or without `sha256:` in front. The value comes from `csaw lock digest`, kept somewhere a pull request cannot write. A pull request can change the lock and the policy together; it cannot change that value.

```bash
csaw audit --lock --strict --expect-digest "$APPROVED_DIGEST"
```

A top-level key that is none of the above is reported as `policy.unknown_key` and otherwise ignored.

## Mount Health Details

`mount.unhealthy` and `mount.stale` use the `detail` field to identify the mount health issue:

| Detail | Meaning |
|---|---|
| `missing-source` | The recorded source file no longer exists. Reported as `mount.stale` when the project's copy is intact, or every merged hook is still in the tool's hooks file, and not at all when a committed lock matches the mount. |
| `missing-link` | The project path recorded in mount state no longer exists. |
| `replaced-link` | The project path exists but is no longer the expected csaw-managed link. |
| `drifted-link` | The project path is a link, but it points somewhere other than the recorded source. |
| `protected-content-drift` | A protected mounted file no longer matches the SHA-256 hash recorded at mount time. |
| `missing-file` | A copied or generated file recorded in mount state no longer exists. |
| `replaced-file` | The project path exists but is no longer a regular file. |
| `stale` | The source changed since the copy was made and the copy is untouched; `csaw update` refreshes it. Also reported for a tool's hooks file when the source's `hooks/hooks.json` now gives that tool other hooks than the ones merged. Reported as `mount.stale`, or counted under `mount.healthy` when a committed lock matches the mount. |
| `modified-locally` | The project copy was edited after csaw wrote it; csaw never overwrites it. |
| `stale-and-modified` | Both the source and the project copy changed. |
| `unreadable` | The project file could not be hashed. |
| `hooks-missing` | A hook group csaw merged into a tool's hooks file was removed; `csaw update` merges it again. |
| `protected-hash-unreadable` | csaw could not read a protected mounted file to verify its hash. |

`missing-link`, `replaced-link`, and `drifted-link` apply to symlink-mode mounts; the file issues apply to copies and generated files.

To accept an intentional change to a protected source file, remount the context; csaw records the new hash.

## Example Reports

Passing report:

```json
{
  "project_root": "/path/to/project",
  "subject": "mount",
  "policy_path": "/path/to/project/.csaw/policy.yml",
  "policy_found": true,
  "mounted": 2,
  "findings": [
    {
      "id": "policy.loaded",
      "severity": "ok",
      "message": "project policy loaded",
      "path": "/path/to/project/.csaw/policy.yml"
    },
    {
      "id": "mount.healthy",
      "severity": "ok",
      "message": "2 mounted file(s) healthy"
    },
    {
      "id": "lock.match",
      "severity": "ok",
      "message": "mounted context matches the lock",
      "path": ".csaw/lock.yml"
    }
  ]
}
```

Failing report:

```json
{
  "project_root": "/path/to/project",
  "subject": "mount",
  "policy_path": "/path/to/project/.csaw/policy.yml",
  "policy_found": true,
  "mounted": 1,
  "findings": [
    {
      "id": "source.required.missing",
      "severity": "error",
      "message": "required source \"client-acme\" is not active",
      "source": "client-acme"
    },
    {
      "id": "source.blocked.active",
      "severity": "error",
      "message": "blocked source \"other-client-beta\" is active",
      "source": "other-client-beta",
      "detail": "matched other-client-*"
    }
  ]
}
```

Failing `--lock` report, for a lock that names a repository the policy does not allow:

```json
{
  "project_root": "/path/to/project",
  "subject": "lock",
  "policy_path": "/path/to/project/.csaw/policy.yml",
  "policy_found": true,
  "mounted": 7,
  "findings": [
    {
      "id": "source.allowed.unlisted",
      "severity": "error",
      "message": "source \"team\" is not on the allowlist",
      "source": "team",
      "detail": "example.org/other/ai-team matches no allowed_sources entry"
    },
    {
      "id": "lock.loaded",
      "severity": "ok",
      "message": "lock loaded: 7 file(s) from 1 source(s)",
      "path": ".csaw/lock.yml"
    }
  ]
}
```
