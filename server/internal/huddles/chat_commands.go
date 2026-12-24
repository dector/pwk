package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

type chatCommand struct {
	FailureID    string         `json:"failureId,omitempty"`
	ReplyID      uint64         `json:"replyId,omitempty"`
	Type         string         `json:"type"`
	RequestID    string         `json:"requestId"`
	Content      string         `json:"content"`
	Tone         pwkpolicy.Tone `json:"tone,omitempty"`
	Tool         string         `json:"tool,omitempty"`
	ToolChanges  []string       `json:"toolChanges,omitempty"`
	SkillChanges []string       `json:"skillChanges,omitempty"`
	Spanish      *bool          `json:"spanish,omitempty"`
	Private      bool           `json:"private,omitempty"`
	QueueItemID  string         `json:"queueItemId,omitempty"`
	QueueVersion int            `json:"queueVersion,omitempty"`
}

func validQueueItemID(id string) bool {
	return len(id) <= 256 && strings.TrimSpace(id) != ""
}

func (cmd chatCommand) changesSettings() bool {
	return len(cmd.ToolChanges) != 0 || len(cmd.SkillChanges) != 0 || cmd.Spanish != nil
}

func (cmd chatCommand) enqueues() bool {
	return cmd.Type == "enqueue" || cmd.Type == "enqueue_auto"
}

func (cmd chatCommand) queueMutation() bool {
	return cmd.enqueues() || cmd.Type == "edit_queued" || cmd.Type == "send_queued" || cmd.Type == "recall_queued"
}

