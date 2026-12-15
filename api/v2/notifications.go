package apiv2

import (
	"context"
	"net/url"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type NotificationType string

const (
	ReplyReady NotificationType = "reply_ready"
	RunFailed  NotificationType = "run_failed"
)

type Notification struct {
	ID        string           `json:"id"`
	Type      NotificationType `json:"type"`
	Time      time.Time        `json:"time"`
	HuddleUID string           `json:"huddle_uid"`
	Title     string           `json:"title"`
}

type NotificationConn struct {
	conn *websocket.Conn
}

// ConnectNotifications subscribes to the requested types until the connection
// closes. It delivers live events only. The context bounds the handshake.
func (c *Client) ConnectNotifications(ctx context.Context, types ...NotificationType) (*NotificationConn, error) {
	query := url.Values{}
	for _, kind := range types {
		query.Add("type", string(kind))
	}
	conn, _, err := websocket.Dial(ctx, c.http.BaseURL+"/v2/notifications?"+query.Encode(), &websocket.DialOptions{HTTPClient: c.http.HTTP})
	if err != nil {
		return nil, err
	}
	return &NotificationConn{conn: conn}, nil
}

// Read receives one event. Use one reader at a time; cancelling a read closes
// the connection.
func (c *NotificationConn) Read(ctx context.Context) (Notification, error) {
	var event Notification
	err := wsjson.Read(ctx, c.conn, &event)
	return event, err
}

// Close immediately closes the WebSocket.
func (c *NotificationConn) Close() { _ = c.conn.CloseNow() }
