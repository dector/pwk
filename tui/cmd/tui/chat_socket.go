package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/coder/websocket"

	"pwk/tui/internal/fantail"
)

type serverEvent struct {
	queueSummary
	Lifecycle    string          `json:"lifecycle"`
	Commands     []helpCommand   `json:"commands"`
	Type         string          `json:"type"`
	Huddle       huddle          `json:"huddle"`
	Revision     uint64          `json:"revision"`
	State        chatState       `json:"state"`
	RequestID    string          `json:"requestId"`
	SubmissionID string          `json:"submissionId"`
	Tone         chatTone        `json:"tone"`
	Code         string          `json:"code"`
	Message      string          `json:"message"`
	Content      string          `json:"content"`
	Timestamp    int64           `json:"timestamp"`
	Activity     string          `json:"activity"`
	Startup      *startupPreview `json:"startup"`
	Worker       workerEntry     `json:"worker"`
	Workers      []workerEntry   `json:"workers"`
}
type command struct {
	ReplyID      uint64   `json:"replyId,omitempty"`
	Type         string   `json:"type"`
	RequestID    string   `json:"requestId"`
	Content      string   `json:"content,omitempty"`
	Tone         chatTone `json:"tone,omitempty"`
	Tool         string   `json:"tool,omitempty"`
	Private      bool     `json:"private,omitempty"`
	QueueItemID  string   `json:"queueItemId,omitempty"`
	QueueVersion int      `json:"queueVersion,omitempty"`

	recalledDraft string // Client-only: edited queue text to restore after acknowledgement.
	shellDraft    string // Original composer text, including the prefix.
	workerDraft   string // Original /worker input.
	startsHuddle  bool   // Client-only: distinguish /start from a no-op on an active huddle.
	keepDraft     bool   // Client-only: the command did not come from the composer.
}

type dialResult struct {
	generation uint64
	conn       *websocket.Conn
	err        error
}
type socketEvent struct {
	generation uint64
	event      serverEvent
	err        error
}
type writeResult struct {
	generation uint64
	command    command
	err        error
}

func (c *chatScreen) disconnect() {
	if q := c.queueView; q != nil {
		q.stop()
		q.notice = ""
		if q.edit != nil && q.edit.request != nil {
			q.edit.stop()
			q.edit.err = fmt.Errorf("disconnected")
		}
	}
	c.git.stop()
	if c.cancel != nil {
		c.cancel()
		c.cancel = nil
	}
	if c.conn != nil {
		_ = c.conn.CloseNow()
		c.conn = nil
	}
	c.tools.loading = nil
	if c.shellRunning() {
		c.pending = nil // Never replay a command that might already have run.
	}
	c.ready, c.connecting, c.writing = false, false, false
	c.activity = ""
	c.workers = nil
	c.startup = nil
	c.seenReplyID = 0
	c.animationFrame, c.animationPending = 0, false
	c.interruptUntil, c.interruptNoticeUntil = time.Time{}, time.Time{}
	c.interruptRequestID = ""
	c.steerUntil = time.Time{}
}
func (m model) openHuddle(s huddle) (tea.Model, tea.Cmd) {
	m.closeGitloom()
	m.preview.stop()
	m.git.stop()
	if m.drafts == nil {
		m.drafts = make(map[string]*chatScreen)
	}
	c := m.drafts[s.UID]
	if c == nil {
		c = &chatScreen{motto: pickStartupMotto()}
		if m.draftStore != "" {
			m.loadDraft(c, s.UID)
		}
		m.drafts[s.UID] = c
	}
	c.huddle = s
	c.composerSize = composerNormal
	m.chat = c
	// Fall back to uploading here if the terminal didn't answer the
	// startup keyboard query.
	var logo tea.Cmd
	if m.kittyLogoTries == 0 {
		logo = m.queueKittyLogo()
	}
	next, connect := m.connectChat()
	return next, tea.Batch(logo, connect)
}
func (m model) connectChat() (tea.Model, tea.Cmd) {
	c := m.chat
	c.disconnect()
	m.generation++
	c.generation = m.generation
	c.ctx, c.cancel = context.WithCancel(context.Background())
	c.connecting, c.notice = true, "Connecting…"
	dial := m.dialChat(c, huddleSocketURL(m.serverURL, c.huddle.UID))
	return m, tea.Batch(dial, m.startDraftSync(c, false), m.loadSidebarGit())
}

