package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/dector/pwk/server/pkg/pidur"
)

type Chat struct {
	store          *Store
	engine         Engine
	mu             sync.Mutex
	connections    map[uint64]context.CancelFunc
	watchers       map[string]map[chan struct{}]bool
	viewers        map[string]map[uint64]func(any)
	preparing      map[string]bool
	workers        map[string]*workerRun
	nextConnection uint64
	closed         bool
}

func RegisterChat(mux *http.ServeMux, store *Store, e Engine) *Chat {
	h := &Chat{store: store, engine: e, connections: make(map[uint64]context.CancelFunc), watchers: make(map[string]map[chan struct{}]bool), viewers: make(map[string]map[uint64]func(any)), preparing: make(map[string]bool), workers: make(map[string]*workerRun)}
	mux.HandleFunc("GET /huddles/{uid}/connect", h.connect)
	return h
}
func (h *Chat) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for _, worker := range h.workers {
		worker.cancel()
	}
	for _, cancel := range h.connections {
		cancel()
	}
}

// Huddle metadata changes refresh every viewer, not just the sender.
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

// RecordFinishedReply runs even when no chat is subscribed.
func (h *Chat) RecordFinishedReply(ctx context.Context, uid string, id uint64) error {
	changed, err := h.store.RecordFinishedReply(ctx, uid, id)
	if changed {
		h.notifyChanged(uid)
	}
	return err
}

func (h *Chat) markReplySeen(ctx context.Context, uid string, id uint64) error {
	changed, err := h.store.MarkReplySeen(ctx, uid, id)
	if changed {
		h.notifyChanged(uid)
	}
	return err
}

type queueFrame struct {
	Type string `json:"type"`
	pidur.QueueSummary
}

// The huddle operation lock orders queue updates with initial queue summaries.
func (h *Chat) broadcastQueue(uid string, summary pidur.QueueSummary) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, send := range h.viewers[uid] {
		send(queueFrame{Type: "queue", QueueSummary: summary})
	}
}

type activityFrame struct {
	Type     string `json:"type"`
	Activity string `json:"activity"`
}

// The caller holds the huddle operation lock until the deferred restoration.
func (h *Chat) prepareActivity(uid string) func() {
	h.setActivity(uid, true)
	return func() { h.setActivity(uid, false) }
}

func (h *Chat) setActivity(uid string, preparing bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	activity := "idle"
	if preparing {
		h.preparing[uid] = true
		activity = "preparing"
	} else {
		delete(h.preparing, uid)
	}
	for _, send := range h.viewers[uid] {
		send(activityFrame{Type: "activity", Activity: activity})
	}
}

type chatCommand struct {
	ReplyID      uint64 `json:"replyId,omitempty"`
	Type         string `json:"type"`
	RequestID    string `json:"requestId"`
	Content      string `json:"content"`
	Tool         string `json:"tool,omitempty"`
	Private      bool   `json:"private,omitempty"`
	QueueItemID  string `json:"queueItemId,omitempty"`
	QueueVersion int    `json:"queueVersion,omitempty"`
}

func validQueueItemID(id string) bool {
	return len(id) <= 256 && strings.TrimSpace(id) != ""
}

func (cmd chatCommand) queueMutation() bool {
	return cmd.Type == "enqueue" || cmd.Type == "edit_queued" || cmd.Type == "send_queued" || cmd.Type == "recall_queued"
}

type shellResultFrame struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Content   string `json:"content,omitempty"`
	Timestamp int64  `json:"timestamp,omitempty"`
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

