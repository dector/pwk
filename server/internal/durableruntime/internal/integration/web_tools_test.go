//go:build unix

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestMoeRutaWebTools(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	const key = "fixture-ruta-key"
	var modelCatalogs, toolCatalogs, calls, turn atomic.Int32
	var allowFetch atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+key {
			t.Error("missing Ruta bearer key")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			modelCatalogs.Add(1)
			fmt.Fprint(w, `{"ext-ruta":{"tools_url":"/v1/tools"},"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "GET /v1/tools":
			toolCatalogs.Add(1)
			fmt.Fprint(w, `{"tools":[{"name":"web_search","method":"POST","path":"/v1/tools/web-search"}`)
			if allowFetch.Load() {
				fmt.Fprint(w, `,{"name":"web_fetch","method":"POST","path":"/v1/tools/web-fetch"}`)
			}
			fmt.Fprint(w, `]}`)
		case "POST /v1/tools/web-search", "POST /v1/tools/web-fetch":
			calls.Add(1)
			field, value, result := "query", "fixture query", `{"results":[{"url":"https://example.com","title":"Fixture","snippet":"search marker"}]}`
			if strings.HasSuffix(r.URL.Path, "web-fetch") {
				field, value, result = "url", "https://example.com", `{"url":"https://example.com","final_url":"https://example.com","text":"fetch marker"}`
			}
			var input map[string]string
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input) != 1 || input[field] != value {
				t.Errorf("unexpected %s input: %v (%v)", r.URL.Path, input, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			fmt.Fprint(w, result)
		case "POST /v1/chat/completions":
			var request struct {
				Tools    []struct{ Function struct{ Name string } }
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode model request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var names []string
			for _, tool := range request.Tools {
				names = append(names, tool.Function.Name)
			}
			slices.Sort(names)
			want := []string{"ask_user"}
			if turn.Load() == 3 {
				want = append(want, "web_fetch", "web_search")
			}
			if !slices.Equal(names, want) {
				t.Errorf("turn %d advertises %v, want %v", turn.Load(), names, want)
			}
			var results []string
			for _, msg := range request.Messages {
				if msg.Role == "tool" {
					results = append(results, msg.Content)
				}
			}
			delta, finish := `{"role":"assistant","content":"Done."}`, "stop"
			if turn.Load() == 3 && len(results) < 2 {
				name, args := "web_search", `{"query":" fixture query "}`
				if len(results) == 1 {
					name, args = "web_fetch", `{"url":"https://example.com"}`
				}
				delta = fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":%q,"type":"function","function":{"name":%q,"arguments":%q}}]}`, "call_"+name, name, args)
				finish = "tool_calls"
			} else if turn.Load() == 3 && (!strings.Contains(results[0], "search marker") || !strings.Contains(results[1], "fetch marker")) {
				t.Errorf("missing tool results: %v", results)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":null}]}\n\n", delta)
			fmt.Fprintf(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", finish)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	w, err := durable.OpenBundle(ctx, bundle, t.TempDir(), durable.ProviderConfig{BaseURL: provider.URL + "/v1", Model: "fixture", APIKey: key})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	cfg, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cfg.DirectoryKey = "dir-" + strings.Repeat("a", 64)
	sub, err := w.Subscribe(ctx, "web", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	var lastReply uint64
	run := func() {
		t.Helper()
		n := turn.Add(1)
		if _, err := w.SubmitInput(ctx, "web", cfg, durable.InputDraft{RequestID: fmt.Sprintf("turn-%d", n), Content: "Try the enabled tools.", WhenBusy: durable.RejectWhenBusy}); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case frame := <-sub.Updates:
				state := frame.State
				if state.Status == "failed" {
					t.Fatal(state.Error)
				}
				if state.Status == "idle" && state.FinishedReplyID > lastReply {
					lastReply = state.FinishedReplyID
					return
				}
			case <-sub.Done:
				t.Fatal("subscription closed")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	setTools := func(tools ...string) {
		t.Helper()
		next := cfg
		next.Tools = append([]string{}, tools...)
		if err := w.Configure(ctx, "web", cfg, next); err != nil {
			t.Fatal(err)
		}
		cfg = next
	}
	run()
	if toolCatalogs.Load() != 0 {
		t.Fatal("Bare should not request the tool catalog")
	}
	setTools("web_fetch")
	run() // Requested locally, but Ruta does not advertise fetch yet.
	allowFetch.Store(true)
	setTools("web_fetch", "web_search")
	run()
	setTools()
	run()
	if toolCatalogs.Load() != 2 || calls.Load() != 2 {
		t.Fatalf("got %d tool discoveries and %d executions, want two each", toolCatalogs.Load(), calls.Load())
	}
	if modelCatalogs.Load() != 1 {
		t.Fatalf("tool toggles should reuse the model catalog link, got %d model catalog requests", modelCatalogs.Load())
	}
}
