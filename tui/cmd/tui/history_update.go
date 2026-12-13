package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m model) updateHistoryWorking(msg historyWorkingLoaded) (tea.Model, tea.Cmd) {
	wasWorking := m.selectedHuddleWorking()
	if msg.failed {
		return m, nextHistoryWorkingTick()
	}
	// A poll started before a snapshot cannot replace streamed counts, even
	// if the stream has already disconnected by the time the poll returns.
	if msg.queues != nil && !m.queueStreamLive && msg.queueEpoch == m.queueStreamEpoch {
		m.queuedPrompts = msg.queues
	}
	m.updateAttentionQueue(msg.attention)
	if !msg.repoHuddlesChecked.IsZero() {
		m.repoHuddlesChecked = msg.repoHuddlesChecked
		if msg.repoHuddleIDs != nil {
			m.repoHuddleIDs = msg.repoHuddleIDs
		}
	}
	m.repoHuddleUpdates = nil
	for uid := range m.repoHuddleIDs {
		if msg.attention[uid] || msg.failures[uid] {
			if m.repoHuddleUpdates == nil {
				m.repoHuddleUpdates = make(map[string]bool)
			}
			m.repoHuddleUpdates[uid] = true
		}
	}
	if c := m.chat; c != nil {
		if msg.children != nil {
			c.huddle.ChildCount = msg.children[c.huddle.UID]
			c.runningSubHuddles = nil
			if msg.runningChildren != nil {
				running := msg.runningChildren[c.huddle.UID]
				c.runningSubHuddles = &running
			}
		}
		return m, nextHistoryWorkingTick()
	}
	m.workingHuddles, m.failedHuddles = msg.huddles, msg.failures
	if msg.children != nil {
		for _, huddles := range [][]huddle{m.huddles, m.historyCandidates} {
			for i := range huddles {
				huddles[i].ChildCount = msg.children[huddles[i].UID]
			}
		}
	}
	var newReply, selectionChanged bool
	if msg.attention != nil {
		if m.selected < len(m.huddles) {
			h := m.huddles[m.selected]
			newReply = msg.attention[h.UID] && !h.NeedsAttention
		}
		for _, huddles := range [][]huddle{m.huddles, m.historyCandidates} {
			for i := range huddles {
				huddles[i].NeedsAttention = msg.attention[huddles[i].UID]
			}
		}
	}
	if m.err == nil && !m.loading && m.inActiveView() {
		selectionChanged = m.applyHistoryFilter()
	}
	var refresh tea.Cmd
	if m.chat == nil && !m.loading && !m.draftRecovery {
		if selectionChanged {
			refresh = m.loadHistorySelection()
		} else if m.form == nil && (wasWorking || m.selectedHuddleWorking() || m.preview.Activity != nil || newReply) {
			refresh = m.requestHistoryPreview(true)
		}
	}
	return m, tea.Batch(nextHistoryWorkingTick(), refresh)
}

func (m model) updateHuddlesLoaded(msg huddlesLoaded) (tea.Model, tea.Cmd) {
	if msg.request != m.historyLoadRequest {
		return m, nil
	}
	if msg.draftHistories != nil {
		return m.updateDraftHistories(*msg.draftHistories)
	}
	m.applyDraftIndex(msg.drafts)
	m.loading = false
	m.err = msg.err
	m.draftRecovery = false
	if msg.err != nil && m.inCurrentHistory() {
		msg.huddles = m.localRecoveryHuddles(msg.drafts.recovery)
		if err := msg.drafts.recoveryErr; err != nil {
			m.err = errors.Join(m.err, fmt.Errorf("read local drafts: %w", err))
		}
		m.draftRecovery = len(msg.huddles) > 0
	}
	m.historyCandidates = nil
	if msg.err == nil || m.draftRecovery {
		uid := m.selectUID
		if uid == "" {
			uid = m.selectedHuddleUID()
		}
		huddles := msg.huddles
		if !m.draftRecovery {
			huddles = slices.DeleteFunc(huddles, func(h huddle) bool { return !m.includesHuddle(h) })
		}
		if m.inCurrentHistory() {
			m.historyCandidates = huddles
			huddles = m.visibleHistoryHuddles()
		}
		m.setHistoryList(huddles, uid)
		m.selectUID = ""
		cmd := m.loadHistorySelection()
		drafts := m.loadDraftHistories()
		return m, tea.Batch(cmd, drafts)
	}
	return m, nil
}