func huddleHelp(requestID string, huddle Huddle) helpFrame {
	commands := []helpCommand{
		{Command: "/help", Description: "Show commands available in this huddle state"},
		{Command: "/info", Description: "Show huddle configuration"},
		{Command: "/new", Description: "Complete this huddle and open the new huddle form (TUI)"},
		{Command: "/tools", Description: "Browse tool calls and load completed results (TUI)"},
		{Command: "/set", Description: "Show current model, reasoning level, and settings usage"},
		{Command: "/set model <model>", Description: "Change the model"},
		{Command: "/set reason <level>", Description: "Change the reasoning level"},
		{Command: "/set mod <model> <reason>", Description: "Change model and reasoning together"},
	}
	if huddle.Lifecycle == "created" {
		commands = append(commands,
			helpCommand{Command: "/start", Description: "Start the huddle"},
			helpCommand{Command: modeCommand, Description: "Choose whether to load AGENTS.md at startup"},
			helpCommand{Command: "/+tool <read|bash|edit|write|worker>", Description: "Enable one tool before /start"},
			helpCommand{Command: "/++basic", Description: "Enable read, bash, edit, and write"})
	}
	if huddle.Lifecycle == "started" {
		commands = append(commands, helpCommand{Command: "/worker <prompt>", Description: "Run a task in a sub-huddle and wait for its answer"})
	}
	if huddle.Lifecycle == "started" && huddle.Config != nil && slices.Contains(huddle.Config.Tools, "bash") {
		commands = append(commands,
			helpCommand{Command: "! <command>", Description: "Run Bash in the huddle; include the result in agent context"},
			helpCommand{Command: "!! <command>", Description: "Run Bash in the huddle; show the result only here"})
	}
	return helpFrame{Type: "help", RequestID: requestID, Lifecycle: huddle.Lifecycle, Commands: commands}
}

type huddleFrame struct {
	Type    string          `json:"type"`
	Huddle  Huddle          `json:"huddle"`
	Preset  string          `json:"preset,omitempty"`
	Startup *startupPreview `json:"startup,omitempty"`
}

func (h *Chat) configuredHuddle(ctx context.Context, uid string) (Huddle, error) {
	s, err := h.store.Get(ctx, uid)
	if err != nil || s.Config != nil {
		return s, err
	}
	config, err := h.engine.Preview(ctx, s.CWD)
	if err != nil {
		return Huddle{}, err
	}
	return h.store.EnsureConfig(ctx, uid, config)
}

