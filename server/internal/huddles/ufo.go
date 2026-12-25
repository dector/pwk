package huddles

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkhistory"
	"github.com/dector/ufo/pkg/ai/openai"
	ufo "github.com/dector/ufo/pkg/harness"
	"github.com/dector/ufo/pkg/tools"
	"github.com/dector/ufo/pkg/tools/bash"
	"github.com/dector/ufo/pkg/tools/listfiles"
	"github.com/dector/ufo/pkg/tools/read"
)

const ufoBackend = "ufo"

var ufoToolNames = []string{"read", "ls", "bash"}

type ufoEngine struct {
	harness        ufo.Harness
	tools          []tools.Tool
	responsesModel func(context.Context, string) (bool, int, error)
	mu             sync.Mutex
	runs           map[string]*ufoRun
	subscribers    map[string]map[chan durable.VersionedState]bool
	revision       uint64
}

type ufoRun struct {
	turn         ufo.LiveTurn
	thread       ufo.Thread
	conversation string
	state        durable.State
}

// EnableUFO initializes the opt-in backend before the huddle routes are registered.
func (s *Store) EnableUFO(path string, provider durable.ProviderConfig, responsesModel func(context.Context, string) (bool, int, error)) (func(context.Context) error, error) {
	catalog := []tools.Tool{read.New(), listfiles.New(), bash.New()}
	harness, err := ufo.NewBuilder().WithSQLiteStore(path).
		WithModelBackend(openai.NewClient(strings.TrimRight(provider.BaseURL, "/")+"/responses", provider.APIKey)).
		WithToolRegistry(ufo.NewToolRegistry(catalog...)).
		WithAutoAbandonOnFind().Build()
	if err != nil {
		return nil, err
	}
	s.ufo = &ufoEngine{harness: harness, tools: catalog, responsesModel: responsesModel,
		runs: make(map[string]*ufoRun), subscribers: make(map[string]map[chan durable.VersionedState]bool)}
	return harness.Close, nil
}

func usesUFO(config *durable.Config) bool { return config != nil && config.Backend == ufoBackend }

func ufoUnavailable() error {
	return &durable.Error{Code: "backend_unavailable", Message: "UFO is unavailable on this server"}
}

func (e *ufoEngine) create(ctx context.Context, config durable.Config) (string, error) {
	if e == nil {
		return "", ufoUnavailable()
	}
	supported, contextWindow, err := e.responsesModel(ctx, config.Model)
	if err != nil {
		return "", &durable.Error{Code: "backend_unavailable", Message: "Could not check the model's Responses API support"}
	}
	if !supported {
		return "", &durable.Error{Code: "backend_unavailable", Message: "This model does not advertise /v1/responses, which UFO requires"}
	}
	// Pass an explicit absolute workspace so tools cannot fall back to the server's cwd.
	if !filepath.IsAbs(config.CWD) {
		return "", &durable.Error{Code: "configuration", Message: "UFO requires an absolute huddle workspace"}
	}
	effort := config.ThinkingLevel
	if effort == "off" {
		effort = ""
	}
	prompt := ufo.NewSystemPromptBuilder().WithBase(config.SystemPrompt).Build()
	builder := e.harness.Session(ufo.SessionOptions{}).ConversationBuilder().
		WithWorkdir(config.CWD).WithModel(ufo.Model{Provider: config.Provider, ID: config.Model, Effort: effort, ContextWindowTokens: contextWindow}).WithSystemPrompt(prompt)
	var selected []tools.Tool
	for i, name := range ufoToolNames {
		if slices.Contains(config.Tools, name) {
			selected = append(selected, e.tools[i])
		}
	}
	if len(selected) == 0 {
		builder = builder.WithNoTools()
	} else {
		builder = builder.WithTools(selected[0], selected[1:]...)
	}
	c, err := builder.Build(ctx)
	if err != nil {
		return "", err
	}
	return c.UID(), nil
}

func (e *ufoEngine) thread(ctx context.Context, config *durable.Config) (ufo.Thread, error) {
	return e.openThread(ctx, config, 0)
}

func (e *ufoEngine) openThread(ctx context.Context, config *durable.Config, contextWindow int) (ufo.Thread, error) {
	if e == nil || config.UFOConversation == "" {
		return nil, ufoUnavailable()
	}
	session := e.harness.Session(ufo.SessionOptions{Model: ufo.Model{
		Provider: config.Provider, ID: config.Model, ContextWindowTokens: contextWindow,
	}})
	c, err := session.FindConversation(ctx, config.UFOConversation)
	if err != nil {
		return nil, err
	}
	return c.DefaultThread(), nil
}

