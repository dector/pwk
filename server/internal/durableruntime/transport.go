package durable

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/dector/pwk/server/internal/durableruntime/internal/moe"
	"github.com/dector/pwk/server/internal/pwkhistory"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

type skillPrompt struct {
	Skills       []string `json:"skills"`
	SystemPrompt string   `json:"system_prompt"`
}

type command struct {
	Standalone bool            `json:"standalone,omitempty"`
	Method     string          `json:"method"`
	HuddleID   string          `json:"huddleId"`
	CWD        string          `json:"cwd,omitempty"`
	Config     *Config         `json:"config,omitempty"`
	Content    string          `json:"content,omitempty"`
	InputDraft *wireInputDraft `json:"inputDraft,omitempty"`
	NextTools  *[]string       `json:"nextTools,omitempty"`
	NextSkills *skillPrompt    `json:"nextSkills,omitempty"`
	*pwkpolicy.ToneTransition
	conversationIdentity
	RequestID       string              `json:"requestId,omitempty"`
	FailureID       string              `json:"failureId,omitempty"`
	EntryID         string              `json:"entryId,omitempty"`
	Role            string              `json:"role,omitempty"`
	DestinationID   string              `json:"destinationId,omitempty"`
	Private         bool                `json:"private,omitempty"`
	EntryScan       *entryScan          `json:"entryScan,omitempty"`
	WorkspaceKey    string              `json:"workspaceKey,omitempty"`
	QueueProjects   map[string][]string `json:"queueProjects,omitempty"`
	QueueOffset     *int                `json:"queueOffset,omitempty"`
	QueueItemID     string              `json:"queueItemId,omitempty"`
	QueueVersion    int                 `json:"queueVersion,omitempty"`
	QueueRecall     bool                `json:"queueRecall,omitempty"`
	QueueAutoSend   bool                `json:"queueAutoSend,omitempty"`
	QueueSend       bool                `json:"queueSend,omitempty"`
	RecoveryConfigs map[string]Config   `json:"recoveryConfigs,omitempty"`
	Delegation      *DelegationResult   `json:"delegation,omitempty"`
}
type reply struct {
	OK bool `json:"ok"`
	conversationIdentity
	SubmissionID    string                   `json:"submissionId"`
	Tone            pwkpolicy.Tone           `json:"tone"`
	Code            string                   `json:"code"`
	Error           string                   `json:"error"`
	FailureID       string                   `json:"failureId"`
	Event           string                   `json:"event"`
	HuddleID        string                   `json:"huddleId"`
	State           wireState                `json:"state"`
	Config          *Config                  `json:"config"`
	ToolResult      *ToolResult              `json:"toolResult"`
	EntryPage       *entryScanPage           `json:"entryPage"`
	Queue           *pwkpolicy.QueueSummary  `json:"queue"`
	QueueCount      *int                     `json:"queueCount"`
	QueueCounts     map[string]int           `json:"queueCounts"`
	QueuePreviews   []pwkpolicy.QueuePreview `json:"queuePreviews"`
	QueueItem       *pwkpolicy.QueueItem     `json:"queueItem"`
	ShellResult     *string                  `json:"shellResult"`
	ForkDraft       *string                  `json:"forkDraft"`
	RecoveryHuddles []string                 `json:"recoveryHuddles"`
	WorkspaceKey    string                   `json:"workspaceKey"`
	InvocationID    string                   `json:"invocationId"`
	DelegationID    string                   `json:"delegationId"`
	Prompt          string                   `json:"prompt"`
	Title           string                   `json:"title"`

	HistoryPreview *pwkhistory.Preview           `json:"historyPreview"`
	Transcript     *[]pwkhistory.TranscriptEntry `json:"transcript"`
}

// The guest publishes the PWK view alongside conversation state so coalescing
// cannot mix metadata with a different transcript revision.
type wireState struct {
	State
	Queue    *pwkpolicy.QueueSummary `json:"queue"`
	Tone     pwkpolicy.Tone          `json:"tone"`
	Messages []wireMessage           `json:"messages"`
}

type wireMessage struct {
	Message
	ToneChange pwkpolicy.Tone `json:"toneChange"`
}