func (m model) dialChat(c *chatScreen, endpoint string) tea.Cmd {
	ctx, generation := c.ctx, c.generation
	return func() tea.Msg {
		dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		conn, _, err := websocket.Dial(dialCtx, endpoint, &websocket.DialOptions{HTTPClient: m.client})
		if conn != nil {
			conn.SetReadLimit(16 << 20)
			// Also cover a successful dial whose result arrives after leaving
			// the screen (or after the program has stopped processing messages).
			go func() { <-ctx.Done(); _ = conn.CloseNow() }()
		}
		return dialResult{generation, conn, err}
	}
}
func readSocket(c *chatScreen) tea.Cmd {
	ctx, conn, generation := c.ctx, c.conn, c.generation
	return func() tea.Msg {
		_, data, err := conn.Read(ctx)
		var event serverEvent
		if err == nil {
			err = json.Unmarshal(data, &event)
		}
		return socketEvent{generation, event, err}
	}
}
func writeSocket(c *chatScreen, cmd command) tea.Cmd {
	c.writing = true
	ctx, conn, generation := c.ctx, c.conn, c.generation
	return func() tea.Msg {
		writeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		data, err := json.Marshal(cmd)
		if err == nil {
			err = conn.Write(writeCtx, websocket.MessageText, data)
		}
		return writeResult{generation, cmd, err}
	}
}
func (m model) markVisibleReplySeen() tea.Cmd {
	c := m.chat
	if c == nil || !c.ready || c.conn == nil || c.writing || m.terminalBlurred || c.composerSize == composerMax && !c.composerListOpen() ||
		m.blackout.active || m.gitloom != nil || m.rename != nil || m.sidebarExclusive() || c.timeline || c.scroll != 0 || c.jumpToTop || c.jumpToLatest || c.showInfo || c.showHelp || c.showTools || c.showShortcuts || c.sidebarDialog || c.palette != nil || c.filePicker != nil || c.draftReview != nil || c.subHuddlePeek() != nil {
		return nil
	}
	id := c.state.FinishedReplyID
	if id <= c.seenReplyID {
		return nil
	}
	c.seenReplyID = id
	return writeSocket(c, command{Type: "mark_reply_seen", RequestID: newRequestID(), ReplyID: id})
}

