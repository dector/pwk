package huddles

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

type queueDelta struct {
	UID   string `json:"uid"`
	Count int    `json:"count"`
}

type queueSeed struct {
	done chan struct{}
	err  error // published by closing done
}

type queueSubscriber struct {
	updates chan queueDelta
	cancel  context.CancelFunc
}

// queueStatus keeps the last known counts and fans out absolute worker updates.
// A seed is loaded lazily, once for all clients; there is no periodic DB read.
type queueStatus struct {
	ctx           context.Context
	cancel        context.CancelFunc
	stop          func()
	projects      func(context.Context) (map[string][]string, error)
	source        pwkpolicy.QueueStatusOperations
	activity      *activityStatus
	previewSource previewStateSource

	mu         sync.Mutex
	counts     map[string]int // nil until seeded
	pending    map[string]int // latest worker events while unseeded
	removed    map[string]struct{}
	generation uint64
	seed       *queueSeed
	clients    map[*queueSubscriber]struct{}
}

func newQueueStatus(projects func(context.Context) (map[string][]string, error), source pwkpolicy.QueueStatusOperations) *queueStatus {
	ctx, cancel := context.WithCancel(context.Background())
	h := &queueStatus{ctx: ctx, cancel: cancel, projects: projects, source: source,
		pending: make(map[string]int), removed: make(map[string]struct{}), clients: make(map[*queueSubscriber]struct{})}
	h.stop = source.ObserveQueueCounts(h.update)
	return h
}

func (h *queueStatus) close() {
	h.cancel() // Also closes hijacked sockets, which http.Server.Shutdown does not own.
	h.stop()
}

func (h *queueStatus) update(uid string, count int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if uid == "" {
		h.generation++
		h.counts = nil
		clear(h.pending)
		// Clients must reconnect and get a new snapshot, not continue from
		// a cache that may have missed a committed write before worker failure.
		for client := range h.clients {
			client.cancel()
		}
		clear(h.clients)
		return
	}
	if _, gone := h.removed[uid]; !gone {
		h.setLocked(uid, count)
	}
}

func (h *queueStatus) remove(uid string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// IDs are never reused. Ignore a late publication for a deleted huddle.
	h.removed[uid] = struct{}{}
	h.setLocked(uid, 0)
}

func (h *queueStatus) setLocked(uid string, count int) {
	if h.counts == nil {
		h.pending[uid] = count
		return
	}
	if h.counts[uid] == count {
		return
	}
	if count == 0 {
		delete(h.counts, uid)
	} else {
		h.counts[uid] = count
	}
	for client := range h.clients {
		select {
		case client.updates <- queueDelta{UID: uid, Count: count}:
		default:
			// Missing a delta would leave the client with an incorrect count.
			client.cancel()
			delete(h.clients, client)
		}
	}
}

func (h *queueStatus) load(seed *queueSeed, generation uint64) {
	// Independent of any one subscriber, so its disconnect cannot abort the
	// shared read for everyone else.
	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
	defer cancel()
	var counts map[string]int
	projects, err := h.projects(ctx)
	if err == nil {
		counts, err = h.source.QueueCounts(ctx, projects)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if err == nil && generation != h.generation {
		err = errors.New("queue counts invalidated while loading")
	}
	if err == nil {
		h.counts = make(map[string]int, len(counts))
		for uid, count := range counts {
			if _, gone := h.removed[uid]; !gone && count > 0 {
				h.counts[uid] = count
			}
		}
		for uid, count := range h.pending {
			h.setLocked(uid, count)
		}
		clear(h.pending)
	}
	h.seed = nil
	seed.err = err
	close(seed.done)
}

func (h *queueStatus) subscribe(ctx context.Context, client *queueSubscriber) (map[string]int, error) {
	for ctx.Err() == nil {
		h.mu.Lock()
		if h.counts != nil {
			// Capture the snapshot and register for deltas under the same lock.
			counts := maps.Clone(h.counts)
			h.clients[client] = struct{}{}
			h.mu.Unlock()
			return counts, nil
		}
		seed := h.seed
		if seed == nil {
			seed = &queueSeed{done: make(chan struct{})}
			h.seed = seed
			go h.load(seed, h.generation)
		}
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-seed.done:
			if seed.err != nil {
				return nil, seed.err
			}
		}
	}
	return nil, ctx.Err()
}

func (h *queueStatus) connect(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithCancel(h.ctx)
	defer cancel()
	conn.SetReadLimit(1024)
	watches := make(chan previewWatch, 1)
	go func() {
		defer cancel()
		readPreviewWatches(ctx, conn, watches)
	}()
	client := &queueSubscriber{updates: make(chan queueDelta, 64), cancel: cancel}
	counts, err := h.subscribe(ctx, client)
	if err != nil {
		if ctx.Err() == nil {
			slog.Debug("load status queue counts", "error", err)
		}
		return
	}
	defer func() {
		h.mu.Lock()
		delete(h.clients, client)
		h.mu.Unlock()
	}()
	var activity *huddleActivity
	var activityUpdates <-chan *huddleActivity
	if h.activity != nil {
		subscriber := &activitySubscriber{updates: make(chan *huddleActivity, 1), cancel: cancel}
		unsubscribe := h.activity.subscribe(subscriber)
		defer unsubscribe()
		activityUpdates = subscriber.updates
		select {
		case <-ctx.Done():
			return
		case activity = <-activityUpdates:
		}
	}
	type statusActivityFrame struct {
		Activity *huddleActivity `json:"activity,omitempty"`
	}
	if err := writeFrame(ctx, conn, struct {
		QueueCounts map[string]int `json:"queue_counts"`
		statusActivityFrame
	}{counts, statusActivityFrame{activity}}); err != nil {
		return
	}
	preview := previewSubscription{source: h.previewSource}
	defer preview.stop()
	var previewTick <-chan time.Time
	var previewChanges <-chan struct{}
	// Keep idle sockets alive through proxies and reap dead peers. This does
	// not touch SQLite or send application frames.
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case update := <-client.updates:
			if writeFrame(ctx, conn, update) != nil {
				return
			}
		case activity := <-activityUpdates:
			if writeFrame(ctx, conn, statusActivityFrame{activity}) != nil {
				return
			}
		case watch := <-watches:
			preview.selectHuddle(watch)
			previewTick, previewChanges = nil, preview.changes
			if preview.publish(ctx, conn) != nil {
				return
			}
		case <-previewChanges:
			// Stop waking on each token while the batch is pending.
			previewChanges = nil
			preview.timer = time.NewTimer(previewUpdateDelay)
			previewTick = preview.timer.C
		case <-previewTick:
			preview.timer, previewTick = nil, nil
			select {
			case <-preview.changes:
			default:
			}
			previewChanges = preview.changes
			if preview.publish(ctx, conn) != nil {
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
