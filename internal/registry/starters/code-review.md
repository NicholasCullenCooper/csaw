---
name: code-review
description: Review a change for correctness, tests, readability and security before it is merged. Use it when asked to review a diff, a branch or a pull request.
---

# Code review

## Steps

1. Read the whole change before commenting on any of it:

   ```
   git diff main...HEAD
   ```

2. Check correctness first. Does the change do what it claims? Try the edge cases: empty input, the largest input, a failure halfway through.
3. Check the tests. Run them with the project's own command and confirm they pass. Name any important path that has no test.
4. Check readability and simplicity. Would someone new to the code follow it? Is there a simpler way to the same result?
5. Check security: input that is not validated, secrets in code or logs, queries built from strings, missing permission checks.
6. Write the review. For each point give the file and line, say what is wrong, and suggest the smallest fix. Say what was done well, too.

The review is done when every changed file has been read and each finding names a file, a line and a fix.

## If something fails

- **The diff is empty.** Confirm the base branch with `git branch -a` and compare against the right one.
- **The tests cannot be run.** Say so in the review, with the command and its error, and review the tests by reading them.
- **The change is too large to hold in mind.** Review it one commit at a time: `git log --oneline main..HEAD` lists them.
