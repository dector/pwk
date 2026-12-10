package main

import (
	"context"
	"fmt"
	"net/url"
	"slices"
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
	previews          map[string]historyPreview
	previewPage       *subHuddlePreviewPage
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
		list.cancelPreviewPage()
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
	msg.items = slices.DeleteFunc(msg.items, func(item huddle) bool {
		return item.ParentUID != c.huddle.UID
	})
	if list.selection < len(list.items) {
		uid := list.items[list.selection].UID
		for i, item := range msg.items {
			if item.UID == uid {
				list.selection = i
				break
			}
		}
	}
	list.cancelPreviewPage()
	list.items, list.previews = msg.items, nil
	c.huddle.ChildCount = len(msg.items)
	m.scrollChatSubHuddles(0)
}

func (m model) scrollChatSubHuddles(delta int) {
	list := m.chat.subs
	_, composer := m.chatLayout()
	list.fit(delta, list.pageSize(composer.rows))
}

// Keep each entry together. Drop the heading on very short screens so the
// selected item can still have a second line when two rows are available.
func (list *chatSubHuddles) showHeading(rows int) bool { return rows >= 3 || len(list.items) == 0 }

func (list *chatSubHuddles) pageSize(rows int) int {
	if list.showHeading(rows) {
		rows--
	}
	return max(1, rows/2)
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
	if list.showHeading(rows) {
		s.line(s.muted(heading))
		rows--
	}
	pageSize := list.pageSize(v.rows)
	for i := list.offset; i < min(list.offset+pageSize, len(list.items)) && rows > 0; i++ {
		item := list.items[i]
		label := huddleLabel(item)
		if item.Archived {
			label += " [archived]"
		}
		preview := list.previews[item.UID]
		selected := i == list.selection
		first := ""
		if excerpt := subHuddleExcerpt(preview.First); excerpt != "" && s.width >= 12 {
			label = ansi.Truncate(label, (s.width-2)/2, "...")
			first = " · " + excerpt
		}

		var normal, title, muted ansi.Style
		if s.styled {
			title = ansi.NewStyle(1).ForegroundColor(composerGold)
			muted = ansi.NewStyle(2)
			if selected {
				amber := ansi.RGBColor{R: 69, G: 55, B: 33}
				normal = ansi.NewStyle().BackgroundColor(amber).ForegroundColor(ansi.RGBColor{R: 220, G: 224, B: 231})
				title = ansi.NewStyle(1).BackgroundColor(amber).ForegroundColor(ansi.RGBColor{R: 241, G: 210, B: 155})
				muted = ansi.NewStyle().BackgroundColor(amber).ForegroundColor(ansi.RGBColor{R: 182, G: 170, B: 151})
			}
		} else if selected && s.width >= 5 {
			// With colors off, brackets identify the selection instead of a background.
			label = "[" + ansi.Truncate(label, s.width-4, "…") + "]"
		}
		line := func(text string) {
			text = ansi.Truncate(text, s.width, "...")
			if selected && s.styled {
				text += normal.Styled(strings.Repeat(" ", s.width-ansi.StringWidth(text)))
			}
			s.line(text)
			rows--
		}
		line(normal.Styled("  ") + title.Styled(label) + muted.Styled(first))
		if rows > 0 {
			role, text := subHuddleLatestPreview(preview)
			line(normal.Styled("  ") + muted.Styled(role) + normal.Styled(text))
		}
	}
	for range rows {
		s.line("")
	}
}

func subHuddleExcerpt(excerpt *historyExcerpt) string {
	if excerpt == nil {
		return ""
	}
	return strings.Join(strings.Fields(plain(excerpt.Text)), " ")
}

func subHuddleLatestPreview(preview historyPreview) (role, text string) {
	if activity := preview.Activity; activity != nil && activity.ToolCall != nil {
		return "Tool: ", plain(activity.ToolCall.Name)
	}
	last := preview.Last
	if last == nil {
		last = preview.First
	}
	text = subHuddleExcerpt(last)
	if text == "" {
		return "", ""
	}
	switch last.Role {
	case "user":
		return "You: ", text
	case "assistant":
		return "Assistant: ", text
	case "tool", "toolResult":
		return "Tool: ", text
	default:
		return "", text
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

type subHuddlePreviewPage struct {
	first, end int
	cancel     context.CancelFunc
}

type subHuddlePreviewLoaded struct {
	page    *subHuddlePreviewPage
	uid     string
	preview historyPreview
}

func (list *chatSubHuddles) cancelPreviewPage() {
	if list.previewPage != nil {
		list.previewPage.cancel()
		list.previewPage = nil
	}
}

func (m model) loadVisibleSubHuddlePreviews() tea.Cmd {
	list := m.chat.subs
	if list.request != nil || len(list.items) == 0 {
		return nil
	}
	_, composer := m.chatLayout()
	rows := list.pageSize(composer.rows)
	list.fit(0, rows)
	first, end := list.offset, min(list.offset+rows, len(list.items))
	if page := list.previewPage; page != nil && page.first == first && page.end == end {
		return nil
	}
	list.cancelPreviewPage()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	page := &subHuddlePreviewPage{first, end, cancel}
	list.previewPage = page
	client := m.client
	var cmds []tea.Cmd
	for _, item := range list.items[first:end] {
		uid := item.UID
		if _, ok := list.previews[uid]; ok || item.unstarted() {
			continue
		}
		endpoint := m.serverURL + "/huddles/" + url.PathEscape(uid) + "/history-preview"
		cmds = append(cmds, func() tea.Msg {
			// Don't fetch every interim page when scrolling quickly.
			timer := time.NewTimer(120 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return nil
			}
			msg := subHuddlePreviewLoaded{page: page, uid: uid}
			if fetchHistoryPreview(ctx, client, endpoint, &msg.preview) != nil {
				return nil
			}
			return msg
		})
	}
	return tea.Batch(cmds...)
}
