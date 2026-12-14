package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var timelineNumberStyle = ansi.NewStyle().ForegroundColor(composerGold)

const timelineCopyNoticeDuration = 2 * time.Second

type timelineCopyExpired struct{ deadline time.Time }

func openTimeline(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	c.closeQueue()
	if !c.timeline {
		c.timeline, c.timelineSelection, c.timelineScroll = true, 0, 0
	}
	return nil
}

func (m model) updateTimelineKey(key tea.KeyPressMsg) tea.Cmd {
	c := m.chat
	pressed := key.Keystroke()
	if c.timelineAction != nil {
		if !key.IsRepeat {
			switch pressed {
			case "esc":
				c.timelineAction = nil
			case "y":
				text := c.timelineAction.Content
				c.timelineAction = nil
				deadline := time.Now().Add(timelineCopyNoticeDuration)
				c.timelineCopiedUntil = deadline
				return tea.Batch(tea.SetClipboard(text), tea.Tick(time.Until(deadline), func(time.Time) tea.Msg {
					return timelineCopyExpired{deadline}
				}))
			case "f":
				return m.startFork()
			}
		}
		return nil
	}
	var delta int
	switch pressed {
	case "esc":
		if !key.IsRepeat {
			c.timeline = false
		}
		return nil
	case "enter":
		if key.IsRepeat || c.forking != nil {
			return nil
		}
	case "up":
		c.timelineScroll--
		return nil
	case "down":
		c.timelineScroll++
		return nil
	case "j":
		delta = 1
	case "k":
		delta = -1
	case "J", "shift+j", "shift+J":
		delta = 5
	case "K", "shift+k", "shift+K":
		delta = -5
	default:
		return nil
	}
	if c.timelineSelection == 0 && delta > 0 {
		return nil
	}
	room, _ := m.chatLayout()
	width := max(1, m.width)
	if m.sidebarVisible(room) {
		width -= m.sidebarWidth() + huddleSidebarGap
	}
	c.markdown.prepare(width, terminalStylesEnabled(), len(c.state.Messages))
	count := c.timelineMessageCount()
	if pressed == "enter" {
		selected := c.timelineSelected(count)
		for i, message := range c.state.Messages {
			if !c.timelineMessage(i, message) {
				continue
			}
			selected--
			if selected == 0 {
				c.timelineAction = &message
				break
			}
		}
		return nil
	}
	selected := min(count, max(1, c.timelineSelected(count)+delta))
	if selected == count {
		selected = 0
	}
	if c.timelineSelection != selected {
		c.timelineSelection, c.timelineScroll = selected, 0
	}
	return nil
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
		if c.timelineMessage(index, message) {
			count++
		}
	}
	return count
}

func (c *chatScreen) timelineMessage(index int, message chatMessage) bool {
	return message.Role == "user" || (message.Role == "assistant" && strings.TrimSpace(message.Content) != "" &&
		len(c.markdown.render(index, message.Content)) > 0)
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
	canFork := m.chat.canForkTimelineMessage()
	actions := 1
	if canFork {
		actions++
	}
	if capacity >= actions+2 {
		row(s.bold("Message actions"), "")
	}
	row("Copy", "y")
	if canFork && capacity >= 2 {
		if m.chat.forking != nil {
			row("Forking…", "")
		} else {
			row("Fork", "f")
		}
	}
	if capacity > actions {
		row(s.muted("Esc Close"), "")
	}
	if boxed {
		rows = append(rows, s.accent("╰"+strings.Repeat("─", width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}
