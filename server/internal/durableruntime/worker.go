package durable

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/dector/pwk/server/internal/durableruntime/internal/moe"
)

type listener struct {
	process *process // set only on activation-scoped listeners
	updates chan VersionedState
	done    chan struct{}
}
type huddleState struct {
	recordedReply uint64
	state         State
	revision      uint64
	listeners     map[*listener]bool
}

// Worker owns one lazy engine and multiplexes its huddles.
type Worker struct {
	mu                 sync.Mutex
	ctx                context.Context
	cancel             context.CancelFunc
	dataDir            string
	process            *process
	moe                *moe.Backend
	huddles            map[string]*huddleState
	next               uint64
	closed             bool
	closeDone          chan struct{}
	standalone         bool
	onRunError         func(context.Context, string, string, string) error
	onFinishedReply    func(context.Context, string, uint64) error
	resolveRecoverySet RecoveryResolver
	delegate           func(context.Context, string, string, string) DelegationResult
	createHandoff      func(context.Context, string, string, string) DelegationResult

	runStatusObserver     chan<- struct{}
	liveStateObservers    map[string]map[chan struct{}]struct{}
	queueObserver         *queueCountObserver
	deliveringQueueCounts bool
}

func newWorker(ctx context.Context, dataDir string, backend *moe.Backend, standalone bool) (*Worker, error) {
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	childCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w := &Worker{
		ctx: childCtx, cancel: cancel, dataDir: dataDir,
		standalone: standalone, closeDone: make(chan struct{}),
		moe: backend, huddles: make(map[string]*huddleState),
	}
	go func() {
		select {
		case <-ctx.Done():
		case <-childCtx.Done():
		}
		_ = w.Close()
	}()
	return w, nil
}

// ObserveFinishedReplies registers the server's persistence callback before use.
func (w *Worker) ObserveFinishedReplies(fn func(context.Context, string, uint64) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onFinishedReply = fn
}

// ObserveRunErrors registers the server's persistence callback before use.
func (w *Worker) ObserveRunErrors(fn func(context.Context, string, string, string) error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.onRunError = fn
}

// RecoveryRequest identifies the workspace and the batch requested by the engine.
type RecoveryRequest struct {
	WorkspaceKey string
	RouteIDs     []string
}

// RecoveryResolver supplies a config for each requested ID or returns an error.
type RecoveryResolver func(context.Context, RecoveryRequest) (map[string]Config, error)

// SetRecoveryResolver registers the config resolver for future activations.
// Each activation captures its resolver and uses the activation context, not the caller's.
func (w *Worker) SetRecoveryResolver(resolve RecoveryResolver) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.resolveRecoverySet = resolve
}

// ObserveRunStatuses signals when the running/failed huddle sets may have changed.
// A buffered channel lets the consumer coalesce changes and read the latest state.
func (w *Worker) ObserveRunStatuses(ch chan<- struct{}) func() {
	w.mu.Lock()
	w.runStatusObserver = ch
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.runStatusObserver == ch {
			w.runStatusObserver = nil
		}
	}
}

func (w *Worker) runStatusesChangedLocked() {
	select {
	case w.runStatusObserver <- struct{}{}:
	default:
	}
}

func runBadge(status string) string {
	if status == "running" || status == "failed" {
		return status
	}
	return ""
}

func (w *Worker) stateLocked(id string) *huddleState {
	s := w.huddles[id]
	if s == nil {
		s = &huddleState{state: State{Messages: []Message{}, Status: "idle"}, listeners: make(map[*listener]bool)}
		w.huddles[id] = s
	}
	return s
}
func (w *Worker) publishLocked(uid string, s *huddleState, state State) {
	if state.Messages == nil {
		state.Messages = []Message{}
	}
	if runBadge(s.state.Status) != runBadge(state.Status) {
		w.runStatusesChangedLocked()
	}
	s.state = state
	s.revision++
	w.liveStateChangedLocked(uid)
	update := VersionedState{Revision: s.revision, State: state}
	for l := range s.listeners {
		select {
		case l.updates <- update:
		default:
			// These are full replacement states, not patches. Keep only the
			// newest pending update instead of retaining many large transcripts.
			select {
			case <-l.updates:
			default:
			}
			l.updates <- update // The lock serializes publishers; only a reader can race.
		}
	}
}
func (w *Worker) Preview(ctx context.Context, cwd string) (Config, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return Config{}, err
	}
	r, err := w.call(ctx, p, command{Method: "preview", CWD: cwd})
	if err != nil {
		return Config{}, err
	}
	if r.Config == nil {
		return Config{}, &Error{"engine_error", "worker preview returned no config"}
	}
	return *r.Config, nil
}

