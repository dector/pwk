# Use Pi Durable from Go with `pidur`

`pidur` runs PWK's Pi Durable adapter inside your Go application using moejs.
One `pidur.Worker` starts the JavaScript engine on first use and multiplexes
conversations. You do not need the PWK HTTP server or Bun at runtime.

## Install and configure

1. In your Go project, add the package (replace `COMMIT_SHA` with a PWK revision):

   ```sh
   go get github.com/dector/pwk/server/pkg/pidur@COMMIT_SHA
   ```

2. Check out PWK at the same revision and build the guest bundle from the PWK
   repository root with the Bun version in `.bun-version`:

   ```sh
   bash server/bundle-moejs.sh /path/to/guest.js
   ```

   Deploy the bundle with your Go application and load it with `pidur.NewMoeWorker`,
   or embed it in your binary and pass its contents to `pidur.NewEmbeddedMoeWorker`.
   Build your application with `-tags purego` to match PWK's release build.

3. Set the model service variables in your Go application's environment before
   creating the worker:

   | Variable | Purpose | Default |
   |---|---|---|
   | `PWK_PROVIDER_BASE_URL` | Model API base URL, including `/v1` | `http://127.0.0.1:23162/v1` |
   | `PWK_MODEL` | Model ID | `cheff` |
   | `PWK_PROVIDER_API_KEY` | Bearer token, if the service requires one | Unset |

   The service must list the selected model at `GET <base URL>/models`, with
   `supported_endpoints` in `ext-ruta` or legacy `ext-pproxy` advertising `/v1/chat/completions` or
   `/v1/responses`. A generic OpenAI-compatible endpoint may not provide that
   metadata.

## Send a message and watch updates

```go
import (
    "context"

    "github.com/dector/pwk/server/pkg/pidur"
)

func runChat(ctx context.Context, render func(pidur.State)) error {
    worker, err := pidur.NewMoeWorker(ctx, "/opt/pwk/guest.js", "/var/lib/myapp/agents")
    if err != nil {
        return err
    }
    defer worker.Close()

    cfg, err := worker.Preview(ctx, "/path/to/project")
    if err != nil {
        return err
    }

    const id = "chat-42"
    sub, err := worker.Subscribe(ctx, id, cfg)
    if err != nil {
        return err
    }
    defer sub.Cancel()
    render(sub.Snapshot.State)

    if _, err := worker.Submit(ctx, id, cfg, "request-1", "What can you help me with?"); err != nil {
        return err
    }

    for {
        select {
        case frame := <-sub.Frames:
            render(frame.State)
        case <-sub.Done:
            return nil
        case <-ctx.Done():
            return ctx.Err()
        }
    }
}
```

- In a long-running app, create one `Worker` and reuse it across chats. Pass an
  application-lifetime context to `NewMoeWorker`; use request contexts for calls.
- `Preview` returns defaults with no tools enabled and requires an absolute
  project path. `Subscribe` and `Submit` open the conversation if needed.
  `Submit` returns a submission ID, not the answer. Use a new request ID for
  each new message and reuse it when retrying that message.
- `Frames` contains full replacement snapshots and may skip intermediate
  updates. `Done` is a lifecycle signal, not a reply-completion signal.
  `sub.Cancel()` only unsubscribes; use `Interrupt` to stop a running reply.
- Reuse the conversation ID and data directory across restarts to keep history.
  Use a writable data directory and don't run multiple workers against the
  same store. Your app owns the conversation IDs and configuration;
  it does not need the server's `pwk.db`.

## Third-party dependencies

| Dependency | Used for |
|---|---|
| [moejs](https://github.com/MoeForge/moejs) | Runs the guest bundle inside Go. |
| [Bun](https://bun.sh/) | Installs JavaScript dependencies and builds the guest bundle. Not needed at runtime. |
| `@earendil-works/pi-durable` | Durable conversations, scheduling, tools, and the SQLite storage adapter. |
| `@earendil-works/pi-ai` | Model registry and streaming model API clients. |
| `@earendil-works/chord` | Context used by the Pi Durable APIs. |
| A compatible model service | Runs inference. It is not bundled with the worker. |

`worker/package.json` lists direct JS dependencies, and `worker/bun.lock` pins
resolved versions, including transitive dependencies. TypeScript and
`@types/bun` are development dependencies for type checking.
