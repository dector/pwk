package main

import tea "charm.land/bubbletea/v2"

func (c *chatScreen) blurSidebar() {
	c.sidebarFocused, c.sidebarDialog = false, false
}

func resizeChatSidebar(delta int) func(*model) tea.Cmd {
	return func(m *model) tea.Cmd {
		width := m.sidebarWidth()
		if resized := clamp(width+delta, sidebarMinPanelWidth, m.maxSidebarWidth()); resized != width {
			m.sidebarWidthPreference = resized
		}
		return nil
	}
}

func toggleChatSidebar(m *model) tea.Cmd {
	c := m.chat
	if m.width < sidebarMinimumWidth {
		if c.sidebarFocused {
			c.blurSidebar()
		} else {
			c.sidebarFocused = true
		}
	} else if c.composerSize == composerNormal {
		c.sidebarHidden = !c.sidebarHidden || c.sidebarFocused
		c.blurSidebar()
	}
	c.palette = nil
	return nil
}

func toggleSidebarFocus(m *model) tea.Cmd {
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
		toggleChatSidebar(&m)
		return true
	case "shift+tab":
		toggleSidebarFocus(&m)
		return true
	}
	if !c.sidebarFocused {
		return false
	}
	switch key {
	case "esc":
		c.blurSidebar()
	case "enter":
		if m.sidebarExclusive() {
			c.openChatPalette()
		} else {
			c.sidebarDialog = true
		}
	case "ctrl+q":
		return false
	}
	return true
}

func (m model) clickSidebar(msg tea.MouseClickMsg) {
	c := m.chat
	if msg.Button != tea.MouseLeft || !c.sidebarFocused || c.palette != nil || c.showShortcuts || c.timelineAction != nil {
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
	width := m.sidebarWidth()
	if m.sidebarExclusive() {
		room, left, clip := m.exclusiveSidebarLayout()
		x := left + (width-len(sidebarMenuButton))/2 - clip
		if msg.Y >= 0 && msg.Y == c.sidebarFooter(room, width).buttonRow && msg.X >= x && msg.X < x+len(sidebarMenuButton) {
			c.openChatPalette()
		}
		return
	}
	room, composer := m.chatLayout()
	sidebarVisible := m.sidebarVisible(room)
	footer, _ := m.chatSidebarFooter(room, composer, sidebarVisible)
	x := m.chatViewport().width - width + (width-len(sidebarButton))/2
	if sidebarVisible && msg.Y == footer.buttonRow && msg.X >= x && msg.X < x+len(sidebarButton) {
		c.sidebarDialog = true
	}
}
