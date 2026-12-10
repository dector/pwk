package pidur

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"
)

type command struct {
	ID              string              `json:"id"`
	Method          string              `json:"method"`
	HuddleID        string              `json:"huddleId"`
	CWD             string              `json:"cwd,omitempty"`
	Config          *Config             `json:"config,omitempty"`
	Content         string              `json:"content,omitempty"`
	RequestID       string              `json:"requestId,omitempty"`
	EntryID         string              `json:"entryId,omitempty"`
	Role            string              `json:"role,omitempty"`
	DestinationID   string              `json:"destinationId,omitempty"`
	Private         bool                `json:"private,omitempty"`
	ProjectUUID     string              `json:"projectUuid,omitempty"`
	QueueProjects   map[string][]string `json:"queueProjects,omitempty"`
	QueueOffset     *int                `json:"queueOffset,omitempty"`
	QueueItemID     string              `json:"queueItemId,omitempty"`
	QueueVersion    int                 `json:"queueVersion,omitempty"`
	QueueRecall     bool                `json:"queueRecall,omitempty"`
	QueueSend       bool                `json:"queueSend,omitempty"`
	RecoveryConfigs map[string]Config   `json:"recoveryConfigs,omitempty"`
	Delegation      *DelegationResult   `json:"delegation,omitempty"`
}
type reply struct {
	ID              string          `json:"id"`
	OK              bool            `json:"ok"`
	SubmissionID    string          `json:"submissionId"`
	Code            string          `json:"code"`
	Error           string          `json:"error"`
	Event           string          `json:"event"`
	HuddleID        string          `json:"huddleId"`
	State           State           `json:"state"`
	Config          *Config         `json:"config"`
	ToolResult      *ToolResult     `json:"toolResult"`
	HistoryPreview  *HistoryPreview `json:"historyPreview"`
	Queue           *QueueSummary   `json:"queue"`
	QueueCounts     map[string]int  `json:"queueCounts"`
	QueuePreviews   []QueuePreview  `json:"queuePreviews"`
	QueueItem       *QueueItem      `json:"queueItem"`
	ShellResult     *string         `json:"shellResult"`
	ForkDraft       *string         `json:"forkDraft"`
	RecoveryHuddles []string        `json:"recoveryHuddles"`
	ProjectUUID     string          `json:"projectUuid"`
	InvocationID    string          `json:"invocationId"`
	DelegationID    string          `json:"delegationId"`
	Prompt          string          `json:"prompt"`
}
type process struct {
	cmd         *exec.Cmd
	input       io.WriteCloser
	writes      chan []byte
	done        chan struct{}
	pending     map[string]chan reply
	active      map[string]*activation
	delegations map[string]context.CancelFunc
	live        map[string]bool // Includes huddles recovered by project-wide scheduling.
}
type activation struct {
	done      chan struct{}
	err       error
	config    Config
	releasing chan struct{}
}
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

// Worker owns one lazy, multiplexed Bun child. All locks protect memory only.
type Worker struct {
	mu                 sync.Mutex
	ctx                context.Context
	cancel             context.CancelFunc
	path, dataDir      string
	process            *process
	huddles            map[string]*huddleState
	next               uint64
	closed             bool
	onFinishedReply    func(context.Context, string, uint64) error
	loadRecoveryConfig func(context.Context, string, string) (Config, error)
	delegate           func(context.Context, string, string, string) DelegationResult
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
			if info, err := os.Stat(filepath.Dir(candidate)); err == nil && info.IsDir() {
				path = candidate
				break
			}
		}
		// Discovery may precede worker installation; startup stays lazy.
		if path == "" {
			path = filepath.Join(cwd, "worker", "index.ts")
		}
	}
	var err error
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if dataDir == "" {
		dataDir = ".pwk/engine"
	}
	dataDir, err = filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	childCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w := &Worker{ctx: childCtx, cancel: cancel, path: path, dataDir: dataDir, huddles: make(map[string]*huddleState)}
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

// LoadProjectRecoveryConfig registers the server's authoritative config lookup
// before use. The worker asks only for other huddles with unfinished work.
func (w *Worker) LoadProjectRecoveryConfig(fn func(context.Context, string, string) (Config, error)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.loadRecoveryConfig = fn
}

