package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"pwk/tui/internal/fantail"
)

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case gitloomResult:
		if m.gitloom == nil || msg.view != m.gitloom {
			return m, nil
		}
		if !msg.view.closeRequested(msg.msg) {
			return m, msg.view.update(msg.msg)
		}
		m.closeGitloom()
		return m, m.markVisibleReplySeen()
	case tea.KeyMsg, tea.MouseMsg, tea.PasteMsg, tea.PasteStartMsg, tea.PasteEndMsg:
		if m.gitloom != nil {
			return m, m.gitloom.update(msg)
		}
	}
	if result, ok := msg.(draftSyncResult); ok {
		uid := result.job.uid
		before := m.historyDraftText(uid)
		m.finishDraftSync(result)
		if m.chat == nil && m.err == nil && !m.loading && m.inCurrentHistory() {
			if before != m.historyDraftText(uid) && m.needsDraftHistory(uid) {
				return m.refreshHistory()
			}
			if m.applyHistoryFilter() {
				cmd := m.loadHistorySelection()
				return m, cmd
			}
		}
		return m, nil
	}
	c := m.chat
	if c != nil && c.draftReview != nil {
		r := c.draftReview
		switch msg := msg.(type) {
		case tea.KeyPressMsg:
			cmd := m.updateDraftReview(msg)
			return m, cmd
		case tea.PasteMsg:
			if r.merging && !r.saving && m.draftReviewFits() {
				r.editor.insert(msg.Content)
			}
			return m, nil
		case tea.MouseWheelMsg:
			switch msg.Button {
			case tea.MouseWheelUp:
				r.offset = max(0, r.offset-3)
			case tea.MouseWheelDown:
				r.offset += 3
			}
			return m, nil
		case tea.MouseClickMsg:
			return m, nil
		}
	}
	wasBusy := c.composerBusy()
	var before string
	if c != nil {
		before = c.draft
	}
	next, cmd := m.update(msg)
	if updated, ok := next.(model); ok {
		if updated.blackout.active && updated.chat != c {
			updated.blackout.active = false
			updated.blackout.palette = nil
			updated.blackout.epoch++
		}
		if updated.gitloom != nil && !updated.gitloom.matches(updated.chat) {
			updated.closeGitloom()
		}
		// Compare around the whole update so paste, commands, and server
		// acknowledgements are persisted just like keyboard edits.
		if c != nil && c.draft != before && updated.draftStore != "" {
			c.draftSync.pending = true
			updated.saveDraft(c)
		}
		if tick := updated.syncFantail(c, wasBusy); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		if tick := updated.syncRateLimitTick(); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		if tick := updated.syncUsageLimitTick(); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		if c := updated.chat; c != nil && c.subs != nil && c.subs.peek == nil {
			if previews := updated.loadVisibleSubHuddlePreviews(); previews != nil {
				cmd = tea.Batch(cmd, previews)
			}
		}
		if seen := updated.markVisibleReplySeen(); seen != nil {
			return updated, tea.Batch(cmd, seen)
		}
		return updated, cmd
	}
	return next, cmd
}

