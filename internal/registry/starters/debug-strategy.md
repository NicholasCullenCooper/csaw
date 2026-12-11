---
name: debug-strategy
description: Narrow down a bug by hypothesis instead of by trying things. Use it for a bug whose cause is not plain from the error.
---

# Debug strategy

## Steps

1. Reproduce it. Write the smallest input or command that triggers the bug, and run it. Do not go on without a reproduction.
2. State one hypothesis in one sentence: what you think is happening, and where.
3. Find the cheapest evidence that would prove the hypothesis wrong, and run it. `git bisect start` finds the commit that introduced a regression; a log line or a failing test narrows the place.
4. If the hypothesis survives, fix the bug at the lowest layer where it starts, not at the topmost symptom.
5. Add a regression test that fails before the fix and passes after. Then run the reproduction from step 1 again and confirm the bug is gone.

Each change made without a hypothesis adds noise. Resist trying a few things.

## If something fails

- **It will not reproduce.** Compare environments first: versions, configuration, data. Write down what differs.
- **The hypothesis was wrong.** Write down what the evidence ruled out, then go back to step 2 with a new one.
- **The fix breaks another test.** The bug sits lower than the fix. Undo the fix with `git restore .` and go back to step 3.
