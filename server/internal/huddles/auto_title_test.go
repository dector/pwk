package huddles

import (
	"context"
	"net/http"
	"testing"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

type pausedTitler struct {
	Engine
	started chan context.Context
	resume  chan struct{}
}

func (e *pausedTitler) SuggestTitle(ctx context.Context, _ string) (string, error) {
	e.started <- ctx
	select {
	case <-e.resume:
		return "Generated title", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestAutoTitleDoesNotOverwriteManualRename(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	config := durable.Config{}
	huddle, err := store.create(ctx, "Default title", t.TempDir(), config, false, "", true)
	if err != nil {
		t.Fatal(err)
	}
	huddle, err = store.Start(ctx, huddle.UID, config)
	if err != nil {
		t.Fatal(err)
	}
	e := &pausedTitler{started: make(chan context.Context, 1), resume: make(chan struct{})}
	chat := RegisterChat(http.NewServeMux(), store, e)
	defer chat.Close()
	unlock, err := store.tryLockHuddle(huddle.UID)
	if err != nil {
		t.Fatal(err)
	}
	chat.maybeAutoTitle(huddle, "First prompt")
	unlock()

	var titleCtx context.Context
	select {
	case titleCtx = <-e.started:
	case <-ctx.Done():
		t.Fatal("Titler did not start")
	}
	// Saving the original text still makes it a manually chosen title.
	if _, err := store.Rename(ctx, huddle.UID, huddle.Title); err != nil {
		t.Fatal(err)
	}
	close(e.resume)
	select {
	case <-titleCtx.Done():
		if titleCtx.Err() != context.Canceled {
			t.Fatalf("automatic title did not finish: %v", titleCtx.Err())
		}
	case <-ctx.Done():
		t.Fatal("automatic title did not finish")
	}
	got, err := store.Get(ctx, huddle.UID)
	if err != nil || got.Title != huddle.Title {
		t.Fatalf("saved title = %q, err = %v; want %q", got.Title, err, huddle.Title)
	}
}
