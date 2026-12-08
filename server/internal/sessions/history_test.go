package sessions

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"pwk/server/internal/engine"
)

type historyTestEngine struct {
	engine.Engine
	requested string
}

func (e *historyTestEngine) HistoryPreview(_ context.Context, uid string) (engine.HistoryPreview, error) {
	e.requested = uid
	return engine.HistoryPreview{First: &engine.HistoryExcerpt{Role: "user", Text: "First prompt"}}, nil
}

func TestHistoryPreviewEndpoint(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	config := engine.Config{}
	session, err := store.Create(ctx, "test", t.TempDir(), config)
	if err != nil {
		t.Fatal(err)
	}
	e := &historyTestEngine{}
	mux := http.NewServeMux()
	Register(mux, store, e)
	get := func(uid string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/"+uid+"/history-preview", nil))
		return w
	}
	if w := get("missing"); w.Code != http.StatusNotFound || e.requested != "" {
		t.Fatalf("missing session: got %d, engine called for %q", w.Code, e.requested)
	}
	if w := get(session.UID); w.Code != http.StatusOK || w.Body.String() != "{}\n" || e.requested != "" {
		t.Fatalf("unstarted session: got %d %q, engine called for %q", w.Code, w.Body, e.requested)
	}
	if _, err := store.Start(ctx, session.UID, config); err != nil {
		t.Fatal(err)
	}
	w := get(session.UID)
	var preview engine.HistoryPreview
	if w.Code != http.StatusOK || e.requested != session.UID || w.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.First == nil || preview.First.Text != "First prompt" {
		t.Fatalf("started session: got %d %q, engine called for %q", w.Code, w.Body, e.requested)
	}
}

type workingTestEngine struct{ engine.Engine }

func (workingTestEngine) WorkingSessions() []string { return []string{"running"} }

func TestWorkingSessionsEndpoint(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, nil, workingTestEngine{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/working", nil))
	if w.Code != http.StatusOK || w.Body.String() != "[\"running\"]\n" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected an uncached list of working IDs, got %d %q %v", w.Code, w.Body.String(), w.Header())
	}
}
