package main

import (
	"context"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

const (
	recentHuddleLimit = 10
	recentHuddleKey   = "alt+i"
)

type recentHuddleDialog struct{ selected int }

func (c *chatScreen) sendingPrompt() bool {
	if c.pending == nil {
		return false
	}
	switch c.pending.Type {
	case "submit", "steer", "send_queued", "enqueue_auto", "worker":
		return true
	default:
		return false
	}
}

func (m *model) recordHuddleInteraction(c *chatScreen) {
	uid := c.huddle.UID
	if uid == "" {
		return
	}
	if i := slices.Index(m.recentHuddles, uid); i >= 0 {
		m.recentHuddles = slices.Delete(m.recentHuddles, i, i+1)
	}
	if len(m.recentHuddles) == recentHuddleLimit {
		m.recentHuddles = m.recentHuddles[:recentHuddleLimit-1]
	}
	m.recentHuddles = slices.Insert(m.recentHuddles, 0, uid)
}

func (m model) updateRecentHuddles(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	dialog := m.chat.recentDialog
	pressed := key.Keystroke()
	switch pressed {
	case "esc", recentHuddleKey:
		if !key.IsRepeat {
			m.chat.recentDialog = nil
		}
	case "enter":
		if !key.IsRepeat && len(m.recentHuddles) != 0 {
			return m.switchHuddle(m.drafts[m.recentHuddles[dialog.selected]].huddle)
		}
	default:
		moveMenuSelection(pressed, &dialog.selected, len(m.recentHuddles))
	}
	return m, nil
}

func (m model) renderRecentHuddles(s *screen, background string) string {
	v := menuView{title: "Recent huddles", selected: m.chat.recentDialog.selected, showHints: true, extraHint: "Enter Switch · Esc Close"}
	for _, uid := range m.recentHuddles {
		h := m.drafts[uid].huddle
		item := menuItem{label: huddleLabel(h)}
		if !m.statusDisconnected {
			if m.historyAttention[uid] {
				item.label = notificationBell + " " + item.label
			}
			if m.workingHuddles[uid] {
				item.label = historyRunningIcon + " " + item.label
			}
		}
		if h.Archived {
			item.label = s.muted("A " + item.label)
		}
		if uid == m.chat.huddle.UID {
			item.hotkey = "Current"
		}
		v.items = append(v.items, item)
	}
	if len(v.items) == 0 {
		v.status = "No recent huddles yet"
	}
	return v.render(s, m.height, background)
}

func (m *model) updateAttentionQueue(attention map[string]bool) {
	if attention == nil {
		return
	}
	m.attentionQueue = slices.DeleteFunc(m.attentionQueue, func(uid string) bool { return !attention[uid] })
	queued := make(map[string]bool, len(m.attentionQueue))
	for _, uid := range m.attentionQueue {
		queued[uid] = true
	}
	var added []string
	for uid, needsAttention := range attention {
		if needsAttention && !queued[uid] {
			added = append(added, uid)
		}
	}
	// The server doesn't give us an arrival order within one poll.
	slices.Sort(added)
	m.attentionQueue = append(m.attentionQueue, added...)
}

type attentionScope uint8

const (
	noAttentionJump attentionScope = iota
	localAttention
	globalAttention
)

type attentionJumpRequest struct {
	cancel context.CancelFunc
	scope  attentionScope
}

type attentionJumpLoaded struct {
	request *attentionJumpRequest
	items   []huddle
	err     error
}

func attentionJumpScope(stroke string) attentionScope {
	switch stroke {
	case "ctrl+alt+i":
		return localAttention
	case "ctrl+alt+shift+i", "ctrl+alt+shift+I", "ctrl+alt+I":
		return globalAttention
	default:
		return noAttentionJump
	}
}

func (m model) attentionRoot() string {
	if m.repoRoot != "" {
		return m.repoRoot
	}
	return m.launchCWD
}

func (m model) attentionCandidate(uid string, scope attentionScope) bool {
	return uid != m.chat.huddle.UID && (scope == globalAttention || m.localHuddleAttention[uid])
}

func (m model) jumpToAttention(scope attentionScope) tea.Cmd {
	c := m.chat
	if c.attentionJump != nil || !slices.ContainsFunc(m.attentionQueue, func(uid string) bool {
		return m.attentionCandidate(uid, scope)
	}) {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	request := &attentionJumpRequest{cancel: cancel, scope: scope}
	c.attentionJump = request
	client := m.client
	options := pwkapi.ListHuddlesOptions{TopLevel: true}
	if scope == globalAttention {
		options = pwkapi.ListHuddlesOptions{Archived: pwkapi.ArchivedAll}
	}
	return func() tea.Msg {
		defer cancel()
		// Recheck unread state in case the reply was seen after the status update.
		items, err := fetchHuddleList(ctx, client, options)
		return attentionJumpLoaded{request, items, err}
	}
}

func (c *chatScreen) cancelAttentionJump() {
	if c.attentionJump != nil {
		c.attentionJump.cancel()
		c.attentionJump = nil
	}
}

func (m model) finishAttentionJump(msg attentionJumpLoaded) (tea.Model, tea.Cmd) {
	c := m.chat
	if c == nil || c.attentionJump != msg.request {
		return m, nil
	}
	c.attentionJump = nil
	if msg.err != nil {
		c.notice = "Could not load huddles needing attention: " + msg.err.Error()
		return m, nil
	}
	unseen := make(map[string]huddle)
	scope := msg.request.scope
	for _, item := range msg.items {
		if !item.NeedsAttention || !m.attentionCandidate(item.UID, scope) {
			continue
		}
		if scope == localAttention && (item.Archived || item.ParentUID != "" || !huddleInRepo(item, m.attentionRoot())) {
			continue
		}
		unseen[item.UID] = item
	}
	for _, uid := range m.attentionQueue {
		if item, ok := unseen[uid]; ok {
			return m.switchHuddle(item)
		}
	}
	return m, nil
}

func (m model) switchHuddle(target huddle) (tea.Model, tea.Cmd) {
	return m.switchHuddleAt(target, "")
}

func (m model) switchHuddleAt(target huddle, entryID string) (tea.Model, tea.Cmd) {
	c := m.chat
	c.recentDialog = nil
	if target.UID == c.huddle.UID {
		return m, nil
	}
	if c.writing || c.shellRunning() {
		c.notice = "Wait for the current write or shell command before switching huddles"
		return m, nil
	}
	if m.draftSaveOutstanding(c) {
		m.retryDraftBeforeLeaving(c, func(m *model) tea.Cmd {
			next, cmd := m.switchHuddleAt(target, entryID)
			*m = next.(model)
			return cmd
		})
		return m, nil
	}
	c.closeQueue()
	c.disconnect()
	if i := slices.IndexFunc(m.huddles, func(item huddle) bool { return item.UID == target.UID }); i >= 0 {
		m.selected = i
		m.keepSelectionVisible()
	}
	next, cmd := m.openHuddle(target)
	if entryID != "" {
		destination := next.(model).chat
		destination.timeline, destination.timelineAction = false, nil
		destination.showInfo, destination.showHelp, destination.showTools = false, false, false
		destination.blurSidebar()
		destination.scrollToBottom(autoScroll)
		destination.jumpToEntry = entryID
	}
	return next, cmd
}
