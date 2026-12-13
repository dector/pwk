package main

const aiGuide = `PWK guide for agents

Handoff: move work to a fresh huddle instead of compacting this one.
When the user asks for a handoff, create the new huddle for them:

1. Write a self-contained prompt with the goal, key decisions and constraints,
   what you did, where you stopped, and what remains. Include relevant files,
   checks and their results, and blockers. Don't include secrets. Ask the
   receiving agent to acknowledge the handoff and wait for the user before
   doing more work.
2. From the task's working directory, run:

   pwk -p "$handoff" --no-headless --title "$title" --json

   Pass your handoff prompt and a short, descriptive title, such as
   "Handoff: Fix login timeout". Don't use --in: this should be a top-level
   huddle in the normal list, not a child of the current one.
3. On success, report the title and huddle_id so the user can switch over.
   If the command fails, report the error and any huddle_id it returned;
   don't assume the handoff was delivered. Leave the original huddle intact.
`
