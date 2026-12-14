package main

import (
	"context"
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

func TestStatusStreamUpdatesListStatus(t *testing.T) {
	m := model{loading: true, huddles: []huddle{{wireHuddle: wireHuddle{UID: "attention"}}}}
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

	apply(pwkapi.StatusUpdate{QueueCounts: map[string]int{"existing": 2}, Activity: &pwkapi.HuddleActivity{}})
	apply(pwkapi.StatusUpdate{UID: "existing", Count: 0})
	apply(pwkapi.StatusUpdate{UID: "new", Count: 1})
	apply(pwkapi.StatusUpdate{Activity: &pwkapi.HuddleActivity{
		Working: []string{"working"}, Attention: []string{"attention"}, Children: map[string]int{"attention": 2},
	}})
	if !m.workingHuddles["working"] || !m.huddles[0].NeedsAttention || m.huddles[0].ChildCount != 2 {
		t.Fatalf("working status was not updated: %+v, %+v", m.workingHuddles, m.huddles[0])
	}
	apply(statusStreamLost{})
	checkQueues(map[string]int{"new": 1})
	apply(pwkapi.StatusUpdate{QueueCounts: map[string]int{}, Activity: &pwkapi.HuddleActivity{}})
	if m.statusDisconnected || m.queuedPrompts == nil || len(m.queuedPrompts) != 0 {
		t.Fatalf("empty reconnect snapshot did not replace queue counts: %v", m.queuedPrompts)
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
		frames := []string{`{"queue_counts":{},"activity":{}}`}
		if attempt == 1 {
			frames = []string{`{"queue_counts":{"one":1},"activity":{}}`, `{"uid":"one","count":2}`}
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
		runStatusStream(ctx, client, nil, func(msg tea.Msg) { messages <- msg })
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
