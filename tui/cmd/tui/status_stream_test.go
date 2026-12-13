package main

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/coder/websocket"
	"github.com/dector/pwk/api"
)

func TestStatusStreamQueuePollingFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		switch r.URL.Path {
		case "/huddles/status":
			http.NotFound(w, r) // Older server.
		case "/huddles/working":
			query := r.URL.Query()
			if query.Get("attention") != "true" || query.Get("children") != "true" {
				t.Errorf("poll should still request attention and child counts: %s", r.URL)
			}
			if query.Get("queue") == "true" {
				io.WriteString(w, `{"working":[],"needs_attention":[],"queue_counts":{"polled":3}}`)
			} else {
				io.WriteString(w, `{"working":["working"],"needs_attention":["attention"],"child_counts":{"attention":2}}`)
			}
		default:
			t.Errorf("unexpected request: %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := model{client: testAPIClient(t, server.URL), loading: true, queueStreamStarting: true,
		huddles: []huddle{{wireHuddle: wireHuddle{UID: "attention"}}}}
	apply := func(msg tea.Msg) {
		updated, _ := m.Update(msg)
		m = updated.(model)
	}
	checkQueues := func(want map[string]int) {
		t.Helper()
		if !maps.Equal(m.queuedPrompts, want) {
			t.Fatalf("queue counts = %v, want %v", m.queuedPrompts, want)
		}
	}

	if msg := m.fetchWorkingHuddles()().(historyWorkingLoaded); msg.queues != nil {
		t.Fatalf("startup poll duplicated the initial snapshot read: %v", msg.queues)
	}
	ctx, cancel := context.WithCancel(t.Context())
	runStatusStream(ctx, m.client, func(msg tea.Msg) {
		cancel()
		if msg != (statusStreamLost{}) {
			t.Fatalf("expected fallback after failed startup connection, got %v", msg)
		}
		apply(msg)
	})
	legacy := m.fetchWorkingHuddles()()
	apply(legacy)
	checkQueues(map[string]int{"polled": 3})

	apply(pwkapi.StatusUpdate{QueueCounts: map[string]int{"existing": 2}})
	apply(pwkapi.StatusUpdate{UID: "existing", Count: 0})
	apply(pwkapi.StatusUpdate{UID: "new", Count: 1})
	apply(legacy) // A legacy request started just before the snapshot.
	checkQueues(map[string]int{"new": 1})

	livePoll := m.fetchWorkingHuddles()().(historyWorkingLoaded)
	if livePoll.queues != nil {
		t.Fatalf("live poll fetched queue counts: %v", livePoll.queues)
	}
	apply(livePoll)
	if !m.workingHuddles["working"] || !m.huddles[0].NeedsAttention || m.huddles[0].ChildCount != 2 {
		t.Fatalf("working status was not updated: %+v, %+v", m.workingHuddles, m.huddles[0])
	}

	apply(statusStreamLost{})
	apply(legacy) // Still stale, even if the socket disconnected before receipt.
	checkQueues(map[string]int{"new": 1})
	apply(m.fetchWorkingHuddles()())
	checkQueues(map[string]int{"polled": 3})

	apply(pwkapi.StatusUpdate{QueueCounts: map[string]int{}})
	if !m.queueStreamLive || m.queuedPrompts == nil || len(m.queuedPrompts) != 0 {
		t.Fatalf("empty reconnect snapshot did not replace fallback counts: %v", m.queuedPrompts)
	}
}

func TestStatusStreamReconnectsAndStops(t *testing.T) {
	var attempts atomic.Int32
	serverClosed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		attempt := attempts.Add(1)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		frames := []string{`{"queue_counts":{}}`}
		if attempt == 1 {
			frames = []string{`{"queue_counts":{"one":1}}`, `{"uid":"one","count":2}`}
		}
		for _, frame := range frames {
			if err := conn.Write(ctx, websocket.MessageText, []byte(frame)); err != nil {
				t.Error(err)
				return
			}
		}
		if attempt == 2 {
			_, _, _ = conn.Read(ctx) // The TUI closes this connection on exit.
			if ctx.Err() == nil {
				close(serverClosed)
			}
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := testAPIClient(t, server.URL)
	messages := make(chan tea.Msg, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runStatusStream(ctx, client, func(msg tea.Msg) { messages <- msg })
	}()
	next := func() tea.Msg {
		t.Helper()
		select {
		case msg := <-messages:
			return msg
		case <-ctx.Done():
			t.Fatal("timed out waiting for a status message")
			return nil
		}
	}
	msg := next()
	if update, ok := msg.(pwkapi.StatusUpdate); !ok || update.QueueCounts["one"] != 1 {
		t.Fatalf("first message = %#v, want full snapshot", msg)
	}
	msg = next()
	if delta, ok := msg.(pwkapi.StatusUpdate); !ok || delta.QueueCounts != nil || delta.UID != "one" || delta.Count != 2 {
		t.Fatalf("second message = %#v, want delta", msg)
	}
	if msg := next(); msg != (statusStreamLost{}) {
		t.Fatalf("third message = %#v, want stream loss", msg)
	}
	msg = next()
	if update, ok := msg.(pwkapi.StatusUpdate); !ok || update.QueueCounts == nil || len(update.QueueCounts) != 0 {
		t.Fatalf("reconnect message = %#v, want empty snapshot", msg)
	}
	cancel()
	for _, ch := range []<-chan struct{}{done, serverClosed} {
		select {
		case <-ch:
		case <-time.After(2 * time.Second):
			t.Fatal("status stream did not close on cancellation")
		}
	}
}
