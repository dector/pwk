package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var timelineNumberStyle = ansi.NewStyle().ForegroundColor(composerGold)

func openTimeline(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	if !c.timeline {
		c.timeline, c.timelineSelection = true, 0
	}
	return nil
}

func (m model) updateTimelineKey(key tea.KeyPressMsg) {
	c := m.chat
	pressed := key.Keystroke()
	if c.timelineDialog {
		switch pressed {
		case "esc", "f", "c":
			c.timelineDialog = false
		}
		return
	}
	var delta int
	switch pressed {
	case "esc":
		if !key.IsRepeat {
			c.timeline = false
		}
		return
	case "enter":
		if key.IsRepeat {
			return
		}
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
	if pressed == "enter" {
		c.timelineDialog = count > 0
		return
	}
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

func (m model) renderTimelineDialog(s *screen, background string) string {
	width, height := min(s.width, 32), max(1, m.height)
	boxed := width >= 8 && height >= 4
	inner, capacity := width, height
	var rows []string
	if boxed {
		inner -= 4
		capacity -= 2
		rows = append(rows, s.accent("╭"+strings.Repeat("─", width-2)+"╮"))
	}
	row := func(label, hotkey string) {
		labelWidth := inner
		if hotkey != "" {
			if inner < 3 {
				label, hotkey = hotkey, ""
			} else {
				labelWidth -= 2 // One column each for the gap and hotkey.
			}
		}
		label = ansi.Truncate(label, labelWidth, "…")
		text := label + strings.Repeat(" ", inner-ansi.StringWidth(label)-len(hotkey)) + s.accent(hotkey)
		if boxed {
			text = s.accent("│") + " " + text + " " + s.accent("│")
		}
		rows = append(rows, text)
	}
	if capacity >= 3 {
		row(s.bold("Message actions"), "")
	}
	row("Fork", "f")
	if capacity >= 2 {
		row("Compact and Fork", "c")
	}
	if capacity >= 4 {
		row(s.muted("Esc Close"), "")
	}
	if boxed {
		rows = append(rows, s.accent("╰"+strings.Repeat("─", width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}

const timelinePreviewRows = 3

func timelineEllipsis(width int) string {
	return "..."[:min(width, 3)]
}
