package huddles

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"
)

type huddleActivity struct {
	Working         []string          `json:"working"`
	Failed          []string          `json:"failed"`
	Attention       []string          `json:"needs_attention"`
	Children        map[string]int    `json:"child_counts"`
	RunningChildren map[string]int    `json:"child_running_counts"`
	RepoUpdates     map[string]string `json:"repo_updates"` // Unarchived top-level huddle ID to CWD.
}

func (s *Store) readActivity(ctx context.Context, statuses map[string]string) (*huddleActivity, error) {
	working, failed := huddleRunLists(statuses)
	failedJSON, err := json.Marshal(failed)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT uid, cwd, COALESCE(parent_uid, ''), archived, finished_reply_id > seen_reply_id
		FROM huddles WHERE deleted_at IS NULL AND (parent_uid IS NOT NULL OR finished_reply_id > seen_reply_id
			OR uid IN (SELECT value FROM json_each(?))) ORDER BY uid`, string(failedJSON))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	a := &huddleActivity{Working: working, Failed: failed, Attention: []string{},
		Children: make(map[string]int), RunningChildren: make(map[string]int), RepoUpdates: make(map[string]string)}
	for rows.Next() {
		var uid, cwd, parent string
		var archived, attention bool
		if err := rows.Scan(&uid, &cwd, &parent, &archived, &attention); err != nil {
			return nil, err
		}
		if attention {
			a.Attention = append(a.Attention, uid)
		}
		if parent != "" {
			a.Children[parent]++
			if statuses[uid] == "running" {
				a.RunningChildren[parent]++
			}
		} else if !archived && (attention || statuses[uid] == "failed") {
			a.RepoUpdates[uid] = cwd
		}
	}
	return a, rows.Err()
}

type activitySubscriber struct {
	updates chan *huddleActivity
	cancel  context.CancelFunc
}

// One read per batch of changes, shared across all connected clients. Activity
// frames replace the entire activity view, so slow readers can skip older ones.
type activityStatus struct {
	changed chan struct{}
	mu      sync.Mutex
	clients map[*activitySubscriber]bool // true after the initial frame has been queued
}

func newActivityStatus(ctx context.Context, store *Store, engine Engine) (*activityStatus, func()) {
	a := &activityStatus{changed: make(chan struct{}, 1), clients: make(map[*activitySubscriber]bool)}
	store.activityObservers.Store(a.changed, struct{}{})
	stopEngine := func() {}
	if source, ok := engine.(interface{ ObserveRunStatuses(chan<- struct{}) func() }); ok {
		stopEngine = source.ObserveRunStatuses(a.changed)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.run(ctx, store, engine)
	}()
	return a, func() {
		store.activityObservers.Delete(a.changed)
		stopEngine()
		<-done
	}
}

func (a *activityStatus) subscribe(client *activitySubscriber) func() {
	a.mu.Lock()
	a.clients[client] = false
	a.mu.Unlock()
	signalActivity(a.changed)
	return func() {
		a.mu.Lock()
		delete(a.clients, client)
		a.mu.Unlock()
	}
}

func (a *activityStatus) run(ctx context.Context, store *Store, engine Engine) {
	var last *huddleActivity
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.changed:
		}
		a.mu.Lock()
		clients := maps.Clone(a.clients)
		a.mu.Unlock()
		if len(clients) == 0 {
			continue
		}
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		next, err := store.readActivity(readCtx, engine.LiveRunStatuses())
		cancel()
		if err != nil {
			if ctx.Err() == nil {
				slog.Debug("load huddle activity", "error", err)
			}
			for client := range clients {
				client.cancel() // Reconnect rather than silently retain a stale view.
			}
			continue
		}
		changed := last == nil || !slices.Equal(last.Working, next.Working) || !slices.Equal(last.Failed, next.Failed) ||
			!slices.Equal(last.Attention, next.Attention) || !maps.Equal(last.Children, next.Children) ||
			!maps.Equal(last.RunningChildren, next.RunningChildren) || !maps.Equal(last.RepoUpdates, next.RepoUpdates)
		last = next
		a.mu.Lock()
		for client, sent := range clients {
			if _, present := a.clients[client]; !present || (sent && !changed) {
				continue
			}
			select {
			case <-client.updates:
			default:
			}
			client.updates <- next
			a.clients[client] = true
		}
		a.mu.Unlock()
	}
}

func signalActivity(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (s *Store) activityChanged() {
	s.activityObservers.Range(func(key, _ any) bool {
		signalActivity(key.(chan struct{}))
		return true
	})
}
