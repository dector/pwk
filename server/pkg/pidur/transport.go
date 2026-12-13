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
	"strconv"
	"syscall"
	"time"
)

type command struct {
	ID              string              `json:"id"`
	Method          string              `json:"method"`
	HuddleID        string              `json:"huddleId"`
	CWD             string              `json:"cwd,omitempty"`
	Config          *Config             `json:"config,omitempty"`
	Content         string              `json:"content,omitempty"`
	Tone            Tone                `json:"tone,omitempty"`
	RequestID       string              `json:"requestId,omitempty"`
	FailureID       string              `json:"failureId,omitempty"`
	EntryID         string              `json:"entryId,omitempty"`
	Role            string              `json:"role,omitempty"`
	DestinationID   string              `json:"destinationId,omitempty"`
	Private         bool                `json:"private,omitempty"`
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
	ID              string          `json:"id"`
	OK              bool            `json:"ok"`
	SubmissionID    string          `json:"submissionId"`
	Tone            Tone            `json:"tone"`
	Code            string          `json:"code"`
	Error           string          `json:"error"`
	FailureID       string          `json:"failureId"`
	Event           string          `json:"event"`
	HuddleID        string          `json:"huddleId"`
	State           State           `json:"state"`
	Config          *Config         `json:"config"`
	ToolResult      *ToolResult     `json:"toolResult"`
	HistoryPreview  *HistoryPreview `json:"historyPreview"`
	Queue           *QueueSummary   `json:"queue"`
	QueueCount      *int            `json:"queueCount"`
	QueueCounts     map[string]int  `json:"queueCounts"`
	QueuePreviews   []QueuePreview  `json:"queuePreviews"`
	QueueItem       *QueueItem      `json:"queueItem"`
	ShellResult     *string         `json:"shellResult"`
	ForkDraft       *string         `json:"forkDraft"`
	RecoveryHuddles []string        `json:"recoveryHuddles"`
	WorkspaceKey    string          `json:"workspaceKey"`
	ProjectUUID     string          `json:"projectUuid"`
	InvocationID    string          `json:"invocationId"`
	DelegationID    string          `json:"delegationId"`
	Prompt          string          `json:"prompt"`

	Transcript *[]TranscriptEntry `json:"transcript"`
}
type commandFrame struct {
	data          []byte
	id            string   // Go-owned completion ID for embedded calls
	providerBases []string // authorized by the Go caller, never read from guest frames
}

type process struct {
	cmd         *exec.Cmd
	moe         *moeProcess
	input       io.WriteCloser
	writes      chan commandFrame
	done        chan struct{}
	pending     map[string]chan reply
	active      map[string]*activation
	delegations map[string]context.CancelFunc
	live        map[string]bool // Includes huddles recovered by project-wide scheduling.
}

func newProcess() *process {
	return &process{writes: make(chan commandFrame, 128), done: make(chan struct{}), pending: make(map[string]chan reply), delegations: make(map[string]context.CancelFunc), active: make(map[string]*activation), live: make(map[string]bool)}
}

// Called with mu held; preparing and starting the child uses only local resources.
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
	if w.moe != nil {
		return w.startMoeLocked()
	}
	cmd, err := w.workerCommandLocked()
	if err != nil {
		return nil, err
	}
	// Let the server coordinate terminal Ctrl+C instead of interrupting the worker too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
		if w.runtimeDir != "" && errors.Is(err, os.ErrPermission) {
			return nil, fmt.Errorf("start embedded worker (use PWK_WORKER_RUNTIME_DIR on an executable filesystem): %w", err)
		}
		return nil, fmt.Errorf("start worker: %w", err)
	}
	p := newProcess()
	p.cmd, p.input = cmd, input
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

func (w *Worker) workerCommandLocked() (*exec.Cmd, error) {
	if len(w.embeddedWorker) == 0 {
		info, err := os.Stat(w.path)
		if err != nil {
			return nil, fmt.Errorf("locate worker source (check WORKER_PATH): %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("worker source %q is not a regular file (check WORKER_PATH)", w.path)
		}
		cmd := exec.CommandContext(w.ctx, "bun", "run", w.path)
		cmd.Dir = filepath.Dir(w.path)
		return cmd, nil
	}

	const name = "pwk-worker"
	if w.runtimeDir == "" {
		dir, err := os.MkdirTemp(w.runtimeRoot, "pwk-worker-")
		if err != nil {
			return nil, fmt.Errorf("create embedded worker directory under %q: %w", w.runtimeRoot, err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), w.embeddedWorker, 0700); err != nil {
			_ = os.RemoveAll(dir)
			return nil, fmt.Errorf("extract embedded worker: %w", err)
		}
		w.runtimeDir = dir
	}
	return exec.CommandContext(w.ctx, filepath.Join(w.runtimeDir, name)), nil
}

func (w *Worker) writeLoop(p *process) {
	for {
		select {
		case <-p.done:
			return
		case frame := <-p.writes:
			var err error
			if p.moe != nil {
				w.moe.registerProviders(frame.providerBases)
				err = w.sendMoe(p, frame)
			} else {
				_, err = p.input.Write(frame.data)
			}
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
			if r.WorkspaceKey != "" || r.ProjectUUID != "" {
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
	// A queue transaction may have committed without a publication. The last
	// live counts (including counts for dormant huddles) cannot seed a cache.
	w.enqueueQueueCountLocked("", 0)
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
		state.Retry = nil
		w.publishLocked(s, state)
	}
	w.mu.Unlock()
	if p.moe != nil {
		p.moe.stopNow()
	} else {
		_ = p.input.Close()
		_ = p.cmd.Process.Kill()
	}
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
	// The command limit counts JSON bytes, not the subprocess newline.
	if len(data) > 8<<20 {
		return reply{}, &Error{"configuration", "worker command exceeds the 8 MiB protocol limit"}
	}
	frame := commandFrame{data: data}
	if p.moe != nil {
		frame.id = c.ID
		// The server supplies configs from its own defaults or huddle store;
		// neither HTTP nor WebSocket clients can set base_url. Recovery IDs
		// from the guest are resolved against that store by Go.
		addBase := func(config Config) error {
			base, err := parseMoeBase(config.BaseURL)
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
	} else {
		frame.data = append(data, '\n')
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
		if p.moe != nil && c.Method == "preview" && r.Config != nil {
			// Preview configs may be persisted and sent back to Go as trusted
			// inputs. Do not let a guest reply choose a new endpoint that way.
			r.Config.BaseURL = w.moe.defaultBase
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
		if p.moe != nil {
			p.moe.stopNow()
		} else {
			_ = p.cmd.Process.Kill()
		}
	}
}

func (w *Worker) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	w.queueObserver = nil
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
		done := p.done
		if p.moe != nil {
			p.moe.closeGuest()
			done = p.moe.stopped
		} else {
			_ = p.input.Close()
		}
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			w.fail(p, errors.New("engine shutdown"))
		}
	}
	w.cancel()
	if w.runtimeDir != "" {
		if err := os.RemoveAll(w.runtimeDir); err != nil {
			return fmt.Errorf("clean up embedded worker: %w", err)
		}
	}
	return nil
}
