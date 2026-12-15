## Breaking change: Huddle naming

Update the server, TUI, and worker together. HTTP and WebSocket routes now use
`/huddles` instead of `/sessions`. The WebSocket metadata frame is now
`{"type":"huddle","huddle":{...}}`, and the worker protocol uses `huddleId`
instead of `sessionId`. The old API names are not accepted.

The server migrates the existing SQLite database on startup. Huddle IDs and
stored conversation history are preserved. Older servers cannot open the
migrated database.

## Huddle history

Use **↑/↓** or **j/k** to browse huddles. The preview shows the first user
message and the latest saved message, separated by an ellipsis. It moves below
the list on narrow terminals and doesn't open or resume the huddle. Press
**Enter** to open the selected huddle or **N** to start a new one.

The top-right Git badge shows the selected huddle's worktree on the server.
`+N -M` counts uncommitted line changes against `HEAD`, excluding untracked and
binary files. `↑N` and `↓N` appear only for nonzero ahead and behind counts
against the configured upstream as of the last fetch. The badge never fetches
from the remote. Press **r** to refresh.

## CLI handoffs

Ask your agent to “create a handoff using `pwk ai`” to continue in a fresh
huddle instead of compacting the current conversation. `pwk ai` prints the
agent workflow without connecting to the server or creating anything. The
agent creates a new huddle with the task context and gives you its title and
ID so you can switch to it. The original huddle stays intact.

```sh
pwk -p "$handoff" --no-headless --title "$title" --json
```

`-p` creates a huddle, sends the first prompt, and waits for a reply without
opening the TUI. By default it creates a headless huddle. `--no-headless`
makes a top-level huddle appear in the normal list instead. `--title TITLE`
sets its title; omit it to use the default. `--json` includes the new huddle ID
when available.

## Chat shortcuts

