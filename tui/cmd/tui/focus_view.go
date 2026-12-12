package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

const (
	focusViewMaxWidth  = 120
	focusViewMaxHeight = 40
)

type chatViewport struct {
	width, height int
	left, top     int
}

func (m model) chatViewport() chatViewport {
	v := chatViewport{width: m.width, height: m.height}
	c := m.chat
	if !m.focusView || c == nil || c.runLog != nil || c.draftReview != nil || c.subHuddlePeek() != nil {
		return v
	}
	v.width, v.height = min(v.width, focusViewMaxWidth), min(v.height, focusViewMaxHeight)
	v.left, v.top = (m.width-v.width)/2, (m.height-v.height)/2
	return v
}

func toggleFocusView(m *model) tea.Cmd {
	m.chat.palette = nil
	m.focusView = !m.focusView
	return nil
}

func (v chatViewport) place(view tea.View) tea.View {
	if v.left == 0 && v.top == 0 {
		return view
	}
	// The alternate screen renderer clears the unused space below and to the right.
	var content strings.Builder
	content.WriteString(strings.Repeat("\n", v.top))
	pad := strings.Repeat(" ", v.left)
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
		cursor.X += v.left
		cursor.Y += v.top
		view.Cursor = &cursor
	}
	return view
}

func (m model) chatMousePosition(x, y int) (localX, localY int, inside bool) {
	v := m.chatViewport()
	if v.width == m.width && v.height == m.height {
		return x, y, true
	}
	x, y = x-v.left, y-v.top
	return x, y, x >= 0 && x < v.width && y >= 0 && y < v.height
}