func (wire wireState) decode() State {
	state := wire.State
	state.pwk = pwkpolicy.LiveState{Queue: wire.Queue, Tone: wire.Tone}
	if wire.Messages != nil {
		state.Messages = make([]Message, len(wire.Messages))
		for i, m := range wire.Messages {
			state.Messages[i] = m.Message
			if m.ToneChange != "" {
				if state.pwk.MessageTones == nil {
					state.pwk.MessageTones = make(map[int]pwkpolicy.Tone)
				}
				state.pwk.MessageTones[i] = m.ToneChange
			}
		}
	}
	return state
}

type commandFrame struct {
	data          []byte
	id            uint64   // Go-owned completion ID
	providerBases []string // authorized by the Go caller, never read from guest frames
}

type process struct {
	guest       *moe.Guest
	stopped     chan struct{}
	writes      chan commandFrame
	done        chan struct{}
	pending     map[uint64]chan reply
	active      map[string]*activation
	delegations map[string]context.CancelFunc
	live        map[string]bool // Includes huddles recovered by project-wide scheduling.
}

func newProcess() *process {
	return &process{writes: make(chan commandFrame, 128), done: make(chan struct{}), stopped: make(chan struct{}), pending: make(map[uint64]chan reply), delegations: make(map[string]context.CancelFunc), active: make(map[string]*activation), live: make(map[string]bool)}
}

// Called with mu held; starting the guest uses only local resources.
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
	p := newProcess()
	guest, err := w.moe.Start(w.ctx, w.dataDir, func(data string) error {
		var r reply
		if err := json.Unmarshal([]byte(data), &r); err != nil {
			return err
		}
		w.receive(p, r)
		return nil
	})
	if err != nil {
		return nil, err
	}
	p.guest = guest
	w.process = p
	go w.writeLoop(p)
	go func() {
		guest.Run(func() { w.fail(p, errors.New("embedded engine stopped")) })
		w.mu.Lock()
		if w.process == p {
			w.process = nil
			w.runStatusesChangedLocked()
		}
		close(p.stopped)
		w.mu.Unlock()
	}()
	return p, nil
}

