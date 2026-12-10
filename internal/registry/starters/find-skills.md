---
name: find-skills
description: Find and use a skill from your csaw sources when the task needs one that is not mounted in this project. Use it when you lack a procedure for the task, or the user asks which skills exist.
---

# Find a skill

Your sources hold more skills than this project mounts. This skill finds one for the task at hand, reads it, and follows it.

## Steps

1. Search every source on this machine. The search reads local checkouts only, so it works offline:

   ```
   csaw find "<a few words for the task>" --kind skill --json
   ```

2. Pick from `matches`. Prefer the highest `score`, and between close scores the higher `priority`. Read each `description` before choosing, and skip a match whose description does not fit the task.
3. Read the file at the match's `file` in full. That is the skill's SKILL.md. Any file it names is beside it in the same folder.
4. Follow that skill's own steps for the task.
5. If the skill should stay in this project, mount it, and tell the user you did:

   ```
   csaw mount paths "<the match's mount value>" --keep
   ```

6. Check the result: once it is mounted, `csaw which <skill-name> --json` should print the skill's source and commit. Say in your answer which skill you used and which source it came from.

## If something fails

- **No match.** Search again with fewer or different words, or without `--kind skill`. `csaw find --json` with no words lists everything.
- **Still nothing.** The sources may be behind. Ask the user before running `csaw pull`, which fetches from the network, then search again.
- **`csaw` is not found, or no source is registered.** Stop and tell the user. `csaw source list` shows what is registered.
- **The mount stops for a file that is in the way.** Do not pass `--force`. Use the skill from where it is (step 3) and tell the user which file was in the way.
