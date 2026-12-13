package durable

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMoeProviderAllowlist(t *testing.T) {
	base, err := parseMoeBase("http://127.0.0.1:12345/v1/")
	if err != nil {
		t.Fatal(err)
	}
	b := &moeBackend{base: base}
	for _, tc := range []struct {
		method, path string
		allowed      bool
	}{
		{"GET", "/v1/models", true}, {"POST", "/v1/chat/completions", true}, {"POST", "/v1/responses", true},
		{"GET", "/v1/chat/completions", false}, {"POST", "/v1/../v1/responses", false}, {"POST", "/v1/responses?extra=1", false},
		{"POST", "/v1/%72esponses", false}, {"POST", "http://example.test/v1/responses", false},
	} {
		raw := tc.path
		if raw[0] == '/' {
			raw = "http://127.0.0.1:12345" + raw
		}
		req, err := http.NewRequest(tc.method, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		if allowed := b.allow(req) == nil; allowed != tc.allowed {
			t.Errorf("%s %s: allowed = %v", tc.method, raw, allowed)
		}
	}
}

// Run with PWK_MOEJS_TEST_BUNDLE pointing to the browser-target worker bundle.
func TestMoeWorkerChat(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	for _, endpoint := range []string{"/v1/chat/completions", "/v1/responses"} {
		t.Run(endpoint, func(t *testing.T) { testMoeWorkerChat(t, bundle, endpoint) })
	}
}

func testMoeWorkerChat(t *testing.T, bundle, endpoint string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	const prompt = "What is the capital of France?"
	tone := ToneTransition{Tone: "tell", Instruction: "Caller-supplied mode instruction."}
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":[%q]}}]}`, endpoint)
		case r.Method == "POST" && r.URL.Path == endpoint:
			posts.Add(1)
			body, err := io.ReadAll(r.Body)
			if err != nil || !strings.Contains(string(body), tone.Instruction) {
				t.Errorf("model request missing caller-supplied instruction: %s (%v)", body, err)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			if endpoint == "/v1/responses" {
				streamTestResponse(w)
				return
			}
			fmt.Fprint(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"Paris.\"},\"finish_reason\":null}]}\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(40 * time.Millisecond)
			fmt.Fprint(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	providerConfig := ProviderConfig{BaseURL: provider.URL + "/v1", Model: "fixture", APIKey: "fake-only"}
	dir := t.TempDir()
	newWorker := func() *Worker {
		w, err := NewMoeWorker(ctx, bundle, dir, providerConfig)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
	w := newWorker()
	cwd := t.TempDir()
	config, err := w.Preview(ctx, cwd)
	if err != nil {
		t.Fatal(err)
	}
	config.DirectoryKey = "dir-0000000000000000000000000000000000000000000000000000000000000000"
	if err := w.Prepare(ctx, "test", config); err != nil {
		t.Fatal(err)
	}
	sub, err := w.Subscribe(ctx, "test", config)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	if sub.Snapshot.State.Status != "idle" {
		t.Fatalf("initial: %+v", sub.Snapshot)
	}
	result, err := w.SubmitWithTone(ctx, "test", config, "req-1", prompt, tone)
	if err != nil || result.ID == "" || result.Tone != tone.Tone {
		t.Fatalf("submit: %+v %v", result, err)
	}
	gotRunning := false
wait:
	for {
		select {
		case frame := <-sub.Frames:
			s := frame.State
			if s.Status == "failed" {
				t.Fatalf("turn failed: %+v", s)
			}
			if s.Status == "running" {
				gotRunning = true
			}
			if s.FinishedReplyID > 0 && s.Status == "idle" {
				if len(s.Messages) != 2 || s.Messages[0].Content != prompt || s.Messages[0].ToneChange != tone.Tone || s.Messages[1].Content != "Paris." {
					t.Fatalf("unexpected state: %+v", s)
				}
				break wait
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	if !gotRunning {
		t.Fatal("did not observe running")
	}
	db := filepath.Join(dir, "directories", config.DirectoryKey, "agent.sqlite")
	if _, err := os.Stat(db); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "test")); !os.IsNotExist(err) {
		t.Fatalf("configured directory huddle created a legacy store: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(db + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("expected closed WAL, got %v", err)
	}
	w = newWorker()
	preview, _, err := w.HistoryPreviewForProject(ctx, "test", config.DirectoryKey)
	if err != nil || preview.Last == nil || preview.Last.Text != "Paris." {
		t.Fatalf("history: %+v %v", preview, err)
	}
	again, err := w.SubmitWithTone(ctx, "test", config, "req-1", prompt, tone)
	if err != nil || again != result || posts.Load() != 1 {
		t.Fatalf("replay: %+v %v (posts %d)", again, err, posts.Load())
	}
	if err := w.Release(ctx, "test", config); err != nil {
		t.Fatal(err)
	}
}

func TestMoeWorkerShell(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cwd := t.TempDir()
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /v1/chat/completions":
			var request struct {
				Tools    []struct{ Function struct{ Name string } }
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode provider request: %v", err)
				http.Error(w, "invalid fixture request", http.StatusBadRequest)
				return
			}
			seen := map[string]bool{}
			for _, tool := range request.Tools {
				seen[tool.Function.Name] = true
			}
			for _, name := range []string{"bash", "read", "edit", "write", "worker"} {
				if !seen[name] {
					t.Errorf("missing tool %s from %v", name, seen)
				}
			}
			var public, instructions bool
			for _, msg := range request.Messages {
				public = public || msg.Role == "user" && strings.Contains(msg.Content, "User ran this shell command:") && strings.Contains(msg.Content, "\n"+cwd)
				instructions = instructions || strings.Contains(msg.Content, "Fixture skill catalog")
				if strings.Contains(msg.Content, "private-marker") {
					t.Error("private shell leaked into model context")
				}
			}
			if !public || !instructions {
				t.Errorf("missing public shell result or instructions: %+v", request.Messages)
			}
			var delta, reason string
			switch posts.Add(1) {
			case 1:
				args, _ := json.Marshal(map[string]string{"command": `printf 'model-cwd=%s\n' "$PWD"; printf 'model-stderr\n' >&2; exit 7`})
				delta = fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_bash","type":"function","function":{"name":"bash","arguments":%q}}]}`, args)
				reason = "tool_calls"
			case 2:
				var last struct{ Role, Content string }
				if n := len(request.Messages); n != 0 {
					last = request.Messages[n-1]
				}
				if last.Role != "tool" || !strings.Contains(last.Content, "model-cwd="+cwd) ||
					!strings.Contains(last.Content, "model-stderr") || !strings.Contains(last.Content, "code 7") {
					t.Errorf("unexpected Bash tool result: %+v", last)
				}
				delta, reason = `{"role":"assistant","content":"Shell finished."}`, "stop"
			default:
				t.Error("unexpected model request")
				http.Error(w, "unexpected fixture request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":null}]}\n\n", delta)
			fmt.Fprintf(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", reason)
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	providerConfig := ProviderConfig{BaseURL: provider.URL + "/v1", Model: "fixture", APIKey: "fake-only"}
	t.Setenv("BASH_ENV", "")

	w, err := NewMoeWorker(ctx, bundle, t.TempDir(), providerConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	config, err := w.Preview(ctx, cwd)
	if err != nil {
		t.Fatal(err)
	}
	config.DirectoryKey = moeFixtureDirectory
	config.Mode = "normal"
	config.Tools = []string{"bash", "read", "edit", "write", "worker"}
	config.Skills = []string{"fixture"}
	config.SystemPrompt = "Fixture skill catalog"
	sub, err := w.Subscribe(ctx, "shell", config)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	out, err := w.RunShell(ctx, "shell", config, `printf 'private-marker-%s\n' {1..510}; exit 3`, true)
	if err != nil || !strings.Contains(out, "Exit code: 3\n[earlier output truncated]") ||
		!strings.Contains(out, "\nprivate-marker-510\n") || strings.Contains(out, "\nprivate-marker-1\n") {
		t.Fatalf("private shell result: %v\n%s", err, out)
	}
	if out, err := w.RunShell(ctx, "shell", config, "pwd", false); err != nil || out != "" {
		t.Fatalf("public shell result: %q, %v", out, err)
	}
	wait := func(done func(State) bool) {
		t.Helper()
		for {
			select {
			case frame := <-sub.Frames:
				if frame.State.Status == "failed" {
					t.Fatalf("turn failed: %+v", frame.State)
				}
				if done(frame.State) {
					return
				}
			case <-sub.Done:
				t.Fatal("subscription closed")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	wait(func(s State) bool {
		return s.Status == "idle" && len(s.Messages) == 1 && s.Messages[0].Role == "shell" && strings.Contains(s.Messages[0].Content, cwd)
	})
	if posts.Load() != 0 {
		t.Fatal("direct shell started a model turn")
	}
	if _, err := w.SubmitInput(ctx, "shell", config, InputDraft{RequestID: "req-1", Content: "Run the fixture command.", WhenBusy: RejectWhenBusy}); err != nil {
		t.Fatal(err)
	}
	wait(func(s State) bool {
		return s.Status == "idle" && s.FinishedReplyID > 0 && len(s.Messages) > 0 && s.Messages[len(s.Messages)-1].Content == "Shell finished."
	})

	shellDone := make(chan error, 1)
	go func() {
		out, err := w.RunShell(ctx, "shell", config, `printf started > shell-started; exec sleep 45`, true)
		if err == nil && !strings.Contains(out, "Bash failed: aborted") {
			err = fmt.Errorf("expected aborted shell result, got %q", out)
		}
		shellDone <- err
	}()
	// Close only after the actual command has started, not during activation.
	for {
		if _, err := os.Stat(filepath.Join(cwd, "shell-started")); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case err := <-shellDone:
			t.Fatalf("shell completed before shutdown: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-shellDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestMoeWorkerSharedDirectoryInterruptIsolation(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	finishBeta := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /v1/chat/completions":
			var request struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) != 1 || request.Messages[0].Role != "user" {
				http.Error(w, "expected one user message", http.StatusBadRequest)
				return
			}
			var finish <-chan struct{}
			var reply string
			switch request.Messages[0].Content {
			case "alpha prompt":
				reply = "alpha partial"
			case "beta prompt":
				reply, finish = "beta reply", finishBeta
			default:
				http.Error(w, "unexpected prompt", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":null}]}\n\n", reply)
			w.(http.Flusher).Flush()
			select {
			case <-finish:
				fmt.Fprint(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
			case <-r.Context().Done():
			case <-ctx.Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer func() {
		cancel() // Unblock gated handlers on failure before closing the server.
		provider.Close()
	}()
	providerConfig := ProviderConfig{BaseURL: provider.URL + "/v1", Model: "fixture", APIKey: "fake-only"}
	w, err := NewMoeWorker(ctx, bundle, t.TempDir(), providerConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	config, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config.DirectoryKey = moeFixtureDirectory
	start := func(id string) *Subscription {
		t.Helper()
		sub, err := w.Subscribe(ctx, id, config)
		if err != nil {
			t.Fatalf("subscribe %s: %v", id, err)
		}
		t.Cleanup(sub.Cancel)
		if receipt, err := w.SubmitInput(ctx, id, config, InputDraft{RequestID: "req-1", Content: id + " prompt", WhenBusy: RejectWhenBusy}); err != nil || receipt == "" {
			t.Fatalf("submit %s: %+v %v", id, receipt, err)
		}
		return sub
	}
	wait := func(sub *Subscription, label, status, reply string) State {
		t.Helper()
		last := sub.Snapshot.State
		for {
			select {
			case frame := <-sub.Frames:
				last = frame.State
				if last.Status == "failed" {
					t.Fatalf("%s: %s", label, last.Error)
				}
				if last.Status == status && (reply == "" || (len(last.Messages) == 2 && last.Messages[1].Content == reply)) {
					return last
				}
			case <-sub.Done:
				t.Fatalf("%s: subscription closed", label)
			case <-ctx.Done():
				t.Fatalf("%s: waiting for %s: %v (last state: %+v)", label, status, ctx.Err(), last)
			}
		}
	}
	alpha := start("alpha")
	beta := start("beta")
	// Both turns must stream before either can finish. Interrupt alpha while
	// beta's response is still gated, then let beta finish normally.
	wait(alpha, "alpha", "running", "alpha partial")
	wait(beta, "beta", "running", "beta reply")
	if err := w.Interrupt(ctx, "alpha", config, "interrupt-alpha"); err != nil {
		t.Fatal(err)
	}
	if state := wait(alpha, "alpha", "idle", ""); state.FinishedReplyID != 0 || len(state.Messages) == 0 || state.Messages[0].Content != "alpha prompt" {
		t.Fatalf("alpha after interrupt: %+v", state)
	}
	close(finishBeta)
	state := wait(beta, "beta", "idle", "")
	if state.FinishedReplyID == 0 || len(state.Messages) != 2 || state.Messages[0].Content != "beta prompt" || state.Messages[1].Content != "beta reply" {
		t.Fatalf("beta after alpha interrupt: %+v", state)
	}
}

func streamTestResponse(w http.ResponseWriter) {
	send := func(kind string, obj map[string]any) {
		obj["type"] = kind
		data, _ := json.Marshal(obj)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, data)
	}
	send("response.created", map[string]any{"response": map[string]any{"id": "resp_test"}})
	msg := map[string]any{"type": "message", "id": "msg_test", "role": "assistant", "status": "in_progress", "content": []any{}}
	send("response.output_item.added", map[string]any{"output_index": 0, "item": msg})
	send("response.output_text.delta", map[string]any{"output_index": 0, "delta": "Paris."})
	w.(http.Flusher).Flush()
	time.Sleep(40 * time.Millisecond)
	msg["status"] = "completed"
	msg["content"] = []any{map[string]any{"type": "output_text", "text": "Paris.", "annotations": []any{}}}
	send("response.output_item.done", map[string]any{"output_index": 0, "item": msg})
	send("response.completed", map[string]any{"response": map[string]any{"id": "resp_test", "status": "completed", "output": []any{msg}}})
}
