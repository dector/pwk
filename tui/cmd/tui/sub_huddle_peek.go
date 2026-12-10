package main

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
)

func (c *chatScreen) subHuddlePeek() *chatScreen {
	if c == nil || c.subs == nil {
		return nil
	}
	return c.subs.peek
}

func (m *model) connectSubHuddlePeek(peek *chatScreen) tea.Cmd {
	m.generation++
	peek.generation = m.generation
	peek.ctx, peek.cancel = context.WithCancel(context.Background())
	peek.connecting, peek.notice = true, "Connecting…"
	return m.dialChat(peek, huddleSocketURL(m.serverURL, peek.huddle.UID)+"?peek=true")
}

func updateSubHuddlePeek(peek *chatScreen, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case dialResult:
		peek.connecting = false
		if msg.err != nil {
			peek.disconnect()
			peek.notice = fmt.Sprintf("Connect failed: %v · Ctrl+R retry", msg.err)
			return nil
		}
		peek.conn, peek.notice = msg.conn, "Waiting for transcript…"
	case socketEvent:
		if msg.err != nil {
			peek.disconnect()
			if peek.notice == "" || peek.notice == "Waiting for transcript…" {
				peek.notice = fmt.Sprintf("Disconnected: %v", msg.err)
			}
			peek.notice += " · Ctrl+R reconnect"
			return nil
		}
		e := msg.event
		switch e.Type {
		case "huddle":
			peek.huddle = e.Huddle
		case "snapshot", "update":
			if e.Type == "snapshot" || peek.ready && e.Revision > peek.revision {
				peek.state, peek.revision, peek.ready, peek.notice = e.State, e.Revision, true, ""
			}
		case "worker_history":
			peek.workers = e.Workers
		case "worker":
			peek.updateWorker(e.Worker)
		case "error":
			peek.notice = e.Message
		}
	}
	return readSocket(peek)
}

func (m model) subHuddlePeekView(peek *chatScreen) tea.View {
	s := newScreen(m.width)
	s.line(s.bold("Read-only · " + huddleLabel(peek.huddle)))
	if m.height > 1 {
		footer := "↑↓ scroll · Esc back to sub-huddles"
		switch {
		case peek.notice != "":
			footer = plain(peek.notice) + " · Esc back"
		case peek.state.Error != "":
			footer = plain(peek.state.Error) + " · Esc back"
		case peek.state.Status == "running":
			footer = "Running · " + footer
		}
		room := m.height - 2
		lines, _, _, _, _ := m.transcriptLines(s, peek, s.width, room, true)
		if peek.ready && len(lines) == 0 {
			lines = []string{s.muted("No messages yet")}
		}
		maxScroll := max(0, len(lines)-room)
		if peek.jumpToTop {
			peek.scroll, peek.jumpToTop = maxScroll, false
		}
		peek.scroll = min(peek.scroll, maxScroll)
		end := len(lines) - peek.scroll
		start := max(0, end-room)
		for row := range room {
			if start+row < end {
				s.line(lines[start+row])
			} else {
				s.line("")
			}
		}
		s.line(s.muted(footer))
	}
	view := s.view()
	view.MouseMode = tea.MouseModeCellMotion
	view.KeyboardEnhancements.ReportEventTypes = true
	return view
}
