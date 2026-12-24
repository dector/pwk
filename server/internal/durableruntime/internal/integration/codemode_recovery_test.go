//go:build unix

package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

const codemodeFixtureReply = "Codemode checks finished."

type codemodeFixtureStep struct {
	code     string   // empty sends the final assistant reply
	want     []string // substrings expected in the previous Codemode result
	tool     string   // required offered Codemode name; defaults to codemode_js
	disabled string   // Codemode name that must not be offered
}

func codemodeFixtureProvider(t *testing.T, steps ...codemodeFixtureStep) (durable.ProviderConfig, *atomic.Int32) {
	t.Helper()
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"sol","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
			return
		}
		if r.Method != "POST" || r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		round := int(posts.Add(1))
		reject := func(format string, args ...any) {
			t.Errorf("Codemode provider round %d: %s", round, fmt.Sprintf(format, args...))
			http.Error(w, "unexpected fixture request", http.StatusBadRequest)
		}
		var request struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct {
				Role, Content string
				CallID        string `json:"tool_call_id"`
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || round > len(steps) {
			reject("unexpected provider request: %v", err)
			return
		}
		step := steps[round-1]
		toolName := step.tool
		if toolName == "" {
			toolName = "codemode_js"
		}
		offered := false
		for _, tool := range request.Tools {
			offered = offered || tool.Function.Name == toolName
			if tool.Function.Name == step.disabled {
				reject("unexpected offered tool %s", step.disabled)
				return
			}
		}
		if !offered {
			reject("expected offered tool %s", toolName)
			return
		}
		if len(step.want) != 0 {
			var result string
			for _, message := range request.Messages {
				if message.Role == "tool" && message.CallID == fmt.Sprintf("call_%d", round-1) {
					result = message.Content
				}
			}
			for _, want := range step.want {
				if !strings.Contains(strings.ToLower(result), strings.ToLower(want)) {
					reject("expected %q in result %q", want, result)
					return
				}
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		chunk := func(delta, finish string) {
			fmt.Fprintf(w, "data: {\"id\":\"codemode-check-%d\",\"model\":\"sol\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", round, delta, finish)
		}
		if step.code != "" {
			args, _ := json.Marshal(map[string]string{"code": step.code})
			chunk(fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_%d","type":"function","function":{"name":%q,"arguments":%q}}]}`, round, toolName, string(args)), "null")
			chunk(`{}`, `"tool_calls"`)
		} else {
			chunk(fmt.Sprintf(`{"role":"assistant","content":%q}`, codemodeFixtureReply), "null")
			chunk(`{}`, `"stop"`)
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	return durable.ProviderConfig{BaseURL: srv.URL + "/v1", Model: "sol", APIKey: "fake-only"}, &posts
}

func codemodeFixtureWorker(t *testing.T, ctx context.Context, bundle, dir, cwd string, provider durable.ProviderConfig, tools ...string) (*durable.Worker, durable.Config) {
	t.Helper()
	worker, err := durable.OpenBundle(ctx, bundle, dir, provider)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.Close() })
	cfg, err := worker.Preview(ctx, cwd)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Mode, cfg.Model, cfg.Tools = "normal", "sol", tools
	return worker, cfg
}

func codemodeFixtureAwait(t *testing.T, ctx context.Context, sub *durable.Subscription, after uint64) uint64 {
	t.Helper()
	state := sub.Snapshot.State
	for {
		if state.Status == "failed" {
			t.Fatalf("Codemode turn failed: %s", state.Error)
		}
		if state.Status == "idle" && state.FinishedReplyID > after {
			if last := len(state.Messages) - 1; last < 0 || state.Messages[last].Role != "assistant" || state.Messages[last].Content != codemodeFixtureReply {
				t.Fatalf("unexpected finished turn: %+v", state)
			}
			return state.FinishedReplyID
		}
		select {
		case frame := <-sub.Updates:
			state = frame.State
		case <-sub.Done:
			t.Fatal("subscription closed before Codemode finished")
		case <-ctx.Done():
			t.Fatalf("waiting for Codemode: %v; status: %s", ctx.Err(), state.Status)
		}
	}
}

func TestMoeCodemodePython(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	// The embedded interpreter must work even when no executable is on PATH.
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cwd := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("host fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	provider, posts := codemodeFixtureProvider(t,
		codemodeFixtureStep{tool: "codemode_py", code: fmt.Sprintf(`from pathlib import Path
print(Path(%q).read_text())
Path('written.txt').write_text("quotes: '\" and $HOME")`, outside)},
		codemodeFixtureStep{tool: "codemode_py", code: `raise ValueError('python fixture error')`, want: []string{"Python exited with code 0", "host fixture"}},
		codemodeFixtureStep{code: `return [typeof hostCodemodePython, "codemode_py" in tools].join("/")`, want: []string{"Python exited with code 1", "Traceback", "ValueError: python fixture error"}},
		codemodeFixtureStep{want: []string{"undefined/false"}},
		codemodeFixtureStep{disabled: "codemode_py"},
	)
	worker, cfg := codemodeFixtureWorker(t, ctx, bundle, t.TempDir(), cwd, provider, "codemode_js", "codemode_py")
	const id = "codemode-python"
	sub, err := worker.Subscribe(ctx, id, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	if _, err := worker.SubmitInput(ctx, id, cfg, durable.InputDraft{RequestID: "python-turn", Content: "Exercise Python and JavaScript.", WhenBusy: durable.RejectWhenBusy}); err != nil {
		t.Fatal(err)
	}
	finished := codemodeFixtureAwait(t, ctx, sub, 0)
	if got, err := os.ReadFile(filepath.Join(cwd, "written.txt")); err != nil || string(got) != `quotes: '" and $HOME` {
		t.Fatalf("expected Python to write literal text in the huddle directory: %q, %v", got, err)
	}
	next := cfg
	next.Tools = []string{"codemode_js"}
	if err := worker.Configure(ctx, id, cfg, next); err != nil {
		t.Fatal(err)
	}
	if _, err := worker.SubmitInput(ctx, id, next, durable.InputDraft{RequestID: "python-off", Content: "Check the tools after disabling Python.", WhenBusy: durable.RejectWhenBusy}); err != nil {
		t.Fatal(err)
	}
	codemodeFixtureAwait(t, ctx, sub, finished)
	if posts.Load() != 5 {
		t.Fatalf("expected five model requests, got %d", posts.Load())
	}
}

func TestMoeCodemodeBudgetContainment(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	const child = "PWK_TEST_CODEMODE_BUDGET_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMoeCodemodeBudgetContainment$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("budget subprocess: %v\n%s", err, out)
		}
		return
	}
	provider, posts := codemodeFixtureProvider(t,
		codemodeFixtureStep{code: `void tools.write({path: 'must-not-exist', content: 'unexpected'}); while (true) {}`},
		codemodeFixtureStep{code: `return 'healthy-after-timeout'`, want: []string{"turn time limit exceeded"}},
		codemodeFixtureStep{code: `await api("write"); globalThis.retained = new ArrayBuffer(80 * 1024 * 1024); return "unexpected success"`, want: []string{"Script completed", "healthy-after-timeout"}},
		codemodeFixtureStep{code: `return 'healthy-after-memory'`, want: []string{"memory limit"}},
		codemodeFixtureStep{want: []string{"Script completed", "healthy-after-memory"}},
	)
	cwd := t.TempDir()
	worker, cfg := codemodeFixtureWorker(t, ctx, bundle, t.TempDir(), cwd, provider, "codemode_js", "write")
	const id = "codemode-budgets"
	sub, err := worker.Subscribe(ctx, id, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	if _, err := worker.SubmitInput(ctx, id, cfg, durable.InputDraft{RequestID: "budget-turn", Content: "Exercise the Codemode limits.", WhenBusy: durable.RejectWhenBusy}); err != nil {
		t.Fatal(err)
	}
	codemodeFixtureAwait(t, ctx, sub, 0)
	if posts.Load() != 5 {
		t.Fatalf("expected five model requests, got %d", posts.Load())
	}
	if _, err := os.Stat(filepath.Join(cwd, "must-not-exist")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a nested call queued before the sandbox failed must not run: %v", err)
	}
}

func TestMoeCodemodeCrashReplay(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is required for the crash fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	const (
		id            = "codemode-crash"
		childDir      = "PWK_TEST_CODEMODE_CRASH_DIR"
		childCwd      = "PWK_TEST_CODEMODE_CRASH_CWD"
		childProvider = "PWK_TEST_CODEMODE_CRASH_PROVIDER"
	)
	// Optionally exercise an upgrade rather than a same-version restart.
	crashBundle, crashName := bundle, "codemode_js"
	if legacy := os.Getenv("PWK_MOEJS_TEST_LEGACY_CODEMODE_BUNDLE"); legacy != "" {
		crashBundle, crashName = legacy, "codemode"
	}
	if dir := os.Getenv(childDir); dir != "" {
		provider := durable.ProviderConfig{BaseURL: os.Getenv(childProvider), Model: "sol", APIKey: "fake-only"}
		worker, cfg := codemodeFixtureWorker(t, ctx, crashBundle, dir, os.Getenv(childCwd), provider, crashName, "bash")
		sub, err := worker.Subscribe(ctx, id, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Cancel()
		if _, err := worker.SubmitInput(ctx, id, cfg, durable.InputDraft{RequestID: "crash-turn", Content: "Exercise Codemode replay.", WhenBusy: durable.RejectWhenBusy}); err != nil {
			t.Fatal(err)
		}
		<-ctx.Done()
		t.Fatal("crash fixture was not killed")
	}

	provider, posts := codemodeFixtureProvider(t,
		codemodeFixtureStep{tool: crashName, code: `const completed = await tools.bash({command: 'echo once >> completed-count; echo saved-result'});
let interrupted;
try {
  await tools.bash({command: 'owner=$PPID; echo once >> running-count; for ((n=0; n<300; n++)); do kill -0 "$owner" 2>/dev/null || exit 0; sleep 0.05; done'});
  interrupted = 'unexpected success';
} catch (error) { interrupted = error.message; }
return {completed: completed.output, interrupted};`},
		codemodeFixtureStep{tool: crashName, want: []string{"Script completed", "saved-result", "was interrupted", "may have partially run"}},
		codemodeFixtureStep{disabled: "codemode"},
	)
	dir, cwd := t.TempDir(), t.TempDir()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMoeCodemodeCrashReplay$")
	cmd.Env = append(os.Environ(), childDir+"="+dir, childCwd+"="+cwd, childProvider+"="+provider.BaseURL)
	var log strings.Builder
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	t.Cleanup(func() {
		if wait != nil {
			_ = cmd.Process.Kill()
			<-wait
		}
	})
	ticks := time.NewTicker(10 * time.Millisecond)
	defer ticks.Stop()
	for {
		// The second call can run only after the first result has been journaled
		// and delivered to the script. Its marker proves it already made a side effect.
		if data, err := os.ReadFile(filepath.Join(cwd, "running-count")); err == nil && string(data) == "once\n" {
			break
		}
		select {
		case err := <-wait:
			wait = nil
			t.Fatalf("crash subprocess exited early: %v\n%s", err, log.String())
		case <-ctx.Done():
			t.Fatal("second Codemode call did not start before timeout")
		case <-ticks.C:
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := <-wait; err == nil {
		wait = nil
		t.Fatal("crash subprocess exited without being killed")
	}
	wait = nil

	worker, cfg := codemodeFixtureWorker(t, ctx, bundle, dir, cwd, provider, "codemode_js", "bash")
	sub, err := worker.Subscribe(ctx, id, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	finished := codemodeFixtureAwait(t, ctx, sub, 0)
	if _, err := worker.SubmitInput(ctx, id, cfg, durable.InputDraft{RequestID: "after-replay", Content: "Check the next turn's tool name.", WhenBusy: durable.RejectWhenBusy}); err != nil {
		t.Fatal(err)
	}
	codemodeFixtureAwait(t, ctx, sub, finished)
	if posts.Load() != 3 {
		t.Fatalf("expected the original request, continuation, and next turn, got %d requests", posts.Load())
	}
	for _, name := range []string{"completed-count", "running-count"} {
		if data, err := os.ReadFile(filepath.Join(cwd, name)); err != nil || string(data) != "once\n" {
			t.Fatalf("nested call ran more than once or was missing: %s: %q, %v", name, data, err)
		}
	}
}
