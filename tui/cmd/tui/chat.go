package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/coder/websocket"
)

type chatMessage struct {
	ID          string     `json:"id"`
	ForkEntryID string     `json:"forkEntryId"`
	Role        string     `json:"role"`
	Content     string     `json:"content"`
	Thinking    string     `json:"thinking"`
	Timestamp   int64      `json:"timestamp"`
	ToolCalls   []toolCall `json:"toolCalls,omitempty"`
}
type contextUsage struct {
	Tokens        int64 `json:"tokens"`
	ContextWindow int64 `json:"contextWindow"`
}
type sessionUsage struct {
	Input     int64  `json:"input"`
	Output    int64  `json:"output"`
	CacheRead *int64 `json:"cacheRead"`
}
type chatState struct {
	FinishedReplyID       uint64        `json:"finishedReplyId"`
	SteeringQueued        bool          `json:"steeringQueued"`
	Messages              []chatMessage `json:"messages"`
	Status                string        `json:"status"`
	Error                 string        `json:"error"`
	UsageLimitResetAtUnix int64         `json:"usageLimitResetAtUnix"`
	ContextUsage          *contextUsage `json:"contextUsage"`
	SessionUsage          *sessionUsage `json:"sessionUsage"`
	RateLimits            *rateLimits   `json:"rateLimits"`
}
type helpCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}
type queueSummary struct {
	Count       int  `json:"count"`
	AutoAdvance bool `json:"autoAdvance"`
}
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
	Code         string          `json:"code"`
	Message      string          `json:"message"`
	Content      string          `json:"content"`
	Timestamp    int64           `json:"timestamp"`
	Activity     string          `json:"activity"`
	Startup      *startupPreview `json:"startup"`
}
type command struct {
	ReplyID      uint64 `json:"replyId,omitempty"`
	Type         string `json:"type"`
	RequestID    string `json:"requestId"`
	Content      string `json:"content,omitempty"`
	Tool         string `json:"tool,omitempty"`
	Private      bool   `json:"private,omitempty"`
	QueueItemID  string `json:"queueItemId,omitempty"`
	QueueVersion int    `json:"queueVersion,omitempty"`

	recalledDraft string // Client-only: edited queue text to restore after acknowledgement.
	shellDraft    string // Original composer text, including the prefix.
	startsHuddle  bool   // Client-only: distinguish /start from a no-op on an active huddle.
	keepDraft     bool   // Client-only: the command did not come from the composer.
}

func (cmd command) matchesDraft(draft string) bool {
	if cmd.Type == "shell" {
		return !cmd.keepDraft && cmd.shellDraft == draft
	}
	return !cmd.keepDraft && cmd.Type != "toggle_preset" && cmd.Content == draft
}

