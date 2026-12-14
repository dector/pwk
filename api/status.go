package pwkapi

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/coder/websocket"
)

// HuddleActivity is a complete replacement for the non-queue list status.
type HuddleActivity struct {
	Working         []string          `json:"working"`
	Failed          []string          `json:"failed"`
	Attention       []string          `json:"needs_attention"`
	Children        map[string]int    `json:"child_counts"`
	RunningChildren map[string]int    `json:"child_running_counts"`
	RepoUpdates     map[string]string `json:"repo_updates"`
}

// PreviewWatch selects one preview on the status connection. An empty UID
// unsubscribes. WatchID is echoed so the client can discard superseded updates.
type PreviewWatch struct {
	UID     string `json:"uid"`
	WatchID uint64 `json:"watch_id"`
}

// StatusPreview is the live part of the selected huddle preview. Commit changes
// when the client should refresh the committed excerpts from history.
type StatusPreview struct {
	PreviewWatch
	Commit   string           `json:"commit"`
	Last     *HistoryExcerpt  `json:"last"`
	Activity *HistoryActivity `json:"activity"`
}

// StatusUpdate carries a snapshot (QueueCounts is non-nil, even if empty),
// a replacement activity view, a selected preview, or a queue-count delta.
type StatusUpdate struct {
	QueueCounts map[string]int
	Activity    *HuddleActivity
	Preview     *StatusPreview
	UID         string
	Count       int
}

// StatusConn streams status and accepts preview subscriptions. The caller owns its lifecycle and
// handles applying updates and reconnecting.
type StatusConn struct {
	conn         *websocket.Conn
	haveSnapshot bool
}

// ConnectStatus opens GET /huddles/status as a WebSocket. The context bounds
// the handshake only; call Read to receive the initial snapshot.
func (c *Client) ConnectStatus(ctx context.Context) (*StatusConn, error) {
	conn, _, err := websocket.Dial(ctx, c.baseURL+"/huddles/status", &websocket.DialOptions{HTTPClient: c.http})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(16 << 20)
	return &StatusConn{conn: conn}, nil
}

// WatchPreview replaces the current preview subscription on this connection.
func (c *StatusConn) WatchPreview(ctx context.Context, watch PreviewWatch) error {
	data, err := json.Marshal(struct {
		Watch PreviewWatch `json:"watch_preview"`
	}{watch})
	if err != nil {
		return err
	}
	return c.conn.Write(ctx, websocket.MessageText, data)
}

// Read receives one update: a snapshot first, then deltas. Use one reader at a
// time. Canceling a pending socket read closes the underlying WebSocket.
func (c *StatusConn) Read(ctx context.Context) (StatusUpdate, error) {
	_, data, err := c.conn.Read(ctx)
	if err != nil {
		return StatusUpdate{}, err
	}
	var frame struct {
		Activity    *HuddleActivity `json:"activity"`
		Preview     *StatusPreview  `json:"preview"`
		QueueCounts json.RawMessage `json:"queue_counts"`
		UID         *string         `json:"uid"`
		Count       *int            `json:"count"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		return StatusUpdate{}, fmt.Errorf("invalid status update: %w", err)
	}
	if !c.haveSnapshot {
		var counts map[string]*int
		if frame.Preview != nil || frame.UID != nil || frame.Count != nil || json.Unmarshal(frame.QueueCounts, &counts) != nil || counts == nil {
			return StatusUpdate{}, fmt.Errorf("expected initial queue_counts snapshot")
		}
		queues := make(map[string]int, len(counts))
		for uid, count := range counts {
			if uid == "" || count == nil || *count < 0 {
				return StatusUpdate{}, fmt.Errorf("invalid queue count in snapshot for %q", uid)
			}
			queues[uid] = *count
		}
		c.haveSnapshot = true
		return StatusUpdate{QueueCounts: queues, Activity: frame.Activity}, nil
	}
	if frame.QueueCounts == nil && frame.UID == nil && frame.Count == nil {
		if frame.Activity != nil && frame.Preview == nil {
			return StatusUpdate{Activity: frame.Activity}, nil
		}
		if frame.Activity == nil && frame.Preview != nil && frame.Preview.WatchID != 0 && frame.Preview.UID != "" {
			return StatusUpdate{Preview: frame.Preview}, nil
		}
	}
	if frame.Preview != nil || frame.Activity != nil || frame.QueueCounts != nil || frame.UID == nil || *frame.UID == "" || frame.Count == nil || *frame.Count < 0 {
		return StatusUpdate{}, fmt.Errorf("expected queue count delta with uid and non-negative count")
	}
	return StatusUpdate{UID: *frame.UID, Count: *frame.Count}, nil
}

// Close immediately closes the WebSocket without waiting for a close handshake.
func (c *StatusConn) Close() { _ = c.conn.CloseNow() }
