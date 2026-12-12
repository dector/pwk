package main

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

type huddleRunLog struct {
	entries []pwkapi.RunErrorEntry
	loading bool
	err     error
	offset  int
}

type huddleLogLoaded struct {
	log     *huddleRunLog
	entries []pwkapi.RunErrorEntry
	err     error
}

func openHuddleLog(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	c.runLog = &huddleRunLog{}
	return m.loadHuddleLog()
}

func (m model) loadHuddleLog() tea.Cmd {
	log, uid := m.chat.runLog, m.chat.huddle.UID
	log.loading = true
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		entries, err := m.client.HuddleLog(ctx, uid)
		return huddleLogLoaded{log, entries, err}
	}
}

func (m *model) updateHuddleLog(msg tea.Msg) (tea.Cmd, bool) {
	log := m.chat.runLog
	switch msg := msg.(type) {
	case huddleLogLoaded:
		if msg.log == log {
			log.entries, log.err, log.loading = msg.entries, msg.err, false
		}
	case tea.KeyPressMsg:
		page := max(1, m.height-2)
		switch {
		case msg.String() == "esc" || isMenuKey(msg):
			m.chat.runLog = nil
		case msg.String() == "ctrl+q" || msg.String() == "ctrl+c":
			return tea.Quit, true
		case msg.String() == "ctrl+r" && !log.loading:
			return m.loadHuddleLog(), true
		case msg.String() == "up":
			log.offset--
		case msg.String() == "down":
			log.offset++
		case msg.String() == "pgup":
			log.offset -= page
		case msg.String() == "pgdown":
			log.offset += page
		case msg.String() == "home":
			log.offset = 0
		case msg.String() == "end":
			log.offset = len(m.huddleLogLines(newScreen(m.width)))
		}
	case tea.MouseWheelMsg:
		switch msg.Button {
		case tea.MouseWheelUp:
			log.offset -= 3
		case tea.MouseWheelDown:
			log.offset += 3
		}
	case tea.MouseMsg, tea.PasteMsg:
	default:
		return nil, false
	}
	return nil, true
}

func (m model) huddleLogLines(s *screen) []string {
	log := m.chat.runLog
	switch {
	case log.loading:
		return []string{"Loading…"}
	case log.err != nil:
		return wrapChatText("Could not load log: "+log.err.Error(), s.width)
	case len(log.entries) == 0:
		return []string{"No failed runs recorded."}
	}
	var lines []string
	location := m.config.displayLocation()
	for i, entry := range log.entries {
		if i > 0 {
			lines = append(lines, "")
		}
		stamp := time.UnixMilli(entry.Timestamp).In(location).Format("2006-01-02 15:04:05 MST")
		lines = append(lines, s.muted(stamp))
		lines = append(lines, wrapChatText(entry.Message, s.width)...)
	}
	return lines
}

func (m model) renderHuddleLog(s *screen) tea.View {
	log := m.chat.runLog
	s.line(s.bold("Huddle log · newest first"))
	lines := m.huddleLogLines(s)
	room := max(0, m.height-2)
	log.offset = clamp(log.offset, 0, max(0, len(lines)-room))
	for i := 0; i < room; i++ {
		if row := log.offset + i; row < len(lines) {
			s.line(lines[row])
		} else {
			s.line("")
		}
	}
	if m.height > 1 {
		s.line(s.muted("↑/↓ scroll · Ctrl+R refresh · Esc close"))
	}
	v := s.view()
	v.KeyboardEnhancements.ReportEventTypes = true
	return v
}
