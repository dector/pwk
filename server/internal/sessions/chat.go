package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"pwk/server/internal/engine"
)

type Chat struct {
	store          *Store
	engine         engine.Engine
	mu             sync.Mutex
	connections    map[uint64]context.CancelFunc
	nextConnection uint64
	closed         bool
}

func RegisterChat(mux *http.ServeMux, store *Store, e engine.Engine) *Chat {
	h := &Chat{store: store, engine: e, connections: make(map[uint64]context.CancelFunc)}
	mux.HandleFunc("GET /sessions/{uid}/connect", h.connect)
	return h
}
func (h *Chat) Close() {
	h.mu.Lock()
	h.closed = true
	for _, cancel := range h.connections {
		cancel()
	}
	h.mu.Unlock()
}

type chatCommand struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Content   string `json:"content"`
}
type ackFrame struct {
	Type         string `json:"type"`
	RequestID    string `json:"requestId"`
	SubmissionID string `json:"submissionId"`
}
type errorFrame struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId,omitempty"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

func (h *Chat) connect(w http.ResponseWriter, r *http.Request) {
	session, err := h.store.Get(r.Context(), r.PathValue("uid"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "server shutting down")
		return
	}
	h.nextConnection++
	connectionID := h.nextConnection
	h.connections[connectionID] = cancel
	h.mu.Unlock()
	defer func() { h.mu.Lock(); delete(h.connections, connectionID); h.mu.Unlock() }()
	// Default Accept options enforce same-origin for browser clients.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 10)
	go func() { <-ctx.Done(); _ = conn.CloseNow() }()
	responses := make(chan any, 32)
	send := func(frame any) {
		select {
		case responses <- frame:
		case <-ctx.Done():
		default:
			cancel()
		}
	}
	go h.readCommands(ctx, cancel, conn, session, send)
	// The sole data writer sends the snapshot first, before command responses.
	activationCtx, activationCancel := context.WithTimeout(ctx, 60*time.Second)
	sub, err := h.engine.Subscribe(activationCtx, session.UID, session.CWD)
	activationCancel()
	if err != nil {
		_ = writeFrame(ctx, conn, engineError("", err))
		return
	}
	defer sub.Cancel()
	if writeFrame(ctx, conn, sub.Snapshot) != nil {
		return
	}
	sub.Snapshot = engine.Frame{} // Do not retain an obsolete transcript per viewer.
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	// Ping runs separately because it waits for the reader to process the pong.
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-heartbeat.C:
				pingCtx, stop := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pingCtx)
				stop()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-sub.Done:
			_ = conn.Close(websocket.StatusPolicyViolation, "subscription closed or client too slow")
			return
		case frame := <-sub.Frames:
			if writeFrame(ctx, conn, frame) != nil {
				return
			}
		case frame := <-responses:
			if writeFrame(ctx, conn, frame) != nil {
				return
			}
		}
	}
}
func writeFrame(ctx context.Context, conn *websocket.Conn, frame any) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return conn.Write(writeCtx, websocket.MessageText, data)
}
func engineError(requestID string, err error) errorFrame {
	code, message := "engine_error", "engine request failed"
	var e *engine.Error
	if errors.As(err, &e) {
		code, message = e.Code, e.Message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		code, message = "timeout", "engine request timed out"
	}
	return errorFrame{Type: "error", RequestID: requestID, Code: code, Message: message}
}
func (h *Chat) readCommands(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, session Session, send func(any)) {
	defer cancel()
	commands := make(chan chatCommand, 8)
	go h.processCommands(ctx, session, commands, send)
	for {
		kind, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var cmd chatCommand
		if kind != websocket.MessageText || json.Unmarshal(data, &cmd) != nil {
			send(errorFrame{Type: "error", Code: "invalid_command", Message: "expected a JSON command"})
			continue
		}
		if strings.TrimSpace(cmd.RequestID) == "" || len(cmd.RequestID) > 256 || (cmd.Type != "submit" && cmd.Type != "interrupt") || (cmd.Type == "submit" && strings.TrimSpace(cmd.Content) == "") {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "submit requires requestId and content; interrupt requires requestId"})
			continue
		}
		select {
		case commands <- cmd:
		default:
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "busy", Message: "too many pending commands"})
			continue
		}
	}
}

// The read loop remains available for control frames while commands run in order.
func (h *Chat) processCommands(ctx context.Context, session Session, commands <-chan chatCommand, send func(any)) {
	for {
		select {
		case <-ctx.Done():
			return
		case cmd := <-commands:
			if ctx.Err() != nil {
				return
			}
			func() {
				callCtx, stop := context.WithTimeout(ctx, 60*time.Second)
				defer stop()
				var submissionID string
				var err error
				if cmd.Type == "submit" {
					submissionID, err = h.engine.Submit(callCtx, session.UID, session.CWD, cmd.RequestID, cmd.Content)
				} else {
					err = h.engine.Interrupt(callCtx, session.UID, session.CWD, cmd.RequestID)
				}
				if err != nil {
					send(engineError(cmd.RequestID, err))
					return
				}
				send(ackFrame{Type: "ack", RequestID: cmd.RequestID, SubmissionID: submissionID})
			}()
		}
	}
}
