package huddles

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func TestWorkerStoreHistoryAndResult(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "huddles.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	parent, err := store.Create(ctx, "Parent", t.TempDir(), durable.Config{})
	if err != nil {
		t.Fatal(err)
	}
	uid := parent.UID
	if _, err := store.workerEntry(ctx, uid, "manual-1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing worker: %v", err)
	}
	reserve := func(id string) workerEntry {
		t.Helper()
		entry, err := store.reserveWorker(ctx, uid, id, "prompt")
		if err != nil || entry.Status != "running" {
			t.Fatalf("reserve %q: %+v, %v", id, entry, err)
		}
		return entry
	}
	first := reserve("manual-1")
	reserve(agentWorkerPrefix + "call")
	last := reserve("manual-2")
	first.Status, first.Output, first.ChildUID = "succeeded", "answer", "child"
	if err := store.saveWorker(ctx, uid, first); err != nil {
		t.Fatal(err)
	}
	if got, err := store.workerEntry(ctx, uid, first.RequestID); err != nil || got != first {
		t.Fatalf("saved worker: %+v, %v; want %+v", got, err, first)
	}
	if got, err := store.workerHistory(ctx, uid); err != nil || !slices.Equal(got, []workerEntry{first, last}) {
		t.Fatalf("manual history: %+v, %v", got, err)
	}
}
