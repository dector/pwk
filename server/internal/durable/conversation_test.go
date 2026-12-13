package durable_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/dector/pwk/server/internal/durable"
)

func TestPiDurableConversation(t *testing.T) {
	bun, err := exec.LookPath("bun")
	if err != nil {
		t.Skip("bun is required to bundle the Pi Durable fixture")
	}
	worker := filepath.Join("..", "..", "..", "worker")
	if _, err := os.Stat(filepath.Join(worker, "node_modules", "@earendil-works", "pi-durable", "package.json")); errors.Is(err, os.ErrNotExist) {
		t.Skip("install the worker's JS dependencies to run the Pi Durable fixture")
	} else if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	bundle := filepath.Join(t.TempDir(), "guest.js")
	build := exec.CommandContext(ctx, bun, "--no-env-file", "build", "moejs/testdata/conversation.js", "--target=browser", "--format=esm", "--outfile", bundle)
	build.Dir = worker
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("bundle fixture: %v\n%s", err, output)
	}
	source, err := os.ReadFile(bundle)
	if err != nil {
		t.Fatal(err)
	}
	h, err := durable.Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := h.Close(ctx); err != nil {
			t.Error(err)
		}
	})

	conversation, err := h.CreateConversation(ctx, durable.ConversationCreateOptions{
		Ownership: durable.ConversationOwnership{Kind: "ownerless"},
	})
	if err != nil {
		t.Fatal(err)
	}
	const text = "Offline round trip: déjà vu 🐝\n"
	submission, err := conversation.Submit(ctx, durable.SubmissionDraft{
		Type: durable.WriteSubmission, RequestID: "offline-round-trip",
		Entry: durable.EntryDraft{Kind: "example.note", Data: text},
	})
	if err != nil {
		t.Fatal(err)
	}
	settled, err := submission.Wait(ctx)
	if err != nil || settled.ID != submission.ID() || settled.Status != "done" || settled.Entry == 0 {
		t.Fatalf("wait: %+v, %v", settled, err)
	}
	page, err := conversation.Entries(ctx, durable.EntryQuery{}, 10, nil)
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("entries: %+v, %v", page, err)
	}
	entry := page.Items[0]
	if entry.ID != settled.Entry || entry.ConversationID != conversation.ID() || entry.Kind != "example.note" || entry.Data != text {
		t.Fatalf("unexpected entry: %+v", entry)
	}
}
