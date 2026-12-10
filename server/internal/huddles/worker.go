package huddles

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dector/pwk/server/pkg/pidur"
)

type workerRun struct {
	requestID string
	cancel    context.CancelFunc
}

type workerEntry struct {
	RequestID string `json:"requestId"`
	Prompt    string `json:"prompt"`
	Timestamp int64  `json:"timestamp"`
	ChildUID  string `json:"childUid,omitempty"`
	Status    string `json:"status"`
	Output    string `json:"output,omitempty"`
}

type workerFrame struct {
	Type   string      `json:"type"`
	Worker workerEntry `json:"worker"`
}

type workerHistoryFrame struct {
	Type    string        `json:"type"`
	Workers []workerEntry `json:"workers"`
}

const workerColumns = "request_id, prompt, started_at, child_uid, status, output"

// Agent calls appear in the model's normal tool transcript, not the manual list.
// The prefix also keeps public WebSocket request IDs out of the replay namespace.
const agentWorkerPrefix = "pwk:worker:"

func scanWorker(row interface{ Scan(...any) error }) (w workerEntry, err error) {
	err = row.Scan(&w.RequestID, &w.Prompt, &w.Timestamp, &w.ChildUID, &w.Status, &w.Output)
	return
}

func (s *Store) workerHistory(ctx context.Context, parent string) ([]workerEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+workerColumns+` FROM huddle_workers
		WHERE parent_uid = ? AND request_id NOT GLOB ? ORDER BY started_at DESC, rowid DESC LIMIT 20`, parent, agentWorkerPrefix+"*")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []workerEntry
	for rows.Next() {
		entry, err := scanWorker(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	slices.Reverse(entries)
	return entries, rows.Err()
}

func (h *Chat) workerActive(uid string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.workers[uid] != nil
}

func (h *Chat) cancelWorker(uid string, cmd chatCommand, send func(any)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if run := h.workers[uid]; run != nil && run.requestID == cmd.Content {
		run.cancel()
	}
	send(ackFrame{Type: "worker_cancel_requested", RequestID: cmd.RequestID})
}

// Caller holds h.mu to order broadcasts with history snapshots.
func (h *Chat) publishWorker(uid string, entry workerEntry) {
	for _, send := range h.viewers[uid] {
		send(workerFrame{Type: "worker", Worker: entry})
	}
}

func (h *Chat) admitWorker(ctx context.Context, uid string, cmd chatCommand, send func(any)) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	unlock, err := h.store.tryLockHuddle(uid)
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	defer unlock()

	prompt := strings.TrimSpace(cmd.Content)
	h.mu.Lock()
	defer h.mu.Unlock()
	previous, err := h.store.workerEntry(ctx, uid, cmd.RequestID)
	if err == nil {
		if previous.Prompt != prompt {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "Request ID already used for another prompt"})
		} else {
			send(workerFrame{Type: "worker", Worker: previous})
		}
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		send(engineError(cmd.RequestID, err))
		return
	}
	if h.closed || h.workers[uid] != nil || slices.Contains(h.engine.WorkingHuddles(), uid) {
		send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "busy", Message: "Huddle is busy"})
		return
	}
	parent, err := h.store.Get(ctx, uid)
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if parent.Lifecycle != "started" || parent.Config == nil {
		send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "not_started", Message: "Use /start before launching a worker"})
		return
	}
	entry, err := h.store.reserveWorker(ctx, uid, cmd.RequestID, prompt)
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	runCtx, stop := context.WithCancel(context.Background())
	h.workers[uid] = &workerRun{requestID: cmd.RequestID, cancel: stop}
	h.publishWorker(uid, entry)
	go func() {
		defer stop()
		h.runWorker(runCtx, parent, entry, true)
	}()
}

