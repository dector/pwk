package pwkapi

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/coder/websocket"
)

const (
	bootIDHeader   = "PWK-Boot-ID"
	sameBootHeader = "PWK-Same-Boot"
)

// ChatConn is a single chat connection. The caller owns its lifecycle and
// handles snapshots, acknowledgments, reconnects and any retries.
type ChatConn struct {
	conn     *websocket.Conn
	sameBoot bool
}

// SameBoot reports whether the server confirmed the supplied boot ID. This is
// a locality hint, not proof of a shared filesystem or server identity.
func (c *ChatConn) SameBoot() bool { return c.sameBoot }

// DialChat opens a chat connection without sharing a boot ID. Set peek for the
// server's read-only view. The context bounds the handshake only.
func (c *Client) DialChat(ctx context.Context, uid string, peek bool) (*ChatConn, error) {
	return c.DialChatWithBootID(ctx, uid, peek, "")
}

// DialChatWithBootID optionally shares the client's boot ID in the handshake.
// An empty boot ID is equivalent to DialChat.
func (c *Client) DialChatWithBootID(ctx context.Context, uid string, peek bool, bootID string) (*ChatConn, error) {
	path := huddlePath(uid) + "/connect"
	if peek {
		path += "?peek=true"
	}
	opts := websocket.DialOptions{HTTPClient: c.http}
	if bootID != "" {
		opts.HTTPHeader = make(http.Header)
		opts.HTTPHeader.Set(bootIDHeader, bootID)
		hc := *c.http
		hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if check := c.http.CheckRedirect; check != nil {
				if err := check(req, via); err != nil {
					return err
				}
			} else if len(via) >= 10 {
				return http.ErrUseLastResponse
			}
			// Don't share the boot ID with a redirect target.
			req.Header.Del(bootIDHeader)
			return nil
		}
		opts.HTTPClient = &hc
	}
	conn, res, err := websocket.Dial(ctx, c.baseURL+path, &opts)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(16 << 20)
	values := res.Header.Values(sameBootHeader)
	sameBoot := bootID != "" && len(values) == 1 && values[0] == "true" &&
		res.Request != nil && res.Request.Header.Get(bootIDHeader) == bootID
	return &ChatConn{conn: conn, sameBoot: sameBoot}, nil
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