func (m model) updateDraftHistories(msg draftHistoriesLoaded) (tea.Model, tea.Cmd) {
	if m.draftHistoryCancel == nil {
		return m, nil
	}
	m.stopDraftHistoryLoad()
	if m.loading || m.err != nil || !m.inCurrentHistory() {
		return m, nil
	}
	var changed bool
	for i, h := range m.historyCandidates {
		hasMessages, ok := msg.hasMessages[h.UID]
		if !ok || h.hasMessages != nil || h.unstarted() || strings.TrimSpace(m.historyDraftText(h.UID)) == "" {
			continue
		}
		// The preview may predate messages sent from a chat opened while it ran.
		if c := m.drafts[h.UID]; c != nil && (c == m.chat || c.generation > msg.chatGeneration) {
			continue
		}
		m.historyCandidates[i].hasMessages = new(hasMessages)
		changed = true
	}
	if changed && m.chat == nil && m.applyHistoryFilter() {
		cmd := m.loadHistorySelection()
		return m, cmd
	}
	return m, nil
}

func (m model) updateHistoryKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if isMenuKey(msg) {
		key = menuKey
	}
	viewPrefix := m.viewPrefix
	m.viewPrefix, m.noRepoNotice, m.gitloomNotice, m.historyNotice = false, false, "", ""
	if m.subHuddleParent() != "" {
		switch key {
		case "esc":
			if !m.loading {
				return m.leaveSubHuddles()
			}
			return m, nil
		case "v", "V", "N":
			return m, nil
		}
	}
	if m.draftRecovery {
		switch key {
		case "v", "V", "N":
			return m, nil
		}
	}
	switch key {
	case "v", "V":
		m.viewPrefix = !m.loading && !m.archiving && !m.showArchived && !m.showCompleted
	case "d", "D":
		if viewPrefix && !m.loading && !m.archiving {
			if key == "d" {
				m.draftsOnly = !m.draftsOnly
			} else {
				m.includeDraftOnly = m.draftsOnly || !m.includeDraftOnly
				m.draftsOnly = false
			}
			if m.err != nil {
				return m.refreshHistory()
			}
			if m.applyHistoryFilter() {
				cmd := m.loadHistorySelection()
				return m, cmd
			}
		}
	case "a":
		if viewPrefix && !m.loading && !m.archiving {
			m.showActiveOnly = !m.showActiveOnly
			return m.refreshHistory()
		}
	case "h":
		if viewPrefix && !m.loading && !m.archiving {
			m.headlessOnly = !m.headlessOnly
			return m.refreshHistory()
		}
	case "H":
		if viewPrefix && !m.loading && !m.archiving {
			m.showHeadless = m.headlessOnly || !m.showHeadless
			m.headlessOnly = false
			return m.refreshHistory()
		}
	case "A":
		if viewPrefix && !m.loading && !m.archiving {
			return m.switchHistory(true, false)
		}
	case "c":
		if viewPrefix && !m.loading && !m.archiving {
			return m.switchHistory(false, true)
		}
	case "r":
		if viewPrefix && !m.loading && !m.archiving {
			if m.repoRoot == "" {
				m.noRepoNotice = true
				return m, nil
			}
			m.showAllRepos = !m.showAllRepos
			return m.switchHistory(false, false)
		}
	case "esc":
		if (m.showArchived || m.showCompleted) && !m.loading {
			return m.switchHistory(false, false)
		}
	case menuKey:
		if !m.draftRecovery && !m.loading && !m.archiving {
			if !m.showArchived || m.subHuddleParent() != "" || (m.selected < len(m.huddles) &&
				(m.huddles[m.selected].ChildCount > 0 || historyGitloomAvailable(m.huddles[m.selected]))) {
				m.menuUID = m.selectedHuddleUID()
			}
		}
		m.generalMenu = m.menuUID == ""
	case "N":
		if !m.loading && !m.showArchived && !m.showCompleted {
			cwd, err := os.Getwd()
			m.form = &createForm{cwd: cwd, cursor: len([]rune(cwd)), err: err}
		}

	case "ctrl+q", "ctrl+c":
		m.git.stop()
		return m, tea.Quit
	case "ctrl+r":
		if !m.loading {
			return m.refreshHistory()
		}
	case "enter":
		if !m.loading && len(m.huddles) > 0 {
			return m.openHuddle(m.huddles[m.selected])
		}
	case "down", "j", "up", "k":
		if m.loading {
			return m, nil
		}
		previous := m.selected
		if msg.String() == "down" || msg.String() == "j" {
			m.selected++
		} else {
			m.selected--
		}
		m.keepSelectionVisible()
		if m.selected != previous {
			cmd := m.loadHistorySelection()
			return m, cmd
		}
	}
	return m, nil
}
