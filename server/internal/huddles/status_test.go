package huddles

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

type queueStatusStub struct {
	observe func(string, int)
	read    func(context.Context, map[string][]string) (map[string]int, error)
}

func (s *queueStatusStub) observeQueueCounts(fn func(string, int)) func() {
	s.observe = fn
	return func() {}
}

func (s *queueStatusStub) operations() pwkpolicy.QueueStatusOperations {
	return pwkpolicy.QueueStatusOperations{QueueCounts: s.read, ObserveQueueCounts: s.observeQueueCounts}
}

type queueStatusTestEngine struct {
	workingTestEngine
	queue *queueStatusStub
}

func (e queueStatusTestEngine) PWKPolicy() pwkpolicy.Operations[durable.Config] {
	return pwkpolicy.Operations[durable.Config]{QueueStatus: e.queue.operations()}
}

func TestQueuePollingOptIn(t *testing.T) {
	store, err := Open(t.Context(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for _, tc := range []struct {
		name          string
		allow, ask    bool
		wantQueueRead bool
	}{
		{name: "off by default", ask: true},
		{name: "opted in", allow: true, ask: true, wantQueueRead: true},
		{name: "not requested", allow: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			engine := queueStatusTestEngine{queue: &queueStatusStub{
				read: func(context.Context, map[string][]string) (map[string]int, error) {
					reads.Add(1)
					return map[string]int{"running": 2}, nil
				},
			}}
			mux := http.NewServeMux()
			defer Register(mux, store, engine, RegisterOptions{AllowQueuePolling: tc.allow})()
			path := "/huddles/working?attention=true&children=true"
			if tc.ask {
				path += "&queue=true"
			}
			var status struct {
				Working     []string       `json:"working"`
				Attention   []string       `json:"needs_attention"`
				ChildCounts map[string]int `json:"child_counts"`
				QueueCounts map[string]int `json:"queue_counts"`
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &status) != nil || len(status.Working) != 1 || status.Working[0] != "running" || status.Attention == nil || status.ChildCounts == nil {
				t.Fatalf("expected normal working status, got %d %s", w.Code, w.Body)
			}
			if tc.wantQueueRead {
				if reads.Load() != 1 || status.QueueCounts["running"] != 2 {
					t.Fatalf("expected queue counts, got %d reads and %s", reads.Load(), w.Body)
				}
			} else if reads.Load() != 0 || status.QueueCounts != nil {
				t.Fatalf("expected no queue counts, got %d reads and %s", reads.Load(), w.Body)
			}

			if !tc.allow {
				server := httptest.NewServer(mux)
				defer server.Close()
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				conn, _, err := websocket.Dial(ctx, server.URL+"/huddles/status", nil)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.CloseNow()
				if err := wsjson.Read(ctx, conn, &status); err != nil || status.QueueCounts["running"] != 2 || reads.Load() != 1 {
					t.Fatalf("expected a WebSocket queue snapshot, got %v, %v (%d reads)", status.QueueCounts, err, reads.Load())
				}
			}
		})
	}
}

func TestQueueStatusWebSocket(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	var scans atomic.Int32
	e := &queueStatusStub{read: func(ctx context.Context, _ map[string][]string) (map[string]int, error) {
		if scans.Add(1) != 1 {
			return map[string]int{"from-restart": 3}, nil
		}
		close(started)
		select {
		case <-release:
			return map[string]int{"updated": 1, "deleted": 5}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	h := newQueueStatus(func(context.Context) (map[string][]string, error) { return nil, nil }, e.operations())
	server := httptest.NewServer(http.HandlerFunc(h.connect))
	defer server.Close()
	defer h.close()
	dial := func() *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.Dial(ctx, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		return conn
	}
	readSnapshot := func(conn *websocket.Conn, want map[string]int) {
		t.Helper()
		var frame struct {
			QueueCounts map[string]int `json:"queue_counts"`
		}
		if err := wsjson.Read(ctx, conn, &frame); err != nil {
			t.Fatal(err)
		}
		if frame.QueueCounts == nil || !maps.Equal(frame.QueueCounts, want) {
			t.Fatalf("snapshot = %v, want %v", frame.QueueCounts, want)
		}
	}
	readDelta := func(conn *websocket.Conn, want queueDelta) {
		t.Helper()
		var delta queueDelta
		if err := wsjson.Read(ctx, conn, &delta); err != nil || delta != want {
			t.Fatalf("delta = %+v, %v; want %+v", delta, err, want)
		}
	}

	first, second := dial(), dial()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	e.observe("updated", 2) // Races with the first persisted snapshot.
	h.remove("deleted")
	e.observe("deleted", 99) // Late worker publication must not resurrect it.
	close(release)
	for _, c := range []*websocket.Conn{first, second} {
		readSnapshot(c, map[string]int{"updated": 2})
	}
	e.observe("updated", 2) // No-op.
	e.observe("updated", 0)
	for _, c := range []*websocket.Conn{first, second} {
		readDelta(c, queueDelta{UID: "updated", Count: 0})
	}
	third := dial()
	readSnapshot(third, map[string]int{})
	if got := scans.Load(); got != 1 {
		t.Fatalf("%d scans for three clients and live updates, want one", got)
	}

	e.observe("", 0) // Worker invalidation forces re-seeding on reconnect.
	assertClosed := func(conn *websocket.Conn) {
		t.Helper()
		if _, _, err := conn.Read(ctx); err == nil || ctx.Err() != nil {
			t.Fatalf("expected the socket to close, got %v (context: %v)", err, ctx.Err())
		}
	}
	for _, c := range []*websocket.Conn{first, second, third} {
		assertClosed(c)
	}
	fourth := dial()
	readSnapshot(fourth, map[string]int{"from-restart": 3})
	if got := scans.Load(); got != 2 {
		t.Fatalf("%d scans after reconnect, want two", got)
	}
	h.close()
	assertClosed(fourth)
}

func TestQueueStatusDropsSlowSubscriber(t *testing.T) {
	e := &queueStatusStub{read: func(context.Context, map[string][]string) (map[string]int, error) {
		return map[string]int{}, nil
	}}
	h := newQueueStatus(func(context.Context) (map[string][]string, error) { return nil, nil }, e.operations())
	defer h.close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := &queueSubscriber{updates: make(chan queueDelta, 1), cancel: cancel}
	if _, err := h.subscribe(ctx, client); err != nil {
		t.Fatal(err)
	}
	e.observe("first", 1)
	e.observe("next", 2)
	if ctx.Err() == nil {
		t.Fatal("slow client should be disconnected, not miss a delta")
	}
}
