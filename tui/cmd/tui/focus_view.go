package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

const (
	focusViewMaxWidth  = 120
	focusViewMaxHeight = 40
)

type focusViewToggle struct{}

func isFocusViewKey(key tea.KeyPressMsg) bool {
	switch key.Keystroke() {
	case "alt+shift+f", "alt+shift+F", "alt+F":
		return true
	}
	return false
}

func (m *model) toggleFocusView() tea.Cmd {
	size := m.terminalSize
	if size == (tea.WindowSizeMsg{}) {
		// Before the first terminal size report, the layout uses the startup size.
		size = tea.WindowSizeMsg{Width: m.width, Height: m.height}
	}
	m.focusView = !m.focusView
	return m.resizeLayout(size)
}

func (m model) focusOffset() (left, top int) {
	return max(0, (m.terminalSize.Width-m.width)/2), max(0, (m.terminalSize.Height-m.height)/2)
}

func (m model) placeView(view tea.View) tea.View {
	left, top := m.focusOffset()
	if left == 0 && top == 0 {
		return view
	}
	// The alternate screen renderer clears the unused space below and to the right.
	var content strings.Builder
	content.WriteString(strings.Repeat("\n", top))
	pad := strings.Repeat(" ", left)
	for line := range strings.SplitSeq(strings.TrimSuffix(view.Content, "\n"), "\n") {
		if line != "" {
			content.WriteString(pad)
			content.WriteString(line)
		}
		content.WriteByte('\n')
	}
	view.Content = content.String()
	if view.Cursor != nil {
		cursor := *view.Cursor
		cursor.X += left
		cursor.Y += top
		view.Cursor = &cursor
	}
	return view
}

// Translate terminal coordinates before any screen (including an embedded one) handles the event.
func (m model) focusMouse(msg tea.MouseMsg) tea.Msg {
	if m.terminalSize.Width <= m.width && m.terminalSize.Height <= m.height {
		return msg
	}
	mouse := msg.Mouse()
	left, top := m.focusOffset()
	mouse.X, mouse.Y = mouse.X-left, mouse.Y-top
	if mouse.X < 0 || mouse.Y < 0 || mouse.X >= m.width || mouse.Y >= m.height {
		return nil
	}
	switch msg.(type) {
	case tea.MouseClickMsg:
		return tea.MouseClickMsg(mouse)
	case tea.MouseReleaseMsg:
		return tea.MouseReleaseMsg(mouse)
	case tea.MouseWheelMsg:
		return tea.MouseWheelMsg(mouse)
	case tea.MouseMotionMsg:
		return tea.MouseMotionMsg(mouse)
	}
	return msg
}