type chatScreen struct {
	huddle            huddle
	motto             string
	draft             string
	draftErr          error
	draftDirty        bool // The most recent edit has not been backed up.
	draftSync         draftSyncState
	draftReview       *draftReview
	recoveryCopy      *string
	cursor            int
	scroll            int
	jumpToTop         bool
	jumpToLatest      bool
	timeline          bool
	timelineSelection int // One-based message number; zero follows the latest.
	timelineFork      *forkSelection
	forking           *forkRequest
	forkRetries       map[string]string
	showInfo          bool
	showHelp          bool
	showTools         bool
	tools             toolPanel
	helpState         string
	help              []helpCommand
	infoScroll        int
	state             chatState
	queue             queueSummary
	queueView         *queueView
	subs              *chatSubHuddles
	privateShell      []chatMessage // Never part of the server transcript or persisted by the TUI.
	activity          string
	startup           *startupPreview
	revision          uint64
	ready             bool
	seenReplyID       uint64 // Highest reply acknowledged on this connection.
	connecting        bool
	conn              *websocket.Conn
	ctx               context.Context
	cancel            context.CancelFunc
	generation        uint64
	writing           bool
	completing        bool
	pending           *command
	notice            string
	ghost             string
	markdown          markdownCache
	startHint         markdownCache

	composerSize         composerSize
	composerTop          int
	composerManualScroll bool
	sidebarHidden        bool
	sidebarFocused       bool
	sidebarDialog        bool
	git                  gitStatsSelection
	showShortcuts        bool
	shortcutsTop         int
	palette              *chatPalette
	stash                stashedDraft

	interruptUntil       time.Time
	interruptNoticeUntil time.Time
	interruptRequestID   string
	interruptDisarmed    bool
	steerUntil           time.Time
	steerRunEnded        bool

	fantailHatch      fantailHatchState
	animationFrame    int
	animationPending  bool
	composerBusySince time.Time
	cancelBusyTimer   context.CancelFunc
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

const (
	composerAnimationInterval = time.Second / 5
	composerWorkingDelay      = 5 * time.Minute
)

type composerAnimationTick struct{ generation uint64 }
type composerWorkingTimeout struct {
	generation uint64
	busySince  time.Time
}

type steerExpired struct{ deadline time.Time }

func (c *chatScreen) showSteerWarning() bool {
	return !c.steerUntil.IsZero() && !c.steerRunEnded
}

func (c *chatScreen) composerBusy() bool {
	return c != nil && c.ready && c.state.Status == "running"
}

func (m model) composerWorking() bool {
	c := m.chat
	return c.composerBusy() && (m.terminalBlurred ||
		!c.composerBusySince.IsZero() && time.Since(c.composerBusySince) >= composerWorkingDelay)
}

func (m model) composerAnimating() bool {
	return m.chat.composerBusy() && !m.composerWorking() && terminalStylesEnabled()
}

func (c *chatScreen) syncComposerBusyTimer() tea.Cmd {
	if !c.composerBusy() {
		c.stopComposerBusyTimer()
		return nil
	}
	if !c.composerBusySince.IsZero() {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.composerBusySince, c.cancelBusyTimer = time.Now(), cancel
	msg := composerWorkingTimeout{c.generation, c.composerBusySince}
	return func() tea.Msg {
		timer := time.NewTimer(time.Until(msg.busySince.Add(composerWorkingDelay)))
		defer timer.Stop()
		select {
		case <-timer.C:
			return msg
		case <-ctx.Done():
			return nil
		}
	}
}

func (c *chatScreen) stopComposerBusyTimer() {
	if c.cancelBusyTimer != nil {
		c.cancelBusyTimer()
		c.cancelBusyTimer = nil
	}
	c.composerBusySince = time.Time{}
}

func (m model) syncComposerAnimation() tea.Cmd {
	c := m.chat
	if c == nil {
		return nil
	}
	if !m.composerAnimating() {
		c.animationFrame = 0
		return nil
	}
	if c.animationPending {
		return nil
	}
	c.animationPending = true
	tick := composerAnimationTick{generation: c.generation}
	return tea.Tick(composerAnimationInterval, func(time.Time) tea.Msg { return tick })
}

func (m model) updateComposerAnimation(msg composerAnimationTick) (tea.Model, tea.Cmd) {
	c := m.chat
	if c == nil || c.generation != msg.generation || !c.animationPending {
		return m, nil
	}
	c.animationPending = false
	if m.composerAnimating() {
		c.animationFrame = (c.animationFrame + 1) % len(composerRainbow)
	}
	return m, m.syncComposerAnimation()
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
	c.startup = nil
	c.seenReplyID = 0
	c.animationFrame, c.animationPending = 0, false
	c.interruptUntil, c.interruptNoticeUntil = time.Time{}, time.Time{}
	c.interruptRequestID = ""
	c.steerUntil = time.Time{}
	c.stopComposerBusyTimer()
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
		m.blackout.active || m.gitloom != nil || m.rename != nil || m.sidebarExclusive() || c.timeline || c.scroll != 0 || c.jumpToTop || c.jumpToLatest || c.showInfo || c.showHelp || c.showTools || c.showShortcuts || c.sidebarDialog || c.palette != nil || c.draftReview != nil || c.subHuddlePeek() != nil {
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
		var busyTimer, interruptTimer, gitRefresh, queueRefresh tea.Cmd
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
			if e.Type == "snapshot" || c.ready && e.Revision > c.revision {
				newReply := e.State.FinishedReplyID > c.state.FinishedReplyID
				turnEnded := c.ready && (c.composerBusy() && e.State.Status != "running" || newReply)
				if m.fantailEnabled && e.Type == "update" {
					if newReply && m.terminalBlurred {
						m.fantail.finishedWhileBlurred = true
					}
					m.fantail.bashFailures(c.state, e.State)
				}
				if !c.steerUntil.IsZero() && (turnEnded || e.State.Status != "running") {
					// Suppress the second tap even if another run starts before it.
					c.steerRunEnded = true
				}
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
				busyTimer = c.syncComposerBusyTimer()
				c.notice = ""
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
			if c.interruptRequestID != "" && e.RequestID == c.interruptRequestID {
				interruptTimer = c.confirmInterrupt()
			}
			if c.pending != nil && e.RequestID == c.pending.RequestID {
				if c.pending.matchesDraft(c.draft) {
					c.draft, c.cursor = "", 0
				}
				if m.fantailEnabled {
					if c.pending.startsHuddle {
						c.fantailHatch = fantailHatchPending
					} else {
						m.fantail.acknowledge(c.huddle.UID, e.SubmissionID, *c.pending)
					}
				}
				c.notice = "Accepted"
				if c.pending.Type == "enqueue" {
					c.notice = "Prompt queued"
				} else if c.pending.Type == "send_queued" {
					c.notice, c.scroll = "Queued prompt sent", 0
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
			}
		case "error":
			if e.RequestID == c.interruptRequestID {
				c.interruptRequestID = ""
			}
			c.notice = e.Code + ": " + e.Message
			if c.pending != nil && e.RequestID == c.pending.RequestID {
				queueCommand := c.pending.Type == "send_queued" || c.pending.Type == "edit_queued" || c.recallingQueuedPrompt()
				if c.pending.Type == "send_queued" && e.Code == "busy" {
					c.notice = "Agent is Busy"
				}
				if queueCommand && (e.Code == "queue_conflict" || e.Code == "not_found") {
					queueRefresh = m.loadQueuePreviews()
				}
				if c.shellRunning() {
					c.pending = nil
					break
				}
				switch e.Code {
				case "busy", "idle", "invalid_command", "invalid_request", "not_found", "not_started", "config_frozen", "configuration", "queue_conflict":
					c.pending = nil
				default:
					// A timeout or worker failure can follow a durable admission.
					// Retrying must retain the original id, even after reconnect.
					c.notice += " · Ctrl+T retry original request"
				}
				if queueCommand && c.queueView != nil {
					c.queueView.notice = c.notice
				}
			}
		}
		if !c.canInterrupt() {
			c.interruptDisarmed = true
		}
		return m, tea.Batch(readSocket(c), m.syncComposerAnimation(), busyTimer, interruptTimer, gitRefresh, queueRefresh)
	case writeResult:
		if c == nil || c.generation != msg.generation || c.conn == nil {
			return m, nil
		}
		c.writing = false
		if msg.err != nil {
			c.disconnect()
			if msg.command.Type == "interrupt" {
				c.notice = "Interrupt uncertain: " + msg.err.Error() + " · Ctrl+R reconnect"
			} else if msg.command.Type == "shell" {
				c.notice = "Shell result unknown; check before running again · Ctrl+R reconnect"
			} else {
				c.notice = "Send uncertain: " + msg.err.Error() + " · reconnect then Ctrl+T to retry same request"
			}
		}
	}
	return m, nil
}
func newRequestID() string {
	var b [16]byte
	// crypto/rand.Read never returns an error on supported Go platforms.
	_, _ = rand.Read(b[:])
	b[6] = b[6]&15 | 64
	b[8] = b[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// Positive lines scroll down; chat offsets are measured from the bottom.
func (c *chatScreen) scrollBy(lines int) {
	if c.composerSize == composerMax && !c.composerListOpen() {
		return
	}
	if c.showInfo || c.showHelp || c.showTools {
		c.infoScroll = max(0, c.infoScroll+lines)
	} else {
		c.scroll = max(0, c.scroll-lines)
	}
}

type huddleCompleted struct {
	uid string
	err error
}

func (m model) completeHuddle(uid string) tea.Cmd {
	return func() tea.Msg {
		res, err := m.client.Post(m.serverURL+"/huddles/"+url.PathEscape(uid)+"/complete", "application/json", nil)
		if err != nil {
			return huddleCompleted{uid, fmt.Errorf("complete huddle: %w", err)}
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusNoContent {
			return huddleCompleted{uid, fmt.Errorf("complete huddle: server returned %s", res.Status)}
		}
		return huddleCompleted{uid, nil}
	}
}

func (m model) updateChatKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	c := m.chat
	if c.subs != nil && key.String() != "ctrl+d" {
		cmd := m.updateChatSubHuddles(key)
		return m, cmd
	}
	pressed := key.String()
	if key.Keystroke() == "alt+enter" {
		pressed = "alt+enter"
	}
	if (pressed == "ctrl+enter" || pressed == "alt+enter") && key.IsRepeat {
		return m, nil
	}
	if pressed != "ctrl+x" {
		c.interruptUntil = time.Time{}
	}
	if pressed != "ctrl+enter" {
		c.steerUntil = time.Time{}
	}
	send := pressed == "enter" || pressed == "ctrl+enter"
	if c.completing {
		return m, nil
	}
	if q := c.queueView; q != nil && q.edit != nil {
		if pressed == "ctrl+r" && !q.edit.discard {
			q.notice = ""
			return m.connectChat()
		}
		return m, m.updateQueueEditor(key)
	}
	if c.sidebarDialog {
		switch key.String() {
		case "enter", "esc":
			c.sidebarDialog = false
		}
		return m, nil
	}
	if c.timelineFork != nil {
		return m, m.updateTimelineKey(key)
	}
	if c.palette != nil || isMenuKey(key) {
		cmd := m.updateChatPalette(key)
		return m, cmd
	}
	if c.timeline {
		return m, m.updateTimelineKey(key)
	}
	if key.String() == "ctrl+x" && !c.showShortcuts {
		if key.IsRepeat {
			return m, nil
		}
		return m, c.tapInterrupt()
	}
	if m.handleShortcutKey(key) {
		return m, nil
	}
	if c.queueView != nil {
		switch key.Keystroke() {
		case "esc":
			if !key.IsRepeat {
				c.closeQueue()
			}
			return m, nil
		case "enter":
			if !key.IsRepeat {
				return m, m.openQueuedPrompt()
			}
			return m, nil
		case "ctrl+enter":
			if !key.IsRepeat {
				return m, m.sendQueuedPrompt()
			}
			return m, nil
		case "up":
			return m, m.scrollQueue(-1)
		case "down":
			return m, m.scrollQueue(1)
		case "pgup":
			c.scrollBy(-max(1, m.height/3))
			return m, nil
		case "pgdown":
			c.scrollBy(max(1, m.height/3))
			return m, nil
		case "ctrl+d", "ctrl+q", "ctrl+r", "ctrl+t":
			// Keep normal quit, reconnect and retry shortcuts.
		default:
			return m, nil
		}
	}
	switch key.Keystroke() {
	case "alt+t":
		return m, openTimeline(&m)
	case "alt+e":
		if !key.IsRepeat {
			c.composerSize = (c.composerSize + 1) % (composerMax + 1)
			c.blurSidebar()
		}
		return m, nil
	case "alt+o":
		if !m.sidebarExclusive() && c.composerSize != composerMax && !c.showInfo && !c.showHelp && !c.showTools {
			c.jumpToTop, c.jumpToLatest = false, true
		}
		return m, nil
	}
	if key.String() == "tab" && key.IsRepeat && m.width < sidebarMinimumWidth {
		return m, nil
	}
	if m.handleSidebarKey(key.String()) {
		return m, nil
	}
	draft, cursor := c.draft, c.cursor
	defer func() {
		if c.draft != draft || c.cursor != cursor {
			c.composerManualScroll = false
		}
	}()
	if key.String() == "esc" && (c.showInfo || c.showHelp || c.showTools) {
		c.showInfo, c.showHelp, c.showTools = false, false, false
		return m, nil
	}
	if send && strings.TrimSpace(c.draft) == "/new" {
		if c.pending != nil || c.writing {
			c.notice = "Wait for the current request before using /new"
			return m, nil
		}
		c.completing = true
		c.notice = "Completing huddle…"
		return m, m.completeHuddle(c.huddle.UID)
	}
	if send && strings.TrimSpace(c.draft) == "/info" {
		c.showInfo = !c.showInfo
		c.showHelp, c.showTools = false, false
		c.infoScroll = 0
		c.draft, c.cursor = "", 0
		return m, nil
	}
	if send && strings.TrimSpace(c.draft) == "/tools" {
		c.showTools = !c.showTools
		c.showHelp, c.showInfo, c.infoScroll = false, false, 0
		c.tools.follow = true
		c.draft, c.cursor = "", 0
		return m, nil
	}
	if c.showTools && c.composerSize != composerMax {
		switch key.String() {
		case "up", "down":
			c.moveToolSelection(key.String() == "down")
			return m, nil
		case "enter", "ctrl+enter":
			if strings.TrimSpace(c.draft) == "" {
				return m, m.expandTool()
			}
		}
	}
	switch pressed {
	case "ctrl+d":
		if c.draftDirty {
			m.saveDraft(c)
			if c.draftDirty {
				return m, nil
			}
		}
		c.closeChatSubHuddles()
		c.disconnect()
		return m, tea.Quit
	case "ctrl+q":
		if c.ready {
			for i, h := range m.historyCandidates {
				if h.UID == c.huddle.UID {
					m.historyCandidates[i].hasMessages = new(len(c.state.Messages) != 0)
					break
				}
			}
			// Use the latest chat snapshot until the huddle list polls again.
			if m.workingHuddles == nil {
				m.workingHuddles = make(map[string]bool)
			}
			if c.state.Status == "running" {
				m.workingHuddles[c.huddle.UID] = true
			} else {
				delete(m.workingHuddles, c.huddle.UID)
			}
			if c.state.Status == "failed" {
				if m.failedHuddles == nil {
					m.failedHuddles = make(map[string]bool)
				}
				m.failedHuddles[c.huddle.UID] = true
			} else {
				delete(m.failedHuddles, c.huddle.UID)
			}
		}
		c.closeQueue()
		c.disconnect()
		m.chat = nil
		if m.subHuddleParent() != "" || m.showArchived || m.showCompleted || c.huddle.Completed || m.historyDirty || m.inActiveView() || m.needsDraftHistory(c.huddle.UID) {
			return m.refreshHistory()
		}
		if m.inCurrentHistory() && m.err == nil && !m.loading {
			m.applyHistoryFilter()
		}
		cmd := m.loadHistorySelection()
		return m, cmd
	case "ctrl+r":
		return m.connectChat()
	case "pgup":
		c.scrollBy(-max(1, m.height/3))
	case "pgdown":
		c.scrollBy(max(1, m.height/3))
	case "ctrl+home", "ctrl+end":
		if c.composerSize != composerMax && !c.showInfo && !c.showHelp && !c.showTools {
			c.jumpToTop = key.String() == "ctrl+home"
			c.jumpToLatest = false
			if !c.jumpToTop {
				c.scroll = 0
			}
		}
	case "enter", "ctrl+enter", "alt+enter", "ctrl+t", "ctrl+p":
		return m, c.sendChatInput(pressed, c.draft, false)
	default:
		c.editDraftKey(key)
	}
	return m, nil
}

func (c *chatScreen) shellRunning() bool {
	return c.pending != nil && c.pending.Type == "shell"
}

func parseShellInput(input string) (script string, shell, private bool) {
	input = strings.TrimLeftFunc(input, unicode.IsSpace)
	input, shell = strings.CutPrefix(input, "!")
	if !shell {
		return "", false, false
	}
	input, private = strings.CutPrefix(input, "!")
	return strings.TrimLeftFunc(input, unicode.IsSpace), true, private
}

func (c *chatScreen) sendChatInput(key, input string, keepDraft bool) tea.Cmd {
	steerConfirmed := false
	if key == "ctrl+enter" {
		steerConfirmed = time.Now().Before(c.steerUntil)
		c.steerUntil = time.Time{}
		if steerConfirmed && (c.steerRunEnded || !c.composerBusy()) {
			c.notice = "Run ended; input kept."
			return nil
		}
	}
	if key == "ctrl+p" && c.huddle.Lifecycle != "created" {
		c.notice = "Presets can only be switched before /start"
		return nil
	}
	if c.activity == "preparing" {
		c.notice = "Huddle is preparing; wait before sending. Input kept."
		return nil
	}
	if !c.ready || c.conn == nil {
		c.notice = "Not connected; Ctrl+R reconnect"
		return nil
	}
	if c.writing {
		c.notice = "Write in progress; wait before sending"
		return nil
	}
	if c.shellRunning() {
		c.notice = "Waiting for Bash to finish"
		return nil
	}
	if key == "ctrl+t" {
		if c.pending == nil {
			c.notice = "No uncertain request to retry"
			return nil
		}
		// Replays are safe even while running: the server deduplicates requestId.
		c.notice = "Retrying original request…"
		return writeSocket(c, *c.pending)
	}
	if c.pending != nil {
		c.notice = "Awaiting acknowledgement; Ctrl+T retries the same request"
		return nil
	}
	if key == "ctrl+p" {
		c.pending = &command{Type: "toggle_preset", RequestID: newRequestID()}
		c.notice = "Switching preset…"
		return writeSocket(c, *c.pending)
	}
	text := strings.TrimSpace(input)
	if text == "" {
		return nil
	}
	enqueue := key == "alt+enter"
	kind, tool := "submit", ""
	script, shell, private := parseShellInput(input)
	if key == "ctrl+enter" && !shell && !strings.HasPrefix(text, "/") {
		if steerConfirmed {
			kind = "steer"
		} else if c.composerBusy() {
			deadline := time.Now().Add(interruptWindow)
			c.steerUntil, c.steerRunEnded = deadline, false
			return tea.Tick(time.Until(deadline), func(time.Time) tea.Msg { return steerExpired{deadline} })
		}
	}
	if c.state.Status == "running" && kind != "steer" && !enqueue {
		c.notice = "Huddle is running; press Ctrl+X for interrupt options. Input kept."
		return nil
	}
	parts := strings.Fields(text)
	if enqueue {
		switch {
		case c.huddle.Config == nil || c.huddle.Config.ProjectUUID == "":
			c.notice = "Prompt queues require a V2 huddle"
			return nil
		case c.huddle.Lifecycle != "started":
			c.notice = "Use /start before queueing prompts"
			return nil
		case shell || strings.HasPrefix(text, "/"):
			c.notice = "Only plain prompts can be queued"
			return nil
		}
		kind = "enqueue"
	} else if shell {
		if script == "" {
			c.notice = "Usage: ! <command> or !! <command>"
			return nil
		}
		if c.huddle.Lifecycle == "created" {
			c.notice = "Use /start before running Bash. Input kept."
			return nil
		}
		kind = "shell"
	} else if parts[0] == "/set" {
		kind = "set"
	} else if text == "/help" {
		kind = "help"
	} else if parts[0] == "/+tool" {
		if len(parts) != 2 || (parts[1] != "read" && parts[1] != "bash" && parts[1] != "edit" && parts[1] != "write") {
			c.notice = "Usage: /+tool <read|bash|edit|write>"
			return nil
		}
		kind, tool = "add_tool", parts[1]
	} else if parts[0] == "/++basic" {
		if len(parts) != 1 {
			c.notice = "Usage: /++basic"
			return nil
		}
		kind = "add_basic"
	} else if text == "/start" {
		kind = "start"
	} else if parts[0] != "/mode" && c.huddle.Lifecycle == "created" {
		c.notice = "Choose Start in the Ctrl+, menu or type /start. Draft kept."
		return nil
	}
	cmd := command{
		Type: kind, RequestID: newRequestID(), Content: input, Tool: tool,
		keepDraft:    keepDraft,
		startsHuddle: kind == "start" && c.huddle.Lifecycle == "created",
	}
	if kind == "shell" {
		cmd.Content, cmd.Private, cmd.shellDraft = script, private, input
	}
	encoded, err := json.Marshal(cmd)
	if err != nil || len(encoded) > 64<<10 {
		c.notice = "Message is too large (64 KiB limit); shorten the draft before sending"
		return nil
	}
	c.pending = &cmd
	if enqueue {
		c.notice = "Queueing prompt…"
		return writeSocket(c, cmd)
	}
	c.showInfo, c.showHelp, c.showTools = false, false, false
	c.ghost = ""
	c.notice, c.scroll = "Sending…", 0
	return writeSocket(c, *c.pending)
}

func (c *chatScreen) configLines() []string {
	mode := "preview"
	if c.huddle.Lifecycle == "started" {
		mode = "started (model and reasoning adjustable)"
	}
	lines := []string{"Lifecycle: " + c.huddle.Lifecycle, "Configuration: " + mode}
	config := c.huddle.Config
	if config == nil {
		return append(lines, "Configuration unavailable")
	}
	names := func(values []string) string {
		if len(values) == 0 {
			return "none"
		}
		return strings.Join(values, ", ")
	}
	agentMode := config.Mode
	if agentMode == "" {
		agentMode = "mini"
	}
	prompt := config.SystemPrompt
	skills := names(config.Skills)
	if c.huddle.Lifecycle == "created" && agentMode == "normal" {
		prompt = "AGENTS.md instructions will be loaded at /start"
		if slices.Contains(config.Tools, "read") {
			skills = "discover ~/.agents/skills at /start (server)"
		}
	} else if prompt == "" {
		prompt = "none (no custom prompt)"
	}
	return append(lines,
		"Mode: "+agentMode,
		"Model: "+config.Provider+"/"+config.Model,
		"Endpoint: "+config.BaseURL,
		"Working directory: "+config.CWD,
		"Tools: "+names(config.Tools),
		"Skills: "+skills,
		"System prompt: "+prompt,
		"Reasoning: "+config.ThinkingLevel)
}

const (
	huddleSidebarWidth = 30
	huddleSidebarGap   = 2
)

func compactTokens(tokens int64) string {
	switch {
	case tokens >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1_000_000), ".0") + "M"
	case tokens >= 1000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1000), ".0") + "k"
	default:
		return fmt.Sprint(tokens)
	}
}

func (c *chatScreen) visibleContextUsage() *contextUsage {
	u := c.state.ContextUsage
	if c.huddle.Lifecycle == "created" || c.huddle.Lifecycle == "preview" || u == nil || u.ContextWindow <= 0 || u.Tokens < 0 {
		return nil
	}
	return u
}

func (u *contextUsage) percent() float64 {
	return 100 * float64(u.Tokens) / float64(u.ContextWindow)
}

func sidebarCWD(cwd string) string {
	rest, ok := strings.CutPrefix(cwd, "/home/")
	if !ok {
		return cwd
	}
	user, path, _ := strings.Cut(rest, "/")
	if user == "" || user == "." || user == ".." {
		return cwd
	}
	return "~/" + path
}

func (c *chatScreen) sessionUsageLabel() string {
	u := c.state.SessionUsage
	if u == nil || c.huddle.Lifecycle == "created" || c.huddle.Lifecycle == "preview" {
		return ""
	}
	label := fmt.Sprintf("↑%s ↓%s", compactTokens(u.Input), compactTokens(u.Output))
	if u.CacheRead != nil && u.Input > 0 && *u.CacheRead >= 0 && *u.CacheRead <= u.Input {
		hit := 100 * float64(*u.CacheRead) / float64(u.Input)
		label += fmt.Sprintf(" ↺%s ·%.0f%%", compactTokens(*u.CacheRead), hit)
	}
	return label
}

func (c *chatScreen) huddleSidebar(s *screen, limits []string, fieldRoom, valueWidth int) []string {
	hidden := sidebarMetadataHideOrder[:max(0, len(sidebarMetadataHideOrder)-fieldRoom)]
	var rows []string
	appendField := func(label, value string) {
		if slices.Contains(hidden, label) {
			return
		}
		if value == "" {
			value = "—"
		}
		value = ansi.Truncate(plain(value), valueWidth, "…")
		padding := strings.Repeat(" ", valueWidth-ansi.StringWidth(value))
		rows = append(rows, padding+s.metadataValue(value)+" "+s.muted(label))
	}
	var skills string
	if config := c.huddle.Config; config != nil {
		skills = fmt.Sprint(len(config.Skills))
		if c.huddle.Lifecycle == "created" && config.Mode == "normal" && slices.Contains(config.Tools, "read") {
			skills = "pending /start"
		}
	}
	var usage string
	if u := c.visibleContextUsage(); u != nil {
		usage = fmt.Sprintf("~%s / %s", compactTokens(u.Tokens), compactTokens(u.ContextWindow))
		withPercent := fmt.Sprintf("%s (%.0f%%)", usage, u.percent())
		if ansi.StringWidth(withPercent) <= valueWidth {
			usage = withPercent
		}
	}
	appendField("ID", c.huddle.UID)
	appendField("Cwd", sidebarCWD(c.huddle.CWD))
	appendField(sidebarSkillsLabel, skills)
	rows = append(rows, limits...)
	appendField("Context", usage)
	return rows
}

func (m model) transcriptLines(s *screen, c *chatScreen, mainWidth, room int, peek bool) ([]string, int, int, int) {
	var lines []string
	selectedFirst, selectedEnd := -1, -1
	latestEntry := -1
	appendEntry := func(entry []string) {
		if len(entry) > 0 {
			latestEntry = len(lines)
			lines = append(lines, entry...)
		}
	}
	if !peek {
		lines = append(lines, "")
		for _, line := range m.startupBanner(s, mainWidth, room-1) {
			lines = append(lines, ansi.Truncate(line, mainWidth, "…"))
		}
		if len(c.state.Messages) > 0 || (!c.timeline && (c.huddle.Lifecycle == "created" || len(c.huddle.Notices) > 0 || len(c.privateShell) > 0 || c.ghost != "" || c.huddle.ProjectWarning != "")) {
			lines = append(lines, "")
		}
		if !c.timeline && c.huddle.Lifecycle == "created" {
			lines = append(lines, m.startupLines(s, mainWidth)...)
		}
	}
	c.markdown.prepare(mainWidth, s.styled, len(c.state.Messages))
	// User blocks and assistant replies share a separator when adjacent.
	appendGap := func() {
		if len(lines) == 0 || lines[len(lines)-1] != "" {
			lines = append(lines, "")
		}
	}
	appendBlock := func(block []string) {
		if len(block) == 0 {
			return
		}
		appendGap()
		appendEntry(block)
		appendGap()
	}
	selected, previewRows := 0, 0
	if c.timeline {
		selected, previewRows = c.timelineSelected(c.timelineMessageCount()), timelinePreviewRows
	}
	noticeIndex, messageNumber := 0, 0
	numberStyle := func() ansi.Style {
		if messageNumber == selected {
			return timelineNumberStyle
		}
		return messageNumberStyle
	}
	appendMessage := func(block []string, padding int) {
		appendBlock(block)
		latestEntry += padding
		if messageNumber == selected {
			selectedFirst = latestEntry
			selectedEnd = latestEntry + len(block) - 2*padding
		}
	}
	appendLabeledEntry := func(label, content string) {
		appendEntry([]string{s.muted(ansi.Truncate(label, mainWidth, "…"))})
		lines = append(lines, toolTextLines(content, mainWidth)...)
	}
	privateIndex := 0
	appendLocalEntries := func(until int64) {
		for noticeIndex < len(c.huddle.Notices) || privateIndex < len(c.privateShell) {
			if noticeIndex < len(c.huddle.Notices) && (privateIndex == len(c.privateShell) ||
				c.huddle.Notices[noticeIndex].CreatedAt.UnixMilli() <= c.privateShell[privateIndex].Timestamp) {
				notice := c.huddle.Notices[noticeIndex]
				if notice.CreatedAt.UnixMilli() > until {
					return
				}
				appendLabeledEntry("[system notice]", notice.Content)
				noticeIndex++
			} else {
				result := c.privateShell[privateIndex]
				if result.Timestamp > until {
					return
				}
				appendLabeledEntry("[shell · private]", result.Content)
				privateIndex++
			}
		}
	}
	for index, message := range c.state.Messages {
		// Merge by time without changing durable message order or cache indexes.
		if !c.timeline && message.Timestamp > 0 {
			appendLocalEntries(message.Timestamp)
		}
		if message.Role == "assistant" {
			if !c.timeline {
				appendEntry(s.thinkingLines(message.Thinking, mainWidth, false))
			}
			if strings.TrimSpace(message.Content) == "" {
				delete(c.markdown.entries, index)
			} else if reply := c.markdown.render(index, message.Content); len(reply) > 0 {
				messageNumber++
				block := s.numberMessage(reply, messageNumber, mainWidth, numberStyle())
				if previewRows > 0 && len(block) > previewRows {
					block = append(slices.Clone(block[:previewRows]), timelineEllipsis(mainWidth))
				}
				appendMessage(block, 0)
			}
		} else {
			delete(c.markdown.entries, index)
			if message.Role == "user" {
				messageNumber++
				topPadding := 0
				if s.styled {
					topPadding = 1
				}
				appendMessage(s.userMessageLines(message.Content, messageNumber, mainWidth, numberStyle(), previewRows), topPadding)
			} else if !c.timeline {
				appendLabeledEntry("["+plain(message.Role)+"]", message.Content)
			}
		}
		if !c.timeline {
			for _, call := range message.ToolCalls {
				appendEntry(s.toolSummaryLines(call, mainWidth))
			}
		}
	}
	if !c.timeline {
		appendLocalEntries(1<<63 - 1)
		if c.ghost != "" {
			appendLabeledEntry("[system notice · ghost]", c.ghost)
		}
		if c.huddle.ProjectWarning != "" {
			appendLabeledEntry("[system notice · ghost]", c.huddle.ProjectWarning)
		}
	}
	return lines, selectedFirst, selectedEnd, latestEntry
}

func (m model) chatView() tea.View {
	c := m.chat
	s := newScreen(m.width)
	if m.sidebarExclusive() {
		return m.renderExclusiveSidebar(s)
	}
	room, composer := m.chatLayout()
	if !c.timeline && !c.composerListOpen() {
		c.composerTop = composer.top
	}
	showTranscript := c.timeline || c.composerListOpen() || c.composerSize != composerMax
	fullPanel := !c.timeline && (c.showInfo || c.showHelp || c.showTools)
	mainWidth := s.width
	sidebarVisible := m.sidebarVisible(room)
	sidebarWidth := m.sidebarWidth()
	footer, perch := m.chatSidebarFooter(room, composer, sidebarVisible)
	var sidebar []string
	if sidebarVisible {
		mainWidth -= sidebarWidth + huddleSidebarGap
		sidebar = m.sidebarRows(s, footer, room)
	}

	var lines []string
	selectedFirst, selectedEnd, latestEntry := -1, -1, -1
	if showTranscript && !fullPanel {
		lines, selectedFirst, selectedEnd, latestEntry = m.transcriptLines(s, c, mainWidth, room, false)
	}
	if showTranscript && fullPanel && (c.showInfo || c.showHelp) {
		lines = nil
		info := append([]string{"Huddle info — Esc closes", "", "ID: " + c.huddle.UID}, c.configLines()...)
		if c.showHelp {
			info = []string{"Available commands — " + c.helpState + " — Esc closes", ""}
			for _, command := range c.help {
				info = append(info, command.Command+" — "+command.Description, "")
			}
		}
		for _, line := range info {
			for _, part := range strings.Split(line, "\n") {
				lines = append(lines, strings.Split(ansi.Hardwrap(plain(part), mainWidth, true), "\n")...)
			}
		}
	}
	if showTranscript && fullPanel && c.showTools {
		lines = c.toolPanelLines(m.width)
		if c.tools.follow {
			c.infoScroll = max(0, c.tools.selectedLine-min(2, max(0, room-1)))
			c.tools.follow = false
		}
	}
	status, notice := m.footerLines()
	if status != "" {
		status = s.accent(status)
	}
	if notice != "" {
		notice = s.muted(notice)
	}
	transcriptRoom := room
	var feedback []string
	if !c.timeline && showTranscript && c.huddle.Lifecycle == "created" && !fullPanel && m.height >= 3 {
		for _, line := range []string{status, notice} {
			if line != "" {
				feedback = append(feedback, line)
			}
		}
		// Use the two reserved footer rows for the hint and its blank separator.
		// On very short screens, keep status and notices visible instead.
		if len(feedback) <= room {
			transcriptRoom -= len(feedback)
			status, notice = c.startHint.startHint(s.width, s.styled), ""
		} else {
			feedback = nil
		}
	}
	if showTranscript && fullPanel {
		c.infoScroll = min(c.infoScroll, max(0, len(lines)-room))
	} else if showTranscript && !c.timeline {
		maxScroll := max(0, len(lines)-transcriptRoom)
		if c.jumpToTop {
			c.scroll = maxScroll
		} else if c.jumpToLatest && latestEntry >= 0 && transcriptRoom > 0 {
			// Offsets are measured from the bottom. Put the entry as close
			// to the top as possible without scrolling past the transcript.
			c.scroll = max(0, maxScroll-latestEntry)
		}
		c.jumpToTop, c.jumpToLatest = false, false
		c.scroll = min(c.scroll, maxScroll)
	}
	end := max(0, len(lines)-c.scroll)
	start := max(0, end-transcriptRoom)
	if fullPanel {
		// Panels start at the top; chat keeps its bottom-anchored scroll position.
		start = min(c.infoScroll, max(0, len(lines)-room))
		end = min(len(lines), start+room)
	} else if c.timeline {
		maxTop := max(0, len(lines)-transcriptRoom)
		start = maxTop
		if selectedFirst >= 0 {
			// Center the message within the transcript. If it doesn't fit,
			// keep its number visible instead of centering the clipped block.
			messageRows := selectedEnd - selectedFirst
			start = clamp(selectedFirst-max(0, (transcriptRoom-messageRows)/2), 0, maxTop)
		}
		end = min(len(lines), start+transcriptRoom)
	}
	for row := 0; row < room; row++ {
		var line string
		if row >= transcriptRoom {
			line = feedback[row-transcriptRoom]
		} else if start+row < end {
			line = lines[start+row]
		}
		if sidebarVisible {
			line = ansi.Truncate(line, mainWidth, "…")
			if sidebarLine := sidebar[row]; sidebarLine != "" {
				padding := mainWidth + huddleSidebarGap - ansi.StringWidth(line)
				// The gap and sidebar must not inherit the transcript's style.
				if s.styled && strings.IndexByte(line, ansi.ESC) >= 0 && !strings.HasSuffix(line, ansi.ResetStyle) {
					line += ansi.ResetStyle
				}
				line += strings.Repeat(" ", padding) + ansi.Truncate(sidebarLine, sidebarWidth, "…")
			}
		}
		s.line(line)
	}
	feedbackRows := composer.y - room
	if c.composerSize == composerMax || c.composerListOpen() {
		for _, line := range []string{status, notice} {
			if line != "" && feedbackRows > 0 {
				s.line(line)
				feedbackRows--
			}
		}
	} else {
		if feedbackRows == 2 {
			s.line(status)
		}
		if feedbackRows > 0 {
			s.line(notice)
		}
	}
	var cursor *tea.Cursor
	if c.timeline {
		// Keep the same chat and sidebar geometry; only the composer is hidden.
		for range composer.height {
			s.line("")
		}
		if composer.actionFeedback {
			s.line("")
		}
	} else if c.queueView != nil {
		cursor = c.renderQueue(s, composer)
	} else if c.subs != nil {
		m.renderChatSubHuddles(s, composer)
	} else {
		glyphColor := composerLabelColor
		if m.composerAnimating() {
			glyphColor = composerRainbow[c.animationFrame]
		}
		var usageLabel string
		if footer.usage == "" {
			usageLabel = c.sessionUsageLabel()
		}
		cursor = s.composer(composer, c.huddle.Config, glyphColor, m.composerWorking(), c.visibleContextUsage(), usageLabel, footer.model != "", m.terminalBlurred)
	}
	if !c.timeline && composer.actionFeedback {
		if c.showSteerWarning() {
			s.line(s.paint("⚠ Ctrl+Enter to steer", ansi.AttrBrightYellowForegroundColor))
		} else {
			s.line(c.interruptFeedbackLine(s))
		}
	}
	view := s.view()
	if perch {
		view.Content = m.perchFantail(view.Content, composer, sidebarVisible)
	}
	return m.finishChatView(s, view, cursor)
}

func (m model) finishChatView(s *screen, view tea.View, cursor *tea.Cursor) tea.View {
	c := m.chat
	view.KeyboardEnhancements.ReportEventTypes = true
	if m.rename != nil {
		return m.renderRenameDialog(s, view)
	}
	if q := c.queueView; q != nil && q.edit != nil && q.edit.discard {
		view.Content = m.renderQueueDiscard(s, view.Content)
	} else if c.timelineFork != nil {
		view.Content = m.renderTimelineDialog(s, view.Content)
	} else if c.palette != nil {
		view.Content = m.renderChatPalette(s, view.Content)
	} else if c.showShortcuts {
		view.Content = m.renderShortcutDialog(s, view.Content)
	} else if c.sidebarDialog {
		view.Content = m.renderSidebarDialog(s, view.Content)
	} else if !c.sidebarFocused || c.queueView != nil {
		view.Cursor = cursor
	}
	return view
}

func (m model) footerLines() (string, string) {
	c := m.chat
	status := c.state.Status
	// The composer already signals whether the assistant is working.
	if status == "idle" || status == "running" || status == "created" ||
		(status == "failed" && c.state.UsageLimitResetAtUnix > 0) {
		status = ""
	}
	if !c.ready {
		status = "offline"
		if c.connecting {
			status = "connecting"
		}
	}
	if c.activity == "preparing" {
		status = "preparing"
	}
	var statusParts []string
	if status != "" {
		statusParts = append(statusParts, status)
	}
	if c.pending != nil {
		if c.shellRunning() {
			statusParts = append(statusParts, "running Bash…")
		} else if c.activity == "preparing" {
			statusParts = append(statusParts, "validating settings and initializing")
		} else {
			statusParts = append(statusParts, "unacknowledged request (Ctrl+T retry)")
		}
	}
	if resetAt := c.state.UsageLimitResetAtUnix; resetAt > 0 {
		statusParts = append(statusParts, usageLimitStatus(resetAt, time.Now(), m.config.displayLocation()))
	} else if c.state.Error != "" {
		statusParts = append(statusParts, c.state.Error)
	}
	status = plain(strings.Join(statusParts, " · "))
	notice := plain(c.notice)
	if q := c.queueView; q != nil && q.notice != "" {
		notice = plain(q.notice)
	}
	if warning := c.draftSync.warning(c.draft); warning != "" {
		if notice == "" {
			notice = warning
		} else {
			notice = warning + " · " + notice
		}
	}
	if c.draftErr != nil {
		status, notice = plain(c.draftErr.Error()), ""
	}
	if c.ready && c.state.SteeringQueued {
		steering := "Steering... (waiting for command to finish)"
		if notice == "" || notice == "Accepted" {
			notice = steering
		} else {
			notice = steering + " · " + notice
		}
	}
	return status, notice
}
