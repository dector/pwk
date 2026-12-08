package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

const (
	sidebarButton      = "[*-*]"
	sidebarButtonInset = (huddleSidebarWidth - len(sidebarButton)) / 2
	sidebarDialogOK    = "[OK]"
	sidebarDialogWidth = 12
)

func (m model) sidebarFits(room int) bool {
	c := m.chat
	return m.width >= 75 && room > 0 && !c.showInfo && !c.showHelp && !c.showTools
}

func (m model) sidebarVisible(room int) bool {
	c := m.chat
	// Focus reveals the sidebar without changing its saved visibility.
	return (!c.sidebarHidden || c.sidebarFocused) && m.sidebarFits(room)
}

func (c *chatScreen) blurSidebar() {
	c.sidebarFocused, c.sidebarDialog = false, false
}

func toggleChatSidebar(m model) tea.Cmd {
	c := m.chat
	c.sidebarHidden = !c.sidebarHidden || c.sidebarFocused
	c.blurSidebar()
	c.palette = nil
	return nil
}

func toggleSidebarFocus(m model) tea.Cmd {
	c := m.chat
	if c.sidebarFocused {
		c.blurSidebar()
	} else {
		room, _ := m.chatLayout()
		if !m.sidebarFits(room) {
			return nil
		}
		c.sidebarFocused = true
	}
	c.palette = nil
	return nil
}

func (m model) handleSidebarKey(key string) bool {
	c := m.chat
	switch key {
	case "tab":
		toggleChatSidebar(m)
		return true
	case "shift+tab":
		toggleSidebarFocus(m)
		return true
	}
	if !c.sidebarFocused {
		return false
	}
	switch key {
	case "esc":
		c.blurSidebar()
	case "enter":
		c.sidebarDialog = true
	case "ctrl+q":
		return false
	}
	return true
}

func (m model) sidebarDialogPosition() (x, y int) {
	return (m.width - sidebarDialogWidth) / 2, (m.height - 4) / 2
}

func (m model) clickSidebar(msg tea.MouseClickMsg) {
	c := m.chat
	if msg.Button != tea.MouseLeft || !c.sidebarFocused || c.palette != nil || c.showShortcuts {
		return
	}
	if c.sidebarDialog {
		x, y := m.sidebarDialogPosition()
		x += (sidebarDialogWidth - len(sidebarDialogOK)) / 2
		if msg.Y == y+2 && msg.X >= x && msg.X < x+len(sidebarDialogOK) {
			c.sidebarDialog = false
		}
		return
	}
	room, _ := m.chatLayout()
	x := m.width - huddleSidebarWidth + sidebarButtonInset
	if m.sidebarVisible(room) && msg.Y == room-1 && msg.X >= x && msg.X < x+len(sidebarButton) {
		c.sidebarDialog = true
	}
}

func (m model) renderSidebarDialog(s *screen, background string) string {
	const inner = sidebarDialogWidth - 2
	row := func(text string, button bool) string {
		left := (inner - len(text)) / 2
		right := inner - len(text) - left
		if button {
			text = s.paint(text, 7)
		}
		return s.accent("│") + strings.Repeat(" ", left) + text + strings.Repeat(" ", right) + s.accent("│")
	}
	bar := strings.Repeat("─", inner)
	content := strings.Join([]string{s.accent("╭" + bar + "╮"), row("0_0", false), row(sidebarDialogOK, true), s.accent("╰" + bar + "╯")}, "\n")
	x, y := m.sidebarDialogPosition()
	popup := lipgloss.NewLayer(content).X(x).Y(y).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}