func (h *Chat) connect(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	peekValue := r.URL.Query().Get("peek")
	if peekValue != "" && peekValue != "true" && peekValue != "false" {
		writeError(w, http.StatusBadRequest, "peek must be true or false")
		return
	}
	peek := peekValue == "true"
	_, err := h.store.Get(r.Context(), uid)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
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
		delete(h.viewers[uid], connectionID)
		if len(h.viewers[uid]) == 0 {
			delete(h.viewers, uid)
		}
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
	type outboundFrame struct {
		frame   any
		written chan struct{}
	}
	responses := make(chan outboundFrame, 32)
	send := func(frame any) {
		select {
		case responses <- outboundFrame{frame: frame}:
		case <-ctx.Done():
		default:
			cancel()
		}
	}
	// Wait for the ordered write when opening a reply or closing with an error.
	sendSync := func(frame any) error {
		flushCtx, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		written := make(chan struct{})
		select {
		case responses <- outboundFrame{frame: frame, written: written}:
		case <-flushCtx.Done():
			return flushCtx.Err()
		}
		select {
		case <-written:
			return nil
		case <-flushCtx.Done():
			return flushCtx.Err()
		}
	}
	// Keep activity delivery independent of refresh's operation lock.
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case frame := <-responses:
				if err := writeFrame(ctx, conn, frame.frame); err != nil {
					return
				}
				if frame.written != nil {
					close(frame.written)
				}
			}
		}
	}()
	h.mu.Lock()
	if h.viewers[uid] == nil {
		h.viewers[uid] = make(map[uint64]func(any))
	}
	// Load tool history before registering, so updates cannot overtake it.
	history, historyErr := h.store.workerHistory(ctx, uid)
	if historyErr != nil && ctx.Err() == nil {
		slog.Error("load worker history", "error", historyErr)
	}
	if len(history) > 0 {
		send(workerHistoryFrame{Type: "worker_history", Workers: history})
	}
	h.viewers[uid][connectionID] = send
	activity := "idle"
	if h.preparing[uid] {
		activity = "preparing"
	}
	send(activityFrame{Type: "activity", Activity: activity})
	h.mu.Unlock()
	go h.readCommands(ctx, cancel, conn, uid, peek, send)
	var sub *pidur.Subscription
	defer func() {
		if sub != nil {
			sub.Cancel()
		}
	}()
	// Only started huddles subscribe: subscribing activates the durable conversation.
	refresh := func() error {
		callCtx, stop := context.WithTimeout(ctx, 60*time.Second)
		defer stop()
		unlock, err := h.store.lockHuddle(callCtx, uid)
		if err != nil {
			return err
		}
		huddle, err := h.configuredHuddle(callCtx, uid)
		var snapshot *pidur.Frame
		if err == nil && huddle.Lifecycle == "created" {
			snapshot = &pidur.Frame{Type: "snapshot", State: pidur.State{Messages: []pidur.Message{}, Status: "created"}}
		} else if err == nil && sub == nil {
			// Resume may initialize a worker; publish while holding admission.
			func() {
				defer h.prepareActivity(uid)()
				sub, err = h.engine.Subscribe(callCtx, uid, *huddle.Config)
			}()
			if err == nil {
				frame := sub.Snapshot
				snapshot = &frame
				sub.Snapshot = pidur.Frame{}
				if queue, ok := h.engine.(promptQueueEngine); ok && huddle.Config.ProjectUUID != "" {
					var summary pidur.QueueSummary
					summary, err = queue.PromptQueue(callCtx, uid, huddle.Config.ProjectUUID, "", "")
					if err == nil {
						send(queueFrame{Type: "queue", QueueSummary: summary})
					}
				}
			}
		}
		unlock()
		if err != nil {
			return err
		}
		// Recheck warnings on open without replacing the saved project label.
		_, huddle.ProjectWarning = huddleProject(huddle.CWD)
		frame := huddleFrame{Type: "huddle", Huddle: huddle, Preset: previewPreset(huddle)}
		if huddle.Lifecycle == "created" {
			frame.Startup = previewStartup(*huddle.Config)
		}
		send(frame)
		if snapshot != nil {
			if id := snapshot.State.FinishedReplyID; !peek && id != 0 {
				if err := sendSync(*snapshot); err != nil {
					return err
				}
				// The snapshot was sent even if the viewer disconnects immediately.
				seenCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				return h.markReplySeen(seenCtx, uid, id)
			}
			send(*snapshot)
		}
		return nil
	}
	if err := refresh(); err != nil {
		_ = sendSync(engineError("", err))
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
		var frames <-chan pidur.Frame
		var done <-chan struct{}
		if sub != nil {
			frames, done = sub.Frames, sub.Done
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
			if err := refresh(); err != nil {
				_ = sendSync(engineError("", err))
				return
			}
		case <-done:
			_ = conn.Close(websocket.StatusPolicyViolation, "subscription closed or client too slow")
			return
		case frame := <-frames:
			send(frame)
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
	var e *pidur.Error
	if errors.As(err, &e) {
		code, message = e.Code, e.Message
	}
	if errors.Is(err, context.DeadlineExceeded) {
		code, message = "timeout", "engine request timed out"
	}
	if errors.Is(err, sql.ErrNoRows) {
		code, message = "not_found", "huddle not found"
	}
	return errorFrame{Type: "error", RequestID: requestID, Code: code, Message: message}
}
func (h *Chat) readCommands(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, uid string, peek bool, send func(any)) {
	defer cancel()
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
		if cmd.Type == "mark_reply_seen" {
			if peek || cmd.ReplyID == 0 || cmd.ReplyID >= 1<<53 {
				send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "mark_reply_seen requires a valid replyId and a non-peek connection"})
				continue
			}
			callCtx, stop := context.WithTimeout(ctx, 5*time.Second)
			err := h.markReplySeen(callCtx, uid, cmd.ReplyID)
			stop()
			if err != nil {
				send(engineError(cmd.RequestID, err))
			} else if cmd.RequestID != "" {
				send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
			}
			continue
		}
		content := strings.TrimSpace(cmd.Content)
		if cmd.Type == "steer" && (content == "" || strings.HasPrefix(content, "/") || strings.HasPrefix(content, "!")) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "steer requires a chat message, not a slash command or shell input"})
			continue
		}
		if cmd.queueMutation() {
			plainPrompt := content != "" && !strings.HasPrefix(content, "/") && !strings.HasPrefix(content, "!")
			if peek || (cmd.Type == "enqueue" || cmd.Type == "edit_queued") && !plainPrompt ||
				cmd.Type == "recall_queued" && cmd.Content != "" ||
				cmd.Type != "enqueue" && (!validQueueItemID(cmd.QueueItemID) || cmd.QueueVersion < 1) {
				send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "invalid prompt queue command"})
				continue
			}
		}
		if strings.TrimSpace(cmd.RequestID) == "" || len(cmd.RequestID) > 256 || strings.HasPrefix(cmd.RequestID, "pwk:queue:") || strings.HasPrefix(cmd.RequestID, agentWorkerPrefix) ||
			(cmd.Type != "submit" && cmd.Type != "steer" && cmd.Type != "interrupt" && cmd.Type != "start" && cmd.Type != "add_tool" && cmd.Type != "add_basic" && cmd.Type != "toggle_preset" && cmd.Type != "help" && cmd.Type != "set" && cmd.Type != "shell" && cmd.Type != "worker" && cmd.Type != "cancel_worker" && !cmd.queueMutation()) ||
			((cmd.Type == "submit" || cmd.Type == "set" || cmd.Type == "shell") && content == "") ||
			(cmd.Type == "add_tool" && strings.TrimSpace(cmd.Tool) == "") ||
			(cmd.Type == "shell" && (peek || strings.ContainsRune(cmd.Content, 0))) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "requestId is required; submit, set and shell require content; add_tool requires tool; shell requires a non-peek connection and no NUL bytes"})
			continue
		}
		if cmd.Type == "worker" || cmd.Type == "cancel_worker" {
			if peek || content == "" || strings.ContainsRune(content, 0) || cmd.Type == "cancel_worker" && len(cmd.Content) > 256 {
				send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "worker requires a prompt, or an active request ID to cancel, and a non-peek connection"})
			} else if cmd.Type == "cancel_worker" {
				h.cancelWorker(uid, cmd, send)
			} else {
				h.admitWorker(ctx, uid, cmd, send)
			}
			continue
		}
		unlock, err := h.store.tryLockHuddle(uid)
		if err != nil {
			send(engineError(cmd.RequestID, err))
			continue
		}
		if h.workerActive(uid) && cmd.Type != "help" {
			unlock()
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "busy", Message: "A worker is running in this huddle"})
			continue
		}
		// Reserve admission before another draft can be queued.
		go func(cmd chatCommand) {
			defer unlock()
			h.processCommand(ctx, uid, cmd, send)
		}(cmd)
	}
}

