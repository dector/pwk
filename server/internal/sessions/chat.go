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
	watchers       map[string]map[chan struct{}]bool
	nextConnection uint64
	closed         bool
}

func RegisterChat(mux *http.ServeMux, store *Store, e engine.Engine) *Chat {
	h := &Chat{store: store, engine: e, connections: make(map[uint64]context.CancelFunc), watchers: make(map[string]map[chan struct{}]bool)}
	mux.HandleFunc("GET /sessions/{uid}/connect", h.connect)
	return h
}
func (h *Chat) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, cancel := range h.connections {
		cancel()
	}
}

// Configuration changes and starts refresh every viewer, not just the sender.
func (h *Chat) notifyChanged(uid string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.watchers[uid] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

type chatCommand struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Content   string `json:"content"`
	Tool      string `json:"tool,omitempty"`
}
type ackFrame struct {
	Type         string `json:"type"`
	RequestID    string `json:"requestId"`
	SubmissionID string `json:"submissionId,omitempty"`
}
type errorFrame struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId,omitempty"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}
type helpCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}
type helpFrame struct {
	Type      string        `json:"type"`
	RequestID string        `json:"requestId"`
	Lifecycle string        `json:"lifecycle"`
	Commands  []helpCommand `json:"commands"`
}

func sessionHelp(requestID string, session Session) helpFrame {
	commands := []helpCommand{
		{Command: "/help", Description: "Show commands available in this session state"},
		{Command: "/info", Description: "Show session configuration"},
		{Command: "/set", Description: "Show current model, reasoning level, and settings usage"},
		{Command: "/set model <model>", Description: "Change the model"},
		{Command: "/set reason <level>", Description: "Change the reasoning level"},
		{Command: "/set mod <model> <reason>", Description: "Change model and reasoning together"},
	}
	if session.Lifecycle == "created" {
		commands = append(commands,
			helpCommand{Command: "/start", Description: "Start the session"},
			helpCommand{Command: "/+tool read", Description: "Enable the read tool"})
	}
	return helpFrame{Type: "help", RequestID: requestID, Lifecycle: session.Lifecycle, Commands: commands}
}

type sessionFrame struct {
	Type    string  `json:"type"`
	Session Session `json:"session"`
}

func (h *Chat) configuredSession(ctx context.Context, uid string) (Session, error) {
	s, err := h.store.Get(ctx, uid)
	if err != nil || s.Config != nil {
		return s, err
	}
	config, err := h.engine.Preview(ctx, s.CWD)
	if err != nil {
		return Session{}, err
	}
	return h.store.EnsureConfig(ctx, uid, config)
}

