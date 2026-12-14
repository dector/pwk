package huddles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

type historyTestEngine struct {
	Engine
	requested string
}

func (e *historyTestEngine) CommittedHistory(uid, _ string) durable.EntryReader {
	e.requested = uid
	return e
}

func (*historyTestEngine) Entries(context.Context, durable.EntryQuery, int, durable.EntryCursor) (durable.EntryPage, error) {
	return durable.EntryPage{Items: []durable.EntryRecord{{ID: 1, Kind: "pi.user",
		Model: json.RawMessage(`[{"role":"user","content":" First\n prompt "}]`),
	}}}, nil
}

func (*historyTestEngine) LiveState(string) durable.State { return durable.State{} }

func TestHistoryPreviewEndpoint(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	config := durable.Config{}
	huddle, err := store.Create(ctx, "test", t.TempDir(), config)
	if err != nil {
		t.Fatal(err)
	}
	e := &historyTestEngine{}
	mux := http.NewServeMux()
	Register(mux, store, e, RegisterOptions{})
	get := func(uid string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/huddles/"+uid+"/history-preview", nil))
		return w
	}
	if w := get("missing"); w.Code != http.StatusNotFound || e.requested != "" {
		t.Fatalf("missing huddle: got %d, engine called for %q", w.Code, e.requested)
	}
	if w := get(huddle.UID); w.Code != http.StatusOK || w.Body.String() != "{}\n" || e.requested != "" {
		t.Fatalf("unstarted huddle: got %d %q, engine called for %q", w.Code, w.Body, e.requested)
	}
	if _, err := store.Start(ctx, huddle.UID, config); err != nil {
		t.Fatal(err)
	}
	w := get(huddle.UID)
	var preview historyPreview
	if w.Code != http.StatusOK || e.requested != huddle.UID || w.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.First == nil || preview.First.Text != "First prompt" {
		t.Fatalf("started huddle: got %d %q, engine called for %q", w.Code, w.Body, e.requested)
	}
}

type workingTestEngine struct{ Engine }

func (workingTestEngine) LiveRunStatuses() map[string]string {
	return map[string]string{"running": "running"}
}

func TestWorkingHuddlesEndpoint(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, nil, workingTestEngine{}, RegisterOptions{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/huddles/working", nil))
	if w.Code != http.StatusOK || w.Body.String() != "[\"running\"]\n" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected an uncached list of working IDs, got %d %q %v", w.Code, w.Body.String(), w.Header())
	}
}

func TestHistoryPreviewShowsLatestActivityOnlyWhileWorking(t *testing.T) {
	preview := historyPreview{Last: &historyExcerptView{Role: "user", Text: "Current prompt"}}
	state := durable.State{Status: "running", Messages: []durable.Message{
		{Role: "assistant", Thinking: "Previous turn"},
		{Role: "user", Content: "Current prompt"},
		{Role: "assistant", Content: "Latest\nreply", Thinking: "Earlier idea\n**Latest idea**\n\n", LatestActivity: "thinking", ToolCalls: []durable.ToolCall{
			{Name: "write"},
			{Name: "read", Status: "running", Arguments: json.RawMessage(`{"path":"file","timeout":2,"other":"omitted"}`)},
		}},
	}}
	got := historyWithActivity(preview, state)
	if got.Activity == nil || got.Activity.Thinking != "**Latest idea**" || got.Activity.ToolCall != nil || got.Last.Text != "Latest reply" || got.Last.Role != "assistant" {
		t.Fatalf("expected the last thinking line under the latest reply, got %+v", got)
	}
	state.Messages[2].LatestActivity = "tool"
	got = historyWithActivity(preview, state)
	if got.Activity == nil || got.Activity.ToolCall == nil || got.Activity.Thinking != "" {
		t.Fatalf("expected one tool call, got %+v", got.Activity)
	}
	call := got.Activity.ToolCall
	if call.Name != "read" || call.Status != "running" || string(call.Arguments) != `{"path":"file","timeout":2}` {
		t.Fatalf("expected only the latest tool's compact summary, got %+v", call)
	}
	state.Status = "idle"
	if got := historyWithActivity(preview, state); got.Activity != nil || got.Last != preview.Last {
		t.Fatal("idle preview must preserve the durable excerpts with no activity")
	}
	state.Status = "running"
	state.Messages = state.Messages[:2]
	if got := historyWithActivity(preview, state); got.Activity != nil {
		t.Fatal("must not show activity from before the latest user prompt")
	}
}
