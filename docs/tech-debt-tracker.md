# Technical Debt Tracker

Debt that should not block the current change. Backlog-sized work belongs in GitHub Issues.

- Each mount and unmount cycle leaves blank lines behind in `.git/info/exclude`: `RemoveExclusion` drops the managed entry but not the blank separator `AddExclusion` wrote before it.
- Tool detection runs before `csaw use` unmounts the previous mount, so a `.claude/` folder csaw itself created keeps Claude Code detected after you remove `claude` from your tools.
- A partial `csaw unmount` leaves the lock describing files that are no longer mounted until the next mount or update rewrites it.
- `csaw config set tools ""` is rejected, so the tool list can't be cleared from the CLI.
- `inspect` shows which source won for each file, but not which candidates lost or why.
- Collisions between equal-priority sources fail fast; there's no interactive way to resolve them.
- Test coverage is low in `internal/runtime` and `internal/workspace`.
