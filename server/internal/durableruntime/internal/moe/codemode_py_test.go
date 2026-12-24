package moe

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestEmbeddedPythonOutputAndCancellation(t *testing.T) {
	cwd := t.TempDir()
	hostCwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PWK_PYTHON_HOST_ONLY", "host-only")
	got := runEmbeddedPython(t.Context(), cwd, `import json, os
print(json.dumps({"hidden": "PWK_PYTHON_HOST_ONLY" not in os.environ}))
print("x" * 100000)`)
	if got.Failed || !strings.Contains(got.Text, `{"hidden": true}`) ||
		!strings.Contains(got.Text, "[further output truncated]") || len(got.Text) > pythonMaxOutput+128 {
		t.Fatalf("unexpected result: %.200s (len %d)", got.Text, len(got.Text))
	}
	if now, err := os.Getwd(); err != nil || now != hostCwd {
		t.Fatalf("Python changed the Go process's cwd: %q, %v", now, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	if got := runEmbeddedPython(ctx, cwd, "while True:\n    pass"); !got.Failed || got.Text != "Python timed out" {
		t.Fatalf("expected a cooperative timeout, got %+v", got)
	}
}