// The reader holds the huddle lock across this call, including activity cleanup.
func (h *Chat) processCommand(ctx context.Context, uid string, cmd chatCommand, send func(any)) {
	if ctx.Err() != nil {
		return
	}
	if cmd.Type == "shell" || cmd.queueMutation() {
		// Keep admission reserved after disconnect until the worker replies or
		// the operation times out. Enqueue can still update the other viewers.
		ctx = context.WithoutCancel(ctx)
	}
	callCtx, stop := context.WithTimeout(ctx, 60*time.Second)
	defer stop()
	if cmd.Type == "start" {
		defer h.prepareActivity(uid)()
	}
	if cmd.Type == "help" {
		huddle, err := h.store.Get(callCtx, uid)
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		send(huddleHelp(cmd.RequestID, huddle))
		return
	}
	huddle, err := h.configuredHuddle(callCtx, uid)
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if cmd.Type == "submit" {
		if fields := strings.Fields(cmd.Content); len(fields) > 0 && fields[0] == "/mode" {
			cmd.Type = "mode"
		}
	}
	if cmd.Type == "set" || cmd.Type == "mode" || cmd.Type == "toggle_preset" {
		h.setSettings(callCtx, uid, huddle, cmd, send)
		return
	}
	if cmd.Type == "add_tool" || cmd.Type == "add_basic" {
		tools := []string{strings.TrimSpace(cmd.Tool)}
		if cmd.Type == "add_basic" {
			tools = basicTools
		}
		if _, err := h.store.AddTools(callCtx, uid, tools...); err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		h.notifyChanged(uid)
		send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
		return
	}
	if cmd.Type == "start" {
		if huddle.Lifecycle == "started" {
			send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
			return
		}
		config, err := resolveStartConfig(*huddle.Config)
		if err == nil {
			var sub *pidur.Subscription
			sub, err = h.startHuddle(callCtx, uid, config)
			if err == nil {
				sub.Cancel()
			}
		}
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
		return
	}
	if huddle.Lifecycle != "started" {
		send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "not_started", Message: "huddle is in preview; use /start first"})
		return
	}
	if cmd.queueMutation() {
		queue, ok := h.engine.(promptQueueEngine)
		if !ok || huddle.Config.ProjectUUID == "" {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "Prompt queues require a V2 huddle"})
			return
		}
		var summary pidur.QueueSummary
		var submissionID string
		if cmd.Type == "enqueue" {
			summary, err = queue.PromptQueue(callCtx, uid, huddle.Config.ProjectUUID, cmd.RequestID, cmd.Content)
		} else if cmd.Type == "recall_queued" {
			summary, err = queue.RecallQueueItem(callCtx, uid, huddle.Config.ProjectUUID, cmd.QueueItemID, cmd.QueueVersion, cmd.RequestID)
		} else {
			sendItem := cmd.Type == "send_queued"
			content := cmd.Content
			if sendItem {
				content = ""
			}
			summary, submissionID, err = queue.ChangeQueueItem(callCtx, uid, huddle.Config.ProjectUUID, cmd.QueueItemID, cmd.QueueVersion, content, sendItem)
		}
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		h.broadcastQueue(uid, summary)
		if submissionID != "" && (huddle.Archived || huddle.Completed) {
			if err := h.store.Reactivate(callCtx, uid); err != nil {
				send(engineError(cmd.RequestID, err))
				return
			}
			h.notifyChanged(uid)
		}
		send(ackFrame{Type: "ack", RequestID: cmd.RequestID, SubmissionID: submissionID})
		return
	}
	if cmd.Type == "shell" {
		if !slices.Contains(huddle.Config.Tools, "bash") {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "bash_disabled", Message: "Enable the Bash tool to run shell commands"})
			return
		}
		result, err := h.engine.RunShell(callCtx, uid, *huddle.Config, cmd.Content, cmd.Private)
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		frame := shellResultFrame{Type: "shell_result", RequestID: cmd.RequestID}
		if cmd.Private {
			frame.Content, frame.Timestamp = result, time.Now().UnixMilli()
		}
		send(frame)
		return
	}
	var submissionID string
	switch cmd.Type {
	case "submit":
		submissionID, err = h.engine.Submit(callCtx, uid, *huddle.Config, cmd.RequestID, cmd.Content)
	case "steer":
		submissionID, err = h.engine.Steer(callCtx, uid, *huddle.Config, cmd.RequestID, cmd.Content)
	case "interrupt":
		err = h.engine.Interrupt(callCtx, uid, *huddle.Config, cmd.RequestID)
	}
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if cmd.Type == "submit" && (huddle.Archived || huddle.Completed) {
		if err := h.store.Reactivate(callCtx, uid); err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		h.notifyChanged(uid)
	}
	send(ackFrame{Type: "ack", RequestID: cmd.RequestID, SubmissionID: submissionID})
}

// The caller holds admission for uid and owns the returned subscription.
func (h *Chat) startHuddle(ctx context.Context, uid string, config pidur.Config) (*pidur.Subscription, error) {
	if err := h.engine.Prepare(ctx, uid, config); err != nil {
		return nil, err
	}
	committed := false
	defer func() {
		if committed {
			return
		}
		// Activation can outlive a disconnected caller; release the old config.
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if err := h.engine.Release(ctx, uid, config); err != nil {
			slog.Error("release failed huddle preparation", "uid", uid, "error", err)
		}
	}()
	sub, err := h.engine.Subscribe(ctx, uid, config)
	if err != nil {
		return nil, err
	}
	if _, err := h.store.Start(ctx, uid, config); err != nil {
		sub.Cancel()
		return nil, err
	}
	committed = true
	h.notifyChanged(uid)
	return sub, nil
}
