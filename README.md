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
successful `/start` saves the snapshot with the session. Later file edits and
worker restarts don't change it. Modes do not change tools or model settings.

In normal mode, instruction text is visible to session clients and is sent to
the configured model provider. Don't put secrets in these files.
