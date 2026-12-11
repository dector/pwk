package pwkapi

import (
	"context"
	"encoding/json"

	"github.com/coder/websocket"
)

// ChatConn is a single chat connection. The caller owns its lifecycle and
// handles snapshots, acknowledgments, reconnects and any retries.
type ChatConn struct {
	conn *websocket.Conn
}

// DialChat opens a chat connection. Set peek for the server's read-only view.
// The context bounds the handshake only; close the connection when finished.
func (c *Client) DialChat(ctx context.Context, uid string, peek bool) (*ChatConn, error) {
	path := huddlePath(uid) + "/connect"
	if peek {
		path += "?peek=true"
	}
	conn, _, err := websocket.Dial(ctx, c.baseURL+path, &websocket.DialOptions{HTTPClient: c.http})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(16 << 20)
	return &ChatConn{conn: conn}, nil
}

// Read receives one event. Use one reader at a time. Canceling a pending socket
// read closes the underlying WebSocket connection.
func (c *ChatConn) Read(ctx context.Context) (ChatEvent, error) {
	var event ChatEvent
	_, data, err := c.conn.Read(ctx)
	if err == nil {
		err = json.Unmarshal(data, &event)
	}
	return event, err
}

// Write sends one command. A successful write is not a server acknowledgment.
// The caller supplies the request ID and decides whether a retry is safe.
func (c *ChatConn) Write(ctx context.Context, command ChatCommand) error {
	data, err := json.Marshal(command)
	if err != nil {
		return err
	}
	return c.conn.Write(ctx, websocket.MessageText, data)
}

func (c *ChatConn) CloseNow() error { return c.conn.CloseNow() }
