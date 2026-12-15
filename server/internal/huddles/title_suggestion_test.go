package huddles

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

type titlerTestEngine struct {
	historyTestEngine
	input string
}

func (e *titlerTestEngine) SuggestTitle(_ context.Context, text string) (string, error) {
	e.input = text
	return "Suggested title", nil
}

func TestTitleSuggestionDoesNotRename(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	config := durable.Config{}
	h, err := store.Create(ctx, "Original title", t.TempDir(), config)
	if err != nil {
		t.Fatal(err)
	}
	e := &titlerTestEngine{}
	mux := http.NewServeMux()
	defer Register(mux, store, e)()
	request := func(uid string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/huddles/"+uid+"/title-suggestion", nil))
		return w
	}
	if w := request("missing"); w.Code != http.StatusNotFound || e.input != "" {
		t.Fatalf("missing huddle: %d %q, sent %q", w.Code, w.Body, e.input)
	}
	if w := request(h.UID); w.Code != http.StatusConflict || e.input != "" {
		t.Fatalf("unstarted huddle: %d %q, sent %q", w.Code, w.Body, e.input)
	}
	if _, err := store.Start(ctx, h.UID, config); err != nil {
		t.Fatal(err)
	}
	if w := request(h.UID); w.Code != http.StatusOK || w.Body.String() != "{\"title\":\"Suggested title\"}\n" || e.input != "First prompt" {
		t.Fatalf("started huddle: %d %q, sent %q", w.Code, w.Body, e.input)
	}
	got, err := store.Get(ctx, h.UID)
	if err != nil || got.Title != h.Title {
		t.Fatalf("persisted title = %q, err = %v", got.Title, err)
	}
}