func (s *Store) workerEntry(ctx context.Context, parent, requestID string) (workerEntry, error) {
	return scanWorker(s.db.QueryRowContext(ctx, `SELECT `+workerColumns+`
		FROM huddle_workers WHERE parent_uid = ? AND request_id = ?`, parent, requestID))
}

func (s *Store) reserveWorker(ctx context.Context, parent, requestID, prompt string) (workerEntry, error) {
	entry := workerEntry{RequestID: requestID, Prompt: prompt, Timestamp: time.Now().UnixMilli(), Status: "running"}
	_, err := s.db.ExecContext(ctx, `INSERT INTO huddle_workers (parent_uid, request_id, prompt, started_at)
		VALUES (?, ?, ?, ?)`, parent, requestID, prompt, entry.Timestamp)
	return entry, err
}

// Delegate runs on behalf of an agent already in a turn. In particular it must
// not take the parent's command lock: /interrupt can hold that lock while it
// waits for this call and its child to settle.
func (h *Chat) Delegate(ctx context.Context, uid, callID, prompt string) pidur.DelegationResult {
	failure := func(message string) pidur.DelegationResult {
		return pidur.DelegationResult{Output: message, IsError: true}
	}
	prompt = strings.TrimSpace(prompt)
	if !projectUUIDv4.MatchString(callID) || prompt == "" || len(prompt) > 64<<10 || strings.ContainsRune(prompt, 0) {
		return failure("Worker requires a nonempty prompt of at most 64 KiB with no NUL bytes.")
	}
	requestID := agentWorkerPrefix + callID
	admission, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	parent, err := h.store.Get(admission, uid)
	if err != nil || parent.Lifecycle != "started" || parent.Config == nil || !slices.Contains(parent.Config.Tools, "worker") {
		return failure("The worker tool is not enabled for this huddle.")
	}
	result := func(entry workerEntry) pidur.DelegationResult {
		return pidur.DelegationResult{ChildUID: entry.ChildUID, Output: entry.Output, IsError: entry.Status != "done"}
	}
	// Serialize lookup/reservation with manual admission and shutdown. A durable
	// tool replay must never launch a second child for the same call.
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return failure("The server is shutting down.")
	}
	entry, err := h.store.workerEntry(admission, uid, requestID)
	if err == nil {
		h.mu.Unlock()
		if entry.Prompt != prompt {
			return failure("This worker call already used a different prompt.")
		}
		if entry.Status == "running" {
			return failure("This worker call did not settle. Check the sub-huddle.")
		}
		return result(entry)
	}
	if errors.Is(err, sql.ErrNoRows) {
		entry, err = h.store.reserveWorker(admission, uid, requestID, prompt)
	}
	h.mu.Unlock()
	if err != nil {
		return failure("Could not reserve the worker call.")
	}
	return result(h.runWorker(ctx, parent, entry, false))
}

// runWorker does not hold the parent's command lock while waiting for the child.
func (h *Chat) runWorker(ctx context.Context, parent Huddle, entry workerEntry, manual bool) workerEntry {
	output, err := h.workerReply(ctx, parent, &entry, manual)
	switch {
	case err == nil:
		entry.Status, entry.Output = "done", output
	case errors.Is(err, context.Canceled):
		entry.Status, entry.Output = "cancelled", "Worker cancelled."
	default:
		entry.Status, entry.Output = "failed", err.Error()
	}
	const maxOutput = 64 << 10
	if len(entry.Output) > maxOutput {
		end := maxOutput
		for !utf8.RuneStart(entry.Output[end]) {
			end--
		}
		entry.Output = entry.Output[:end] + "\n[See the sub-huddle for the full result.]"
	}
	persistCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := h.saveWorker(persistCtx, parent.UID, entry); err != nil {
		slog.Error("save worker result", "error", err)
	}
	if manual {
		delete(h.workers, parent.UID)
		h.publishWorker(parent.UID, entry)
	}
	return entry
}