func (e *ufoEngine) history(ctx context.Context, config *durable.Config) ([]ufo.HistoryTurn, error) {
	if e == nil {
		return nil, ufoUnavailable()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.historyLocked(ctx, config)
}

func (e *ufoEngine) historyLocked(ctx context.Context, config *durable.Config) ([]ufo.HistoryTurn, error) {
	// FindConversation performs crash recovery and rejects a local active turn.
	for _, run := range e.runs {
		if run.conversation == config.UFOConversation {
			return run.thread.History(ctx)
		}
	}
	thread, err := e.thread(ctx, config)
	if err != nil {
		return nil, err
	}
	return thread.History(ctx)
}

// Tool result handles are numeric for the existing tool-result route. Use
// saved turn and step positions so handles survive a server restart.
func ufoResultID(turn, step int) string {
	return strconv.FormatUint(uint64(turn+1)<<24|uint64(step+1), 10)
}

func ufoAssistant(id string, step ufo.AssistantStep) durable.Message {
	msg := durable.Message{ID: id, Role: "assistant", Content: step.Text}
	for _, call := range step.ToolCalls {
		args := call.Arguments
		if !json.Valid(args) {
			args = json.RawMessage(`null`)
		}
		trimmed := len(args) > 16<<10
		if trimmed {
			args = json.RawMessage(`null`)
		}
		msg.ToolCalls = append(msg.ToolCalls, durable.ToolCall{ID: call.ID, Name: call.Name, Arguments: args, ArgumentsTruncated: trimmed, Status: "running"})
	}
	return msg
}

func ufoUpdateTool(messages []durable.Message, result ufo.ToolResultStep, resultID string) {
	for i := range messages {
		for j := range messages[i].ToolCalls {
			call := &messages[i].ToolCalls[j]
			if call.ID == result.CallID {
				call.Status, call.ResultEntryID = string(result.Status), resultID
			}
		}
	}
}

func ufoContextUsage(window ufo.ContextWindow) *durable.ContextUsage {
	if window.MaxTokens <= 0 || window.Usage == nil || window.Usage.TotalTokens < 0 {
		return nil
	}
	return &durable.ContextUsage{Tokens: int64(window.Usage.TotalTokens), ContextWindow: int64(window.MaxTokens)}
}

// ufoSessionUsage adds one saved reply without mutating any previously published state.
func ufoSessionUsage(prior *durable.SessionUsage, reply *ufo.TokenUsage) *durable.SessionUsage {
	if reply == nil {
		return prior
	}
	total := &durable.SessionUsage{}
	if prior != nil {
		*total = *prior
	}
	total.Input += int64(reply.InputTokens)
	total.Output += int64(reply.OutputTokens)
	if reply.CachedInputTokens != nil {
		cached := int64(*reply.CachedInputTokens)
		if total.CacheRead != nil {
			cached += *total.CacheRead
		}
		total.CacheRead = &cached
	} else if reply.InputTokens > 0 {
		total.CacheReadPartial = true
	}
	return total
}

func ufoState(history []ufo.HistoryTurn) durable.State {
	state := durable.State{Status: "idle"}
	for n, turn := range history {
		start := len(state.Messages)
		status := string(turn.Status)
		switch turn.Status {
		case "", ufo.HistoryTurnCompleted:
			status = "completed"
			state.FinishedReplyID++
		case ufo.HistoryTurnAbandoned:
			status = "interrupted"
		case ufo.HistoryTurnFailed:
			if turn.Failure == ufo.ErrTurnCanceled.Error() {
				status = "interrupted"
			}
		}
		state.Messages = append(state.Messages, durable.Message{
			ID: turn.UID, Role: "user", Content: turn.Input, AttemptStatus: status, AttemptFailure: turn.Failure,
		})
		for i, step := range turn.Steps {
			switch step := step.(type) {
			case ufo.AssistantStep:
				id := fmt.Sprintf("%s:a:%d", turn.UID, i)
				state.Messages = append(state.Messages, ufoAssistant(id, step))
				state.ContextUsage = ufoContextUsage(step.ContextWindow)
				state.SessionUsage = ufoSessionUsage(state.SessionUsage, step.ContextWindow.Usage)
			case ufo.ToolResultStep:
				ufoUpdateTool(state.Messages[start:], step, ufoResultID(n, i))
			}
		}
		ufoInterruptUnfinished(state.Messages[start+1:])
	}
	return state
}

func ufoInterruptUnfinished(messages []durable.Message) {
	for i := range messages {
		for j := range messages[i].ToolCalls {
			call := &messages[i].ToolCalls[j]
			if call.ResultEntryID == "" {
				call.Status = "interrupted"
			}
		}
	}
}

func (e *ufoEngine) subscribe(ctx context.Context, uid string, config *durable.Config) (*durable.Subscription, error) {
	if e == nil {
		return nil, ufoUnavailable()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	var state durable.State
	if run := e.runs[uid]; run != nil {
		state = run.state
	} else {
		history, err := e.historyLocked(ctx, config)
		if err != nil {
			return nil, err
		}
		state = ufoState(history)
	}
	updates, done := make(chan durable.VersionedState, 1), make(chan struct{})
	if e.subscribers[uid] == nil {
		e.subscribers[uid] = make(map[chan durable.VersionedState]bool)
	}
	e.subscribers[uid][updates] = true
	return &durable.Subscription{
		Snapshot: durable.VersionedState{Revision: e.revision, State: state}, Updates: updates, Done: done,
		Cancel: func() {
			e.mu.Lock()
			defer e.mu.Unlock()
			if e.subscribers[uid][updates] {
				delete(e.subscribers[uid], updates)
				if len(e.subscribers[uid]) == 0 {
					delete(e.subscribers, uid)
				}
				close(done)
			}
		},
	}, nil
}

// The caller holds mu and must not mutate messages already published.
func (e *ufoEngine) publish(uid string, state durable.State) {
	e.revision++
	update := durable.VersionedState{Revision: e.revision, State: state}
	for ch := range e.subscribers[uid] {
		select {
		case <-ch:
		default:
		}
		ch <- update
	}
}

func (e *ufoEngine) interrupt(uid string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if run := e.runs[uid]; run != nil {
		if turn, ok := run.turn.(ufo.CancelableTurn); ok {
			turn.Cancel()
		}
	}
}

func (h *Chat) submitUFO(ctx context.Context, huddle Huddle, cmd chatCommand) (string, error) {
	e := h.store.ufo
	if e == nil {
		return "", ufoUnavailable()
	}
	uid := huddle.UID
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(cmd.Content)))
	var oldDigest, turnUID string
	err := h.store.db.QueryRowContext(ctx, `SELECT input_digest, turn_uid FROM huddle_ufo_submissions WHERE huddle_uid = ? AND request_id = ?`, uid, cmd.RequestID).Scan(&oldDigest, &turnUID)
	if err == nil {
		if oldDigest != digest {
			return "", &durable.Error{Code: "invalid_command", Message: "Request ID was already used for a different prompt"}
		}
		return turnUID, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	// Older UFO conversations have no saved limit. Use advertised metadata as a
	// fallback without holding the engine lock or blocking generation on discovery failure.
	lookupCtx, cancelLookup := context.WithTimeout(ctx, 2*time.Second)
	_, contextWindow, _ := e.responsesModel(lookupCtx, huddle.Config.Model)
	cancelLookup()
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.runs[uid] != nil {
		return "", &durable.Error{Code: "busy", Message: "Agent is busy"}
	}
	thread, err := e.openThread(ctx, huddle.Config, contextWindow)
	if err != nil {
		return "", err
	}
	history, err := thread.History(ctx)
	if err != nil {
		return "", err
	}
	turn, err := thread.TrySubmit(ctx, cmd.Content).LiveTurn()
	if err != nil {
		return "", err
	}
	run := &ufoRun{turn: turn, thread: thread, conversation: huddle.Config.UFOConversation, state: ufoState(history)}
	run.state.Status = "running"
	run.state.Messages = append(run.state.Messages, durable.Message{ID: turn.UID(), Role: "user", Content: cmd.Content})
	e.runs[uid] = run
	e.publish(uid, run.state)
	go h.watchUFO(uid, run)
	// UFO has already accepted the turn. Record the receipt even if the socket goes away.
	receiptCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := h.store.db.ExecContext(receiptCtx, `INSERT INTO huddle_ufo_submissions VALUES (?, ?, ?, ?)`, uid, cmd.RequestID, digest, turn.UID()); err != nil {
		slog.Error("save UFO submission receipt", "uid", uid, "error", err)
	}
	return turn.UID(), nil
}

func (h *Chat) watchUFO(uid string, run *ufoRun) {
	e := h.store.ufo
	ctx := context.Background()
	if turn, ok := run.turn.(ufo.EventTurn); ok {
		for event, err := range turn.EventsIter(ctx, ufo.EventOptions{ReplayUnfinished: true, IncludeTextDeltas: true}) {
			if err != nil {
				break
			}
			e.mu.Lock()
			messages := slices.Clone(run.state.Messages)
			var changed bool
			id := func(id ufo.AssistantID) string { return fmt.Sprintf("%s:live:%d", turn.UID(), id) }
			last := len(messages) - 1
			switch event := event.(type) {
			case ufo.AssistantTextDelta:
				if messages[last].ID != id(event.AssistantID) {
					messages = append(messages, durable.Message{ID: id(event.AssistantID), Role: "assistant"})
					last++
				}
				messages[last].Content += event.Text
				changed = true
			case ufo.AssistantFinished:
				run.state.ContextUsage = ufoContextUsage(event.Step.ContextWindow)
				run.state.SessionUsage = ufoSessionUsage(run.state.SessionUsage, event.Step.ContextWindow.Usage)
				msg := ufoAssistant(id(event.AssistantID), event.Step)
				if messages[last].ID == msg.ID {
					messages[last] = msg
				} else {
					messages = append(messages, msg)
				}
				changed = true
			case ufo.ToolFinished:
				// Copy nested slices before modifying an already-published projection.
				for i := len(messages) - 1; i >= 0 && messages[i].Role != "user"; i-- {
					messages[i].ToolCalls = slices.Clone(messages[i].ToolCalls)
					ufoUpdateTool(messages[i:i+1], event.Tool.Result, "")
				}
				changed = true
			}
			if changed {
				run.state.Messages = messages
				e.publish(uid, run.state)
			}
			e.mu.Unlock()
		}
	}
	_, turnErr := run.turn.Wait(ctx)
	history, err := run.thread.History(ctx)
	state := run.state
	if err == nil && len(history) > 0 && history[len(history)-1].UID == run.turn.UID() {
		// Use committed steps for all terminal outcomes, so live and reloaded
		// attempts expose the same tool result handles and status.
		state = ufoState(history)
		if turnErr == nil {
			if _, err := h.RecordFinishedReply(ctx, uid, state.FinishedReplyID); err != nil {
				slog.Warn("record UFO reply", "uid", uid, "error", err)
			}
		}
	} else {
		// Preserve the live transcript if finalization or the history read failed.
		state.Status, state.Error = "failed", "Could not reload the saved UFO turn"
		if turnErr != nil {
			state.Error = turnErr.Error()
		}
		state.Messages = slices.Clone(state.Messages)
		for i := len(state.Messages) - 1; i >= 0; i-- {
			msg := &state.Messages[i]
			if msg.Role == "user" {
				msg.AttemptStatus, msg.AttemptFailure = "failed", state.Error
				if errors.Is(turnErr, ufo.ErrTurnCanceled) {
					msg.AttemptStatus = "interrupted"
				}
				break
			}
			msg.ToolCalls = slices.Clone(msg.ToolCalls)
			for j := range msg.ToolCalls {
				if msg.ToolCalls[j].Status == "running" {
					msg.ToolCalls[j].Status = "interrupted"
				}
			}
		}
	}
	e.mu.Lock()
	delete(e.runs, uid)
	e.publish(uid, state)
	e.mu.Unlock()
}

func (e *ufoEngine) toolResult(ctx context.Context, config *durable.Config, entryID string) (durable.ToolResult, error) {
	history, err := e.history(ctx, config)
	if err != nil {
		return durable.ToolResult{}, err
	}
	id, _ := strconv.ParseUint(entryID, 10, 53)
	turn, position := int(id>>24)-1, int(id&((1<<24)-1))-1
	if turn >= 0 && turn < len(history) && position >= 0 && position < len(history[turn].Steps) {
		if result, ok := history[turn].Steps[position].(ufo.ToolResultStep); ok {
			for _, step := range history[turn].Steps[:position] {
				if msg, ok := step.(ufo.AssistantStep); ok {
					for _, call := range msg.ToolCalls {
						if call.ID != result.CallID {
							continue
						}
						text := string(result.Output)
						if text == "" {
							text = result.Summary
						}
						block, _ := json.Marshal(map[string]string{"type": "text", "text": text})
						return durable.ToolResult{EntryID: entryID, CallID: call.ID, Name: call.Name, Content: []json.RawMessage{block}, IsError: result.Status == ufo.ToolCallFailed}, nil
					}
				}
			}
		}
	}
	return durable.ToolResult{}, &durable.Error{Code: "not_found", Message: "Tool result not found"}
}

func (e *ufoEngine) transcript(ctx context.Context, config *durable.Config) ([]pwkhistory.TranscriptEntry, error) {
	history, err := e.history(ctx, config)
	if err != nil {
		return nil, err
	}
	entries := []pwkhistory.TranscriptEntry{}
	for _, turn := range history {
		entries = append(entries, pwkhistory.TranscriptEntry{Role: "user", Text: turn.Input})
		for _, step := range turn.Steps {
			if reply, ok := step.(ufo.AssistantStep); ok && reply.Text != "" {
				entries = append(entries, pwkhistory.TranscriptEntry{Role: "assistant", Text: reply.Text})
			}
		}
	}
	return entries, nil
}
