package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/coder/websocket"

	"pwk/tui/internal/fantail"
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
type modelThinkingLevels struct {
	Model  string   `json:"model"`
	Levels []string `json:"levels"`
}

type chatState struct {
	FinishedReplyID       uint64               `json:"finishedReplyId"`
	SteeringQueued        bool                 `json:"steeringQueued"`
	Messages              []chatMessage        `json:"messages"`
	Status                string               `json:"status"`
	Error                 string               `json:"error"`
	UsageLimitResetAtUnix int64                `json:"usageLimitResetAtUnix"`
	ContextUsage          *contextUsage        `json:"contextUsage"`
	SessionUsage          *sessionUsage        `json:"sessionUsage"`
	RateLimits            *rateLimits          `json:"rateLimits"`
	ThinkingLevels        *modelThinkingLevels `json:"thinkingLevels"`
}
type helpCommand struct {
	Command     string `json:"command"`
	Description string `json:"description"`
}
type queueSummary struct {
	Count       int  `json:"count"`
	AutoAdvance bool `json:"autoAdvance"`
}

type scrollMode uint8

const (
	follow scrollMode = iota
	autoScroll
	fixed
)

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
	scroll            int // Offset from the bottom of the transcript.
	scrollMax         int // Scroll range of the last rendered transcript.
	scrollMode        scrollMode
	followAnchor      followAnchor
	followFinishedID  uint64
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
	workers           []workerEntry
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

	fantailHatch      fantail.HatchState
	animationFrame    int
	animationPending  bool
	composerBusySince time.Time
	cancelBusyTimer   context.CancelFunc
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
