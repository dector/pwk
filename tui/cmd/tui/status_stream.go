package main

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

type statusStreamLost struct{}

// Keep one reader (and at most one connection) for the entire TUI session.
func runStatusStream(ctx context.Context, client *pwkapi.Client, send func(tea.Msg)) {
	delay := time.Second
	starting := true
	for ctx.Err() == nil {
		if readStatusStream(ctx, client, send) {
			delay = time.Second
		} else if starting && ctx.Err() == nil {
			// The initial HTTP poll skips queue counts while the stream
			// negotiates. Enable fallback if that first attempt fails.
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
		// An older server may never support the stream. Retry in the background
		// without making its queue polling depend on successful socket upgrades.
		delay = min(2*delay, 30*time.Second)
	}
}

// Report whether this connection delivered a snapshot, so successful
// connections reset the retry delay. A dial alone does not make the stream live.
func readStatusStream(ctx context.Context, client *pwkapi.Client, send func(tea.Msg)) bool {
	initialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := client.ConnectStatus(initialCtx)
	if err != nil {
		return false
	}
	defer conn.Close()
	initial, err := conn.Read(initialCtx)
	cancel()
	if err != nil || initial.QueueCounts == nil || ctx.Err() != nil {
		return false
	}
	send(initial)
	for ctx.Err() == nil {
		update, err := conn.Read(ctx)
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

func (m *model) applyStatusUpdate(update pwkapi.StatusUpdate) {
	if update.QueueCounts != nil {
		m.queuedPrompts = update.QueueCounts
		m.queueStreamStarting = false
		m.queueStreamLive = true
		m.queueStreamEpoch++
	} else if m.queueStreamLive && update.UID != "" {
		if update.Count == 0 {
			delete(m.queuedPrompts, update.UID)
		} else {
			m.queuedPrompts[update.UID] = update.Count
		}
	}
}
