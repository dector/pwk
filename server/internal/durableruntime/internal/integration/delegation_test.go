package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestMoeWorkerDelegation(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	for _, tc := range []struct {
		name  string
		abort bool
	}{
		{name: "result"},
		{name: "interrupt", abort: true},
	} {
		t.Run(tc.name, func(t *testing.T) { testMoeWorkerDelegation(t, bundle, tc.abort) })
	}
}

func testMoeWorkerDelegation(t *testing.T, bundle string, abort bool) {
	t.Helper()
	const (
		parent = "parent"
		prompt = "Answer this independently."
		output = "Mock child result."
		answer = "Parent used the child result."
	)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /v1/chat/completions":
			var request struct {
				Tools    []struct{ Function struct{ Name string } }
				Messages []struct {
					Role, Content string
					ToolCallID    string `json:"tool_call_id"`
				}
			}
			// Assistant messages with tool calls may have null content.
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode provider request: %v", err)
				http.Error(w, "invalid fixture request", http.StatusBadRequest)
				return
			}
			var names []string
			for _, tool := range request.Tools {
				names = append(names, tool.Function.Name)
			}
			slices.Sort(names)
			var delta string
			var reason string
			switch n := posts.Add(1); {
			case n == 1 && slices.Equal(names, []string{"ask_user", "worker"}):
				args, _ := json.Marshal(map[string]string{"prompt": "  " + prompt + "  "})
				delta = fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_worker","type":"function","function":{"name":"worker","arguments":%q}}]}`, args)
				reason = "tool_calls"
			case n == 2 && !abort && len(request.Messages) > 0:
				last := request.Messages[len(request.Messages)-1]
				if last.Role == "tool" && last.ToolCallID == "call_worker" && last.Content == output {
					delta = fmt.Sprintf(`{"role":"assistant","content":%q}`, answer)
					reason = "stop"
				}
			}
			if reason == "" {
				t.Errorf("unexpected provider request: %+v", request)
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
	providerConfig := durable.ProviderConfig{BaseURL: provider.URL + "/v1", Model: "fixture", APIKey: "fake-only"}
	w, err := durable.OpenBundle(ctx, bundle, t.TempDir(), providerConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	type delegationCall struct{ parent, id, prompt string }
	started := make(chan delegationCall, 1)
	cancelled := make(chan struct{}, 1)
	var calls atomic.Int32
	w.HandleDelegation(func(childCtx context.Context, parent, id, prompt string) durable.DelegationResult {
		if calls.Add(1) != 1 {
			return durable.DelegationResult{Output: "Unexpected repeated delegation", IsError: true}
		}
		started <- delegationCall{parent, id, prompt}
		if abort {
			<-childCtx.Done()
			cancelled <- struct{}{}
			return durable.DelegationResult{Output: "Mock child cancelled.", IsError: true}
		}
		return durable.DelegationResult{ChildUID: "mock-child", Output: output}
	})

	config, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config.DirectoryKey = moeFixtureDirectory
	if !abort {
		config.Tools = []string{"worker"}
	}
	sub, err := w.Subscribe(ctx, parent, config)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	if abort {
		// Exercise the live /t +worker path as well as enabling on activation.
		configured := config
		configured.Tools = []string{"worker"}
		if err := w.Configure(ctx, parent, config, configured); err != nil {
			t.Fatal(err)
		}
		config = configured
	}
	if _, err := w.SubmitInput(ctx, parent, config, durable.InputDraft{RequestID: "submit", Content: "Delegate a task.", WhenBusy: durable.RejectWhenBusy}); err != nil {
		t.Fatal(err)
	}

	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	awaitState := func(done func(durable.State) bool) {
		t.Helper()
		var last durable.State
		for {
			select {
			case frame := <-sub.Updates:
				last = frame.State
				if last.Status == "failed" {
					t.Fatalf("turn failed: %+v", last)
				}
				if done(last) {
					return
				}
			case <-sub.Done:
				t.Fatal("subscription closed")
			case <-ctx.Done():
				t.Fatalf("waiting for state: %v (last: %+v)", ctx.Err(), last)
			}
		}
	}
	select {
	case call := <-started:
		if call.parent != parent || call.prompt != prompt || !uuid.MatchString(call.id) {
			t.Fatalf("unexpected delegation: %+v", call)
		}
	case <-sub.Done:
		t.Fatal("subscription closed before delegation started")
	case <-ctx.Done():
		t.Fatalf("waiting for delegation: %v", ctx.Err())
	}
	if abort {
		if err := w.Interrupt(ctx, parent, config, "interrupt"); err != nil {
			t.Fatalf("interrupt stalled or failed: %v", err)
		}
		select {
		case <-cancelled:
		default:
			t.Fatal("interrupt returned before cancelling the delegation")
		}
		awaitState(func(s durable.State) bool { return s.Status == "idle" && len(s.Messages) > 0 && s.FinishedReplyID == 0 })
	} else {
		awaitState(func(s durable.State) bool {
			return s.Status == "idle" && s.FinishedReplyID > 0 && len(s.Messages) > 0 && s.Messages[len(s.Messages)-1].Content == answer
		})
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("got %d delegations, want one", n)
	}
}
