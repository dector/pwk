# PWK

PWK runs persistent AI coding conversations called **huddles**. Use `pwk` to work in the terminal or send a prompt from a script. The Go server (`pwkd`) runs Pi Durable in-process through moejs and connects to your model provider. A separate, read-only Web UI lets you browse huddles and transcripts.

## Get started

### Use the Linux release

Download `pwkd-linux-amd64` and `pwk-linux-amd64` from the [rolling prerelease](https://github.com/dector/pwk/releases/tag/latest). Install them somewhere on your `PATH` as `pwkd` and `pwk`, and make them executable. `pwkd` includes the engine bundle and does not need Bun at runtime. The release does not include the Web UI.

Configure the server's model provider before sending your first prompt:

| Variable | Purpose | Default |
| --- | --- | --- |
| `PWK_PROVIDER_BASE_URL` | Model API base URL, including `/v1` for Ruta | `http://127.0.0.1:23162/v1` |
| `PWK_MODEL` | Default model ID | `cheff` |
| `PWK_PROVIDER_API_KEY` | Server-side bearer token when required by the provider | Unset |

Use Ruta or a provider that advertises compatible metadata. The model must appear at `<base URL>/models`, with `supported_endpoints` in `ext-ruta` or legacy `ext-pproxy` listing `/v1/chat/completions` or `/v1/responses`. A generic OpenAI-compatible endpoint may not advertise this metadata. Ruta features such as Titler and web tools also need to be enabled and granted to PWK's key.

Run `pwkd` from a stable working directory (or set absolute storage paths below). In another terminal, `cd` into your project and run `pwk`. Press **N** in history to create a huddle, then send a prompt. The first plain prompt starts the huddle; use `/start` to start without sending one.

### Configure and start at boot (Linux)

Install `pwkd` at a persistent path, then run **`pwkd +init --boot`** as the account that should run the server. It prompts for missing provider settings and saves the URL and key in `$XDG_CONFIG_HOME/pwkd/pwkd.kdl` (normally `~/.config/pwkd/pwkd.kdl`). For unattended setup, set `PWK_PROVIDER_BASE_URL` and `PWK_PROVIDER_API_KEY` (empty for no authentication).

After saving, `--boot` selects the first available option:

1. **Working systemd user manager:** installs and starts `pwkd.service` just like `pwkd +init --systemd`. Enable lingering with `sudo loginctl enable-linger "$(id -un)"` to start before login and keep running after logout. Use `--systemd` to require this backend.
2. **`vm` guest boot hooks v1:** requires `/etc/vm/boot.version` containing `1` plus a newline and `/etc/vm/boot.d`, as provisioned by `vm new dev --on smolvm`. Run inside the guest as **root**. Keep the executable in a trusted root-owned location such as `/usr/local/bin/pwkd`, not `/tmp`. PWK starts in the background now and installs `/etc/vm/boot.d/pwkd` to run in the foreground on each cold start. No login, host helper, or restart supervisor is involved.

If neither is available, `--boot` returns an error and leaves the saved settings in place. **Plain SmolVM does not provide these hooks.** Plain `pwkd +init` saves settings without enabling autostart; on detected SmolVM guests it also launches the server for this boot only.

Both backends default to `pwk.db` and `.pwk/engine` under `$XDG_DATA_HOME/pwkd` (normally `~/.local/share/pwkd`). The VM hook also preserves `DATABASE_PATH` and `ENGINE_DATA_DIR` overrides as absolute paths, not arbitrary shell variables or provider secrets. Repeating the same VM registration won't start a second managed copy or restart a running one. To change paths, inspect and remove the old hook first. Removing it disables future launches without stopping the server. Check `pwkd.log` in the data directory for the initial launch, or the machine logs after a cold start.

### Run from source

From the repository root, with `ror`, Go (see `go.mod` in each module), and Bun (see [`.bun-version`](.bun-version)) installed:

```sh
ror server  # terminal 1
ror ui      # terminal 2
```

`ror server` runs under Gust with hot reload disabled. It installs the guest dependencies, bundles the Pi Durable adapter, and builds and runs `pwkd` from `server/`. The task uses `worker/.env` as a fallback for the three provider variables above; explicit environment variables win. For a direct `pwkd` invocation, set `PWK_MOEJS_ENV_FILE` if you want to load those settings from a file. `ror ui` enables Git Loom; `ror ui:install` installs that TUI build as `~/.local/bin/pwk`.

## Server access and storage

**Keep PWK on a trusted network.** `pwkd` listens on `127.0.0.1:10789` by default (`HOST` and `PORT` override it). The management API has no built-in authentication. The protocol-version header checks compatibility, not identity. Keep both the server and Web UI private; for remote access, use an SSH tunnel or an authenticated TLS proxy rather than exposing either service directly. Even the read-only Web UI exposes transcripts.

The TUI defaults to `http://localhost:10789`; set `SERVER_URL` to use another address. **The huddle's working directory must exist on the server.** Changing `SERVER_URL` does not upload or map files. The TUI's new-huddle form lets you enter a server-side path; `pwk -p` sends the directory you run it from. Tools run with the server account's permissions. A huddle's working directory is not a filesystem sandbox.

Keep **both** storage locations when moving or upgrading the server:

| Variable | Stores | Default |
| --- | --- | --- |
| `DATABASE_PATH` | Huddle metadata in SQLite | `pwk.db` |
| `ENGINE_DATA_DIR` | Durable conversation data, including message history | `.pwk/engine` |

Relative paths are resolved from the server process's working directory. With `ror server`, that's `server/`, not the repository root. Starting `pwkd` from a different directory without setting these paths can make existing huddles or history appear missing. Stop the server before making a filesystem backup and save both locations together.

## Huddle settings

### Presets and models

- **Bare** is the out-of-box preset: the server's default model, reasoning off, no optional tools, and Mini mode (no instruction discovery).
- **Basic** selects Normal mode and medium reasoning, with `read`, `bash`, `edit`, `write`, `codemode_js`, `codemode_py`, `web_search`, and `web_fetch` configured. It uses Ruta's advertised default model when available, otherwise the server default. Web tools are only exposed to the model when Ruta advertises them for PWK's key.

Press **Ctrl+P** in preview to switch presets without starting the huddle. Run `pwk +config` to create or fill in the user config (`~/.config/pwk/config.json` on a typical Linux setup). Set `default_preset` to `bare` or `basic`; `PWK_DEFAULT_PRESET` overrides it. The config also supports `timezone` and a list of `models`.

Open **Ctrl+, → Models** to browse the server's catalog, choose a custom model, change reasoning, or select **Default**. If a saved model is no longer available, reopen the chat to read the history and choose a replacement before sending another prompt.

### Instructions and skills

`/mode mini` skips instruction discovery. `/mode normal` loads `~/AGENTS.md` from the server account, then project `AGENTS.md` files from the Git root down to the huddle's working directory. Outside Git it checks only the working directory for project instructions. Set the mode in preview; discovery runs at startup, not when you enter `/mode`. The saved instruction snapshot survives restarts and later file edits. Changing mode alone doesn't change the model or tools.

Normal mode with `read` enabled also discovers `SKILL.md` under the server account's `~/.agents/skills/`. `~/.agents` may be a relative symlink within the account's home; `skills` itself must not be a symlink. Discovery skips symlinks inside `skills`, hidden subdirectories, and `node_modules`. It doesn't scan project directories or `~/.pi/agent/skills/`.

Skills need YAML `name` and `description` fields. The first valid duplicate name in lexical traversal order wins. Skills with `disable-model-invocation: true` are excluded; `/skill:name` isn't supported. The catalog is saved at startup; skill files stay live and can be read on demand. Skills don't grant tools. Instruction text is visible to huddle clients and sent to the model provider; don't put secrets in it.

### Tool access

Use `/t +NAME` or `/t -NAME` (`/tool` is equivalent) in preview or in an idle, started huddle. `/+tool NAME` also enables a tool in preview. Configurable tools are `read`, `bash`, `edit`, `write`, `grep`, `find`, `ls`, `worker`, `codemode_js`, `codemode_py`, `web_search`, and `web_fetch`.

- **Discovery:** `grep`, `find`, and `ls` are off in both presets. `grep` searches file contents and requires `rg` on the **server's** `PATH`. `find` matches globs, includes dotfiles, and honors `.gitignore`, `.ignore`, and `.rgignore` in the tree and its ancestors, but not Git's global excludes or `.git/info/exclude`. `ls` lists directory entries, including dotfiles. None requires `bash`. Read-only does not mean repo-only: these tools can read outside the workspace within the server user's OS permissions.
- **Web:** `web_search` and `web_fetch` can be toggled separately. They support public content only; PWK sends the query or URL to Ruta, not to the target site. Upstream search/fetch keys stay in Ruta. If Ruta permissions change, toggle the tool off and back on to refresh availability. Ruta also checks permissions on every call.
- **JavaScript (`codemode_js`):** Scripts run in a separate JavaScript runtime with time and memory limits and no direct host access. They can call only the tools enabled for the huddle, and those tools keep their normal permissions. Journaled nested results are replayed after restart without rerunning the tools. A non-retryable call such as `bash` that was in flight at interruption may already have produced side effects. Existing `codemode` selections upgrade automatically; use `/t +codemode_js` for new selections.
- **Python (`codemode_py`, intentionally not filesystem-sandboxed):** Runs embedded CPython 3.14 via [`goccy/go-python`](https://github.com/goccy/go-python) inside the PWK server process. No system Python is required. Each call starts a fresh interpreter in the huddle’s working directory with access to host files as the server user. Network, subprocess spawning, and inherited environment variables are not exposed by the interpreter. Use only in trusted huddles. Output is bounded; the 30-second cancellation deadline is cooperative, not a hard kill. Interrupted calls are not automatically replayed. Basic includes it for new preset selections; Bare and existing tool selections are unchanged.

## Work in the TUI

In **Ctrl+, → Tools**, use `c j` for JavaScript, `c p` for Python, or `Shift+C` to turn both off if either is on, otherwise turn both on. These changes apply on the next send.

### History, projects, and transcripts

- **↑/↓** or **j/k** browse history, **Enter** opens the selected huddle, **N** starts a new one, and **r** refreshes. The preview shows the first user message and latest saved message without opening or resuming the huddle. On narrow terminals it moves below the list.
- The history Git badge shows the selected huddle's worktree **on the server**. `+N -M` counts uncommitted changes against `HEAD`, excluding untracked and binary files. `↑N` and `↓N` show nonzero counts against the configured upstream as of the last fetch. The badge does not fetch.
- Run `pwk +init` inside a Git worktree to create or fill in `.pwk/pwk.kdl` at the Git root. It sets a project name and UUID; use `--no.uuid` to skip generating a UUID. The server reads project settings from its checkout. A working directory can override the project name, but only the Git root can declare the UUID. New huddles use the UUID for durable storage when present, otherwise a directory-based key. Ruta receives the project name only when it advertises project tracking.
- In chat, **Ctrl+, → Huddle → Timeline** lets you inspect full messages, select and copy messages, and fork from eligible entries. Select a saved UFO prompt and press **c** to collapse or expand its attempt details. The prompt and failure/interruption marker stay visible, and saved results remain available in **Tools**. In the fork, **Huddle → Go → Parent** jumps back to the source entry.
- To share a transcript, use **Ctrl+, → Huddle → Export → Share**. Turning sharing on copies a revocable link; selecting **Share [ON]** turns it off. Anyone with the link who can reach the server can read the shared transcript, including saved instructions, tool activity, and future turns. Review it before sharing. Turning sharing off doesn't retract copies someone already made.

### Prompts, drafts, and actions

- **Ctrl+?** or **F1** opens keyboard help; `/help` shows commands for the current huddle state. Open the actions palette with **Ctrl+,**. Use **↑/↓**, **j/k** outside search, or the displayed hotkeys. **/** searches the current menu and **Esc** backs out.
- **Alt+Enter** queues a prompt; **Ctrl+Alt+Enter** queues it to send when idle. **Huddle → Queue** lets you inspect and manage queued prompts. In chat, **Ctrl+Enter** sends when idle; press it twice to steer an active run. **Ctrl+X** twice interrupts, **Ctrl+R** reconnects, and **Alt+R** retries an unacknowledged request or continues a failed run.
- **Ctrl+T** cycles the primary tone (RAW, ITERATE, TELL); **Ctrl+Alt+T** toggles the secondary ASKME tone. Tones guide the conversation; they don't change tool permissions.
- Drafts are saved locally and sync with the server when available. **Ctrl+D** saves the draft locally and quits. When history cannot load, the TUI can list recoverable local drafts. Use **Drafts → Resolve conflict** or **Restore recovery copy** when offered. This is separate from **Notes → Save draft / Restore draft**, a one-per-huddle, in-memory stash useful before `/start` clears the composer. The stash actions don't overwrite existing text.
- **Huddle → Archive** asks for confirmation. `/new` completes the current huddle and opens the new-huddle form.

### Titles and handoffs

For a new huddle without a custom title, PWK sends a short excerpt of the first prompt to Ruta Titler in the background. Chat doesn't wait. If Titler fails or isn't available, PWK keeps the default title and doesn't retry on later messages. Existing huddles aren't auto-renamed, and a manual rename wins. In **Rename**, press **Ctrl+S** to suggest a title from the first saved user message, then edit and save with **Enter** or cancel with **Esc**.

Use `/handoff` in an idle, started huddle to continue in a fresh top-level huddle instead of compacting. The agent gets a built-in tool for that turn to create the destination and send a summary, without shell access. The destination is asked to acknowledge and wait. The original stays open. Native handoffs form a chain; use its latest huddle to hand off again.

## Use the CLI without opening the TUI

```sh
pwk -p "$prompt" --json
pwk -p "$handoff" --no-headless --title "$title" --json
```

`-p` creates a huddle, sends the first prompt, and waits for a reply. New CLI huddles are headless by default; `--no-headless` makes a top-level huddle appear in the normal list. `--in HUDDLE_ID` creates a child of that huddle instead of submitting into it. `-m MODEL[,r=LEVEL]` overrides the model and optionally reasoning (for example, `-m cheff,r=low`). `--json` includes the new huddle ID when available, including on some failures.

Ask an agent to “create a handoff using `pwk ai`” for a CLI-based handoff. `pwk ai` prints the workflow locally; it doesn't contact the server or create a huddle itself. The agent runs the second command above from the task directory and reports the title and ID. This is separate from the native `/handoff` chain.

## Web UI

With the server running, use `ror webui` from the repository root and open <http://localhost:10788/app>. The Web UI is a separate process and uses `SERVER_URL` to reach `pwkd` (default `http://127.0.0.1:10789`). It groups huddles by project or working directory, supports filtering and in-list previews, and shows read-only transcripts with Markdown and raw views. You can refresh a transcript without reloading the page.

**`ror webui` requests Tailscale Serve** through Gust's `-T` flag. If Serve is available, tailnet users allowed by your Tailscale policy can access the Web UI and its transcripts. Use the dev command without `-T` if you want loopback-only access.

Enable **Desktop notifications** in `/app` and grant browser permission to receive alerts for completed replies and failed runs. Keep the `/app` page open; alerts are relayed through a live connection, not sent as background push notifications. The browser needs a secure context, such as localhost or HTTPS.

## Upgrading and compatibility

- **The Bun worker is retired.** Update `pwkd` and `pwk` together, and rebuild the standalone Web UI if you use it. Keep the same `DATABASE_PATH` and `ENGINE_DATA_DIR`. Bun remains a build tool, not a release runtime dependency.
- **Upgrading from Sessions:** The old `/sessions` routes are no longer accepted. Use `/huddles`; the chat metadata frame is now `{"type":"huddle","huddle":{...}}`, and the engine protocol uses `huddleId` instead of `sessionId`. The server migrates the SQLite metadata database on startup and preserves IDs and saved history. Back up before upgrading: older servers cannot open the migrated database.
- **Live status:** The TUI uses one server-wide WebSocket at `GET /huddles/status`, separate from chat. Snapshots and updates cover queues, activity, unread replies, and sub-huddle counts. Reconnect replaces local status with a new snapshot; there is no HTTP polling fallback. Committed previews still load from `GET /huddles/{uid}/history-preview`. Go clients can use `ConnectStatus`. The Web UI uses `GET /v2/huddles` for listing and `GET /v2/notifications` for the upstream notification stream.
- **Git Loom:** Builds with `feat.gitloom` enable **Push** only when the server confirms the TUI's Linux boot ID matches. Other Git write actions are disabled. This is a locality hint for a trusted server, not proof both processes see the same checkout. Set `PWK_NO_BOOT_ID=1` to omit the ID and keep Git Loom read-only. Headless mode, read-only peeks, and builds without Git Loom don't send it. API clients can opt in with `DialChatWithBootID` (`PWK-Boot-ID`, with `PWK-Same-Boot: true` on a match); `DialChat` doesn't send it.

See the [architecture diagram](docs/arch.html) for how the TUI, Go server, Pi Durable, and model provider fit together.
