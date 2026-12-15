# OM (Output Minimizer)

Call `om.Process` after a command finishes. OM only transforms the output you pass in; it does not run commands or change their exit status.

```go
import "github.com/dector/pwk/server/pkg/om"

// Pass the original command and its captured result to OM.
result := om.Process(om.Input{
    Command:  command,
    Stdout:   stdout,
    Stderr:   stderr,
    ExitCode: exitCode,
    Err:      executionErr,
})
```

## Supported commands

- **`go test`**, with optional plain package arguments such as `.` or `./pkg/om ./internal/...`: cuts routine `ok` and `[no test files]` lines. Calls with flags pass through unchanged.
- **`git status`** and **`git status --long`**: cuts recognized English staging, unstaging, and restore hints under the standard headings for staged, unstaged, and untracked files. Keeps branch and upstream details, file paths and renames, conflict and rebase guidance, and status summaries. Only plain-text headings and hints match: ANSI-colored headings or hints, localized or unfamiliar hints, and other forms such as `--short` and `--porcelain` pass through unchanged.

Each consecutive cut becomes one `--- om cut ---` marker. Other stdout lines and all stderr are preserved. Failed or interrupted runs, quoted arguments, pipes, and other shell syntax pass through unchanged. `result.Cut` reports whether OM removed anything; removed text cannot be retrieved from the result.