func (w *Worker) writeLoop(p *process) {
	for {
		select {
		case <-p.done:
			return
		case frame := <-p.writes:
			w.moe.RegisterProviders(frame.providerBases)
			err := moe.Invoke(p.guest, frame.data, p.done, func(r reply) {
				w.complete(p, frame.id, r)
			}, func(err error) { w.fail(p, err) })
			if err != nil {
				w.fail(p, err)
				return
			}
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
	if w.standalone && r.Event != "state" {
		return
	}
	if r.Event == "delegate" || r.Event == "create_handoff" {
		w.beginDelegation(p, r)
		return
	}
	if r.Event == "cancel_delegation" {
		if cancel := p.delegations[r.InvocationID]; cancel != nil {
			cancel()
		}
		return
	}
	if r.Event == "run_error" {
		if record := w.onRunError; record != nil && r.HuddleID != "" && r.FailureID != "" && r.Error != "" {
			w.mu.Unlock()
			ctx, cancel := context.WithTimeout(w.ctx, 5*time.Second)
			err := record(ctx, r.HuddleID, r.FailureID, r.Error)
			cancel()
			w.mu.Lock()
			if err != nil {
				slog.Error("record huddle run error", "huddle", r.HuddleID, "error", err)
			}
		}
		return
	}
	if r.Event == "queue_count" {
		if r.HuddleID != "" && r.QueueCount != nil && *r.QueueCount >= 0 {
			w.enqueueQueueCountLocked(r.HuddleID, *r.QueueCount)
		}
		return
	}
	if r.Event == "queue_counts_invalidated" {
		w.enqueueQueueCountLocked("", 0)
		return
	}
	if r.Event == "state" {
		if r.HuddleID != "" {
			s := w.stateLocked(r.HuddleID)
			if r.WorkspaceKey != "" && !p.live[r.HuddleID] {
				p.live[r.HuddleID] = true
				w.liveMembershipChangedLocked(r.HuddleID)
			}
			if id, record := r.State.FinishedReplyID, w.onFinishedReply; id > s.recordedReply && record != nil {
				// Store the committed reply before any viewer can acknowledge it.
				// Guest events are ordered; do not hold its memory lock over SQL.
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
			w.publishLocked(r.HuddleID, s, r.State.decode())
		}
	}
}

func (w *Worker) complete(p *process, id uint64, r reply) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.process != p {
		return
	}
	if ch := p.pending[id]; ch != nil {
		delete(p.pending, id)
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
	// Keep the process slot until guest cleanup finishes so a restart
	// cannot overlap with the old guest closing its stores.
	close(p.done)
	// A queue transaction may have committed without a publication. The last
	// live counts (including counts for dormant huddles) cannot seed a cache.
	if !w.standalone {
		w.enqueueQueueCountLocked("", 0)
	}
	for _, cancel := range p.delegations {
		cancel()
	}
	for _, ch := range p.pending {
		ch <- reply{Code: "worker_unavailable", Error: err.Error()}
	}
	p.pending = make(map[uint64]chan reply)
	for id, s := range w.huddles {
		if !p.live[id] && p.active[id] == nil {
			continue
		}
		state := s.state
		state.Status = "failed"
		state.Error = "worker unavailable"
		state.Retry = nil
		w.publishLocked(id, s, state)
		s.endScopedListeners(p)
	}
	w.mu.Unlock()
	p.guest.Interrupt()
}
func (w *Worker) call(ctx context.Context, p *process, c command) (reply, error) {
	w.mu.Lock()
	available := false
	if p != nil && w.process == p {
		select {
		case <-p.done:
		default:
			available = true
		}
	}
	if !available {
		w.mu.Unlock()
		if c.ActivationGeneration != 0 {
			return reply{}, &Error{"stale_conversation", "Conversation activation is no longer active"}
		}
		return reply{}, &Error{"worker_unavailable", "worker unavailable"}
	}
	w.next++
	id := w.next
	ch := make(chan reply, 1)
	p.pending[id] = ch
	w.mu.Unlock()
	defer func() { w.mu.Lock(); delete(p.pending, id); w.mu.Unlock() }()
	c.Standalone = w.standalone
	data, err := json.Marshal(c)
	if err != nil {
		return reply{}, err
	}
	if len(data) > 8<<20 {
		return reply{}, &Error{"configuration", "worker command exceeds the 8 MiB protocol limit"}
	}
	frame := commandFrame{data: data, id: id}
	// The server supplies configs from its own defaults or huddle store;
	// neither HTTP nor WebSocket clients can set base_url. Recovery IDs
	// from the guest are resolved against that store by Go.
	addBase := func(config Config) error {
		base, err := moe.ParseProviderBase(config.BaseURL)
		if err != nil {
			return &Error{"configuration", err.Error()}
		}
		frame.providerBases = append(frame.providerBases, base.String())
		return nil
	}
	if c.Config != nil {
		if err := addBase(*c.Config); err != nil {
			return reply{}, err
		}
	}
	for _, config := range c.RecoveryConfigs {
		if err := addBase(config); err != nil {
			return reply{}, err
		}
	}
	select {
	case p.writes <- frame:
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
		if c.Method == "preview" && r.Config != nil {
			// Preview configs may be persisted and sent back to Go as trusted
			// inputs. Do not let a guest reply choose a new endpoint that way.
			r.Config.BaseURL = w.moe.DefaultBaseURL()
		}
		return r, nil
	case <-ctx.Done():
		return reply{}, ctx.Err()
	}
}

// Kill stops the worker without waiting for it to clean up.
func (w *Worker) Kill() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if p := w.process; p != nil {
		p.guest.Interrupt()
	}
}

func (w *Worker) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		if w.standalone {
			<-w.closeDone
		}
		return nil
	}
	w.closed = true
	defer close(w.closeDone)
	w.queueObserver = nil
	p := w.process
	for _, s := range w.huddles {
		for l := range s.listeners {
			close(l.done)
			delete(s.listeners, l)
		}
	}
	w.mu.Unlock()
	if p != nil {
		p.guest.Shutdown()
		select {
		case <-p.stopped:
		case <-time.After(2 * time.Second):
			w.fail(p, errors.New("engine shutdown"))
			if w.standalone {
				// Close must release storage before callers can reopen it.
				<-p.stopped
			}
		}
	}
	w.cancel()
	return nil
}
