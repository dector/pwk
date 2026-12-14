package huddles

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	"github.com/coder/websocket"
	durable "github.com/dector/pwk/server/internal/pwkengine"
)

const previewUpdateDelay = 200 * time.Millisecond

type previewStateSource interface {
	ObserveLiveState(string) (<-chan struct{}, func())
	LiveState(string) durable.State
}

type previewWatch struct {
	UID     string `json:"uid"`
	WatchID uint64 `json:"watch_id"`
}

type statusPreview struct {
	previewWatch
	Commit   string              `json:"commit,omitempty"`
	Last     *historyExcerptView `json:"last,omitempty"`
	Activity *historyActivity    `json:"activity,omitempty"`
}

type statusPreviewFrame struct {
	Preview *statusPreview `json:"preview"`
}

func readPreviewWatches(ctx context.Context, conn *websocket.Conn, watches chan previewWatch) {
	for ctx.Err() == nil {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var command struct {
			Watch *previewWatch `json:"watch_preview"`
		}
		if kind != websocket.MessageText || json.Unmarshal(data, &command) != nil || command.Watch == nil ||
			command.Watch.WatchID == 0 || len(command.Watch.UID) > 128 {
			return
		}
		// Only the latest selection matters if the user moves quickly.
		select {
		case <-watches:
		default:
		}
		watches <- *command.Watch
	}
}

type previewSubscription struct {
	source  previewStateSource
	watch   previewWatch
	changes <-chan struct{}
	cancel  func()
	last    *statusPreview
	timer   *time.Timer
}

func (s *previewSubscription) stop() {
	if s.cancel != nil {
		s.cancel()
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	s.changes, s.cancel, s.last, s.timer = nil, nil, nil, nil
}

func (s *previewSubscription) selectHuddle(watch previewWatch) {
	s.stop()
	s.watch = watch
	if s.source != nil && watch.UID != "" {
		s.changes, s.cancel = s.source.ObserveLiveState(watch.UID)
	}
}

func (s *previewSubscription) publish(ctx context.Context, conn *websocket.Conn) error {
	if s.changes == nil {
		return nil
	}
	state := s.source.LiveState(s.watch.UID)
	live := historyWithActivity(historyPreview{}, state)
	next := &statusPreview{previewWatch: s.watch, Commit: latestPreviewCommit(state), Activity: live.Activity, Last: live.Last}
	if reflect.DeepEqual(s.last, next) {
		return nil
	}
	s.last = next
	return writeFrame(ctx, conn, statusPreviewFrame{Preview: next})
}
