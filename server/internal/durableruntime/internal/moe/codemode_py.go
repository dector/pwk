package moe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/MoeForge/moejs"
	"github.com/MoeForge/moejs/eventloop"
	"github.com/dector/pwk/server/internal/jsbridge"
	python "github.com/goccy/go-python"
	"github.com/goccy/go-python/fs"
)

const (
	pythonTimeout   = 30 * time.Second
	pythonMaxOutput = 32 << 10
)

type pythonResult struct {
	Text   string `json:"text"`
	Failed bool   `json:"failed"`
}

// Native calls are made only from the trusted Durable guest, not the JS sandbox.
// Track runs until they actually finish, even if cancellation takes a while.
func codemodePythonNative(ctx context.Context, loop *eventloop.Loop) moejs.NativeFunc {
	runs := make(map[string]context.CancelFunc)
	return jsbridge.StringArgs(4, func(a []string) (moejs.Value, error) {
		op, id, cwd, source := a[0], a[1], a[2], a[3]
		if op == "cancel" {
			if cancel := runs[id]; cancel != nil {
				cancel()
			}
			return moejs.Undefined(), nil
		}
		if op != "run" || runs[id] != nil {
			return moejs.Undefined(), errors.New("Invalid Python run")
		}
		if len(runs) >= 2 {
			return moejs.Undefined(), errors.New("No Python interpreter slot available")
		}
		if len(source) > 64<<10 || strings.ContainsRune(source, 0) {
			return moejs.Undefined(), errors.New("Python source must be at most 64 KiB with no NUL bytes")
		}
		runCtx, cancel := context.WithTimeout(ctx, pythonTimeout)
		runs[id] = cancel
		promise, settle := loop.NewPromise()
		go func() {
			result := runEmbeddedPython(runCtx, cwd, source)
			cancel()
			encoded, _ := json.Marshal(result)
			settle(func(*moejs.Runtime) (moejs.Value, error) {
				delete(runs, id)
				return moejs.String(string(encoded)), nil
			})
		}()
		return promise, nil
	})
}

type pythonOutput struct {
	buf       bytes.Buffer
	truncated bool
}

func (o *pythonOutput) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := pythonMaxOutput - o.buf.Len(); len(p) > remaining {
		p = p[:remaining]
		o.truncated = true
	}
	_, _ = o.buf.Write(p)
	return n, nil
}

func runEmbeddedPython(ctx context.Context, cwd, source string) (result pythonResult) {
	// Intentionally not a filesystem sandbox. Use the embedded standard
	// library, not the host's Python installation. Keep the WASI defaults for
	// networking, process spawning, environment, and stdin.
	stdlib, err := fs.ExtractStdlib()
	if err != nil {
		return pythonResult{"Could not unpack the embedded Python standard library", true}
	}
	output := &pythonOutput{}
	p, err := python.New(python.Config{FS: fs.NewHostFS(), StdlibDir: stdlib,
		MaxMemoryBytes: 64 << 20, Stdout: output, Stderr: output})
	if err != nil {
		return pythonResult{"Could not initialize embedded Python", true}
	}
	err = execEmbeddedPython(ctx, p, cwd, source)
	if ctx.Err() == nil {
		_ = p.FlushStdio(ctx)
	}
	_ = p.Close()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return pythonResult{"Python timed out", true}
	}
	if ctx.Err() != nil {
		return pythonResult{"Python canceled", true}
	}

	status := "Python exited with code 0"
	var detail string
	failed := false
	if code, ok := python.ExitCode(err); ok {
		status, failed = fmt.Sprintf("Python exited with code %d", code), code != 0
	} else if err != nil {
		var pyErr *python.PythonError
		if errors.As(err, &pyErr) {
			status, failed = "Python exited with code 1", true
			detail = pyErr.Traceback
			if detail == "" {
				detail = pyErr.Error()
			}
			if len(detail) > 4096 {
				detail = "[traceback truncated]\n" + detail[len(detail)-4096:]
			}
		} else {
			status, failed = "Embedded Python runtime failed", true
		}
	}
	if output.buf.Len() != 0 {
		status += "\n" + output.buf.String()
	}
	if output.truncated {
		status += "\n[further output truncated]"
	}
	if detail != "" {
		status += "\n" + detail
	}
	return pythonResult{status, failed}
}

func execEmbeddedPython(ctx context.Context, p *python.Python, cwd, source string) error {
	osModule, err := p.Import(ctx, "os")
	if err != nil {
		return err
	}
	if _, err = osModule.CallMethod(ctx, "chdir", python.ValueOf(cwd)); err != nil {
		return err
	}
	main, err := p.Import(ctx, "__main__")
	if err != nil {
		return err
	}
	globals, err := main.Attr(ctx, "__dict__")
	if err != nil {
		return err
	}
	builtins, err := p.Import(ctx, "builtins")
	if err != nil {
		return err
	}
	code, err := builtins.CallMethod(ctx, "compile", python.ValueOf(source), python.ValueOf("<codemode_py>"), python.ValueOf("exec"))
	if err != nil {
		return err
	}
	// Unlike Eval(src), Call streams output into the bounded Go writer.
	_, err = builtins.CallMethod(ctx, "exec", code, globals)
	return err
}
