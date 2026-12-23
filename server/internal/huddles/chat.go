package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

type Chat struct {
	bootID         string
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
	titleCtx       context.Context
	cancelTitles   context.CancelFunc

	admissionMu sync.Mutex
	draining    bool
	inFlight    map[string]int
}

func RegisterChat(mux *http.ServeMux, store *Store, e Engine) *Chat {
	h := &Chat{store: store, engine: e, connections: make(map[uint64]context.CancelFunc), watchers: make(map[string]map[chan struct{}]bool), viewers: make(map[string]map[uint64]func(any)), preparing: make(map[string]bool), workers: make(map[string]*workerRun)}
	if bootID, err := os.ReadFile("/proc/sys/kernel/random/boot_id"); err == nil {
		h.bootID = strings.TrimSpace(string(bootID))
	}
	store.toolSubmitReceipt = policyOperations(e).ToolSubmitReceipt
	h.titleCtx, h.cancelTitles = context.WithCancel(context.Background())
	mux.HandleFunc("GET /huddles/{uid}/connect", h.connect)
	return h
}

// BeginDrain stops admitting chat work without disconnecting viewers.
func (h *Chat) BeginDrain() {
	h.admissionMu.Lock()
	defer h.admissionMu.Unlock()
	h.draining = true
}

// ActiveHuddleCount includes work already admitted but not yet reflected in
// engine state, such as a shell command or a manual worker still starting.
func (h *Chat) ActiveHuddleCount() int {
	h.admissionMu.Lock()
	defer h.admissionMu.Unlock()
	count := len(h.inFlight)
	for uid, status := range h.engine.LiveRunStatuses() {
		if status == "running" && h.inFlight[uid] == 0 {
			count++
		}
	}
	if e := h.store.ufo; e != nil {
		e.mu.Lock()
		for uid := range e.runs {
			if h.inFlight[uid] == 0 {
				count++
			}
		}
		e.mu.Unlock()
	}
	return count
}

func (h *Chat) admitWork(uid string) (done func()) {
	h.admissionMu.Lock()
	defer h.admissionMu.Unlock()
	if h.draining {
		return nil
	}
	if h.inFlight == nil {
		h.inFlight = make(map[string]int)
	}
	h.inFlight[uid]++
	return func() {
		h.admissionMu.Lock()
		defer h.admissionMu.Unlock()
		if h.inFlight[uid] == 1 {
			delete(h.inFlight, uid)
		} else {
			h.inFlight[uid]--
		}
	}
}

