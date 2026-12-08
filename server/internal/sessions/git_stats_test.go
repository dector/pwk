package sessions

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-git/go-git/v5"
	"pwk/server/internal/engine"
)

func TestGitStatsEndpoint(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	cwd := t.TempDir()
	session, err := store.Create(ctx, "test", cwd, engine.Config{})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	Register(mux, store, nil)
	get := func(uid string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/"+uid+"/git-stats", nil))
		return w
	}
	if w := get("unknown"); w.Code != http.StatusNotFound {
		t.Fatalf("expected not found, got %d: %s", w.Code, w.Body)
	}
	if w := get(session.UID); w.Code != http.StatusOK || w.Body.String() != "{\"git\":null}\n" {
		t.Fatalf("expected no repo, got %d: %s", w.Code, w.Body)
	}
	if _, err := git.PlainInit(cwd, false); err != nil {
		t.Fatal(err)
	}
	if w := get(session.UID); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
		w.Body.String() != `{"git":{"added":0,"removed":0,"ahead":null,"behind":null}}`+"\n" {
		t.Fatalf("expected Git stats without starting the session, got %d: %s", w.Code, w.Body)
	}
}
