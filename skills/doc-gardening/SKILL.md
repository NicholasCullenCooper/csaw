---
name: doc-gardening
description: Use when a code change affects csaw documentation, AGENTS guidance, architecture notes, execution plans, or debt tracking.
---

# Doc Gardening

Keep the repo docs synchronized with the codebase.

## Workflow

1. Update `AGENTS.md` when the agent entry path, validation commands, or repo map changes.
2. Update `ARCHITECTURE.md` when package seams or implementation state changes.
3. Update `README.md`, `docs/guide.md`, and `docs/reference.md` when user-facing commands, flags, files, or behavior change. Verify examples against the built binary.
4. Update the active exec plan if the work is still in flight.
5. Add debt to `docs/tech-debt-tracker.md` only when it should not block the current change.
6. Prefer editing existing durable docs over creating new one-off notes.
7. Keep public docs sanitized: no local workstation paths, secrets, or internal-only planning details.

## Read When Needed

- update checklist: [`references/update-checklist.md`](references/update-checklist.md)
