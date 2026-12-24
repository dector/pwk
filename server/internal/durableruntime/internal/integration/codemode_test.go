//go:build unix

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestMoeCodemodeRoundTrip(t *testing.T) {
	testMoeCodemodeRoundTrip(t, false)
}

func TestMoeCodemodeDiscoveryTools(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("ripgrep is required for grep")
	}
	testMoeCodemodeRoundTrip(t, true)
}

func testMoeCodemodeRoundTrip(t *testing.T, discovery bool) {
	t.Helper()
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	const (
		callID = "call_codemode"
		keep   = "Codemode fixture heading"
		omit   = "Unfiltered fixture body must stay out of the model context."
		reply  = "Read the heading."
	)
	code := `for (const name of ["process", "fetch", "require", "hostShellStart", "hostSQL", "hostToolFS", "hostCodemode"]) {
  if (name in globalThis) throw new Error("unexpected host capability: " + name);
}
for (const name of ["bash", "write", "edit", "worker", "codemode_js"]) {
  if (name in tools) throw new Error("unexpected nested tool: " + name);
}
if (typeof models !== "undefined") throw new Error("unexpected model helper");
const declaration = await api("read");
if (typeof declaration !== "string" || !declaration.includes("path")) throw new Error("missing read declaration");
`
	selected := []string{"read", "codemode_js"}
	if discovery {
		selected = append(selected, "grep", "find", "ls")
		code += `const [found, matches, entries] = await Promise.all([
  tools.find({ pattern: "*.txt" }),
  tools.grep({ pattern: "fixture heading", literal: true }),
  tools.ls({}),
]);
if (found !== "fixture.txt") throw new Error("unexpected find output: " + found);
if (!matches.includes("fixture.txt:1:Codemode fixture heading")) throw new Error("unexpected grep output: " + matches);
if (!entries.includes("fixture.txt")) throw new Error("unexpected ls output: " + entries);
`
	}
	code += `const file = await tools.read({ path: "fixture.txt" });
return file.split("\n")[0];`
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "fixture.txt"), []byte(keep+"\n"+omit+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(map[string]string{"code": code})
	if err != nil {
		t.Fatal(err)
	}

	var posts atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"sol","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /v1/chat/completions":
			round := posts.Add(1)
			reject := func(format string, args ...any) {
				t.Errorf("model round %d: %s", round, fmt.Sprintf(format, args...))
				http.Error(w, "unexpected fixture request", http.StatusBadRequest)
			}
			var request struct {
				Tools []struct {
					Function struct {
						Name       string
						Parameters struct{ Properties map[string]json.RawMessage }
					}
				}
				Messages []struct {
					Role, Content string
					CallID        string `json:"tool_call_id"`
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				reject("decode request: %v", err)
				return
			}
			switch round {
			case 1:
				var names []string
				found := false
				for _, tool := range request.Tools {
					names = append(names, tool.Function.Name)
					if tool.Function.Name == "codemode_js" {
						_, found = tool.Function.Parameters.Properties["code"]
					}
				}
				if !found {
					reject("expected codemode_js with a code parameter, got tools %v", names)
					return
				}
				want := append([]string{"ask_user"}, selected...)
				slices.Sort(want)
				slices.Sort(names)
				if !slices.Equal(names, want) {
					reject("expected tools %v, got %v", want, names)
					return
				}
			case 2:
				var results []string
				for _, message := range request.Messages {
					if strings.Contains(message.Content, omit) {
						reject("unfiltered nested tool output reached the model")
						return
					}
					if message.Role == "tool" {
						if message.CallID != callID {
							reject("unexpected model-visible tool result for %q", message.CallID)
							return
						}
						results = append(results, message.Content)
					}
				}
				if len(results) != 1 || !strings.Contains(results[0], "Script completed") || !strings.Contains(results[0], keep) {
					reject("expected one successful Codemode result with the fixture heading, got %q", results)
					return
				}
			case 3:
				if discovery || len(request.Tools) != 1 || request.Tools[0].Function.Name != "ask_user" {
					reject("expected only ask_user after disabling optional tools, got %+v", request.Tools)
					return
				}
			default:
				reject("unexpected model request %d", round)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			chunk := func(delta, finish string) {
				fmt.Fprintf(w, "data: {\"id\":\"codemode-%d\",\"model\":\"sol\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", round, delta, finish)
			}
			if round == 1 {
				chunk(fmt.Sprintf(`{"role":"assistant","tool_calls":[{"index":0,"id":%q,"type":"function","function":{"name":"codemode_js","arguments":%q}}]}`, callID, string(args)), "null")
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

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	worker, err := durable.OpenBundle(ctx, bundle, t.TempDir(), durable.ProviderConfig{
		BaseURL: provider.URL + "/v1", Model: "sol", APIKey: "fake-only",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	cfg, err := worker.Preview(ctx, cwd)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Mode, cfg.Model = "normal", "sol"
	cfg.Tools, cfg.Skills = []string{"read"}, []string{"fixture"}
	if discovery {
		cfg.Tools = selected
	}
	const huddle = "codemode-round-trip"
	sub, err := worker.Subscribe(ctx, huddle, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Cancel()
	if !discovery {
		next := cfg
		next.Tools = selected
		if err := worker.Configure(ctx, huddle, cfg, next); err != nil {
			t.Fatalf("enable Codemode after start: %v", err)
		}
		cfg = next
	}
	if _, err := worker.SubmitInput(ctx, huddle, cfg, durable.InputDraft{
		RequestID: "codemode-turn", Content: "Return the fixture heading using Codemode.", WhenBusy: durable.RejectWhenBusy,
	}); err != nil {
		t.Fatal(err)
	}
	var firstReply uint64
	for {
		select {
		case frame := <-sub.Updates:
			state := frame.State
			if state.Status == "failed" {
				t.Fatalf("model turn failed: %s", state.Error)
			}
			if state.Status != "idle" || state.FinishedReplyID <= firstReply {
				continue
			}
			wantPosts := int32(2)
			if firstReply != 0 {
				wantPosts = 3
			}
			if last := len(state.Messages) - 1; last < 0 || state.Messages[last].Role != "assistant" || state.Messages[last].Content != reply || posts.Load() != wantPosts {
				t.Fatalf("unexpected finished turn after %d model requests: %+v", posts.Load(), state)
			}
			if discovery || firstReply != 0 {
				return
			}
			firstReply = state.FinishedReplyID
			next := cfg
			next.Tools = []string{}
			if err := worker.Configure(ctx, huddle, cfg, next); err != nil {
				t.Fatalf("disable read and Codemode after start: %v", err)
			}
			if _, err := worker.SubmitInput(ctx, huddle, next, durable.InputDraft{
				RequestID: "no-optional-tools-turn", Content: "Reply without tools.", WhenBusy: durable.RejectWhenBusy,
			}); err != nil {
				t.Fatal(err)
			}
		case <-sub.Done:
			t.Fatal("subscription closed before the model finished")
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