func (h *Chat) Close() {
	h.BeginDrain()
	if h.cancelTitles != nil {
		h.cancelTitles()
	}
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
func (h *Chat) RecordFinishedReply(ctx context.Context, uid string, id uint64) (bool, error) {
	changed, err := h.store.RecordFinishedReply(ctx, uid, id)
	if changed {
		h.notifyChanged(uid)
	}
	return changed, err
}

func (h *Chat) markReplySeen(ctx context.Context, uid string, id uint64) error {
	changed, err := h.store.MarkReplySeen(ctx, uid, id)
	if changed {
		h.notifyChanged(uid)
	}
	return err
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

type huddleFrame struct {
	Type              string          `json:"type"`
	Huddle            Huddle          `json:"huddle"`
	Preset            string          `json:"preset,omitempty"`
	Startup           *startupPreview `json:"startup,omitempty"`
	SkillMenu         *skillMenu      `json:"skillMenu,omitempty"`
	Commands          []helpCommand   `json:"commands,omitempty"`
	ToolChangesOnSend bool            `json:"toolChangesOnSend,omitempty"`
	Spanish           *bool           `json:"spanish,omitempty"`
}

func (h *Chat) configuredHuddle(ctx context.Context, uid string) (Huddle, error) {
	s, err := h.store.Get(ctx, uid)
	if err != nil {
		return s, err
	}
	if s.Config != nil {
		err = h.store.resolveToolSend(ctx, uid, s.Config)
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
	// Keep the server's own boot ID private. Missing IDs never match.
	if h.sameBoot(r) {
		w.Header().Set("PWK-Same-Boot", "true")
	}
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
	var readOnly atomic.Bool
	go h.readCommands(ctx, cancel, conn, uid, peek, &readOnly, send)
	var sub *durable.Subscription
	defer func() {
		if sub != nil {
			sub.Cancel()
		}
	}()
	// Queue data travels with the latest worker state, even if intermediate
	// updates were coalesced. Keep the existing queue event for clients.
	var lastQueue *pwkpolicy.QueueSummary
	sendQueue := func(summary *pwkpolicy.QueueSummary) {
		if summary != nil && (lastQueue == nil || *lastQueue != *summary) {
			send(projectQueue(*summary))
			lastQueue = summary
		}
	}
	// Only started huddles subscribe: subscribing activates the durable conversation.
	refresh := func() error {
		if sub == nil {
			done := h.admitWork(uid)
			if done == nil {
				return nil // A refresh must not activate a huddle during shutdown.
			}
			defer done()
		}
		callCtx, stop := context.WithTimeout(ctx, 60*time.Second)
		defer stop()
		unlock, err := h.store.lockHuddle(callCtx, uid)
		if err != nil {
			return err
		}
		huddle, err := h.configuredHuddle(callCtx, uid)
		var snapshot *durable.VersionedState
		if err == nil && huddle.Lifecycle == "created" {
			snapshot = &durable.VersionedState{State: durable.State{Status: "created"}}
		} else if err == nil && sub == nil {
			// Resume may initialize a worker; publish while holding admission.
			func() {
				defer h.prepareActivity(uid)()
				if usesUFO(huddle.Config) {
					sub, err = h.store.ufo.subscribe(callCtx, uid, huddle.Config)
				} else {
					sub, err = h.engine.Subscribe(callCtx, uid, *huddle.Config)
				}
			}()
			if err == nil {
				initial := sub.Snapshot
				snapshot = &initial
				sub.Snapshot = durable.VersionedState{}
			}
		}
		var engineErr *durable.Error
		unavailable := sub == nil && huddle.Config != nil && errors.As(err, &engineErr) && engineErr.Code == "model_unavailable"
		readOnly.Store(unavailable)
		unlock()
		if err != nil && !unavailable {
			return err
		}
		// Recheck warnings on open without replacing the saved project label.
		_, huddle.ProjectWarning = huddleProject(huddle.CWD)
		frame := huddleFrame{Type: "huddle", Huddle: huddle, Preset: previewPreset(huddle)}
		if !peek {
			frame.Commands = huddleCommands(huddle)
			policy := policyOperations(h.engine)
			frame.ToolChangesOnSend = !usesUFO(huddle.Config) && policy.SubmitWithTools != nil && policy.ToolSubmitReceipt != nil
			if frame.ToolChangesOnSend {
				enabled := spanishEnabled(huddle.Config.SystemPrompt)
				frame.Spanish = &enabled
			}
		}
		var catalog skillCatalog
		var skillErr error
		if huddle.Config.Mode == "normal" && (!peek || huddle.Lifecycle == "created") {
			catalog, skillErr = loadSkillCatalog()
			if !peek && frame.ToolChangesOnSend {
				names := catalog.names()
				slices.Sort(names)
				frame.SkillMenu = &skillMenu{Path: userSkillsPath, Names: names, Unavailable: skillErr != nil}
			}
		}
		if huddle.Lifecycle == "created" {
			frame.Startup = previewStartup(*huddle.Config, catalog, skillErr)
		}
		send(frame)
		if unavailable {
			send(modelUnavailableSnapshot(callCtx, h.engine, huddle))
			return nil
		}
		if snapshot != nil {
			policy := durable.PWKState(snapshot.State)
			if huddle.Lifecycle == "created" {
				// Clients can select a mode before the first send.
				policy.Tone = "raw"
			}
			sendQueue(policy.Queue)
			frame := projectChatState("snapshot", *snapshot, policy)
			if id := snapshot.State.FinishedReplyID; !peek && id != 0 {
				if err := sendSync(frame); err != nil {
					return err
				}
				// The snapshot was sent even if the viewer disconnects immediately.
				seenCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
				defer cancel()
				return h.markReplySeen(seenCtx, uid, id)
			}
			send(frame)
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
		var updates <-chan durable.VersionedState
		var done <-chan struct{}
		if sub != nil {
			updates, done = sub.Updates, sub.Done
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
		case update := <-updates:
			policy := durable.PWKState(update.State)
			sendQueue(policy.Queue)
			send(projectChatState("update", update, policy))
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

func (h *Chat) submitInput(ctx context.Context, uid string, config durable.Config, draft durable.InputDraft) (durable.SubmissionID, error) {
	conversation, err := h.engine.OpenConversation(ctx, uid, config)
	if err != nil {
		return "", err
	}
	submission, err := conversation.Submit(ctx, draft)
	return submission.ID(), err
}

// The caller holds admission for uid and owns the returned subscription.
func (h *Chat) startHuddle(ctx context.Context, uid string, config durable.Config) (*durable.Subscription, error) {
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