// Called with mu held; exec.Start does no protocol or network IO.
func (w *Worker) startLocked() (*process, error) {
	if w.closed || w.ctx.Err() != nil {
		return nil, errors.New("engine is closed")
	}
	if w.process != nil {
		select {
		case <-w.process.done:
			return nil, &Error{"worker_unavailable", "worker is restarting"}
		default:
			return w.process, nil
		}
	}
	cmd := exec.CommandContext(w.ctx, "bun", "run", w.path)
	cmd.Dir = filepath.Dir(w.path)
	cmd.Env = append(os.Environ(), "ENGINE_DATA_DIR="+w.dataDir)
	cmd.Stderr = os.Stderr
	cmd.WaitDelay = 2 * time.Second
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, err
	}
	p := &process{cmd: cmd, input: input, writes: make(chan []byte, 128), done: make(chan struct{}), pending: make(map[string]chan reply), delegations: make(map[string]context.CancelFunc), active: make(map[string]*activation), live: make(map[string]bool)}
	w.process = p
	go w.writeLoop(p)
	go func() {
		scanner := bufio.NewScanner(output)
		scanner.Buffer(make([]byte, 64<<10), 16<<20)
		for scanner.Scan() {
			var r reply
			if err := json.Unmarshal(scanner.Bytes(), &r); err != nil {
				w.fail(p, fmt.Errorf("invalid worker response: %w", err))
				break
			}
			w.receive(p, r)
		}
		if err := scanner.Err(); err != nil {
			w.fail(p, err)
		} else {
			w.fail(p, errors.New("worker exited"))
		}
		_ = cmd.Wait()
		w.mu.Lock()
		if w.process == p {
			w.process = nil
		}
		w.mu.Unlock()
	}()
	return p, nil
}
func (w *Worker) writeLoop(p *process) {
	for {
		select {
		case <-p.done:
			return
		case data := <-p.writes:
			if _, err := p.input.Write(data); err != nil {
				w.fail(p, err)
				return
			}
		}
	}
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
func (w *Worker) receive(p *process, r reply) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.process != p {
		return
	}
	select {
	case <-p.done:
		return
	default:
	}
	if r.Event == "delegate" {
		w.beginDelegation(p, r)
		return
	}
	if r.Event == "cancel_delegation" {
		if cancel := p.delegations[r.InvocationID]; cancel != nil {
			cancel()
		}
		return
	}
	if r.Event == "state" {
		if r.HuddleID != "" {
			if r.ProjectUUID != "" {
				p.live[r.HuddleID] = true
			}
			s := w.stateLocked(r.HuddleID)
			if id, record := r.State.FinishedReplyID, w.onFinishedReply; id > s.recordedReply && record != nil {
				// Store the committed reply before any viewer can acknowledge it.
				// The worker reader is ordered; do not hold its memory lock over SQL.
				w.mu.Unlock()
				ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
				err := record(ctx, r.HuddleID, id)
				cancel()
				w.mu.Lock()
				if err != nil {
					slog.Error("record finished huddle reply", "huddle", r.HuddleID, "error", err)
				} else {
					s.recordedReply = max(s.recordedReply, id)
				}
				select {
				case <-p.done:
					return
				default:
				}
			}
			w.publishLocked(s, r.State)
		}
		return
	}
	if ch := p.pending[r.ID]; ch != nil {
		delete(p.pending, r.ID)
		ch <- r
	}
}
func (w *Worker) fail(p *process, err error) {
	w.mu.Lock()
	if w.process != p {
		w.mu.Unlock()
		return
	}
	select {
	case <-p.done:
		w.mu.Unlock()
		return
	default:
	}
	// Keep the process slot until Wait reaps the child. Never overlap writers
	// with a new worker while the old process is still exiting.
	close(p.done)
	for _, cancel := range p.delegations {
		cancel()
	}
	for _, ch := range p.pending {
		ch <- reply{Code: "worker_unavailable", Error: err.Error()}
	}
	p.pending = make(map[string]chan reply)
	for id, s := range w.huddles {
		if !p.live[id] && p.active[id] == nil {
			continue
		}
		state := s.state
		state.Status = "failed"
		state.Error = "worker unavailable"
		w.publishLocked(s, state)
	}
	w.mu.Unlock()
	_ = p.input.Close()
	_ = p.cmd.Process.Kill()
}
func (w *Worker) call(ctx context.Context, p *process, c command) (reply, error) {
	w.mu.Lock()
	if w.process != p {
		w.mu.Unlock()
		return reply{}, &Error{"worker_unavailable", "worker unavailable"}
	}
	select {
	case <-p.done:
		w.mu.Unlock()
		return reply{}, &Error{"worker_unavailable", "worker unavailable"}
	default:
	}
	w.next++
	c.ID = strconv.FormatUint(w.next, 10)
	ch := make(chan reply, 1)
	p.pending[c.ID] = ch
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(p.pending, c.ID); w.mu.Unlock() }()
	data, err := json.Marshal(c)
	if err != nil {
		return reply{}, err
	}
	if len(data) > 8<<20 {
		return reply{}, &Error{"configuration", "worker command exceeds the 8 MiB protocol limit"}
	}
	data = append(data, '\n')
	select {
	case p.writes <- data:
	case <-p.done:
		return reply{}, &Error{"worker_unavailable", "worker unavailable"}
	case <-ctx.Done():
		return reply{}, ctx.Err()
	}
	select {
	case r := <-ch:
		if !r.OK {
			code := r.Code
			if code == "" {
				code = "engine_error"
			}
			return r, &Error{code, r.Error}
		}
		return r, nil
	case <-ctx.Done():
		return reply{}, ctx.Err()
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

func sameConfig(a, b Config) bool {
	return a.Provider == b.Provider && a.Model == b.Model && a.BaseURL == b.BaseURL &&
		a.CWD == b.CWD && a.ProjectName == b.ProjectName && a.ProjectUUID == b.ProjectUUID && a.Mode == b.Mode && a.SystemPrompt == b.SystemPrompt && a.ThinkingLevel == b.ThinkingLevel &&
		slices.Equal(a.Tools, b.Tools) && slices.Equal(a.Skills, b.Skills)
}

func (w *Worker) activate(ctx context.Context, id string, config Config) (*process, error) {
	for {
		p, releasing, err := w.beginActivation(ctx, id, config)
		if releasing == nil {
			return p, err
		}
		select {
		case <-releasing:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (w *Worker) activateWorker(ctx context.Context, p *process, id string, config Config, load func(context.Context, string, string) (Config, error)) error {
	c := command{Method: "activate", HuddleID: id, Config: &config}
	r, err := w.call(ctx, p, c)
	if err != nil || len(r.RecoveryHuddles) == 0 {
		return err
	}
	if load == nil {
		return &Error{"configuration", "project recovery requires saved huddle configs"}
	}
	c.RecoveryConfigs = make(map[string]Config, len(r.RecoveryHuddles))
	for _, uid := range r.RecoveryHuddles {
		loadCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		saved, err := load(loadCtx, config.ProjectUUID, uid)
		cancel()
		if err != nil {
			slog.Error("load project recovery config", "uid", uid, "error", err)
			return &Error{"configuration", "could not load saved configuration for project recovery"}
		}
		c.RecoveryConfigs[uid] = saved
	}
	r, err = w.call(ctx, p, c)
	if err == nil && len(r.RecoveryHuddles) != 0 {
		return &Error{"configuration", "project recovery configuration is incomplete"}
	}
	return err
}

func (w *Worker) beginActivation(ctx context.Context, id string, config Config) (*process, <-chan struct{}, error) {
	// Own the slices across the asynchronous activation.
	config.Tools = slices.Clone(config.Tools)
	config.Skills = slices.Clone(config.Skills)
	w.mu.Lock()
	p, err := w.startLocked()
	if err != nil {
		w.mu.Unlock()
		return nil, nil, err
	}
	a := p.active[id]
	if a != nil && a.releasing != nil {
		done := a.releasing
		w.mu.Unlock()
		return nil, done, nil
	}
	if a != nil && !sameConfig(a.config, config) {
		w.mu.Unlock()
		return nil, nil, &Error{"configuration", "huddle config differs from active config"}
	}
	if a == nil {
		a = &activation{done: make(chan struct{}), config: config}
		p.active[id] = a
		load := w.loadRecoveryConfig
		go func() {
			activationCtx := w.ctx
			if config.ProjectUUID == "" {
				var cancel context.CancelFunc
				activationCtx, cancel = context.WithTimeout(w.ctx, 60*time.Second)
				defer cancel()
			}
			err := w.activateWorker(activationCtx, p, id, config, load)
			if err != nil && activationCtx.Err() != nil {
				// The worker may finish opening the root after the call expires.
				// Discard the process rather than forgetting a still-live huddle.
				w.fail(p, err)
			}
			w.mu.Lock()
			a.err = err
			if err != nil && p.active[id] == a {
				delete(p.active, id)
			}
			close(a.done)
			w.mu.Unlock()
		}()
	}
	w.mu.Unlock()
	select {
	case <-a.done:
		return p, nil, a.err
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// Release discards an idle initialized huddle, preserving its durable history.
// Activation outlives Subscribe cancellation, so wait for it before releasing.
func (w *Worker) Release(ctx context.Context, id string, config Config) error {
	config.Tools = slices.Clone(config.Tools)
	config.Skills = slices.Clone(config.Skills)
	w.mu.Lock()
	p := w.process
	if p == nil {
		w.mu.Unlock()
		return nil
	}
	a := p.active[id]
	if a == nil && !p.live[id] {
		w.mu.Unlock()
		return nil
	}
	recovered := a == nil
	if recovered {
		// The worker will check config for a huddle recovered before Go subscribed.
		a = &activation{done: make(chan struct{}), config: config}
		close(a.done)
		p.active[id] = a
	} else if !sameConfig(a.config, config) {
		w.mu.Unlock()
		return &Error{"configuration", "huddle config differs from active config"}
	} else if a.releasing != nil {
		w.mu.Unlock()
		return &Error{"busy", "huddle release is in progress"}
	}
	releasing := make(chan struct{})
	a.releasing = releasing
	w.mu.Unlock()
	// Finish activation and the cache transition even if the caller stops
	// waiting. A release must not restart the worker and abort other huddles.
	result := make(chan error, 1)
	go func() {
		<-a.done
		var err error
		if a.err == nil {
			_, err = w.call(w.ctx, p, command{Method: "release", HuddleID: id, Config: &config})
		}
		w.mu.Lock()
		if p.active[id] == a && (err == nil || recovered) {
			delete(p.active, id)
			if err == nil {
				delete(p.live, id)
			}
		}
		a.releasing = nil
		close(releasing)
		w.mu.Unlock()
		result <- err
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Configure activates the stored configuration before atomically applying runtime settings.
func (w *Worker) Configure(ctx context.Context, id string, oldConfig, newConfig Config) error {
	p, err := w.activate(ctx, id, oldConfig)
	if err != nil {
		return err
	}
	newConfig.Tools = slices.Clone(newConfig.Tools)
	newConfig.Skills = slices.Clone(newConfig.Skills)
	_, err = w.call(ctx, p, command{Method: "configure", HuddleID: id, Config: &newConfig})
	if err != nil {
		// Cancellation may race a committed worker reply. Restart so activation
		// reconciles durable agent settings with the authoritative huddle store.
		if ctx.Err() != nil {
			w.fail(p, err)
		}
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.process != p {
		return &Error{"worker_unavailable", "worker unavailable"}
	}
	if a := p.active[id]; a != nil {
		a.config = newConfig
	}
	return nil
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
func (w *Worker) Submit(ctx context.Context, id string, config Config, requestID, content string) (string, error) {
	return w.submit(ctx, id, config, requestID, content, "submit")
}

func (w *Worker) Steer(ctx context.Context, id string, config Config, requestID, content string) (string, error) {
	return w.submit(ctx, id, config, requestID, content, "steer")
}

func (w *Worker) submit(ctx context.Context, id string, config Config, requestID, content, method string) (string, error) {
	p, err := w.activate(ctx, id, config)
	if err != nil {
		return "", err
	}
	r, err := w.call(ctx, p, command{Method: method, HuddleID: id, Config: &config, RequestID: requestID, Content: content})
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

type QueueSummary struct {
	Count       int  `json:"count"`
	AutoAdvance bool `json:"autoAdvance"`
}

type QueuePreview struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
	Preview string `json:"preview"`
}

type QueueItem struct {
	Version int    `json:"version"`
	Content string `json:"content"`
}

// QueueCounts reads persisted counts without activating the huddles.
func (w *Worker) QueueCounts(ctx context.Context, projects map[string][]string) (map[string]int, error) {
	if len(projects) == 0 {
		return map[string]int{}, nil
	}
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return nil, err
	}
	r, err := w.call(ctx, p, command{Method: "queue_counts", QueueProjects: projects})
	if err != nil {
		return nil, err
	}
	if r.QueueCounts == nil {
		return nil, &Error{"engine_error", "worker returned no queue counts"}
	}
	return r.QueueCounts, nil
}

// PromptQueue reads the summary or appends a prompt without submitting it to the agent.
func (w *Worker) PromptQueue(ctx context.Context, id, projectUUID, requestID, content string) (QueueSummary, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, ProjectUUID: projectUUID, RequestID: requestID, Content: content})
	if err != nil {
		return QueueSummary{}, err
	}
	if r.Queue == nil || r.Queue.Count < 0 {
		return QueueSummary{}, &Error{"engine_error", "worker returned an invalid queue summary"}
	}
	return *r.Queue, nil
}

func (w *Worker) QueuePreviews(ctx context.Context, id, projectUUID string, offset int) ([]QueuePreview, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, ProjectUUID: projectUUID, QueueOffset: &offset})
	if err != nil {
		return nil, err
	}
	if r.QueuePreviews == nil || len(r.QueuePreviews) > 10 {
		return nil, &Error{"engine_error", "worker returned invalid queue previews"}
	}
	return r.QueuePreviews, nil
}

func (w *Worker) QueueItem(ctx context.Context, id, projectUUID, itemID string) (QueueItem, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, ProjectUUID: projectUUID, QueueItemID: itemID})
	if err != nil {
		return QueueItem{}, err
	}
	if r.QueueItem == nil || r.QueueItem.Version < 1 {
		return QueueItem{}, &Error{"engine_error", "worker returned an invalid queued prompt"}
	}
	return *r.QueueItem, nil
}

func (w *Worker) ChangeQueueItem(ctx context.Context, id, projectUUID, itemID string, version int, content string, send bool) (QueueSummary, string, error) {
	r, err := w.promptQueue(ctx, command{
		HuddleID: id, ProjectUUID: projectUUID, QueueItemID: itemID, QueueVersion: version, Content: content, QueueSend: send,
	})
	if err != nil {
		return QueueSummary{}, "", err
	}
	if r.Queue == nil || r.Queue.Count < 0 || send && r.SubmissionID == "" {
		return QueueSummary{}, "", &Error{"engine_error", "worker returned an invalid queue result"}
	}
	return *r.Queue, r.SubmissionID, nil
}

func (w *Worker) RecallQueueItem(ctx context.Context, id, projectUUID, itemID string, version int, requestID string) (QueueSummary, error) {
	r, err := w.promptQueue(ctx, command{
		HuddleID: id, ProjectUUID: projectUUID, QueueItemID: itemID, QueueVersion: version, QueueRecall: true, RequestID: requestID,
	})
	if err != nil {
		return QueueSummary{}, err
	}
	if r.Queue == nil || r.Queue.Count < 0 {
		return QueueSummary{}, &Error{"engine_error", "worker returned an invalid queue result"}
	}
	return *r.Queue, nil
}

func (w *Worker) promptQueue(ctx context.Context, cmd command) (reply, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return reply{}, err
	}
	cmd.Method = "prompt_queue"
	return w.call(ctx, p, cmd)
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

func (w *Worker) HistoryPreviewForProject(ctx context.Context, id, projectUUID string) (HistoryPreview, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return HistoryPreview{}, err
	}
	r, err := w.call(ctx, p, command{Method: "history_preview", HuddleID: id, ProjectUUID: projectUUID})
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

func (w *Worker) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	p := w.process
	for _, s := range w.huddles {
		for l := range s.listeners {
			close(l.done)
			delete(s.listeners, l)
		}
	}
	w.mu.Unlock()
	// EOF lets the worker dispose huddles before the context kills it.
	if p != nil {
		_ = p.input.Close()
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			w.fail(p, errors.New("engine shutdown"))
		}
	}
	w.cancel()
	return nil
}
