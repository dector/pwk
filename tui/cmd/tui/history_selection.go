package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m model) selectedHuddleWorking() bool {
	return m.selected < len(m.huddles) && m.workingHuddles[m.huddles[m.selected].UID]
}

func (m *model) loadHistorySelection() tea.Cmd {
	if m.draftRecovery {
		return nil
	}
	return tea.Batch(m.loadHistoryPreview(), m.loadGitStats())
}

func (m model) selectedHuddleUID() string {
	if m.selected < len(m.huddles) {
		return m.huddles[m.selected].UID
	}
	return ""
}

func (m *model) setHistoryList(huddles []huddle, selectedUID string) {
	m.huddles = huddles
	for i, h := range huddles {
		if h.UID == selectedUID {
			m.selected = i
			break
		}
	}
	m.keepSelectionVisible()
}

func (m model) inCurrentHistory() bool {
	return !m.showArchived && !m.showCompleted && !m.draftRecovery && m.subHuddleParent() == ""
}

func (m model) inActiveView() bool {
	return m.showActiveOnly && m.inCurrentHistory()
}

func (m model) includesHuddle(h huddle) bool {
	if parent := m.subHuddleParent(); parent != "" {
		return h.ParentUID == parent
	}
	if h.ParentUID != "" || !m.includesRepoHuddle(h) {
		return false
	}
	switch {
	case m.showArchived || m.showCompleted:
		return true
	case m.headlessOnly:
		return h.Headless
	default:
		return m.showHeadless || !h.Headless
	}
}

func (m model) historyDraftText(uid string) string {
	if c := m.drafts[uid]; c != nil {
		return c.draft
	}
	return m.savedDrafts[uid]
}

func (h huddle) unstarted() bool {
	return h.Lifecycle == "created" || h.Lifecycle == "preview"
}

func (h huddle) withoutMessages() bool {
	if h.hasMessages != nil {
		return !*h.hasMessages
	}
	return h.unstarted()
}

func (m model) needsDraftHistory(uid string) bool {
	if strings.TrimSpace(m.historyDraftText(uid)) == "" {
		return false
	}
	for _, h := range m.historyCandidates {
		if h.UID == uid {
			return h.hasMessages == nil && !h.unstarted()
		}
	}
	return false
}

func (m model) activeHistoryPriority(h huddle) int {
	switch {
	case m.failedHuddles[h.UID]:
		return 0
	case h.NeedsAttention:
		return 1
	default: // Drafts that don't need attention.
		return 2
	}
}

func (m model) visibleHistoryHuddles() []huddle {
	active := m.inActiveView()
	var visible []huddle
	for _, h := range m.historyCandidates {
		hasDraft := strings.TrimSpace(m.historyDraftText(h.UID)) != ""
		if m.draftsOnly {
			if !hasDraft {
				continue
			}
		} else if hasDraft && h.withoutMessages() && !m.includeDraftOnly {
			continue
		}
		if !active || m.failedHuddles[h.UID] || h.NeedsAttention || hasDraft {
			visible = append(visible, h)
		}
	}
	if active {
		slices.SortStableFunc(visible, func(a, b huddle) int {
			if priority := m.activeHistoryPriority(a) - m.activeHistoryPriority(b); priority != 0 {
				return priority
			}
			return b.UpdatedAt.Compare(a.UpdatedAt)
		})
	}
	return visible
}

// Keep the same huddle selected when live status adds or removes other rows.
func (m *model) applyHistoryFilter() bool {
	uid := m.selectedHuddleUID()
	m.setHistoryList(m.visibleHistoryHuddles(), uid)
	if m.menuUID != "" && !m.archiving && !m.settingHeadless && m.selectedHuddleUID() != m.menuUID {
		m.closeHuddleMenu()
	}
	return m.selectedHuddleUID() != uid
}

func (m model) refreshHistory() (tea.Model, tea.Cmd) {
	cmd := m.reloadHistory()
	return m, cmd
}

func (m *model) reloadHistory() tea.Cmd {
	m.loading, m.err, m.historyDirty = true, nil, false
	m.preview.stop()
	m.git.stop()
	m.stopDraftHistoryLoad()
	m.historyLoadRequest++
	return m.fetchHuddles()
}

func (m model) switchHistory(archived, completed bool) (tea.Model, tea.Cmd) {
	m.showArchived, m.showCompleted = archived, completed
	m.huddles, m.historyCandidates, m.selected, m.offset = nil, nil, 0, 0
	return m.refreshHistory()
}