func (h *Chat) connect(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	_, err := h.store.Get(r.Context(), uid)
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
	changed := make(chan struct{}, 1)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		writeError(w, http.StatusServiceUnavailable, "server shutting down")
		return
	}
	h.nextConnection++
	connectionID := h.nextConnection
	h.connections[connectionID] = cancel
	if h.watchers[uid] == nil {
		h.watchers[uid] = make(map[chan struct{}]bool)
	}
	h.watchers[uid][changed] = true
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.connections, connectionID)
		delete(h.watchers[uid], changed)
		if len(h.watchers[uid]) == 0 {
			delete(h.watchers, uid)
		}
		h.mu.Unlock()
	}()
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
	go h.readCommands(ctx, cancel, conn, uid, send)
	var sub *engine.Subscription
	defer func() {
		if sub != nil {
			sub.Cancel()
		}
	}()
	// Only started sessions subscribe: subscribing activates the durable conversation.
	refresh := func() error {
		callCtx, stop := context.WithTimeout(ctx, 60*time.Second)
		defer stop()
		unlock, err := h.store.lockSession(callCtx, uid)
		if err != nil {
			return err
		}
		session, err := h.configuredSession(callCtx, uid)
		var snapshot *engine.Frame
		if err == nil && session.Lifecycle == "created" {
			snapshot = &engine.Frame{Type: "snapshot", State: engine.State{Messages: []engine.Message{}, Status: "created"}}
		} else if err == nil && sub == nil {
			sub, err = h.engine.Subscribe(callCtx, uid, *session.Config)
			if err == nil {
				frame := sub.Snapshot
				snapshot = &frame
				sub.Snapshot = engine.Frame{}
			}
		}
		unlock()
		if err != nil {
			return err
		}
		// Network writes must not block other viewers' session mutations.
		if err := writeFrame(ctx, conn, sessionFrame{Type: "session", Session: session}); err != nil {
			return err
		}
		if snapshot != nil {
			return writeFrame(ctx, conn, *snapshot)
		}
		return nil
	}
	if err := refresh(); err != nil {
		_ = writeFrame(ctx, conn, engineError("", err))
		return
	}
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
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
		var frames <-chan engine.Frame
		var done <-chan struct{}
		if sub != nil {
			frames, done = sub.Frames, sub.Done
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
			if err := refresh(); err != nil {
				_ = writeFrame(ctx, conn, engineError("", err))
				return
			}
		case <-done:
			_ = conn.Close(websocket.StatusPolicyViolation, "subscription closed or client too slow")
			return
		case frame := <-frames:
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
	if errors.Is(err, sql.ErrNoRows) {
		code, message = "not_found", "session not found"
	}
	return errorFrame{Type: "error", RequestID: requestID, Code: code, Message: message}
}
func (h *Chat) readCommands(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, uid string, send func(any)) {
	defer cancel()
	commands := make(chan chatCommand, 8)
	go h.processCommands(ctx, uid, commands, send)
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
		if strings.TrimSpace(cmd.RequestID) == "" || len(cmd.RequestID) > 256 || (cmd.Type != "submit" && cmd.Type != "interrupt" && cmd.Type != "start" && cmd.Type != "add_tool" && cmd.Type != "help" && cmd.Type != "set") || ((cmd.Type == "submit" || cmd.Type == "set") && strings.TrimSpace(cmd.Content) == "") || (cmd.Type == "add_tool" && strings.TrimSpace(cmd.Tool) == "") {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "requestId is required; submit and set require content; add_tool requires tool"})
			continue
		}
		select {
		case commands <- cmd:
		default:
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "busy", Message: "too many pending commands"})
		}
	}
}

func (h *Chat) processCommands(ctx context.Context, uid string, commands <-chan chatCommand, send func(any)) {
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
				unlock, err := h.store.lockSession(callCtx, uid)
				if err != nil {
					send(engineError(cmd.RequestID, err))
					return
				}
				defer unlock()
				if cmd.Type == "help" {
					session, err := h.store.Get(callCtx, uid)
					if err != nil {
						send(engineError(cmd.RequestID, err))
						return
					}
					send(sessionHelp(cmd.RequestID, session))
					return
				}
				session, err := h.configuredSession(callCtx, uid)
				if err != nil {
					send(engineError(cmd.RequestID, err))
					return
				}
				if cmd.Type == "set" {
					h.setSettings(callCtx, uid, session, cmd, send)
					return
				}
				if cmd.Type == "add_tool" {
					if _, err := h.store.AddTool(callCtx, uid, strings.TrimSpace(cmd.Tool)); err != nil {
						send(engineError(cmd.RequestID, err))
						return
					}
					h.notifyChanged(uid)
					send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
					return
				}
				if cmd.Type == "start" {
					session, err = h.store.Start(callCtx, uid)
					if err != nil {
						send(engineError(cmd.RequestID, err))
						return
					}
					// Persist the lifecycle before durable activation. Failed activation
					// can be retried with /start.
					h.notifyChanged(uid)
					sub, err := h.engine.Subscribe(callCtx, uid, *session.Config)
					if err != nil {
						send(engineError(cmd.RequestID, err))
						return
					}
					sub.Cancel()
					send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
					return
				}
				if session.Lifecycle != "started" {
					send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "not_started", Message: "session is in preview; use /start first"})
					return
				}
				var submissionID string
				if cmd.Type == "submit" {
					submissionID, err = h.engine.Submit(callCtx, uid, *session.Config, cmd.RequestID, cmd.Content)
				} else {
					err = h.engine.Interrupt(callCtx, uid, *session.Config, cmd.RequestID)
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
