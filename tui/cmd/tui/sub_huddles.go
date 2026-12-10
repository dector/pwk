package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

type subHuddleScope struct {
	parent     huddle
	selected   string
	backToChat bool
}

func (m model) subHuddleParent() string {
	if len(m.subHuddleTrail) == 0 {
		return ""
	}
	return m.subHuddleTrail[len(m.subHuddleTrail)-1].parent.UID
}

func (m model) subHuddleParentLabel() string {
	parent := m.subHuddleTrail[len(m.subHuddleTrail)-1].parent
	if title := strings.TrimSpace(plain(parent.Title)); title != "" {
		return title
	}
	return plain(parent.UID)
}

func (m *model) enterSubHuddles(parent huddle, backToChat bool) tea.Cmd {
	m.subHuddleTrail = append(m.subHuddleTrail, subHuddleScope{parent: parent, selected: m.selectedHuddleUID(), backToChat: backToChat})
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
	if scope.backToChat {
		m.err, m.historyDirty = nil, true
		return m.openHuddle(scope.parent)
	}
	return m.refreshHistory()
}

func (m *model) resetSubHuddleList(selected string) {
	m.huddles, m.historyCandidates = nil, nil
	m.selected, m.offset, m.selectUID = 0, 0, selected
}

func openChatSubHuddles(m *model) tea.Cmd {
	c := m.chat
	if c.draftDirty {
		m.saveDraft(c)
		if c.draftErr != nil {
			c.palette = nil
			return nil
		}
	}
	c.palette = nil
	c.disconnect()
	m.chat = nil
	return m.enterSubHuddles(c.huddle, true)
}
