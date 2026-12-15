package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	interruptWindow         = 750 * time.Millisecond
	interruptNoticeDuration = 2 * time.Second
)

type interruptExpired struct{ deadline time.Time }

func expireInterruptFeedback(deadline time.Time) tea.Cmd {
	return tea.Tick(time.Until(deadline), func(time.Time) tea.Msg { return interruptExpired{deadline} })
}

func (c *chatScreen) confirmInterrupt() tea.Cmd {
	c.interruptRequestID = ""
	c.interruptNoticeUntil = time.Now().Add(interruptNoticeDuration)
	return expireInterruptFeedback(c.interruptNoticeUntil)
}

func (c *chatScreen) showInterruptPrompt() bool {
	return !c.interruptUntil.IsZero() && !c.interruptDisarmed
}

func (c *chatScreen) interruptFeedbackLine(s *screen) string {
	if c.showInterruptPrompt() {
		return s.paint("Press Ctrl+X again to interrupt", ansi.AttrBrightBlueForegroundColor)
	}
	return s.paint("Agent interrupted.", ansi.AttrBrightRedForegroundColor)
}

func (c *chatScreen) canInterrupt() bool {
	return !c.modelUnavailable() && (c.composerBusy() || c.activeWorker() != "") && c.conn != nil && c.huddle.Lifecycle != "created" &&
		c.activity != "preparing" && c.interruptRequestID == ""
}

func (c *chatScreen) tapInterrupt() tea.Cmd {
	if !c.canInterrupt() {
		return nil
	}
	now := time.Now()
	if !c.interruptDisarmed && now.Before(c.interruptUntil) {
		return c.interrupt()
	}
	c.interruptUntil, c.interruptDisarmed = now.Add(interruptWindow), false
	return expireInterruptFeedback(c.interruptUntil)
}

func (c *chatScreen) interrupt() tea.Cmd {
	c.interruptUntil = time.Time{}
	if !c.canInterrupt() {
		return nil
	}
	if c.writing {
		c.notice = "Write in progress; try interrupting again"
		return nil
	}
	c.interruptNoticeUntil = time.Time{}
	c.interruptRequestID = newRequestID()
	if worker := c.activeWorker(); worker != "" {
		return writeSocket(c, command{wireCommand: wireCommand{Type: "cancel_worker", RequestID: c.interruptRequestID, Content: worker}})
	}
	return writeSocket(c, command{wireCommand: wireCommand{Type: "interrupt", RequestID: c.interruptRequestID}})
}

func interruptFromPalette(m *model) tea.Cmd {
	m.chat.palette = nil
	return m.chat.interrupt()
}
