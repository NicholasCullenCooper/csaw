# Technical Debt Tracker

Debt that should not block the current change. Backlog-sized work belongs in GitHub Issues.

- `csaw init` doesn't commit the scaffold, so the first `csaw status` reports every new file as an uncommitted edit.
- `.csaw/lock.yml` shows up in `git status`, survives `csaw unmount`, and records local sources by absolute path, which leaks a path and breaks `--frozen` on other machines if committed.
- When no configured tool reads a kind (rules or agents with only Codex), csaw copies those files to their source paths in the project, where nothing reads them.
- `csaw config set tools ""` is rejected, so the tool list can't be cleared from the CLI.
- `inspect` shows which source won for each file, but not which candidates lost or why.
- Collisions between equal-priority sources fail fast; there's no interactive way to resolve them.
- Test coverage is low in `internal/runtime` and `internal/workspace`.