func (m model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.blackout.active {
		switch msg := msg.(type) {
		case tea.KeyPressMsg:
			cmd := m.updateBlackoutKey(msg)
			return m, cmd
		case tea.MouseMsg, tea.PasteMsg:
			return m, nil
		}
	}
	switch msg := msg.(type) {
	case blackoutTick:
		if m.blackout.active && !m.terminalBlurred && msg == blackoutTick(m.blackout.epoch) {
			m.blackout.frame = m.blackout.frame.Next()
			return m, m.nextBlackoutFrame()
		}
		return m, nil
	case fantail.Tick:
		m.fantail.Advance(msg)
		return m, nil
	case tea.KeyboardEnhancementsMsg:
		// The renderer queries this in its first frame, after entering the
		// alternate screen. Upload here so the main screen can use the image.
		if m.kittyLogoTries == 0 {
			cmd := m.queueKittyLogo()
			return m, cmd
		}
	case tea.RawMsg:
		if upload, ok := msg.Msg.(kittyLogoUpload); ok && upload.reply.epoch == m.kittyLogoEpoch {
			// Start waiting once Bubble Tea has queued the bytes for output.
			return m, upload.reply.wait()
		}
	case uv.KittyGraphicsEvent:
		if m.kittyLogoTries > 0 && string(msg.Payload) == "OK" {
			switch msg.Options.ID {
			case kittyLogoID:
				m.kittyLogoReady = true
			case kittyMainLogoID:
				m.kittyMainLogoReady = true
			}
		}
	case kittyLogoTimeout:
		if m.kittyLogo && msg.epoch == m.kittyLogoEpoch && msg.attempt == m.kittyLogoTries {
			if msg.attempt == kittyLogoMaxTries {
				m.kittyLogoFailed = !m.kittyLogoReady || !m.kittyMainLogoReady
				return m, nil
			}
			cmd := m.queueKittyLogo()
			return m, cmd
		}
	case kittyLogoRefresh:
		if m.kittyLogo && uint64(msg) == m.kittyLogoEpoch {
			m.kittyLogoReady, m.kittyMainLogoReady = false, false
			m.kittyLogoTries = 0
			m.kittyLogoFailed = false
			cmd := m.queueKittyLogo()
			return m, cmd
		}
	case tea.ColorProfileMsg:
		// The placeholders need their indexed foreground color intact.
		if m.kittyLogo {
			for _, id := range []int{kittyLogoID, kittyMainLogoID} {
				color := ansi.IndexedColor(id)
				m.kittyLogo = m.kittyLogo && msg.Profile.Convert(color) == color
			}
			if !m.kittyLogo {
				m.keepSelectionVisible()
			}
		}
	case draftSyncTick:
		cmds := []tea.Cmd{nextDraftSyncTick()}
		for _, c := range m.drafts {
			if cmd := m.startDraftSync(c, true); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return m, tea.Batch(cmds...)
	case historyWorkingTick:
		if m.form == nil {
			return m, m.fetchWorkingHuddles()
		}
		return m, nextHistoryWorkingTick()
	case historyWorkingLoaded:
		wasWorking := m.selectedHuddleWorking()
		if msg.failed {
			return m, nextHistoryWorkingTick()
		}
		if c := m.chat; c != nil {
			if msg.children != nil {
				c.huddle.ChildCount = msg.children[c.huddle.UID]
			}
			return m, nextHistoryWorkingTick()
		}
		m.workingHuddles, m.failedHuddles = msg.huddles, msg.failures
		if msg.queues != nil {
			m.queuedPrompts = msg.queues
		}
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
			if m.err == nil && !m.loading && m.inActiveView() {
				selectionChanged = m.applyHistoryFilter()
			}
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
	case historyPreviewLoaded:
		if msg.request == m.preview.request && m.preview.cancel != nil {
			refreshing := m.preview.refreshing
			m.preview.stop()
			if msg.err == nil || !refreshing {
				m.preview.historyPreview, m.preview.err = msg.preview, msg.err
			}
		}
	case gitStatsLoaded:
		if msg.request == m.git.request && m.git.cancel != nil {
			m.git.stop()
			m.git.stats = msg.stats
		}
	case sidebarGitLoaded:
		if c := m.chat; c != nil && c.generation == msg.generation && c.git.request == msg.request && c.git.cancel != nil {
			c.git.stop()
			c.git.stats = msg.stats
		}
	case chatSubHuddlesLoaded:
		m.finishChatSubHuddles(msg)
	case subHuddlePreviewLoaded:
		if c := m.chat; c != nil && c.subs != nil && msg.page == c.subs.previewPage {
			if c.subs.previews == nil {
				c.subs.previews = make(map[string]historyPreview)
			}
			c.subs.previews[msg.uid] = msg.preview
		}
	case toolResultLoaded:
		return m.updateToolResult(msg)
	case queueLoaded[[]queuePreview]:
		if c := m.chat; c != nil && c.queueView != nil && c.queueView.request == msg.request {
			q := c.queueView
			q.stop()
			q.previews, q.err = msg.value, msg.err
			_, v := m.chatLayout()
			for i, item := range q.previews[:min(len(q.previews), v.rows)] {
				if item.ID == msg.request.selectedID {
					q.selection = q.offset + i
					break
				}
			}
		}
	case queueLoaded[queueItem]:
		if c := m.chat; c != nil && c.queueView != nil {
			if e := c.queueView.edit; e != nil && e.request == msg.request {
				e.stop()
				e.err = msg.err
				if msg.err == nil {
					e.input = &chatScreen{}
					e.input.insert(msg.value.Content)
					e.saved, e.version = e.input.draft, msg.value.Version
				}
			}
		}
	case forkResult:
		return m.finishFork(msg)
	case dialResult:
		if peek := m.chat.subHuddlePeek(); peek != nil && peek.generation == msg.generation {
			return m, updateSubHuddlePeek(peek, msg)
		}
		return m.updateSocket(msg)
	case socketEvent:
		if peek := m.chat.subHuddlePeek(); peek != nil && peek.generation == msg.generation {
			return m, updateSubHuddlePeek(peek, msg)
		}
		return m.updateSocket(msg)
	case writeResult:
		return m.updateSocket(msg)
	case rateLimitTick:
		m.rateLimitTickPending = false
		return m, nil
	case usageLimitTick:
		m.usageLimitTickPending = false
		return m, nil
	case composerAnimationTick:
		return m.updateComposerAnimation(msg)
	case composerWorkingTimeout:
		if c := m.chat; c != nil && c.generation == msg.generation && c.composerBusySince == msg.busySince {
			return m, m.syncComposerAnimation()
		}
	case steerExpired:
		if c := m.chat; c != nil && c.steerUntil == msg.deadline {
			c.steerUntil = time.Time{}
		}
	case interruptExpired:
		if c := m.chat; c != nil {
			if c.interruptUntil == msg.deadline {
				c.interruptUntil = time.Time{}
			}
			if c.interruptNoticeUntil == msg.deadline {
				c.interruptNoticeUntil = time.Time{}
			}
		}
	case tea.FocusMsg, tea.BlurMsg:
		_, m.terminalBlurred = msg.(tea.BlurMsg)
		if !m.terminalBlurred {
			m.fantail.SetFinishedWhileBlurred(false)
		} else if m.chat != nil {
			m.chat.interruptUntil = time.Time{}
			m.chat.steerUntil = time.Time{}
		}
		var blackout tea.Cmd
		if m.blackout.active {
			blackout = m.resetBlackoutAnimation()
		}
		return m, tea.Batch(m.syncComposerAnimation(), blackout)
	case tea.WindowSizeMsg:
		wasNarrow := m.width < sidebarMinimumWidth
		m.width, m.height = msg.Width, msg.Height
		m.keepSelectionVisible()
		if m.chat != nil && m.chat.sidebarFocused {
			narrow := m.width < sidebarMinimumWidth
			switch {
			case wasNarrow != narrow:
				// Focus belongs to the old layout; keep the wide visibility preference.
				m.chat.blurSidebar()
			case !narrow:
				room, _ := m.chatLayout()
				if !m.sidebarVisible(room) {
					m.chat.blurSidebar()
				}
			}
		}
		cmd := m.scheduleKittyLogoRefresh()
		if m.gitloom != nil {
			cmd = tea.Batch(cmd, m.gitloom.update(msg))
		}
		if m.chat != nil && m.chat.queueView != nil {
			cmd = tea.Batch(cmd, m.scrollQueue(0))
		}
		return m, cmd
	case huddleCreated:
		if m.form == nil {
			return m, nil
		}
		m.form.submitting = false
		m.form.err = msg.err
		if msg.err == nil {
			m.form, m.err = nil, nil
			if m.includesHuddle(msg.huddle) {
				if m.historyCandidates == nil {
					m.historyCandidates = m.huddles
				}
				m.historyCandidates = slices.Insert(m.historyCandidates, 0, msg.huddle)
				m.setHistoryList(m.visibleHistoryHuddles(), msg.huddle.UID)
			}
			return m.openHuddle(msg.huddle)
		}
	case tea.PasteMsg:
		if m.rename != nil {
			if !m.rename.saving {
				m.rename.insertText(msg.Content)
			}
		} else if m.chat != nil {
			if m.chat.subs != nil {
				return m, nil
			}
			m.chat.interruptUntil, m.chat.steerUntil = time.Time{}, time.Time{}
			if q := m.chat.queueView; q != nil && q.edit != nil {
				if !m.chat.recallingQueuedPrompt() && !q.edit.discard && q.edit.input != nil {
					q.edit.input.insert(msg.Content)
				}
			} else if p := m.chat.palette; p != nil {
				if p.searching {
					p.setQuery(p.query + plain(msg.Content))
				}
			} else if !m.chat.timeline && m.chat.queueView == nil && !m.chat.showShortcuts && !m.chat.completing && !m.chat.sidebarFocused {
				m.chat.insert(msg.Content)
			}
		} else if m.form != nil && !m.form.submitting {
			m.form.insertText(msg.Content)
		}
	case renamePreviewLoaded:
		if d := m.rename; d != nil && d == msg.dialog {
			d.previewLoading, d.preview, d.previewErr = false, msg.first, msg.err
		}
	case huddleRenamed:
		if m.rename == nil || !m.rename.saving {
			return m, nil
		}
		if msg.err != nil {
			m.rename.saving, m.rename.err = false, msg.err
			return m, nil
		}
		m.rename = nil
		if c := m.chat; c != nil && c.huddle.UID == msg.huddle.UID {
			c.huddle.Title, c.huddle.UpdatedAt = msg.huddle.Title, msg.huddle.UpdatedAt
		}
		for _, huddles := range [][]huddle{m.huddles, m.historyCandidates} {
			for i := range huddles {
				if huddles[i].UID == msg.huddle.UID {
					huddles[i].Title, huddles[i].UpdatedAt = msg.huddle.Title, msg.huddle.UpdatedAt
					break
				}
			}
		}
	case huddleCompleted:
		c := m.chat
		if c == nil || c.huddle.UID != msg.uid || !c.completing {
			return m, nil
		}
		c.completing = false
		if msg.err != nil {
			c.notice = msg.err.Error()
			return m, nil
		}
		c.draft, c.cursor, c.composerManualScroll = "", 0, false
		c.disconnect()
		m.chat = nil
		if m.subHuddleParent() != "" {
			return m.refreshHistory()
		}
		m.showArchived, m.showCompleted = false, false
		m.historyDirty = true
		cwd := c.huddle.CWD
		m.form = &createForm{cwd: cwd, cursor: len([]rune(cwd))}
		return m, nil
	case chatArchived:
		c := m.chat
		if c == nil || c.huddle.UID != msg.uid || c.palette == nil || !c.palette.archiving {
			return m, nil
		}
		c.palette = nil
		if msg.err != nil {
			c.notice = msg.err.Error()
			return m, nil
		}
		c.disconnect()
		m.chat = nil
		return m.refreshHistory()
	case huddleArchived:
		m.archiving = false
		m.closeHuddleMenu()
		m.err = msg.err
		if msg.err == nil {
			return m.refreshHistory()
		}
	case huddlesLoaded:
		m.indexDrafts()
		m.loading = false
		m.err = msg.err
		m.draftRecovery = false
		if msg.err != nil && m.draftStore != "" && m.inCurrentHistory() {
			var err error
			msg.huddles, err = m.draftStore.recoveryHuddles()
			if err != nil {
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
			return m, cmd
		}
	case tea.MouseClickMsg:
		if m.chat != nil && m.rename == nil && m.chat.subs == nil {
			m.chat.interruptUntil, m.chat.steerUntil = time.Time{}, time.Time{}
			if q := m.chat.queueView; q == nil || q.edit == nil {
				m.clickSidebar(msg)
			}
		}
	case tea.MouseWheelMsg:
		if m.chat != nil && !m.chat.timeline && m.rename == nil && m.chat.palette == nil && !m.chat.sidebarDialog {
			delta := 0
			switch msg.Button {
			case tea.MouseWheelUp:
				delta = -3
			case tea.MouseWheelDown:
				delta = 3
			}
			if peek := m.chat.subHuddlePeek(); peek != nil {
				peek.scrollBy(delta)
			} else if m.chat.showShortcuts {
				m.scrollShortcuts(delta)
			} else if delta != 0 && !m.sidebarExclusive() {
				return m, m.scrollChatAt(msg.Y, delta)
			}
		}
	case tea.KeyPressMsg:
		if m.rename != nil {
			return m.updateRenameDialog(msg)
		}
		if m.chat != nil {
			return m.updateChatKey(msg)
		}
		if m.form != nil {
			return m.updateCreateForm(msg)
		}
		if m.huddleMenuOpen() {
			return m.updateHuddleMenu(msg)
		}
		key := msg.String()
		if isMenuKey(msg) {
			key = menuKey
		}
		viewPrefix := m.viewPrefix
		m.viewPrefix, m.noRepoNotice = false, false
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
				if !m.showArchived || m.subHuddleParent() != "" || (m.selected < len(m.huddles) && m.huddles[m.selected].ChildCount > 0) {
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
	}
	return m, nil
}
