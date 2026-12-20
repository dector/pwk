//go:build unix

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestMoeBasicTools(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	const (
		huddle        = "basic"
		prompt        = "Read the listed skill, then write, edit, and verify the workspace fixture."
		reply         = "Verified the fixture."
		filename      = "basic.txt"
		fileText      = "local fixture\n"
		editedText    = "updated fixture\n"
		skillName     = "fixture-notes"
		skillDesc     = "Work with the Basic parity fixture"
		skillBody     = "Body marker from the read-only skill fixture."
		skillText     = "---\nname: " + skillName + "\ndescription: " + skillDesc + "\n---\n" + skillBody + "\n"
		publicScript  = `printf '%s-%s\n' public shell`
		privateScript = `printf '%s-%s\n' private shell`
		publicOutput  = "public-shell"
		privateOutput = "private-shell"
		bashCommand   = `test -n "$BASH_VERSION" && IFS= read -r line < basic.txt && printf 'bash: %s\n' "$line"`
	)
	// Keep the read-only skill outside the workspace: read must accept its absolute path.
	skillPath := filepath.Join(t.TempDir(), "SKILL.md")
	if err := os.WriteFile(skillPath, []byte(skillText), 0444); err != nil {
		t.Fatal(err)
	}
	catalogEntry := fmt.Sprintf(`{"name":%q,"description":%q,"path":%q}`, skillName, skillDesc, skillPath)
	tools := []struct {
		id, name, result string
		args             map[string]any
	}{
		{"call_read", "read", strings.TrimSuffix(skillText, "\n"), map[string]any{"path": skillPath}},
		{"call_write", "write", "Successfully wrote to " + filename, map[string]any{"path": filename, "content": fileText}},
		{"call_edit", "edit", "Successfully replaced 1 block(s) in " + filename, map[string]any{
			"path":  filename,
			"edits": []map[string]string{{"oldText": "local", "newText": "updated"}},
		}},
		{"call_bash", "bash", "bash: " + strings.TrimSpace(editedText), map[string]any{"command": bashCommand}},
	}
	containsPrivate := func(text string) bool {
		return strings.Contains(text, privateScript) || strings.Contains(text, privateOutput)
	}

	var requests, posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"sol","ext-ruta":{"supported_endpoints":["/v1/chat/completions"],"reasoning_efforts":["medium"]}}]}`)
		case "POST /v1/chat/completions":
			round := int(posts.Add(1)) - 1
			reject := func(format string, args ...any) {
				t.Errorf("model round %d: %s", round+1, fmt.Sprintf(format, args...))
				http.Error(w, "unexpected fixture request", http.StatusBadRequest)
			}
			var request struct {
				Model    string
				Stream   bool
				Tools    []struct{ Function struct{ Name string } }
				Messages []struct {
					Role, Content string
					CallID        string `json:"tool_call_id"`
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				reject("decode request: %v", err)
				return
			}
			var names []string
			for _, tool := range request.Tools {
				names = append(names, tool.Function.Name)
			}
			slices.Sort(names)
			if request.Model != "sol" || !request.Stream || !slices.Equal(names, []string{"ask_user", "bash", "edit", "read", "write"}) {
				reject("expected streaming Basic tools on sol, got model=%q stream=%t tools=%v", request.Model, request.Stream, names)
				return
			}
			publicAt, promptAt := -1, -1
			hasCatalog := false
			results := map[string]string{}
			for i, message := range request.Messages {
				if containsPrivate(message.Content) {
					reject("private shell command or output reached the model")
					return
				}
				if strings.Contains(message.Content, skillBody) && (message.Role != "tool" || message.CallID != "call_read") {
					reject("skill body reached the model outside the read result")
					return
				}
				if message.Role == "system" && strings.Contains(message.Content, catalogEntry) {
					hasCatalog = true
				}
				if message.Role == "user" && strings.HasPrefix(message.Content, "User ran this shell command:\n") && strings.Contains(message.Content, publicOutput) {
					publicAt = i
				}
				if message.Role == "user" && message.Content == prompt {
					promptAt = i
				}
				if message.Role == "tool" {
					results[message.CallID] = message.Content
				}
			}
			if !hasCatalog {
				reject("missing saved skill catalog entry in system instructions: %s", catalogEntry)
				return
			}
			if publicAt < 0 || promptAt <= publicAt || round > len(tools) || len(results) != round {
				reject("expected public shell context before prompt and %d tool results, got positions %d/%d and results %v", round, publicAt, promptAt, results)
				return
			}
			for _, tool := range tools[:round] {
				if !strings.Contains(results[tool.id], tool.result) {
					reject("tool result %s: got %q, want %q", tool.id, results[tool.id], tool.result)
					return
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			chunk := func(delta, finish string) {
				fmt.Fprintf(w, "data: {\"id\":\"basic-%d\",\"model\":\"sol\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", round, delta, finish)
				w.(http.Flusher).Flush()
			}
			if round < len(tools) {
				tool := tools[round]
				args, _ := json.Marshal(tool.args)
				chunk(fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}]}`, tool.id, tool.name, args), "null")
				chunk(`{}`, `"tool_calls"`)
			} else {
				chunk(fmt.Sprintf(`{"role":"assistant","content":%q}`, reply), "null")
				chunk(`{}`, `"stop"`)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			t.Errorf("unexpected provider request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	providerConfig := durable.ProviderConfig{BaseURL: provider.URL + "/v1", Model: "sol", APIKey: "fake-only"}
	t.Setenv("BASH_ENV", "")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dataDir, cwd := t.TempDir(), t.TempDir()
	newWorker := func() *durable.Worker {
		t.Helper()
		w, err := durable.OpenBundle(ctx, bundle, dataDir, providerConfig)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
	w := newWorker()
	cfg, err := w.Preview(ctx, cwd)
	if err != nil {
		t.Fatal(err)
	}
	// Use the saved Normal Basic config at the engine boundary, not the Bare preview.
	// The server resolves the catalog before saving; the worker receives only its metadata.
	cfg.Mode, cfg.Model, cfg.ThinkingLevel = "normal", "sol", "medium"
	cfg.Tools = []string{"read", "bash", "edit", "write"}
	cfg.Skills = []string{skillName}
	cfg.SystemPrompt = "\n\nAvailable skills: use the read tool on a listed SKILL.md when its description matches the task. Skills do not grant tool permissions.\n" + catalogEntry + "\n"
	cfg.DirectoryKey = "dir-" + strings.Repeat("a", 64)
	sub, err := w.Subscribe(ctx, huddle, cfg)
	if err != nil {
		t.Fatalf("activate Basic: %v", err)
	}
	defer sub.Cancel()
	wait := func(label string, ready func(durable.State) bool) durable.State {
		t.Helper()
		last := sub.Snapshot.State
		for {
			select {
			case frame := <-sub.Updates:
				last = frame.State
				if last.Status == "failed" {
					t.Fatalf("%s: %s", label, last.Error)
				}
				if ready(last) {
					return last
				}
			case <-sub.Done:
				t.Fatalf("%s: subscription closed", label)
			case <-ctx.Done():
				t.Fatalf("%s: %v (last state: %+v)", label, ctx.Err(), last)
			}
		}
	}

	// The UI strips ! and !! before calling the engine with private=false/true.
	if result, err := w.RunShell(ctx, huddle, cfg, publicScript, false); err != nil || result != "" {
		t.Fatalf("public !: want an empty direct result, got %q, %v", result, err)
	}
	publicState := wait("public shell result", func(s durable.State) bool {
		return s.Status == "idle" && len(s.Messages) > 0 && s.Messages[0].Role == "shell"
	})
	publicText := publicState.Messages[0].Content
	if !strings.Contains(publicText, "$ "+publicScript+"\nExit code: 0\n"+publicOutput) || publicState.FinishedReplyID != 0 {
		t.Fatalf("public ! did not append an idle shell result: %+v", publicState)
	}
	if result, err := w.RunShell(ctx, huddle, cfg, privateScript, true); err != nil || !strings.Contains(result, "$ "+privateScript+"\nExit code: 0\n"+privateOutput) {
		t.Fatalf("private !!: want direct shell output, got %q, %v", result, err)
	}
	if posts.Load() != 0 {
		t.Fatal("! or !! started a model turn")
	}

	if receipt, err := w.SubmitInput(ctx, huddle, cfg, durable.InputDraft{RequestID: "basic-turn", Content: prompt, WhenBusy: durable.RejectWhenBusy}); err != nil || receipt == "" {
		t.Fatalf("submit: %+v, %v", receipt, err)
	}
	state := wait("model turn", func(s durable.State) bool { return s.Status == "idle" && s.FinishedReplyID > 0 })
	if len(state.Messages) == 0 || state.Messages[len(state.Messages)-1].Role != "assistant" ||
		state.Messages[len(state.Messages)-1].Content != reply || posts.Load() != int32(len(tools)+1) {
		t.Fatalf("unexpected finished turn after %d model requests: %+v", posts.Load(), state)
	}
	if got, err := os.ReadFile(filepath.Join(cwd, filename)); err != nil || string(got) != editedText {
		t.Fatalf("model write/edit in configured cwd: got %q, want %q (%v)", got, editedText, err)
	}
	if got, err := os.ReadFile(skillPath); err != nil || string(got) != skillText {
		t.Fatalf("read-only skill fixture changed: %q, %v", got, err)
	}
	calls := map[string]durable.ToolCall{}
	for _, message := range state.Messages {
		if containsPrivate(message.Content) {
			t.Fatalf("private !! reached live state: %+v", message)
		}
		for _, call := range message.ToolCalls {
			calls[call.ID] = call
		}
	}
	sub.Cancel()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	// A fresh worker must be able to read the committed entries without a provider request.
	before := requests.Load()
	w = newWorker()
	for _, tool := range tools {
		call := calls[tool.id]
		if call.Name != tool.name || call.Status != "succeeded" || !durable.ValidEntryID(call.ResultEntryID) {
			t.Fatalf("missing successful tool call %s: %+v", tool.id, call)
		}
		result, err := w.ToolResult(ctx, huddle, cfg, call.ResultEntryID)
		if err != nil || result.EntryID != call.ResultEntryID || result.CallID != tool.id || result.Name != tool.name || result.IsError {
			t.Fatalf("persisted %s result: %+v, %v", tool.name, result, err)
		}
		var text strings.Builder
		for _, block := range result.Content {
			var part struct{ Type, Text string }
			if err := json.Unmarshal(block, &part); err != nil {
				t.Fatalf("decode %s result: %v", tool.name, err)
			}
			if part.Type == "text" {
				text.WriteString(part.Text)
			}
		}
		if !strings.Contains(text.String(), tool.result) {
			t.Fatalf("persisted %s result text: got %q, want %q", tool.name, text.String(), tool.result)
		}
	}
	entries, err := w.PWKHistory().SharedTranscript(ctx, huddle, cfg.DirectoryKey)
	if err != nil {
		t.Fatal(err)
	}
	var shellEntries []string
	for _, entry := range entries {
		if containsPrivate(entry.Text) {
			t.Fatalf("private !! was persisted: %+v", entry)
		}
		if entry.Role == "shell" {
			shellEntries = append(shellEntries, entry.Text)
		}
	}
	if !slices.Equal(shellEntries, []string{publicText}) {
		t.Fatalf("cold transcript: shell entries=%q, want [%q]", shellEntries, publicText)
	}
	if requests.Load() != before {
		t.Fatal("cold reads contacted the provider")
	}
}