func (m model) updateSocket(msg tea.Msg) (tea.Model, tea.Cmd) {
	c := m.chat
	switch msg := msg.(type) {
	case dialResult:
		if c == nil || c.generation != msg.generation {
			if msg.conn != nil {
				_ = msg.conn.CloseNow()
			}
			return m, nil
		}
		c.connecting = false
		if msg.err != nil {
			c.disconnect()
			c.notice = "Connect failed: " + msg.err.Error()
			return m, nil
		}
		c.conn, c.notice = msg.conn, "Waiting for snapshot…"
		return m, readSocket(c)
	case socketEvent:
		if c == nil || c.generation != msg.generation || c.conn == nil {
			return m, nil
		}
		if msg.err != nil {
			priorNotice := c.notice
			wasReady, shellRunning := c.ready, c.shellRunning()
			c.disconnect()
			c.notice = "Disconnected: " + msg.err.Error() + " · Ctrl+R reconnect"
			if shellRunning {
				c.notice = "Shell result unknown; check before running again · Ctrl+R reconnect"
			} else if !wasReady && priorNotice != "" && priorNotice != "Waiting for snapshot…" {
				c.notice = priorNotice + " · Ctrl+R reconnect"
			}
			return m, nil
		}
		e := msg.event
		var interruptTimer, gitRefresh, queueRefresh, childRefresh tea.Cmd
		switch e.Type {
		case "activity":
			c.activity = e.Activity
		case "queue":
			c.queue = e.queueSummary
			if c.ready {
				queueRefresh = m.loadQueuePreviews()
			}
		case "huddle":
			m.historyDirty = m.historyDirty || c.huddle.Completed != e.Huddle.Completed
			cwdChanged := c.huddle.CWD != e.Huddle.CWD
			c.huddle, c.startup = e.Huddle, e.Startup
			if cwdChanged {
				c.git.stop()
				gitRefresh = m.loadSidebarGit()
			}
			for _, huddles := range [][]huddle{m.huddles, m.historyCandidates} {
				for i := range huddles {
					if huddles[i].UID == e.Huddle.UID {
						presence := huddles[i].hasMessages
						huddles[i] = e.Huddle
						huddles[i].hasMessages = presence
						break
					}
				}
			}
		case "snapshot", "update":
			gitRefresh, queueRefresh = m.applySocketState(e)
		case "worker_history":
			c.workers = e.Workers
			for _, entry := range c.workers {
				c.acknowledgeWorker(entry)
			}
		case "worker":
			c.updateWorker(e.Worker)
			c.acknowledgeWorker(e.Worker)
			if e.Worker.Status != "running" {
				gitRefresh = m.loadSidebarGit()
				if c.notice == "Cancelling worker…" {
					c.notice = ""
				}
			}
			if e.Worker.ChildUID != "" && c.subs != nil {
				childRefresh = m.loadChatSubHuddles()
			}
		case "worker_cancel_requested":
			if c.interruptRequestID != "" && e.RequestID == c.interruptRequestID {
				c.interruptRequestID = ""
				if c.activeWorker() != "" {
					c.notice = "Cancelling worker…"
				}
			}
		case "shell_result":
			if c.shellRunning() && e.RequestID == c.pending.RequestID {
				if c.pending.Private {
					const limit = 20
					if len(c.privateShell) >= limit {
						c.privateShell = slices.Delete(c.privateShell, 0, 1)
					}
					c.privateShell = append(c.privateShell, chatMessage{Timestamp: e.Timestamp, Content: e.Content})
				}
				if c.pending.matchesDraft(c.draft) {
					c.draft, c.cursor = "", 0
				}
				c.pending = nil
				c.notice = ""
				gitRefresh = m.loadSidebarGit()
			}
		case "help":
			if c.pending != nil && c.pending.Type == "help" && e.RequestID == c.pending.RequestID {
				if c.pending.matchesDraft(c.draft) {
					c.draft, c.cursor = "", 0
				}
				c.pending = nil
				c.help, c.helpState = e.Commands, e.Lifecycle
				c.showHelp, c.showInfo, c.showTools, c.infoScroll = true, false, false, 0
				c.blurSidebar()
				c.notice = ""
			}
		case "notice":
			c.ghost = e.Content
			if c.pending != nil && e.RequestID == c.pending.RequestID {
				if c.pending.matchesDraft(c.draft) {
					c.draft, c.cursor = "", 0
				}
				c.pending = nil
				c.notice = ""
			}
		case "ack":
			interruptTimer = m.applySocketAck(e)
		case "error":
			queueRefresh = m.applySocketError(e)
		}
		if !c.canInterrupt() {
			c.interruptDisarmed = true
		}
		return m, tea.Batch(readSocket(c), m.syncComposerAnimation(), interruptTimer, gitRefresh, queueRefresh, childRefresh)
	case writeResult:
		if c == nil || c.generation != msg.generation || c.conn == nil {
			return m, nil
		}
		c.writing = false
		if msg.err != nil {
			c.disconnect()
			if msg.command.Type == "interrupt" || msg.command.Type == "cancel_worker" {
				c.notice = "Interrupt uncertain: " + msg.err.Error() + " · Ctrl+R reconnect"
			} else if msg.command.Type == "shell" {
				c.notice = "Shell result unknown; check before running again · Ctrl+R reconnect"
			} else {
				c.notice = "Send uncertain: " + msg.err.Error() + " · reconnect then Alt+R to retry same request"
			}
		}
	}
	return m, nil
}

func (m model) applySocketState(e serverEvent) (gitRefresh, queueRefresh tea.Cmd) {
	c := m.chat
	if e.Type != "snapshot" && (!c.ready || e.Revision <= c.revision) {
		return nil, nil
	}

	newReply := e.State.FinishedReplyID > c.state.FinishedReplyID
	turnEnded := c.ready && (c.composerBusy() && e.State.Status != "running" || newReply)
	if m.fantailEnabled && e.Type == "update" {
		if newReply && m.terminalBlurred {
			m.fantail.SetFinishedWhileBlurred(true)
		}
		m.fantail.ObserveFailures(fantailTools(c.state, false), fantailTools(e.State, false))
	}
	if !c.steerUntil.IsZero() && (turnEnded || e.State.Status != "running") {
		// Suppress the second tap even if another run starts before it.
		c.steerRunEnded = true
	}
	c.observeFollowState(e.State, e.Type == "update" && newReply)
	c.state, c.revision, c.ready = e.State, e.Revision, true
	if turnEnded {
		c.interruptDisarmed = true
		gitRefresh = m.loadSidebarGit()
	}
	if e.Type == "snapshot" {
		queueRefresh = m.loadQueuePreviews()
		// Normal opens already acknowledge the snapshot on the server.
		c.seenReplyID = max(c.seenReplyID, e.State.FinishedReplyID)
	}
	c.notice = ""
	return gitRefresh, queueRefresh
}

