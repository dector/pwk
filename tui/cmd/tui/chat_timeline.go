package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

var timelineNumberStyle = ansi.NewStyle().ForegroundColor(composerGold)

func openTimeline(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	if !c.timeline {
		c.timeline, c.timelineSelection, c.timelineTop = true, 0, -1
	}
	return nil
}

func (m model) updateTimelineKey(key tea.KeyPressMsg) {
	c := m.chat
	var delta int
	switch key.Keystroke() {
	case "esc":
		c.timeline = false
		return
	case "j":
		delta = 1
	case "k":
		delta = -1
	case "J", "shift+j", "shift+J":
		delta = 5
	case "K", "shift+k", "shift+K":
		delta = -5
	default:
		return
	}
	if c.timelineSelection == 0 && delta > 0 {
		return
	}
	room, _ := m.chatLayout()
	width := max(1, m.width)
	if m.sidebarVisible(room) {
		width -= huddleSidebarWidth + huddleSidebarGap
	}
	c.markdown.prepare(width, terminalStylesEnabled(), len(c.state.Messages))
	count := c.timelineMessageCount()
	selected := min(count, max(1, c.timelineSelected(count)+delta))
	if selected == count {
		selected = 0
	}
	c.timelineSelection = selected
}

func (c *chatScreen) timelineSelected(count int) int {
	if c.timelineSelection == 0 {
		return count
	}
	return min(c.timelineSelection, count)
}

func (c *chatScreen) timelineMessageCount() int {
	count := 0
	for index, message := range c.state.Messages {
		switch message.Role {
		case "user":
			count++
		case "assistant":
			if strings.TrimSpace(message.Content) != "" && len(c.markdown.render(index, message.Content)) > 0 {
				count++
			}
		}
	}
	return count
}

const timelinePreviewRows = 3

func timelineEllipsis(width int) string {
	return "..."[:min(width, 3)]
}
