package main

import (
	"context"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"

	"pwk/tui/internal/fantail"
)

type chatMessage = pwkapi.ChatMessage
type contextUsage = pwkapi.ContextUsage
type chatState = pwkapi.ChatState
type helpCommand = pwkapi.HelpCommand
type queueSummary = pwkapi.QueueSummary

type scrollMode uint8

const (
	follow scrollMode = iota
	autoScroll
	fixed
)

type chatScreen struct {
	huddle            huddle
	motto             string
	toolChangesOnSend bool
	spanishOff        bool
	serverSpanish     *bool // nil if this server does not support the preference.
	stagedTools       map[string]bool
	stagedSkills      map[string]bool
	skillMenu         *pwkapi.SkillMenu
	toneSelection     chatTone // Local override until a direct send is acknowledged.
	draft             string
	composerEditor    *composerEditor
	draftErr          error
	draftDirty        bool // The latest attempted save failed and can be retried.
	draftSync         draftSyncState
	draftReview       *draftReview
	recentDialog      *recentHuddleDialog
	attentionJump     *attentionJumpRequest
	recoveryCopy      *string
	cursor            int
	scroll            int // Offset from the bottom of the transcript.
	scrollMax         int // Scroll range of the last rendered transcript.
	scrollMode        scrollMode
	followAnchor      followAnchor
	followFinishedID  uint64
	jumpToTop         bool
	jumpToLatest      bool
	jumpToEntry       string // Durable entry ID to reveal after opening a fork's parent.
	timeline          bool
	timelineSelection int                  // One-based message number; zero follows the latest.
	timelineScroll    int                  // Line offset from the selected message’s default view.
	timelineMarked    map[int]followAnchor // Marks by transcript index, independent of the focused number.
	timelineAction    *timelineMessageActions
	collapsedAttempts map[string]bool // Hide details, not the prompt or status.
	forking           *forkRequest
	forkRetries       map[string]string
	runLog            *huddleRunLog
	showInfo          bool
	showHelp          bool
	showTools         bool
	tools             toolPanel
	helpState         string
	help              []helpCommand
	commands          []helpCommand
	infoScroll        int
	state             chatState
	questions         *questionEditor
	queue             queueSummary
	queueView         *queueView
	subs              *chatSubHuddles
	runningSubHuddles *int // nil until the activity endpoint supplies a count.
	workers           []workerEntry
	privateShell      []chatMessage // Never part of the server transcript or persisted by the TUI.
	activity          string
	startup           *startupPreview
	revision          uint64
	ready             bool
	seenReplyID       uint64 // Highest reply acknowledged on this connection.
	connecting        bool
	conn              *pwkapi.ChatConn
	ctx               context.Context
	cancel            context.CancelFunc
	generation        uint64
	writing           bool
	completing        bool
	pending           *command
	notice            string
	ghost             string
	markdown          markdownCache
	transcript        transcriptCache
	startHint         markdownCache

	composerSize         composerSize
	composerTop          int
	composerManualScroll bool
	composerWrapEnd      bool // Keep the cursor on the preceding row at a soft-wrap boundary.
	vimNormalMode        bool
	vimGReady            bool // Waiting for the second g in gg.
	sidebarHidden        bool
	sidebarFocused       bool
	sidebarDialog        bool
	git                  gitStatsSelection
	showShortcuts        bool
	shortcutsTop         int
	palette              *chatPalette
	filePicker           *filePicker
	stash                stashedDraft

	timelineCopiedUntil  time.Time
	interruptUntil       time.Time
	interruptNoticeUntil time.Time
	interruptRequestID   string
	interruptDisarmed    bool
	steerUntil           time.Time
	steerRunEnded        bool

	notificationBadgeFrame int
	notificationBadgeNext  time.Time

	fantailHatch     fantail.HatchState
	animationFrame   int
	animationPending bool
}

const composerAnimationInterval = 250 * time.Millisecond

type composerAnimationTick struct{ generation uint64 }

type steerExpired struct{ deadline time.Time }

func (c *chatScreen) showSteerWarning() bool {
	return !c.steerUntil.IsZero() && !c.steerRunEnded
}

func (c *chatScreen) composerBusy() bool {
	return c != nil && c.ready && c.state.Status == "running"
}

func (m model) composerAnimating() bool {
	return m.chat.composerBusy() && !m.terminalBlurred && terminalStylesEnabled()
}

func (m model) syncComposerAnimation() tea.Cmd {
	c := m.chat
	if c == nil {
		return nil
	}
	if !c.composerBusy() {
		c.animationFrame = 0
		return nil
	}
	if !m.composerAnimating() || c.animationPending {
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
		c.animationFrame = (c.animationFrame + 1) % composerWavePeriod
	}
	return m, m.syncComposerAnimation()
}

type huddleCompleted struct {
	uid string
	err error
}

func (m model) completeHuddle(uid string) tea.Cmd {
	return func() tea.Msg {
		err := m.client.CompleteHuddle(context.Background(), uid)
		if err != nil {
			err = fmt.Errorf("complete huddle: %w", err)
		}
		return huddleCompleted{uid, err}
	}
}