type shellResultFrame struct {
	Type      string `json:"type"`
	RequestID string `json:"requestId"`
	Content   string `json:"content,omitempty"`
	Timestamp int64  `json:"timestamp,omitempty"`
}
type ackFrame struct {
	Type         string         `json:"type"`
	RequestID    string         `json:"requestId"`
	SubmissionID string         `json:"submissionId,omitempty"`
	Tone         pwkpolicy.Tone `json:"tone,omitempty"`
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

func huddleCommands(huddle Huddle) []helpCommand {
	if usesUFO(huddle.Config) {
		commands := []helpCommand{
			{Command: "/help", Description: "Show commands available in this huddle state"},
			{Command: "/info", Description: "Show huddle configuration"},
			{Command: "/tools", Description: "Browse tool calls and results"},
		}
		if huddle.Lifecycle == "created" {
			commands = append(commands, helpCommand{Command: "/start", Description: "Start without sending a prompt (the first plain prompt also starts the huddle)"})
		}
		return commands
	}
	commands := []helpCommand{
		{Command: "/help", Description: "Show commands available in this huddle state"},
		{Command: "/info", Description: "Show huddle configuration"},
		{Command: "/new", Description: "Complete this huddle and open the new huddle form (TUI)"},
		{Command: "/tools", Description: "Browse tool calls and load completed results (TUI)"},
		{Command: "/set", Description: "Show current model, reasoning level, and settings usage"},
		{Command: "/set model <model>", Description: "Change the model"},
		{Command: "/set default", Description: "Switch to the server's default model"},
		{Command: "/set reason <level>", Description: "Change the reasoning level"},
		{Command: "/set mod <model> <reason>", Description: "Change model and reasoning together"},
	}
	if huddle.Lifecycle == "created" || huddle.Lifecycle == "started" {
		usage := toolToggleUsage()
		commands = append(commands,
			helpCommand{Command: "/tool " + usage, Description: "Enable (+) or disable (-) a tool while idle"},
			helpCommand{Command: "/t " + usage, Description: "Alias for /tool"})
	}
	if huddle.Lifecycle == "created" {
		commands = append(commands,
			helpCommand{Command: "/start", Description: "Start without sending a prompt (the first plain prompt also starts the huddle)"},
			helpCommand{Command: modeCommand, Description: "Choose whether to load AGENTS.md at startup"},
			helpCommand{Command: "/+tool <read|bash|edit|write|grep|find|ls|worker|codemode_js|codemode_py|web_search|web_fetch>", Description: "Enable one tool before /start"},
			helpCommand{Command: "/++basic", Description: "Select Basic tools: read, bash, edit, write, codemode_js, codemode_py (not sandboxed), web_search, and web_fetch"})
	}
	if huddle.Lifecycle == "started" {
		commands = append(commands,
			helpCommand{Command: "/handoff", Description: "Move task context to a fresh top-level huddle"},
			helpCommand{Command: "/worker <prompt>", Description: "Run a task in a sub-huddle and wait for its answer"})
	}
	if huddle.Lifecycle == "started" && huddle.Config != nil && slices.Contains(huddle.Config.Tools, "bash") {
		commands = append(commands,
			helpCommand{Command: "! <command>", Description: "Run Bash in the huddle; include the result in agent context"},
			helpCommand{Command: "!! <command>", Description: "Run Bash in the huddle; show the result only here"})
	}
	return commands
}

func engineError(requestID string, err error) errorFrame {
	code, message := "engine_error", "engine request failed"
	var e *durable.Error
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
func (h *Chat) readCommands(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, uid string, peek bool, readOnly *atomic.Bool, send func(any)) {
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
		if readOnly.Load() && cmd.Type != "help" && (peek || cmd.Type != "set" || !isModelSelection(cmd.Content)) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "read_only", Message: "Saved model unavailable; choose a replacement before sending"})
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
		if cmd.Type == "submit" && content == "/handoff" && peek {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "/handoff requires a non-peek connection"})
			continue
		}
		if cmd.changesSettings() && (peek || cmd.Type != "submit" || content == "" || strings.HasPrefix(content, "/") || strings.HasPrefix(content, "!")) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "Tool, skill and Spanish changes require a direct chat message"})
			continue
		}
		if cmd.Tone != "" && (cmd.Type != "submit" || peek || !cmd.Tone.Valid() || content == "" || strings.HasPrefix(content, "/") || strings.HasPrefix(content, "!")) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "tone requires a direct chat message and must be raw, iterate, or tell"})
			continue
		}
		if cmd.Type == "continue" && (peek || cmd.Content != "" || strings.TrimSpace(cmd.FailureID) == "" || len(cmd.FailureID) > 256) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "continue requires a failed run and a non-peek connection"})
			continue
		}
		if cmd.Type == "steer" && (content == "" || strings.HasPrefix(content, "/") || strings.HasPrefix(content, "!")) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "steer requires a chat message, not a slash command or shell input"})
			continue
		}
		if cmd.queueMutation() {
			plainPrompt := content != "" && !strings.HasPrefix(content, "/") && !strings.HasPrefix(content, "!")
			if peek || (cmd.enqueues() || cmd.Type == "edit_queued") && !plainPrompt ||
				cmd.Type == "recall_queued" && cmd.Content != "" ||
				!cmd.enqueues() && (!validQueueItemID(cmd.QueueItemID) || cmd.QueueVersion < 1) {
				send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "invalid prompt queue command"})
				continue
			}
		}
		if strings.TrimSpace(cmd.RequestID) == "" || len(cmd.RequestID) > 256 || strings.HasPrefix(cmd.RequestID, "pwk:queue:") || strings.HasPrefix(cmd.RequestID, agentWorkerPrefix) || strings.HasPrefix(cmd.RequestID, toolSendPrefix) ||
			(cmd.Type != "submit" && cmd.Type != "steer" && cmd.Type != "continue" && cmd.Type != "interrupt" && cmd.Type != "start" && cmd.Type != "add_tool" && cmd.Type != "add_basic" && cmd.Type != "toggle_preset" && cmd.Type != "toggle_backend" && cmd.Type != "help" && cmd.Type != "set" && cmd.Type != "shell" && cmd.Type != "worker" && cmd.Type != "cancel_worker" && !cmd.queueMutation()) ||
			((cmd.Type == "submit" || cmd.Type == "set" || cmd.Type == "shell") && content == "") ||
			(cmd.Type == "add_tool" && strings.TrimSpace(cmd.Tool) == "") ||
			(cmd.Type == "shell" && (peek || strings.ContainsRune(cmd.Content, 0))) || (cmd.Type == "toggle_backend" && peek) {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "requestId is required; submit, set and shell require content; add_tool requires tool; shell requires a non-peek connection and no NUL bytes"})
			continue
		}
		done := h.admitWork(uid)
		if done == nil {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "server_shutting_down", Message: "Server is shutting down"})
			continue
		}
		if cmd.Type == "worker" || cmd.Type == "cancel_worker" {
			if peek || content == "" || strings.ContainsRune(content, 0) || cmd.Type == "cancel_worker" && len(cmd.Content) > 256 {
				send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "worker requires a prompt, or an active request ID to cancel, and a non-peek connection"})
			} else if cmd.Type == "cancel_worker" {
				h.cancelWorker(uid, cmd, send)
			} else if h.admitWorker(ctx, uid, cmd, send, done) {
				continue // The worker releases admission when its result is persisted.
			}
			done()
			continue
		}
		unlock, err := h.store.tryLockHuddle(uid)
		if err != nil {
			done()
			send(engineError(cmd.RequestID, err))
			continue
		}
		if h.workerActive(uid) && cmd.Type != "help" {
			unlock()
			done()
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "busy", Message: "A worker is running in this huddle"})
			continue
		}
		// Reserve admission before another draft can be queued.
		go func() {
			defer done()
			defer unlock()
			h.processCommand(ctx, uid, cmd, send)
		}()
	}
}

