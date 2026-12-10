package main

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type subHuddleScope struct {
	parent   huddle
	selected string
}

func (m model) subHuddleParent() string {
	if len(m.subHuddleTrail) == 0 {
		return ""
	}
	return m.subHuddleTrail[len(m.subHuddleTrail)-1].parent.UID
}

func (m model) subHuddleParentLabel() string {
	return huddleLabel(m.subHuddleTrail[len(m.subHuddleTrail)-1].parent)
}

func (m *model) enterSubHuddles(parent huddle) tea.Cmd {
	m.subHuddleTrail = append(m.subHuddleTrail, subHuddleScope{parent: parent, selected: m.selectedHuddleUID()})
	m.viewPrefix = false
	m.closeHuddleMenu()
	m.resetSubHuddleList("")
	return m.reloadHistory()
}

func (m model) leaveSubHuddles() (tea.Model, tea.Cmd) {
	last := len(m.subHuddleTrail) - 1
	scope := m.subHuddleTrail[last]
	m.subHuddleTrail = m.subHuddleTrail[:last]
	m.resetSubHuddleList(scope.selected)
	return m.refreshHistory()
}

func (m *model) resetSubHuddleList(selected string) {
	m.huddles, m.historyCandidates = nil, nil
	m.selected, m.offset, m.selectUID = 0, 0, selected
}

type chatSubHuddles struct {
	items             []huddle
	selection, offset int
	err               error
	request           *subHuddleListRequest
	peek              *chatScreen // Uses transcript rendering, never the chat command path.
}

type subHuddleListRequest struct{ cancel context.CancelFunc }

type chatSubHuddlesLoaded struct {
	request *subHuddleListRequest
	items   []huddle
	err     error
}

func openChatSubHuddles(m *model) tea.Cmd {
	c := m.chat
	c.closeQueue()
	c.palette = nil
	c.timeline = false
	c.blurSidebar()
	c.subs = &chatSubHuddles{}
	return m.loadChatSubHuddles()
}

func (c *chatScreen) subHuddlePeek() *chatScreen {
	if c == nil || c.subs == nil {
		return nil
	}
	return c.subs.peek
}

func (c *chatScreen) closeChatSubHuddles() {
	if list := c.subs; list != nil {
		if list.request != nil {
			list.request.cancel()
		}
		if list.peek != nil {
			list.peek.disconnect()
		}
		c.subs = nil
	}
}

func (m model) loadChatSubHuddles() tea.Cmd {
	c := m.chat
	list := c.subs
	if list.request != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	request := &subHuddleListRequest{cancel}
	list.request, list.err = request, nil
	query := url.Values{"parent_uid": {c.huddle.UID}, "archived": {"all"}}
	endpoint := m.serverURL + "/huddles?" + query.Encode()
	client := m.client
	return func() tea.Msg {
		defer cancel()
		items, err := fetchHuddleList(ctx, client, endpoint)
		return chatSubHuddlesLoaded{request, items, err}
	}
}

func (m model) finishChatSubHuddles(msg chatSubHuddlesLoaded) {
	c := m.chat
	if c == nil || c.subs == nil || c.subs.request != msg.request {
		return
	}
	list := c.subs
	list.request, list.err = nil, msg.err
	if msg.err != nil {
		return
	}
	if list.selection < len(list.items) {
		uid := list.items[list.selection].UID
		for i, item := range msg.items {
			if item.UID == uid {
				list.selection = i
				break
			}
		}
	}
	list.items = msg.items
	c.huddle.ChildCount = len(msg.items)
	m.scrollChatSubHuddles(0)
}

func (m model) scrollChatSubHuddles(delta int) {
	list := m.chat.subs
	_, composer := m.chatLayout()
	list.fit(delta, max(1, composer.rows-1))
}

func (list *chatSubHuddles) fit(delta, rows int) {
	list.selection = clamp(list.selection+delta, 0, max(0, len(list.items)-1))
	list.offset = clamp(list.offset, max(0, list.selection-rows+1), min(list.selection, max(0, len(list.items)-rows)))
}

func huddleLabel(h huddle) string {
	if title := strings.TrimSpace(plain(h.Title)); title != "" {
		return title
	}
	return plain(h.UID)
}

func (m model) renderChatSubHuddles(s *screen, v composerViewport) {
	list := m.chat.subs
	heading := "Sub-huddles · ↑↓ move · Enter view · Esc close"
	switch {
	case list.err != nil:
		heading = "Load sub-huddles: " + plain(list.err.Error()) + " · Ctrl+R retry · Esc close"
	case list.request != nil:
		heading = "Loading sub-huddles… · Esc close"
	case len(list.items) == 0:
		heading = "No sub-huddles · Ctrl+R refresh · Esc close"
	}
	rows := v.rows
	if rows > 1 || len(list.items) == 0 {
		s.line(s.muted(heading))
		rows--
	}
	list.fit(0, max(1, rows))
	for row := range rows {
		var line string
		if i := list.offset + row; i < len(list.items) {
			item := list.items[i]
			label := huddleLabel(item)
			if item.Archived {
				label += " [archived]"
			}
			if i == list.selection {
				line = s.paint("› "+label, ansi.AttrReverse)
			} else {
				line = "  " + label
			}
		}
		s.line(line)
	}
}

func (m *model) updateChatSubHuddles(key tea.KeyPressMsg) tea.Cmd {
	c := m.chat
	list := c.subs
	if peek := list.peek; peek != nil {
		switch key.Keystroke() {
		case "esc":
			if !key.IsRepeat {
				peek.disconnect()
				list.peek = nil
			}
		case "ctrl+r":
			if !key.IsRepeat && peek.conn == nil && !peek.connecting {
				return m.connectSubHuddlePeek(peek)
			}
		case "up", "k":
			peek.scrollBy(-1)
		case "down", "j":
			peek.scrollBy(1)
		case "pgup":
			peek.scrollBy(-max(1, m.height-2))
		case "pgdown":
			peek.scrollBy(max(1, m.height-2))
		case "home":
			peek.jumpToTop = true
		case "end":
			peek.scroll = 0
		}
		return nil
	}
	switch key.Keystroke() {
	case "esc":
		if !key.IsRepeat {
			c.closeChatSubHuddles()
		}
	case "enter":
		if !key.IsRepeat && list.selection < len(list.items) {
			list.peek = &chatScreen{huddle: list.items[list.selection]}
			return m.connectSubHuddlePeek(list.peek)
		}
	case "up", "k":
		m.scrollChatSubHuddles(-1)
	case "down", "j":
		m.scrollChatSubHuddles(1)
	case "ctrl+r":
		if !key.IsRepeat {
			return m.loadChatSubHuddles()
		}
	}
	return nil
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
		lines, _, _, _ := m.transcriptLines(s, peek, s.width, room, true)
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
