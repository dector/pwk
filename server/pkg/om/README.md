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

OM recognizes bare `go test` with optional plain package arguments, such as `go test .` and `go test ./pkg/om ./internal/...`. Flags, quoting, and shell syntax are not supported and pass through unchanged.

On success, each consecutive block of routine `ok` and `[no test files]` stdout lines becomes one `--- om cut ---` marker. Other stdout lines and all stderr are preserved. Failed or interrupted runs pass through unchanged. `result.Cut` reports whether OM removed anything; removed text cannot be retrieved from the result.
