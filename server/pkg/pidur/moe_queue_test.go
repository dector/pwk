package pidur

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestMoeWorkerPromptQueue(t *testing.T) {
	bundle := os.Getenv("PWK_MOEJS_TEST_BUNDLE")
	if bundle == "" {
		t.Skip("set PWK_MOEJS_TEST_BUNDLE to run the embedded guest integration test")
	}
	testWorkerPromptQueue(t, func(ctx context.Context, dir string) (*Worker, error) {
		return NewMoeWorker(ctx, bundle, dir)
	})
}

func TestBunWorkerPromptQueue(t *testing.T) {
	if _, err := exec.LookPath("bun"); err != nil {
		t.Skip("Bun is not installed")
	}
	if _, err := os.Stat("../../../worker/node_modules/@earendil-works/pi-durable"); err != nil {
		t.Skip("install worker dependencies to run the Bun integration test")
	}
	testWorkerPromptQueue(t, func(ctx context.Context, dir string) (*Worker, error) {
		return NewWorker(ctx, "", dir)
	})
}

func testWorkerPromptQueue(t *testing.T, create func(context.Context, string) (*Worker, error)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	finishFirst := make(chan struct{})
	var posts, requests atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "GET /v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[{"id":"fixture","ext-ruta":{"supported_endpoints":["/v1/chat/completions"]}}]}`)
		case "POST /v1/chat/completions":
			if posts.Add(1) == 1 {
				select {
				case <-finishFirst:
				case <-r.Context().Done():
					return
				case <-ctx.Done():
					return
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"id\":\"chunk\",\"model\":\"fixture\",\"created\":1,\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"fixture reply\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer func() { cancel(); provider.Close() }()
	t.Setenv("PWK_PROVIDER_BASE_URL", provider.URL+"/v1")
	t.Setenv("PWK_PROVIDER_API_KEY", "fake-only")
	t.Setenv("PWK_MODEL", "fixture")
	dir := t.TempDir()
	newWorker := func() *Worker {
		t.Helper()
		w, err := create(ctx, dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		return w
	}
	w := newWorker()
	const id, draft, recalled, automatic = "queue-huddle", "draft", "recalled", "automatic"
	const original, edited, followup = "first  draft", "edited draft", "next prompt"
	route := moeFixtureDirectory
	checkCounts := func(w *Worker, want int) {
		t.Helper()
		counts, err := w.QueueCounts(ctx, map[string][]string{route: {id, "unbound"}, moeFixtureProject: {id}})
		if err != nil || counts[id] != want || (want == 0 && len(counts) != 0) || (want != 0 && len(counts) != 1) {
			t.Fatalf("counts: %v, %v; want %d", counts, err, want)
		}
		if _, err := os.Stat(filepath.Join(dir, "projects", moeFixtureProject)); !os.IsNotExist(err) {
			t.Fatalf("counts touched missing workspace: %v", err)
		}
	}
	checkCounts(w, 0)
	if requests.Load() != 0 {
		t.Fatal("cold counts called the provider")
	}
	config, err := w.Preview(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	config.DirectoryKey = route
	subscribe := func(w *Worker, want int) *Subscription {
		t.Helper()
		sub, err := w.Subscribe(ctx, id, config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(sub.Cancel)
		if q := sub.Snapshot.State.Queue; q == nil || q.Count != want || q.Revision != 1 || q.AutoAdvance {
			t.Fatalf("initial queue: %+v; want count %d at revision 1", q, want)
		}
		return sub
	}
	sub := subscribe(w, 0)
	wait := func(sub *Subscription, predicate func(State) bool) State {
		t.Helper()
		for {
			select {
			case frame := <-sub.Frames:
				s := frame.State
				if s.Status == "failed" {
					t.Fatalf("mock turn failed: %s", s.Error)
				}
				if predicate(s) {
					return s
				}
			case <-sub.Done:
				t.Fatal("subscription closed")
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
		}
	}
	appendItem := func(w *Worker, key, content string, auto bool, count, autoCount int) {
		t.Helper()
		q, submission, err := w.PromptQueue(ctx, id, route, key, content, auto)
		if err != nil || submission != "" || q.Count != count || q.AutoSendCount != autoCount {
			t.Fatalf("append %s: %+v %q %v", key, q, submission, err)
		}
	}
	checkError := func(err error, code string) {
		t.Helper()
		var e *Error
		if !errors.As(err, &e) || e.Code != code {
			t.Fatalf("expected %s, got %v", code, err)
		}
	}
	appendItem(w, draft, original, false, 1, 0)
	first := wait(sub, func(s State) bool { return s.Queue != nil && s.Queue.Count == 1 }).Queue
	if first.Revision <= 1 {
		t.Fatalf("append did not advance revision: %+v", first)
	}
	previews, err := w.QueuePreviews(ctx, id, route, 0)
	if err != nil || len(previews) != 1 || previews[0] != (QueuePreview{ID: draft, Preview: "first draft", Version: 1}) {
		t.Fatalf("previews: %+v %v", previews, err)
	}
	for range 2 { // Retrying an edit after a lost reply must not increment its version again.
		q, _, err := w.ChangeQueueItem(ctx, id, route, draft, 1, edited, false)
		if err != nil || q.Count != 1 {
			t.Fatalf("edit: %+v %v", q, err)
		}
	}
	_, _, err = w.ChangeQueueItem(ctx, id, route, draft, 1, "stale edit", false)
	checkError(err, "queue_conflict")
	appendItem(w, draft, original, false, 1, 0)
	_, _, err = w.PromptQueue(ctx, id, route, draft, "different request", false)
	checkError(err, "invalid_request")
	appendItem(w, recalled, "recall me", false, 2, 0)
	for range 2 {
		q, err := w.RecallQueueItem(ctx, id, route, recalled, 1, "recall-request")
		if err != nil || q.Count != 1 {
			t.Fatalf("recall: %+v %v", q, err)
		}
	}
	_, err = w.QueueItem(ctx, id, route, recalled)
	checkError(err, "not_found")
	checkCounts(w, 1)
	if err := w.Release(ctx, id, config); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w = newWorker()
	before := requests.Load()
	checkCounts(w, 1)
	if requests.Load() != before {
		t.Fatal("persisted counts called the provider")
	}
	_, err = w.QueueItem(ctx, id, route, draft)
	checkError(err, "not_active")
	events := make(chan queueCountEvent, 16)
	stopObserving := w.ObserveQueueCounts(func(uid string, count int) { events <- queueCountEvent{uid, count} })
	defer stopObserving()
	sub = subscribe(w, 1)
	nextQueueCount(t, events, queueCountEvent{id, 1})
	item, err := w.QueueItem(ctx, id, route, draft)
	if err != nil || item != (QueueItem{Content: edited, Version: 2}) {
		t.Fatalf("persisted item: %+v %v", item, err)
	}
	q, receipt, err := w.ChangeQueueItem(ctx, id, route, draft, item.Version, "", true)
	if err != nil || q.Count != 0 || receipt == "" {
		t.Fatalf("manual send: %+v %q %v", q, receipt, err)
	}
	nextQueueCount(t, events, queueCountEvent{id, 0})
	wait(sub, func(s State) bool { return s.Status == "running" })
	appendItem(w, automatic, followup, true, 1, 1)
	nextQueueCount(t, events, queueCountEvent{id, 1})
	_, _, err = w.ChangeQueueItem(ctx, id, route, automatic, 1, "", true)
	checkError(err, "busy")
	queued := wait(sub, func(s State) bool { return s.Queue != nil && s.Queue.AutoSendCount == 1 }).Queue
	close(finishFirst)
	nextQueueCount(t, events, queueCountEvent{id, 0})
	final := wait(sub, func(s State) bool {
		return s.Status == "idle" && len(s.Messages) == 4 && s.Queue != nil && s.Queue.Count == 0
	})
	if final.Queue.Revision <= queued.Revision || final.Messages[0].Content != edited || final.Messages[2].Content != followup {
		t.Fatalf("after auto-send: %+v (queue %+v)", final, final.Queue)
	}
	_, replay, err := w.ChangeQueueItem(ctx, id, route, draft, item.Version, "", true)
	if err != nil || replay != receipt {
		t.Fatalf("send replay: %q %v; want %q", replay, err, receipt)
	}
	appendItem(w, automatic, followup, true, 0, 0)
	checkCounts(w, 0)
	if n := posts.Load(); n != 2 {
		t.Fatalf("got %d provider completions; want one manual send and one automatic send", n)
	}

	appendItem(w, "retained", "survive a worker exit", false, 1, 0)
	w.Kill()
	// The reset supersedes any buffered updates; it must not look like the
	// huddle's count going to zero. A read after restart still sees the item.
waitReset:
	for {
		select {
		case event := <-events:
			if event.uid == "" {
				break waitReset
			}
		case <-ctx.Done():
			t.Fatal("worker exit did not invalidate the seed")
		}
	}
	for {
		w.mu.Lock()
		reaped := w.process == nil
		w.mu.Unlock()
		if reaped {
			break
		}
		select {
		case <-time.After(5 * time.Millisecond):
		case <-ctx.Done():
			t.Fatal("worker was not reaped")
		}
	}
	checkCounts(w, 1)
	subscribe(w, 1)
	nextQueueCount(t, events, queueCountEvent{id, 1})
}

func TestMoeDatabaseReadOnly(t *testing.T) {
	m := moeProcess{ctx: context.Background(), dataDir: t.TempDir(), databases: make(map[string]moeDatabase)}
	store := "workspace:" + moeFixtureDirectory
	call := func(op, statement string) any {
		t.Helper()
		value, err := m.sql(store, op, statement, "[]")
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	if call("openReadOnly", "") != false {
		t.Fatal("read-only open created a missing store")
	}
	call("open", "")
	t.Cleanup(func() { _, _ = m.sql(store, "close", "", "[]") })
	call("run", "PRAGMA journal_mode=DELETE; CREATE TABLE fixture (n INT);")
	call("close", "")
	if call("openReadOnly", "") != true {
		t.Fatal("read-only open did not find the store")
	}
	rows := call("query", "PRAGMA journal_mode").([]map[string]any)
	if len(rows) != 1 || rows[0]["journal_mode"] != "delete" {
		t.Fatalf("read-only open changed journal mode: %v", rows)
	}
	if _, err := m.sql(store, "run", "INSERT INTO fixture VALUES (1)", "[]"); err == nil {
		t.Fatal("read-only connection accepted a write")
	}
}
