package main

import (
	"context"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

type statusStreamLost struct{}

// The TUI publishes the latest selection without blocking the update loop.
type previewWatchSelection struct {
	mu      sync.Mutex
	watch   pwkapi.PreviewWatch
	changed chan struct{}
}

func (s *previewWatchSelection) set(watch pwkapi.PreviewWatch) {
	s.mu.Lock()
	s.watch = watch
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

func (s *previewWatchSelection) write(ctx context.Context, conn *pwkapi.StatusConn) error {
	var sent pwkapi.PreviewWatch
	for ctx.Err() == nil {
		s.mu.Lock()
		watch := s.watch
		s.mu.Unlock()
		if sent != watch {
			writeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.WatchPreview(writeCtx, watch)
			cancel()
			if err != nil {
				return err
			}
			sent = watch
		}
		select {
		case <-ctx.Done():
		case <-s.changed:
		}
	}
	return ctx.Err()
}

// Keep one reader (and at most one connection) for the entire TUI session.
func runStatusStream(ctx context.Context, client *pwkapi.Client, selection *previewWatchSelection, send func(tea.Msg)) {
	delay := time.Second
	starting := true
	for ctx.Err() == nil {
		if readStatusStream(ctx, client, selection, send) {
			delay = time.Second
		} else if starting && ctx.Err() == nil {
			send(statusStreamLost{})
		}
		starting = false
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(2*delay, 30*time.Second)
	}
}

// Report whether this connection delivered a snapshot, so successful
// connections reset the retry delay. A dial alone does not make the stream live.
func readStatusStream(ctx context.Context, client *pwkapi.Client, selection *previewWatchSelection, send func(tea.Msg)) bool {
	initialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := client.ConnectStatus(initialCtx)
	if err != nil {
		return false
	}
	defer conn.Close()
	initial, err := conn.Read(initialCtx)
	cancel()
	if err != nil || initial.QueueCounts == nil || initial.Activity == nil || ctx.Err() != nil {
		return false
	}
	send(initial)
	session, stop := context.WithCancel(ctx)
	defer stop()
	if selection != nil {
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			defer stop() // If a write fails, abort the reader and reconnect.
			_ = selection.write(session, conn)
		}()
		defer func() {
			stop()
			<-writerDone
		}()
	}
	for ctx.Err() == nil {
		update, err := conn.Read(session)
		if err != nil {
			if ctx.Err() == nil {
				send(statusStreamLost{})
			}
			break
		}
		send(update)
	}
	return true
}

func (m *model) applyStatusUpdate(update pwkapi.StatusUpdate) tea.Cmd {
	if update.QueueCounts != nil {
		m.queuedPrompts = update.QueueCounts
		m.statusDisconnected = false
	} else if !m.statusDisconnected && m.queuedPrompts != nil && update.UID != "" {
		if update.Count == 0 {
			delete(m.queuedPrompts, update.UID)
		} else {
			m.queuedPrompts[update.UID] = update.Count
		}
	}
	if update.Preview != nil {
		return m.applyHistoryPreviewUpdate(update.Preview)
	}
	if update.Activity != nil {
		return m.applyHuddleActivity(update.Activity)
	}
	return nil
}