func (h *Chat) saveWorker(ctx context.Context, uid string, entry workerEntry) error {
	_, err := h.store.db.ExecContext(ctx, `UPDATE huddle_workers SET child_uid = ?, status = ?, output = ?
		WHERE parent_uid = ? AND request_id = ?`, entry.ChildUID, entry.Status, entry.Output, uid, entry.RequestID)
	return err
}

func (h *Chat) workerReply(ctx context.Context, parent Huddle, entry *workerEntry, manual bool) (string, error) {
	setup, stop := context.WithTimeout(ctx, 60*time.Second)
	defer stop()
	// Use the parent's working directory and settings, with a separate transcript.
	config := *parent.Config
	config.Tools = slices.DeleteFunc(slices.Clone(config.Tools), func(name string) bool { return name == "worker" })
	child, err := h.store.create(setup, "Worker", parent.CWD, config, true, parent.UID)
	if err != nil {
		return "", err
	}
	entry.ChildUID = child.UID
	h.notifyChanged(parent.UID)
	h.mu.Lock()
	err = h.saveWorker(setup, parent.UID, *entry)
	if err == nil && manual {
		h.publishWorker(parent.UID, *entry)
	}
	h.mu.Unlock()
	if err != nil {
		return "", err
	}
	unlock, err := h.store.lockHuddle(setup, child.UID)
	if err != nil {
		return "", err
	}
	sub, err := func() (*pidur.Subscription, error) {
		defer unlock()
		sub, err := h.startHuddle(setup, child.UID, config)
		if err != nil {
			return nil, err
		}
		if err := setup.Err(); err != nil {
			sub.Cancel()
			return nil, err
		}
		// Once submission starts, let it settle before interrupting. Otherwise
		// cancellation could race admission and leave a child running.
		callCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_, err = h.engine.Submit(callCtx, child.UID, config, entry.RequestID, entry.Prompt)
		if err != nil {
			sub.Cancel()
			if ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
				if stopErr := h.interruptWorker(child.UID, config, entry.RequestID); stopErr != nil {
					return nil, errors.New("Could not confirm cancellation. Check the sub-huddle.")
				}
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
			}
			return nil, err
		}
		return sub, nil
	}()
	if err != nil {
		return "", err
	}
	defer sub.Cancel()
	text, err := waitWorkerReply(ctx, sub)
	if err != nil && ctx.Err() != nil {
		if interruptErr := h.interruptWorker(child.UID, config, entry.RequestID); interruptErr != nil {
			return "", errors.New("Could not confirm cancellation. Check the sub-huddle.")
		}
		return "", ctx.Err()
	}
	return text, err
}

func (h *Chat) interruptWorker(uid string, config pidur.Config, requestID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return h.engine.Interrupt(ctx, uid, config, requestID)
}

func waitWorkerReply(ctx context.Context, sub *pidur.Subscription) (string, error) {
	baseline := sub.Snapshot.State.FinishedReplyID
	var ran bool
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-sub.Done:
			return "", errors.New("Lost the worker connection. Check the sub-huddle.")
		case frame, ok := <-sub.Frames:
			if !ok {
				return "", errors.New("Lost the worker connection. Check the sub-huddle.")
			}
			state := frame.State
			switch state.Status {
			case "running":
				ran = true
			case "failed":
				if state.Error == "" {
					return "", errors.New("Worker failed without an error message.")
				}
				return "", errors.New(state.Error)
			case "idle":
				if state.FinishedReplyID > baseline {
					prefix := strconv.FormatUint(state.FinishedReplyID, 10) + ":"
					var reply strings.Builder
					for _, message := range state.Messages {
						if message.Role == "assistant" && strings.HasPrefix(message.ID, prefix) {
							reply.WriteString(message.Content)
						}
					}
					if reply.Len() > 0 {
						return reply.String(), nil
					}
				}
				if ran || state.FinishedReplyID > baseline {
					return "", errors.New("Worker ended without a final reply.")
				}
			}
		}
	}
}