// The reader holds the huddle lock across this call, including activity cleanup.
func (h *Chat) processCommand(ctx context.Context, uid string, cmd chatCommand, send func(any)) {
	if ctx.Err() != nil {
		return
	}
	if cmd.Type == "shell" || cmd.Type == "continue" || cmd.queueMutation() || cmd.changesSettings() {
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
		send(helpFrame{Type: "help", RequestID: cmd.RequestID, Lifecycle: huddle.Lifecycle, Commands: huddleCommands(huddle)})
		return
	}
	huddle, err := h.configuredHuddle(callCtx, uid)
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if cmd.Type == "toggle_backend" {
		h.toggleBackend(callCtx, huddle, cmd, send)
		return
	}
	if usesUFO(huddle.Config) {
		h.processUFO(callCtx, huddle, cmd, send)
		return
	}
	if cmd.Type == "submit" {
		if fields := strings.Fields(cmd.Content); len(fields) > 0 {
			switch fields[0] {
			case "/mode":
				cmd.Type = "mode"
			case "/t", "/tool":
				cmd.Type = "toggle_tool"
			}
		}
	}
	if cmd.Type == "set" || cmd.Type == "mode" || cmd.Type == "toggle_preset" || cmd.Type == "toggle_tool" {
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
	var nextTools []string
	if cmd.changesSettings() {
		policy := policyOperations(h.engine)
		if policy.SubmitWithTools == nil || policy.ToolSubmitReceipt == nil {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "This engine does not support settings changes on send"})
			return
		}
		nextTools, err = applyToolChanges(huddle.Config.Tools, cmd.ToolChanges)
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
	}
	var planned *durable.Config
	text := strings.TrimSpace(cmd.Content)
	autoStart := huddle.Lifecycle == "created" && cmd.Type == "submit" &&
		text != "" && !strings.HasPrefix(text, "/") && !strings.HasPrefix(text, "!")
	if huddle.Lifecycle != "started" && (cmd.Type == "start" || autoStart) {
		if autoStart {
			defer h.prepareActivity(uid)()
		}
		config, err := resolveStartConfig(*huddle.Config)
		if err == nil && len(cmd.SkillChanges) > 0 {
			next := config
			next.Tools = nextTools
			err = applySkillChanges(&next, cmd.SkillChanges)
			planned = &next
		}
		if err == nil {
			var sub *durable.Subscription
			sub, err = h.startHuddle(callCtx, uid, config)
			if err == nil {
				sub.Cancel()
			}
		}
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		// Submit under the same huddle lock, using the newly frozen config.
		huddle.Config, huddle.Lifecycle = &config, "started"
	}
	if cmd.Type == "start" {
		send(ackFrame{Type: "ack", RequestID: cmd.RequestID})
		return
	}
	if huddle.Lifecycle != "started" {
		send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "not_started", Message: "huddle is in preview; use /start first"})
		return
	}
	if cmd.queueMutation() {
		queue := policyOperations(h.engine).Queue
		workspaceKey := huddle.Config.WorkspaceKey()
		if !queue.Available() || workspaceKey == "" {
			send(errorFrame{Type: "error", RequestID: cmd.RequestID, Code: "invalid_command", Message: "Prompt queues require a V2 huddle"})
			return
		}
		var submissionID string
		var sentPrompt string
		if cmd.enqueues() {
			_, submissionID, err = queue.PromptQueue(callCtx, uid, workspaceKey, cmd.RequestID, cmd.Content, cmd.Type == "enqueue_auto")
			sentPrompt = cmd.Content
		} else if cmd.Type == "recall_queued" {
			_, err = queue.RecallQueueItem(callCtx, uid, workspaceKey, cmd.QueueItemID, cmd.QueueVersion, cmd.RequestID)
		} else {
			sendItem := cmd.Type == "send_queued"
			content := cmd.Content
			if sendItem {
				if huddle.autoTitlePending {
					// Sending removes the queue item; read the exact version first.
					item, lookupErr := queue.QueueItem(callCtx, uid, workspaceKey, cmd.QueueItemID)
					if lookupErr == nil && item.Version == cmd.QueueVersion {
						sentPrompt = item.Content
					}
				}
				content = ""
			}
			_, submissionID, err = queue.ChangeQueueItem(callCtx, uid, workspaceKey, cmd.QueueItemID, cmd.QueueVersion, content, sendItem)
		}
		if err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		if submissionID != "" && (huddle.Archived || huddle.Completed) {
			if err := h.store.Reactivate(callCtx, uid); err != nil {
				send(engineError(cmd.RequestID, err))
				return
			}
			h.notifyChanged(uid)
		}
		send(ackFrame{Type: "ack", RequestID: cmd.RequestID, SubmissionID: submissionID})
		if submissionID != "" {
			h.maybeAutoTitle(huddle, sentPrompt)
		}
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
	var submission pwkpolicy.SubmissionReceipt
	var inputID durable.SubmissionID
	switch cmd.Type {
	case "submit":
		if text == "/handoff" {
			inputID, err = h.submitHandoff(callCtx, uid, *huddle.Config, cmd.RequestID)
		} else if nextTools != nil {
			submission, err = h.submitToolChanges(callCtx, huddle, cmd, nextTools, planned)
		} else if tone := toneTransition(cmd.Tone); tone != nil {
			if submit := policyOperations(h.engine).SubmitWithTone; submit != nil {
				submission, err = submit(callCtx, uid, *huddle.Config, cmd.RequestID, cmd.Content, *tone)
			} else {
				err = &durable.Error{Code: "invalid_command", Message: "This engine does not support tone transitions"}
			}
		} else {
			inputID, err = h.submitInput(callCtx, uid, *huddle.Config, durable.InputDraft{
				RequestID: cmd.RequestID, Content: cmd.Content, WhenBusy: durable.RejectWhenBusy,
			})
		}
	case "steer":
		inputID, err = h.submitInput(callCtx, uid, *huddle.Config, durable.InputDraft{
			RequestID: cmd.RequestID, Content: cmd.Content, WhenBusy: durable.SteerWhenBusy, WhenIdle: durable.RejectWhenIdle,
		})
	case "continue":
		if engine, ok := h.engine.(continueEngine); ok {
			submission.ID, err = engine.Continue(callCtx, uid, *huddle.Config, cmd.RequestID, cmd.FailureID)
		} else {
			err = &durable.Error{Code: "invalid_command", Message: "This engine does not support continuing failed runs"}
		}
	case "interrupt":
		err = h.engine.Interrupt(callCtx, uid, *huddle.Config, cmd.RequestID)
	}
	if err != nil {
		send(engineError(cmd.RequestID, err))
		return
	}
	if (cmd.Type == "submit" || cmd.Type == "continue") && (huddle.Archived || huddle.Completed) {
		if err := h.store.Reactivate(callCtx, uid); err != nil {
			send(engineError(cmd.RequestID, err))
			return
		}
		h.notifyChanged(uid)
	}
	ack := ackFrame{Type: "ack", RequestID: cmd.RequestID, SubmissionID: submission.ID, Tone: submission.Tone}
	if inputID != "" {
		ack.SubmissionID = string(inputID)
	}
	send(ack)
	if cmd.Type == "submit" && ack.SubmissionID != "" {
		h.maybeAutoTitle(huddle, text)
	}
}
