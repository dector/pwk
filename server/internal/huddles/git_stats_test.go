package huddles

import (
	"net/http"
	"net/http/httptest"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/go-git/go-git/v5"
)

func TestGitStatsEndpoint(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cwd := t.TempDir()
	huddle, err := store.Create(ctx, "test", cwd, durable.Config{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, store, nil, RegisterOptions{})
	get := func(uid string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/huddles/"+uid+"/git-stats", nil))
		return w
	}
	if w := get("unknown"); w.Code != http.StatusNotFound {
		t.Fatalf("expected not found, got %d: %s", w.Code, w.Body)
	}
	if w := get(huddle.UID); w.Code != http.StatusOK || w.Body.String() != "{\"git\":null}\n" {
		t.Fatalf("expected no repo, got %d: %s", w.Code, w.Body)
	}
	if _, err := git.PlainInit(cwd, false); err != nil {
		t.Fatal(err)
	}
	if w := get(huddle.UID); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
		w.Body.String() != `{"git":{"added":0,"removed":0,"ahead":null,"behind":null}}`+"\n" {
		t.Fatalf("expected Git stats without starting the huddle, got %d: %s", w.Code, w.Body)
	}
}
