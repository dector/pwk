# Use Pi Durable from Go with `pidur`

`pidur` is a Go client for PWK's TypeScript worker. One `pidur.Worker` starts
one Bun child process on first use and multiplexes conversations over its
stdin/stdout. You do not need to run the PWK HTTP server.

## Install and configure

1. In your Go project, add the package (replace `COMMIT_SHA` with a published
   PWK revision):

   ```sh
   go get github.com/dector/pwk/server/pkg/pidur@COMMIT_SHA
   ```

2. Check out PWK at the same revision and install the worker dependencies:

   ```sh
   cd /path/to/pwk/worker
   bun install --frozen-lockfile
   ```

   Deploy the worker directory with its dependencies. The Go package does not
   bundle it. Put `bun` on your Go application's `PATH` and pass the absolute
   path to `worker/index.ts` to `pidur.NewWorker`.

3. Configure the model service in your Go application's environment. The
   worker inherits it:

   | Variable | Purpose | Default |
   |---|---|---|
   | `PWK_PROVIDER_BASE_URL` | Model API base URL, including `/v1` | `http://127.0.0.1:23162/v1` |
   | `PWK_MODEL` | Model ID | `cheff` |
   | `PWK_PROVIDER_API_KEY` | Bearer token, if the service requires one | Unset |

   The service must list the selected model at `GET <base URL>/models`, with
   `ext-pproxy.supported_endpoints` advertising `/v1/chat/completions` or
   `/v1/responses`. A generic OpenAI-compatible endpoint may not provide that
   metadata.

## Send a message and watch updates

```go
import (
    "context"

    "github.com/dector/pwk/server/pkg/pidur"
)

func runChat(ctx context.Context, render func(pidur.State)) error {
    worker, err := pidur.NewWorker(ctx, "/opt/pwk/worker/index.ts", "/var/lib/myapp/agents")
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
  application-lifetime context to `NewWorker`; use request contexts for calls.
- `Preview` returns defaults with no tools enabled and requires an absolute
  project path. `Subscribe` and `Submit` open the conversation if needed.
  `Submit` returns a submission ID, not the answer. Use a new request ID for
  each new message and reuse it when retrying that message.
- `Frames` contains full replacement snapshots and may skip intermediate
  updates. `Done` is a lifecycle signal, not a reply-completion signal.
  `sub.Cancel()` only unsubscribes; use `Interrupt` to stop a running reply.
- Reuse the conversation ID and data directory across restarts to keep history.
  The worker stores each conversation in `<dataDir>/<id>/agent.sqlite`. Use a
  writable data directory and don't run multiple workers against the same
  conversation database. Your app owns the conversation IDs and configuration;
  it does not need the server's `pwk.db`.

## Third-party dependencies

| Dependency | Used for |
|---|---|
| [Bun](https://bun.sh/) | Runs the TypeScript worker and provides `bun:sqlite`. No separate Node.js or SQLite executable is required. |
| `@earendil-works/pi-durable` | Durable conversations, scheduling, tools, and the SQLite storage adapter. |
| `@earendil-works/pi-ai` | Model registry and streaming model API clients. |
| `@earendil-works/chord` | Context used by the Pi Durable APIs. |
| A compatible model service | Runs inference. It is not bundled with the worker. |

The Go wrapper itself uses only the Go standard library. The enclosing server
module declares other dependencies for the PWK server, not for the wrapper.
`worker/package.json` lists direct JS dependencies, and `worker/bun.lock` pins
resolved versions, including transitive dependencies. TypeScript and
`@types/bun` are development dependencies for type checking.
