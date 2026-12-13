package pidur

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

type listener struct {
	frames chan Frame
	done   chan struct{}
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
	path, dataDir      string
	embeddedWorker     []byte
	runtimeRoot        string
	runtimeDir         string
	process            *process
	moe                *moeBackend
	huddles            map[string]*huddleState
	next               uint64
	closed             bool
	onRunError         func(context.Context, string, string, string) error
	onFinishedReply    func(context.Context, string, uint64) error
	loadRecoveryConfig func(context.Context, string, string) (Config, error)
	delegate           func(context.Context, string, string, string) DelegationResult

	queueObserver         *queueCountObserver
	deliveringQueueCounts bool
}

func NewWorker(ctx context.Context, path, dataDir string) (*Worker, error) {
	if path == "" {
		var candidates []string
		cwd, _ := os.Getwd()
		for dir := cwd; dir != ""; dir = filepath.Dir(dir) {
			candidates = append(candidates, filepath.Join(dir, "worker", "index.ts"))
			if filepath.Dir(dir) == dir {
				break
			}
		}
		if exe, err := os.Executable(); err == nil {
			dir := filepath.Dir(exe)
			candidates = append(candidates, filepath.Join(dir, "worker", "index.ts"), filepath.Join(dir, "..", "worker", "index.ts"))
		}
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && info.Mode().IsRegular() {
				path = candidate
				break
			}
		}
		// Discovery may precede worker installation; startup stays lazy.
		if path == "" {
			path = filepath.Join(cwd, "worker", "index.ts")
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return newWorker(ctx, path, dataDir, nil, "")
}

// NewEmbeddedWorker launches a bundled worker executable without looking up Bun.
// The executable must remain unchanged for the lifetime of the Worker.
// An empty runtimeRoot uses the system temporary directory.
func NewEmbeddedWorker(ctx context.Context, executable []byte, dataDir, runtimeRoot string) (*Worker, error) {
	if len(executable) == 0 {
		return nil, errors.New("embedded worker executable is empty")
	}
	if runtimeRoot == "" {
		runtimeRoot = os.TempDir()
	}
	runtimeRoot, err := filepath.Abs(runtimeRoot)
	if err != nil {
		return nil, err
	}
	return newWorker(ctx, "", dataDir, executable, runtimeRoot)
}

func newWorker(ctx context.Context, path, dataDir string, executable []byte, runtimeRoot string) (*Worker, error) {
	if dataDir == "" {
		dataDir = ".pwk/engine"
	}
	dataDir, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	childCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w := &Worker{
		ctx: childCtx, cancel: cancel, path: path, dataDir: dataDir,
		embeddedWorker: executable, runtimeRoot: runtimeRoot, huddles: make(map[string]*huddleState),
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

// LoadProjectRecoveryConfig registers the server's authoritative config lookup
// before use. The worker asks only for other huddles with unfinished work.
func (w *Worker) LoadProjectRecoveryConfig(fn func(context.Context, string, string) (Config, error)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.loadRecoveryConfig = fn
}

func (w *Worker) stateLocked(id string) *huddleState {
	s := w.huddles[id]
	if s == nil {
		s = &huddleState{state: State{Messages: []Message{}, Status: "idle"}, listeners: make(map[*listener]bool)}
		w.huddles[id] = s
	}
	return s
}
func (w *Worker) publishLocked(s *huddleState, state State) {
	if state.Messages == nil {
		state.Messages = []Message{}
	}
	s.state = state
	s.revision++
	f := Frame{Type: "update", Revision: s.revision, State: state}
	for l := range s.listeners {
		select {
		case l.frames <- f:
		default:
			// These are full replacement states, not patches. Keep only the
			// newest pending update instead of retaining many large transcripts.
			select {
			case <-l.frames:
			default:
			}
			l.frames <- f // The lock serializes publishers; only a reader can race.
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
	p, err := w.activate(ctx, id, config)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.process != p {
		return nil, &Error{"worker_unavailable", "worker unavailable"}
	}
	s := w.stateLocked(id)
	l := &listener{frames: make(chan Frame, 1), done: make(chan struct{})}
	initial := Frame{Type: "snapshot", Revision: s.revision, State: s.state}
	s.listeners[l] = true
	cancel := func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if s.listeners[l] {
			delete(s.listeners, l)
			close(l.done)
		}
	}
	return &Subscription{Snapshot: initial, Frames: l.frames, Done: l.done, Cancel: cancel}, nil
}
func (w *Worker) Submit(ctx context.Context, id string, config Config, requestID, content string, tone Tone) (SubmissionReceipt, error) {
	return w.submit(ctx, id, config, requestID, content, "submit", tone)
}

func (w *Worker) Steer(ctx context.Context, id string, config Config, requestID, content string) (string, error) {
	r, err := w.submit(ctx, id, config, requestID, content, "steer", "")
	return r.ID, err
}

func (w *Worker) submit(ctx context.Context, id string, config Config, requestID, content, method string, tone Tone) (SubmissionReceipt, error) {
	p, err := w.activate(ctx, id, config)
	if err != nil {
		return SubmissionReceipt{}, err
	}
	r, err := w.call(ctx, p, command{Method: method, HuddleID: id, Config: &config, RequestID: requestID, Content: content, Tone: tone})
	return SubmissionReceipt{ID: r.SubmissionID, Tone: r.Tone}, err
}
func (w *Worker) Continue(ctx context.Context, id string, config Config, requestID, failureID string) (string, error) {
	p, err := w.activate(ctx, id, config)
	if err != nil {
		return "", err
	}
	r, err := w.call(ctx, p, command{Method: "continue", HuddleID: id, Config: &config, RequestID: requestID, FailureID: failureID})
	return r.SubmissionID, err
}

func (w *Worker) RunShell(ctx context.Context, id string, config Config, script string, private bool) (string, error) {
	p, err := w.activate(ctx, id, config)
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
	p, err := w.activate(ctx, id, config)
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

// HistoryPreview does not activate a huddle: browsing must not resume work.
func (w *Worker) HistoryPreview(ctx context.Context, id string) (HistoryPreview, error) {
	return w.HistoryPreviewForProject(ctx, id, "")
}

func (w *Worker) HistoryPreviewForProject(ctx context.Context, id, workspaceKey string) (HistoryPreview, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return HistoryPreview{}, err
	}
	r, err := w.call(ctx, p, command{Method: "history_preview", HuddleID: id, WorkspaceKey: workspaceKey})
	if err != nil {
		return HistoryPreview{}, err
	}
	if r.HistoryPreview == nil {
		return HistoryPreview{}, &Error{"engine_error", "worker returned no history preview"}
	}
	return w.historyWithLiveActivity(id, *r.HistoryPreview), nil
}

func (w *Worker) WorkingHuddles() []string {
	return w.HuddleActivity().Working
}

// HuddleActivity reads live run states without activating any huddles.
func (w *Worker) HuddleActivity() HuddleActivity {
	activity := HuddleActivity{Working: []string{}, Failed: []string{}}
	w.mu.Lock()
	if p := w.process; p != nil && !w.closed {
		for id, s := range w.huddles {
			if p.live[id] || p.active[id] != nil {
				switch s.state.Status {
				case "running":
					activity.Working = append(activity.Working, id)
				case "failed":
					activity.Failed = append(activity.Failed, id)
				}
			}
		}
	}
	w.mu.Unlock()
	slices.Sort(activity.Working)
	slices.Sort(activity.Failed)
	return activity
}
