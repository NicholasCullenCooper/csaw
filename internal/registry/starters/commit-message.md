---
name: commit-message
description: Write a clear commit message for the staged change. Use it when asked to commit, or to word a commit.
---

# Commit message

## Steps

1. Read what is staged, and nothing else:

   ```
   git diff --staged
   ```

2. Write the subject line: imperative mood ("Add retry to upload", not "Added"), under 72 characters, no full stop.
3. Leave one blank line, then write the body: what changed and why, not how. Wrap it at 72 characters, and name the issue or pull request it belongs to.
4. Commit, then check the result: `git log -1` should show the subject on one line and the body below a blank line.

## If something fails

- **Nothing is staged.** `git status` shows what changed. Stage only what belongs in this commit with `git add <file>`.
- **The change does two things.** Split it: `git add -p` stages one part at a time, and each part gets its own commit.
- **The message is wrong after committing.** `git commit --amend` rewords the last commit, as long as it has not been pushed.
