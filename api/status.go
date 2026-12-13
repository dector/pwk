package pwkapi

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/coder/websocket"
)

// StatusUpdate is either a full queue-count snapshot or a single queue-count delta.
// A non-nil QueueCounts identifies a snapshot, including an empty snapshot.
// Otherwise UID identifies the queue and Count is its new count (zero removes it).
type StatusUpdate struct {
	QueueCounts map[string]int
	UID         string
	Count       int
}

// StatusConn is a read-only status stream. The caller owns its lifecycle and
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

// Read receives one update: a snapshot first, then deltas. Use one reader at a
// time. Canceling a pending socket read closes the underlying WebSocket.
func (c *StatusConn) Read(ctx context.Context) (StatusUpdate, error) {
	_, data, err := c.conn.Read(ctx)
	if err != nil {
		return StatusUpdate{}, err
	}
	var frame struct {
		QueueCounts json.RawMessage `json:"queue_counts"`
		UID         *string         `json:"uid"`
		Count       *int            `json:"count"`
	}
	if err := json.Unmarshal(data, &frame); err != nil {
		return StatusUpdate{}, fmt.Errorf("invalid status update: %w", err)
	}
	if !c.haveSnapshot {
		var counts map[string]*int
		if frame.UID != nil || frame.Count != nil || json.Unmarshal(frame.QueueCounts, &counts) != nil || counts == nil {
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
		return StatusUpdate{QueueCounts: queues}, nil
	}
	if frame.QueueCounts != nil || frame.UID == nil || *frame.UID == "" || frame.Count == nil || *frame.Count < 0 {
		return StatusUpdate{}, fmt.Errorf("expected queue count delta with uid and non-negative count")
	}
	return StatusUpdate{UID: *frame.UID, Count: *frame.Count}, nil
}

// Close immediately closes the WebSocket without waiting for a close handshake.
func (c *StatusConn) Close() { _ = c.conn.CloseNow() }