func (m model) applySocketAck(e serverEvent) tea.Cmd {
	c := m.chat
	var interruptTimer tea.Cmd
	if c.interruptRequestID != "" && e.RequestID == c.interruptRequestID {
		interruptTimer = c.confirmInterrupt()
	}
	if c.pending == nil || e.RequestID != c.pending.RequestID {
		return interruptTimer
	}

	if c.pending.Tone != "" && e.Tone != "" {
		// The worker commits the tone with the prompt, before acknowledging it.
		c.state.Tone = e.Tone
		if c.toneSelection == c.pending.Tone {
			c.toneSelection = ""
		}
	}
	if c.pending.matchesDraft(c.draft) {
		c.draft, c.cursor = "", 0
	}
	if m.fantailEnabled {
		if c.pending.startsHuddle {
			c.fantailHatch = fantail.HatchPending
		} else if c.pending.Type == "submit" {
			m.fantail.AcknowledgeSubmission(c.huddle.UID, e.SubmissionID, c.pending.Content)
		}
	}
	c.notice = "Accepted"
	if c.pending.Type == "enqueue" {
		c.notice = "Prompt queued"
	} else if c.pending.Type == "send_queued" {
		c.notice = "Queued prompt sent"
		mode := autoScroll
		if c.scrollMode == follow && c.state.Status == "running" {
			mode = follow
		}
		c.scrollToBottom(mode)
		if q := c.queueView; q != nil {
			q.notice = c.notice
		}
	} else if c.recallingQueuedPrompt() {
		c.replaceDraft(c.pending.recalledDraft)
		c.closeQueue()
		c.blurSidebar()
		c.notice = "Prompt moved to input · Not sent"
	} else if c.pending.Type == "edit_queued" {
		c.notice = "Queued prompt saved"
		if q := c.queueView; q != nil {
			q.notice = c.notice
			if e := q.edit; e != nil && e.id == c.pending.QueueItemID && e.version == c.pending.QueueVersion {
				e.saved, e.version = c.pending.Content, c.pending.QueueVersion+1
			}
		}
	} else if c.pending.Type == "add_tool" {
		c.notice = "Tool enabled: " + c.pending.Tool
	} else if c.pending.Type == "add_basic" {
		c.notice = "Basic tools enabled: read, bash, edit, write"
	} else if c.pending.Type == "toggle_preset" {
		c.notice = ""
	}
	c.pending = nil
	return interruptTimer
}

func (m model) applySocketError(e serverEvent) tea.Cmd {
	c := m.chat
	if e.RequestID == c.interruptRequestID {
		c.interruptRequestID = ""
	}
	c.notice = e.Code + ": " + e.Message
	if c.pending == nil || e.RequestID != c.pending.RequestID {
		return nil
	}

	var queueRefresh tea.Cmd
	queueCommand := c.pending.Type == "send_queued" || c.pending.Type == "edit_queued" || c.recallingQueuedPrompt()
	if c.pending.Type == "send_queued" && e.Code == "busy" {
		c.notice = "Agent is Busy"
	}
	if queueCommand && (e.Code == "queue_conflict" || e.Code == "not_found") {
		queueRefresh = m.loadQueuePreviews()
	}
	if c.shellRunning() {
		c.pending = nil
		return queueRefresh
	}
	switch e.Code {
	case "busy", "idle", "invalid_command", "invalid_request", "not_found", "not_started", "config_frozen", "configuration", "queue_conflict":
		c.pending = nil
	default:
		// A timeout or worker failure can follow a durable admission.
		// Retrying must retain the original id, even after reconnect.
		c.notice += " · Alt+R retry original request"
	}
	if queueCommand && c.queueView != nil {
		c.queueView.notice = c.notice
	}
	return queueRefresh
}

func newRequestID() string {
	var b [16]byte
	// crypto/rand.Read never returns an error on supported Go platforms.
	_, _ = rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
