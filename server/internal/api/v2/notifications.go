package apiv2

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/dector/pwk/server/internal/huddles"
)

const (
	ReplyReady = "reply_ready"
	RunFailed  = "run_failed"
)

type notification struct {
	ID        string    `json:"id"`
	Type      string    `json:"type"`
	Time      time.Time `json:"time"`
	HuddleUID string    `json:"huddle_uid"`
	Title     string    `json:"title"`
}

type notificationSubscriber struct {
	types  map[string]bool
	events chan notification
	cancel context.CancelFunc
}

type Notifications struct {
	ctx     context.Context
	cancel  context.CancelFunc
	store   *huddles.Store
	mu      sync.Mutex
	clients map[*notificationSubscriber]struct{}
}

func RegisterNotifications(mux *http.ServeMux, store *huddles.Store) *Notifications {
	ctx, cancel := context.WithCancel(context.Background())
	n := &Notifications{ctx: ctx, cancel: cancel, store: store, clients: make(map[*notificationSubscriber]struct{})}
	mux.HandleFunc("GET /v2/notifications", n.connect)
	return n
}

// Close stops the upgraded connections, which HTTP server shutdown doesn't own.
func (n *Notifications) Close() { n.cancel() }

// Publish sends a newly recorded event to current subscribers only. A slow
// client is disconnected rather than blocking the worker.
func (n *Notifications) Publish(ctx context.Context, kind, uid string) {
	n.mu.Lock()
	var subscribers []*notificationSubscriber
	for client := range n.clients {
		if client.types[kind] {
			subscribers = append(subscribers, client)
		}
	}
	n.mu.Unlock()
	if len(subscribers) == 0 {
		return
	}

	title, err := n.store.NotificationTitle(ctx, uid)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("load notification title", "huddle", uid, "error", err)
		}
		return
	}
	if chars := []rune(title); len(chars) > 160 {
		title = string(chars[:159]) + "…"
	}
	event := notification{ID: rand.Text(), Type: kind, Time: time.Now().UTC(), HuddleUID: uid, Title: title}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, client := range subscribers {
		if _, present := n.clients[client]; !present {
			continue
		}
		select {
		case client.events <- event:
		default:
			delete(n.clients, client)
			client.cancel()
		}
	}
}

func (n *Notifications) connect(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	requested := query["type"]
	if err != nil || len(requested) == 0 || len(requested) > 2 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "specify one or more notification types using type"})
		return
	}
	types := make(map[string]bool, len(requested))
	for _, kind := range requested {
		if (kind != ReplyReady && kind != RunFailed) || types[kind] {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown or duplicate notification type"})
			return
		}
		types[kind] = true
	}
	if n.ctx.Err() != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(n.ctx)
	defer cancel()
	client := &notificationSubscriber{types: types, events: make(chan notification, 32), cancel: cancel}
	n.mu.Lock()
	n.clients[client] = struct{}{}
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		delete(n.clients, client)
		n.mu.Unlock()
	}()

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	// The subscription is fixed at upgrade. Only control frames are expected.
	ctx = conn.CloseRead(ctx)
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case event := <-client.events:
			writeCtx, stop := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(writeCtx, conn, event)
			stop()
			if err != nil {
				return
			}
		case <-heartbeat.C:
			pingCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pingCtx)
			stop()
			if err != nil {
				return
			}
		}
	}
}