// Prepare validates provider metadata without activating or persisting a huddle.
func (w *Worker) Prepare(ctx context.Context, id string, config Config) error {
	config.Tools = slices.Clone(config.Tools)
	config.Skills = slices.Clone(config.Skills)
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = w.call(ctx, p, command{Method: "prepare", HuddleID: id, Config: &config})
	return err
}

func (w *Worker) Subscribe(ctx context.Context, id string, config Config) (*Subscription, error) {
	p, _, err := w.activate(ctx, id, config)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.process != p {
		return nil, &Error{"worker_unavailable", "worker unavailable"}
	}
	return w.subscribeLocked(id, nil), nil
}

func (w *Worker) subscribeLocked(id string, p *process) *Subscription {
	s := w.stateLocked(id)
	l := &listener{process: p, updates: make(chan VersionedState, 1), done: make(chan struct{})}
	initial := VersionedState{Revision: s.revision, State: s.state}
	s.listeners[l] = true
	cancel := func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if s.listeners[l] {
			delete(s.listeners, l)
			close(l.done)
		}
	}
	return &Subscription{Snapshot: initial, Updates: l.updates, Done: l.done, Cancel: cancel}
}

func (w *Worker) Continue(ctx context.Context, id string, config Config, requestID, failureID string) (string, error) {
	p, _, err := w.activate(ctx, id, config)
	if err != nil {
		return "", err
	}
	r, err := w.call(ctx, p, command{Method: "continue", HuddleID: id, Config: &config, RequestID: requestID, FailureID: failureID})
	return r.SubmissionID, err
}

func (w *Worker) RunShell(ctx context.Context, id string, config Config, script string, private bool) (string, error) {
	p, _, err := w.activate(ctx, id, config)
	if err != nil {
		return "", err
	}
	r, err := w.call(ctx, p, command{Method: "shell", HuddleID: id, Config: &config, Content: script, Private: private})
	if err != nil {
		return "", err
	}
	if r.ShellResult == nil {
		return "", &Error{Code: "engine_error", Message: "worker did not return a shell result"}
	}
	return *r.ShellResult, nil
}

func (w *Worker) Interrupt(ctx context.Context, id string, config Config, requestID string) error {
	p, _, err := w.activate(ctx, id, config)
	if err != nil {
		return err
	}
	_, err = w.call(ctx, p, command{Method: "interrupt", HuddleID: id, Config: &config, RequestID: requestID})
	return err
}
func (w *Worker) ToolResult(ctx context.Context, id string, config Config, entryID string) (ToolResult, error) {
	if !ValidEntryID(entryID) {
		return ToolResult{}, &Error{Code: "not_found", Message: "tool result not found"}
	}
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return ToolResult{}, err
	}
	r, err := w.call(ctx, p, command{Method: "tool_result", HuddleID: id, Config: &config, EntryID: entryID})
	if err != nil {
		return ToolResult{}, err
	}
	if r.ToolResult == nil || r.ToolResult.EntryID != entryID || r.ToolResult.CallID == "" || r.ToolResult.Name == "" || r.ToolResult.Content == nil {
		return ToolResult{}, &Error{Code: "engine_error", Message: "worker returned an invalid tool result"}
	}
	for _, block := range r.ToolResult.Content {
		var content struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(block, &content); err != nil || content.Type == "" {
			return ToolResult{}, &Error{Code: "engine_error", Message: "worker returned an invalid tool result block"}
		}
	}
	return *r.ToolResult, nil
}

// Fork works against committed project history without activating either huddle.
func (w *Worker) Fork(ctx context.Context, source, destination string, config Config, entryID, role string) (string, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return "", err
	}
	r, err := w.call(ctx, p, command{Method: "fork", HuddleID: source, DestinationID: destination, Config: &config, EntryID: entryID, Role: role})
	if err != nil {
		return "", err
	}
	if r.ForkDraft == nil || (role == "user" && *r.ForkDraft == "") || (role == "assistant" && *r.ForkDraft != "") {
		return "", &Error{"engine_error", "worker returned an invalid fork draft"}
	}
	return *r.ForkDraft, nil
}

// LiveState returns a read-only snapshot without starting the worker or
// activating the huddle. It returns the zero state when the huddle is not live.
func (w *Worker) LiveState(id string) State {
	w.mu.Lock()
	defer w.mu.Unlock()
	// Published states are replaced, not edited in place.
	if p, s := w.process, w.huddles[id]; p != nil && (p.live[id] || p.active[id] != nil) && s != nil {
		return s.state
	}
	return State{}
}

// LiveRunStatuses snapshots published run statuses by conversation route ID
// without starting the worker or activating any conversations.
func (w *Worker) LiveRunStatuses() map[string]string {
	statuses := make(map[string]string)
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.process; p != nil && !w.closed {
		for id, s := range w.huddles {
			if s.revision != 0 && (p.live[id] || p.active[id] != nil) {
				statuses[id] = s.state.Status
			}
		}
	}
	return statuses
}
