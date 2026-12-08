## Session history

Use **↑/↓** or **j/k** to browse sessions. The preview shows the first user
message and the latest saved message, separated by an ellipsis. It moves below
the list on narrow terminals and doesn't open or resume the session. Press
**Enter** to open the selected session or **N** to start a new one.

The top-right Git badge shows the selected session's worktree on the server.
`+N -M` counts uncommitted line changes against `HEAD`, excluding untracked and
binary files. `↑N` and `↓N` appear only for nonzero ahead and behind counts
against the configured upstream as of the last fetch. The badge never fetches
from the remote. Press **r** to refresh.

## Chat shortcuts

Press **Ctrl+?** (or **F1** if your terminal doesn't send Ctrl+?) to open the
keyboard shortcuts dialog. Press **Esc** to close it.

Press **Ctrl+,** in chat to open the actions palette. Use **/** to search the
current menu, **j/k** to move outside search, or the hotkey shown on the right.
**Esc** exits search or goes back one menu level.

To set a draft aside while you run `/start`, press **Ctrl+,**, then **s**, **s**
(**Stash >** → **Save draft...**). Once `/start` clears the composer, press
**Ctrl+,**, then **s**, **r** to restore it. Each session has one stash in memory
until you quit the TUI. Saving and restoring never overwrite existing text.

To archive the current chat, press **Ctrl+,**, then **c** (**Chat...**) and
**Shift+A** (**Archive...**). Confirm with **y** or cancel with **n**.

## Preview presets

New TUI sessions start in **Bare**: the default model, reasoning off, no tools,
and no `AGENTS.md` discovery. Before `/start`, press **Ctrl+P** to switch to
**Basic**: `read`, `bash`, `edit`, and `write` tools, normal mode, model `sol`,
and medium reasoning. Press it again to return to Bare. The preview shows the
confirmed preset and its settings; switching doesn't send a chat message or
start the session.

## Session modes

Choose a mode in preview, before `/start`:

- `/mode mini` (default): don't discover agent instructions.
- `/mode normal`: at `/start`, load `~/AGENTS.md` from the account running the
  server, then project `AGENTS.md` files from the Git root down to the session's
  working directory. Outside Git, only the working directory is checked for
  project instructions. No subdirectories are scanned.

`/mode` only records the choice; it doesn't read any instruction files. A
successful `/start` saves the `AGENTS.md` snapshot with the session. Later file
edits and worker restarts don't change it. Modes do not change tools or model
settings.

In normal mode, instruction text is visible to session clients and is sent to
the configured model provider. Don't put secrets in these files.

## Skills

In Normal mode with the `read` tool enabled (including the Basic preset),
`/start` discovers `SKILL.md` files under the server account’s `~/.agents/skills/`.
`~/.agents` may be a relative symlink that resolves within the server account’s
home (for example, `~/.agents → .agent`). The `skills` directory itself must not
be a symlink. Within it, symlinks, hidden subdirectories, and `node_modules` are
skipped. Project directories and `~/.pi/agent/skills/` are not scanned.

Skills need YAML frontmatter with a `name` and `description`. For duplicate
names, the first valid skill in lexical traversal order wins; the server logs
both paths. Skills with `disable-model-invocation: true` are excluded because
PWK does not yet support `/skill:name`.

The TUI lists the names, and the model gets the names, descriptions, and paths.
It can read the full skill on demand. The catalog is saved at `/start`, but the
files themselves stay live. Skills do not grant any additional tools.