Press **Ctrl+?** (or **F1** if your terminal doesn't send Ctrl+?) to open the
keyboard shortcuts dialog. Press **Esc** to close it.

Press **Ctrl+,** in chat to open the actions palette. Use **↑/↓** to move,
**/** to search the current menu, or the hotkey shown on the right. **j/k**
also moves outside search. **Esc** exits search or goes back one menu level.

To set a draft aside while you run `/start`, press **Ctrl+,**, then **n**, **s**
(**Notes ›** → **Save draft**). Once `/start` clears the composer, press
**Ctrl+,**, then **n**, **r** to restore it. Each huddle has one stash in memory
until you quit the TUI. Saving and restoring never overwrite existing text.

To archive the current huddle, press **Ctrl+,**, then **h** (**Huddle ›**) and
**Shift+A** (**Archive ›**). Confirm with **y** or cancel with **n**.

To continue in a fresh huddle instead of compacting, type `/handoff` in an
idle, started huddle. The agent uses a built-in tool enabled for that turn to
create a huddle in the normal list and send it a summary of the goal, progress,
stopping point, and remaining work. No shell access is needed. The receiving
agent is asked to acknowledge the summary and wait. The original huddle stays
open. Use the title the agent reports to find and open the new huddle.

## Huddle titles with Ruta

When you send the first prompt in a new huddle without a custom title, PWK
sends a short excerpt to Ruta Titler in the background. Chat doesn't wait.
If Titler is unavailable or fails, PWK keeps the default title and doesn't
retry on later messages. Existing huddles are not renamed automatically, and
a manual rename always wins.

In **Rename**, press **Ctrl+S** to suggest a title from the first saved user
message. Edit the suggestion and press **Enter** to save, or press **Esc** to
leave the saved title unchanged.

Enable Titler in Ruta's settings and grant it to the client configured with
`PWK_PROVIDER_API_KEY`.

## Changing tools

Use `/tool +<name>` to enable a tool and `/tool -<name>` to disable it.
`/t` is an alias. Both work before `/start` and in idle, started huddles.
Configurable tools: `read`, `bash`, `edit`, `write`, `grep`, `find`, `ls`,
`worker`, `codemode`, `web_search`, and `web_fetch`. The `/+tool <name>` command
still works before start.

## Read-only discovery tools

Use `/t +grep`, `/t +find`, or `/t +ls` to opt in.
These tools are not in Basic. `grep` searches file contents and
returns paths and line numbers. `find` matches file globs, includes dotfiles,
and reads `.gitignore`, `.ignore`, and `.rgignore` rules in the search tree and
its ancestors. It does not read Git's global excludes or `.git/info/exclude`.
`ls` lists directory entries, including dotfiles. Only `grep` requires `rg`
(ripgrep) on the **server's** `PATH`. These tools don't require `bash`. When
Codemode is configured, scripts can also call the discovery tools that are
enabled for that huddle.

**Read-only does not mean repo-only.** The huddle's working directory resolves
relative paths; it is not a filesystem sandbox. Enabled file tools can access
paths outside the workspace within the server user's OS permissions. Codemode
has no direct filesystem access, but its calls inherit the enabled tools'
permissions. If `bash` is enabled, it also runs with the server user's
filesystem permissions.

## Web search and fetch (opt-in)

Use `/t +web_search` or `/t +web_fetch` to opt in separately. Use the `-`
form to turn them off. Neither tool is in Bare or Basic. Ruta must have a
provider configured for that tool and allow it for PWK's client key. PWK uses
`PWK_PROVIDER_API_KEY`; upstream search/fetch keys stay in Ruta.

PWK checks availability when opening a huddle with a web tool enabled or when
enabling one in a running huddle. A tool that Ruta doesn't advertise stays
hidden from the model. If permissions change, toggle the tool off and back on
to refresh discovery. Ruta checks access again on every call. Only public web
content is supported; PWK sends the query or URL to Ruta, not to the target site.

## Codemode

Basic includes Codemode; Bare does not. Use `/t +codemode` to enable it
manually or `/t -codemode` to turn it off. Scripts can only call enabled
tools, so enable any additional tools separately. To try it, ask: “Use Codemode to read a file in this directory
and return only its first line.”

Scripts run in a separate JavaScript runtime with time and memory limits and
no direct host access. Nested tools keep their normal permissions, including
host filesystem access for `read` and shell access for `bash`. Enabling
Codemode does not enable extra model or image-generation tools.

After a restart, journaled nested results are replayed without running the
tools again. An in-flight tool that is unsafe to retry, such as `bash`, is
reported as interrupted and may already have produced side effects.

## Git Loom

When built with Git Loom, the TUI sends its Linux boot ID when opening or
reconnecting to a chat. Git Loom enables **Push** only if the server confirms a
match. Other Git write actions remain disabled. A boot ID match is a locality
hint for a trusted server, not proof that both processes see the same checkout.

Set `PWK_NO_BOOT_ID=1` to omit the boot ID and keep Git Loom read-only. Chat
still works. Headless mode, read-only peeks, and builds without Git Loom do not
send the ID.

For API clients, `PWK-Boot-ID` is an optional header on the chat WebSocket
upgrade request. The server replies with `PWK-Same-Boot: true` only on a match;
it never exposes its own boot ID. The Go client's `DialChat` omits the header.
Clients that want to share a boot ID can use `DialChatWithBootID` instead.

## Live huddle status

The TUI opens one server-wide WebSocket at `GET /huddles/status`, separate
from chat sockets. It receives a snapshot of queue counts and huddle activity
(running and failed status, unread replies, and sub-huddle counts), followed by
live updates. A queue count of zero clears the badge. On reconnect, the TUI
replaces its status with the new snapshot. There is no HTTP polling fallback.

The TUI also watches the selected huddle's preview activity over this socket.
`GET /huddles/{uid}/history-preview` is still used to load committed excerpts
and on-demand previews. Go clients can open the status stream with `ConnectStatus`.

## Preview presets

Sending your first plain prompt starts the huddle with the current settings.
Use `/start` if you want to start without sending a prompt. Other commands
keep their existing behavior.

New TUI huddles start in **Bare**: the default model, reasoning off, no tools,
and no `AGENTS.md` discovery. While in preview, press **Ctrl+P** to switch to
**Basic**: `read`, `bash`, `edit`, `write`, and `codemode` tools, normal mode,
model `sol`, and medium reasoning. Press it again to return to Bare. The preview shows the
confirmed preset and its settings; switching doesn't send a chat message or
start the huddle.

## Huddle modes

Choose a mode in preview, before starting the huddle:

- `/mode mini` (default): don't discover agent instructions.
- `/mode normal`: at startup, load `~/AGENTS.md` from the account running the
  server, then project `AGENTS.md` files from the Git root down to the huddle's
  working directory. Outside Git, only the working directory is checked for
  project instructions. No subdirectories are scanned.

`/mode` only records the choice; it doesn't read any instruction files. A
successful start saves the `AGENTS.md` snapshot with the huddle. Later file
edits and worker restarts don't change it. Modes do not change tools or model
settings.

In normal mode, instruction text is visible to huddle clients and is sent to
the configured model provider. Don't put secrets in these files.

## Skills

In Normal mode with the `read` tool enabled (including the Basic preset),
startup discovers `SKILL.md` files under the server account’s `~/.agents/skills/`.
`~/.agents` may be a relative symlink that resolves within the server account’s
home (for example, `~/.agents → .agent`). The `skills` directory itself must not
be a symlink. Within it, symlinks, hidden subdirectories, and `node_modules` are
skipped. Project directories and `~/.pi/agent/skills/` are not scanned.

Skills need YAML frontmatter with a `name` and `description`. For duplicate
names, the first valid skill in lexical traversal order wins; the server logs
both paths. Skills with `disable-model-invocation: true` are excluded because
PWK does not yet support `/skill:name`.

The TUI lists the names, and the model gets the names, descriptions, and paths.
It can read the full skill on demand. The catalog is saved at startup, but the
files themselves stay live. Skills do not grant any additional tools.

## Run the server

From the repository root, run `ror server`, then run `ror ui` in another
terminal. The server task uses Bun to bundle the Pi Durable adapter and runs
it inside the Go server with moejs. The release binary includes the bundle
and does not require Bun at runtime. The standard task uses `worker/.env` as
a fallback for provider settings. The TUI connects to `http://localhost:10789`
by default; set `SERVER_URL` to connect to another server.

For an installed release, replace `pwkd` with the updated binary before
restarting. Keep the same `DATABASE_PATH` and `ENGINE_DATA_DIR` to use your
existing huddles and history. The Bun worker and its engine-selection settings
are no longer supported.

Open [the architecture diagram](docs/arch.html) in a browser to see what
passes between the TUI, Go, Pi Durable, and the model provider.
