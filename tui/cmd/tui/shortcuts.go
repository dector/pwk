package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var chatShortcuts = [...]struct{ key, action string }{
	{"Ctrl+? / F1", "Toggle this dialog"},
	{"Ctrl+,", "Open chat actions"},
	{"Alt+Shift+F", "Toggle Focus View"},
	{"Tab", "Toggle sidebar"},
	{"Shift+Tab", "Move focus to / from sidebar"},
	{"Enter", "Send / open selected tool"},
	{"Alt+Enter", "Queue prompt (V2)"},
	{"Ctrl+Alt+Enter", "Queue prompt to send when idle (V2)"},
	{"Shift+Enter", "Insert a newline"},
	{"Ctrl+Enter", "Send / press twice to steer"},
	{questionFocusLabel, "Focus agent questions in chat"},
	{"Ctrl+Enter", "Queue editor: move to input"},
	{"↑ / ↓", "Move in draft / select a tool"},
	{"Ctrl+← / Ctrl+→", "Move by word"},
	{"Ctrl+C / Ctrl+U", "Clear draft"},
	{"Ctrl+W", "Delete previous word"},
	{"Ctrl+K", "Delete to end of line"},
	{"Home / End", "Input: start / end of row"},
	{"Ctrl+A / Ctrl+E", "Go to start / end of draft"},
	{"Ctrl+Home / Ctrl+End", "Input: start / end of draft"},
	{"Ctrl+Home / Ctrl+End", "Navigation: top / bottom"},
	{"PgUp / PgDn / Wheel", "Scroll"},
	{"Alt+O", "Jump to latest chat entry"},
	{"Alt+I", "Toggle recent huddles"},
	{"Ctrl+Alt+I", "Jump to next unseen reply in repo/workdir"},
	{"Ctrl+Alt+Shift+I", "Jump to next unseen reply anywhere"},
	{"Alt+E", "Cycle input size"},
	{"Esc", "Close panel"},
	{"Ctrl+X twice", "Interrupt current run"},
	{"Ctrl+R", "Reconnect"},
	{"Ctrl+T", "Cycle primary tone: RAW / ITERATE / TELL"},
	{"Ctrl+Alt+T", "Cycle secondary tone: ASKME / ASKME-mk2"},
	{"Alt+R", "Retry unacknowledged request or continue failed run"},
	{"Ctrl+P", "Switch preset before /start"},
	{"Ctrl+Q", "Return to huddle history"},
	{"Ctrl+D", "Save draft locally and quit"},
	{"/help", "List huddle commands"},
	{"/new", "Complete huddle and open the new huddle form"},
	{"/info", "Show huddle info"},
	{"/tools", "Show tool results"},
	{"Ctrl+Alt+E", "Toggle draft editor"},
}

func (m model) visibleChatShortcuts() []struct{ key, action string } {
	if m.editorDisabled {
		return chatShortcuts[:len(chatShortcuts)-1]
	}
	return chatShortcuts[:]
}

func (m model) handleShortcutKey(key tea.KeyPressMsg) bool {
	c := m.chat
	pressed := key.Keystroke()
	switch pressed {
	case "ctrl+?", "ctrl+shift+?", "ctrl+shift+/", "f1":
		c.showShortcuts = !c.showShortcuts
		c.shortcutsTop = 0
		return true
	}
	if !c.showShortcuts {
		return false
	}
	switch pressed {
	case "esc":
		c.showShortcuts = false
	case "up":
		m.scrollShortcuts(-1)
	case "down":
		m.scrollShortcuts(1)
	case "pgup":
		m.scrollShortcuts(-m.shortcutDialogLayout().rows)
	case "pgdown":
		m.scrollShortcuts(m.shortcutDialogLayout().rows)
	}
	return true
}

type shortcutDialogLayout struct {
	width, height, rows   int
	boxed, header, footer bool
}

func (m model) shortcutDialogLayout() shortcutDialogLayout {
	l := shortcutDialogLayout{width: clamp(m.width, 1, 54), height: max(1, m.height)}
	l.boxed = l.width >= 8 && l.height >= 5
	l.rows = l.height
	if l.boxed {
		l.rows -= 2
	}
	l.header, l.footer = l.rows >= 2, l.rows >= 3
	if l.header {
		l.rows--
	}
	if l.footer {
		l.rows--
	}
	l.rows = min(l.rows, len(m.visibleChatShortcuts()))
	return l
}

func (m model) scrollShortcuts(delta int) {
	limit := len(m.visibleChatShortcuts()) - m.shortcutDialogLayout().rows
	m.chat.shortcutsTop = clamp(min(m.chat.shortcutsTop, limit)+delta, 0, limit)
}

func (m model) renderShortcutDialog(s *screen, chat string) string {
	l := m.shortcutDialogLayout()
	inner := l.width
	var rows []string
	if l.boxed {
		inner -= 4
		rows = append(rows, s.accent("╭"+strings.Repeat("─", l.width-2)+"╮"))
	}
	row := func(text string) {
		text = ansi.Truncate(text, inner, "…")
		text += strings.Repeat(" ", inner-ansi.StringWidth(text))
		if l.boxed {
			text = s.accent("│") + " " + text + " " + s.accent("│")
		}
		rows = append(rows, text)
	}
	if l.header {
		row(s.bold("Keyboard shortcuts"))
	}
	shortcuts := m.visibleChatShortcuts()
	first := min(m.chat.shortcutsTop, len(shortcuts)-l.rows)
	for _, shortcut := range shortcuts[first : first+l.rows] {
		gap := 2
		if inner >= 44 {
			gap = 21 - ansi.StringWidth(shortcut.key)
		}
		action := shortcut.action
		if shortcut.key == "Tab" && m.width < sidebarMinimumWidth {
			action = "Switch Chat / Panel"
		}
		row(s.accent(shortcut.key) + strings.Repeat(" ", gap) + action)
	}
	if l.footer {
		text := "Esc Close"
		if l.rows < len(shortcuts) {
			text += " · ↑/↓ Scroll"
		}
		row(s.muted(text))
	}
	if l.boxed {
		rows = append(rows, s.accent("╰"+strings.Repeat("─", l.width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - l.width) / 2).Y((l.height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(chat), popup).Render()
}
