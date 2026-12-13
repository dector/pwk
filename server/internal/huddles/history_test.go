package huddles

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dector/pwk/server/pkg/go-durable"
)

type historyTestEngine struct {
	Engine
	requested string
}

func (e *historyTestEngine) HistoryPreview(_ context.Context, uid string) (durable.HistoryPreview, error) {
	e.requested = uid
	return durable.HistoryPreview{First: &durable.HistoryExcerpt{Role: "user", Text: "First prompt"}}, nil
}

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
	Register(mux, store, e)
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
	var preview durable.HistoryPreview
	if w.Code != http.StatusOK || e.requested != huddle.UID || w.Header().Get("Cache-Control") != "no-store" ||
		json.Unmarshal(w.Body.Bytes(), &preview) != nil || preview.First == nil || preview.First.Text != "First prompt" {
		t.Fatalf("started huddle: got %d %q, engine called for %q", w.Code, w.Body, e.requested)
	}
}

type workingTestEngine struct{ Engine }

func (workingTestEngine) WorkingHuddles() []string { return []string{"running"} }

func TestWorkingHuddlesEndpoint(t *testing.T) {
	mux := http.NewServeMux()
	Register(mux, nil, workingTestEngine{})
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/huddles/working", nil))
	if w.Code != http.StatusOK || w.Body.String() != "[\"running\"]\n" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("expected an uncached list of working IDs, got %d %q %v", w.Code, w.Body.String(), w.Header())
	}
}
