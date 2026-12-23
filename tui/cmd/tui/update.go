package main

import (
	"slices"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"

	"pwk/tui/internal/fantail"
)

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case draftWriteTick:
		m.draftWrites.tickPending = false
		cmd := m.startDraftWrites()
		return m, cmd
	case draftWritesDone:
		cmd := m.finishDraftWrites(msg)
		cmd = tea.Batch(cmd, m.scheduleDraftWrites())
		return m, cmd
	}
	next, cmd := m.updateWithDraftTracking(msg)
	if updated, ok := next.(model); ok {
		if m.chat != nil && m.chat != updated.chat {
			m.chat.closeComposerEditor()
		}
		if c := updated.chat; c != nil && c.composerEditor != nil && c.composerEditor.text != c.draft {
			// A server update or draft review replaced the draft. Reopen on the
			// new baseline so undo in i cannot restore a stale version.
			c.closeComposerEditor()
			c.openComposerEditor()
		}
		if tick := updated.scheduleDraftWrites(); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		updated.syncHistoryPreviewWatch()
		return updated, cmd
	}
	return next, cmd
}

func (m model) updateWithDraftTracking(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyPressMsg); ok && isFocusViewKey(key) {
		if key.IsRepeat {
			return m, nil
		}
		msg = focusViewToggle{}
	}
	if mouse, ok := msg.(tea.MouseMsg); ok {
		msg = m.focusMouse(mouse)
		if msg == nil {
			return m, nil
		}
	}
	switch msg := msg.(type) {
	case gitloomResult:
		if m.gitloom == nil || msg.view != m.gitloom {
			return m, nil
		}
		if sameBoot, ok := msg.msg.(gitloomSameBootChecked); ok && msg.view.child == nil {
			cmd := m.finishGitloomOpen(bool(sameBoot))
			return m, cmd
		}
		if msg.view.closeRequested == nil || !msg.view.closeRequested(msg.msg) {
			return m, msg.view.update(msg.msg)
		}
		m.closeGitloom()
		return m, m.markVisibleReplySeen()
	case tea.KeyMsg, tea.MouseMsg, tea.PasteMsg, tea.PasteStartMsg, tea.PasteEndMsg:
		if m.gitloom != nil {
			if m.gitloom.child == nil {
				if key, ok := msg.(tea.KeyPressMsg); ok {
					switch {
					case key.String() == "esc" || isMenuKey(key):
						m.closeGitloom()
					case key.String() == "ctrl+c" || key.String() == "ctrl+q":
						return m, tea.Quit
					}
				}
				return m, nil
			}
			return m, m.gitloom.update(msg)
		}
	}
	// Let all TUI text fields handle Shift+Backspace as plain Backspace.
	if key, ok := msg.(tea.KeyPressMsg); ok && key.Code == tea.KeyBackspace && key.Mod == tea.ModShift {
		key.Mod = 0
		msg = key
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
	var beforeTone chatTone
	var beforePending *command
	if c != nil {
		before, beforeTone, beforePending = c.draft, c.toneSelection, c.pending
	}
	next, cmd := m.update(msg)
	if c != nil && c.draft != before {
		c.composerWrapEnd = false
	}
	if updated, ok := next.(model); ok {
		if updated.blackout.active && updated.chat != c {
			updated.blackout.active = false
			updated.blackout.palette = nil
			updated.blackout.epoch++
		}
		if updated.gitloom != nil && !updated.gitloom.matches(updated) {
			updated.closeGitloom()
		}
		if c != nil {
			switch msg.(type) {
			case tea.KeyPressMsg, tea.PasteMsg:
				if c.draft != before || c.pending != beforePending && c.sendingPrompt() {
					updated.recordHuddleInteraction(c)
				}
			}
		}
		// Compare around the whole update so paste, commands, and server
		// acknowledgements are persisted just like keyboard edits.
		if c != nil && updated.draftStore != "" && (c.draft != before || c.toneSelection != beforeTone) {
			if c.draft != before {
				c.draftSync.pending = true
			}
			updated.saveDraft(c)
		}
		if tick := updated.syncFantail(c, wasBusy); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		if tick := updated.syncRateLimitTick(); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		if tick := updated.syncChatCountdownTick(); tick != nil {
			cmd = tea.Batch(cmd, tick)
		}
		if tick := updated.syncNotificationBadge(); tick != nil {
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
	if m.chat != nil && m.chat.runLog != nil {
		if cmd, handled := m.updateHuddleLog(msg); handled {
			return m, cmd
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
	case pwkapi.StatusUpdate:
		cmd := m.applyStatusUpdate(msg)
		return m, cmd
	case statusStreamLost:
		m.statusDisconnected = true
	case attentionJumpLoaded:
		return m.finishAttentionJump(msg)
	case historyPreviewLoaded:
		if msg.request == m.preview.request && m.preview.cancel != nil {
			refreshing := m.preview.refreshing
			m.preview.stop()
			if msg.err == nil || !refreshing {
				m.preview.historyPreview, m.preview.err = msg.preview, msg.err
			}
			cmd := m.refreshCommittedPreview()
			return m, cmd
		}
	case gitStatsLoaded:
		if msg.request == m.git.request && m.git.cancel != nil {
			m.git.stop()
			m.git.stats = msg.stats
		}
	case notificationBadgeTick:
		return m, m.updateNotificationBadge(msg)
	case sidebarGitLoaded:
		if c := m.chat; c != nil && c.generation == msg.generation && c.git.request == msg.request && c.git.cancel != nil {
			c.git.stop()
			c.git.stats = msg.stats
		}
	case filePickerLoaded:
		if m.chat != nil && m.chat.filePicker == msg.picker {
			msg.picker.entries, msg.picker.err, msg.picker.loading = msg.entries, msg.err, false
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
	case chatShareResult:
		cmd := m.finishChatShare(msg)
		return m, cmd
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
	case forkParentLoaded:
		return m.finishForkParent(msg)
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
	case chatCountdownTick:
		m.chatCountdownTickPending = false
		return m, nil
	case composerAnimationTick:
		return m.updateComposerAnimation(msg)
	case vocabularyResult:
		msg.apply()
		return m, nil
	case timelineCopyExpired:
		if c := m.chat; c != nil && c.timelineCopiedUntil == msg.deadline {
			c.timelineCopiedUntil = time.Time{}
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
		cmd := m.resizeLayout(msg)
		return m, cmd
	case focusViewToggle:
		cmd := m.toggleFocusView()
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
	case chatModelsLoaded:
		m.updateChatModels(msg)
	case tea.PasteMsg:
		if m.rename != nil {
			if !m.rename.saving && m.rename.suggestCancel == nil {
				m.rename.insertText(msg.Content)
			}
		} else if m.chat != nil {
			m.chat.cancelAttentionJump()
			if e := m.chat.questions; e != nil && e.focused && !m.chat.showShortcuts {
				if e.typing {
					e.answers[e.question].insert(msg.Content)
				}
				return m, nil
			}
			if m.chat.recentDialog != nil || m.chat.subs != nil || m.chat.filePicker != nil {
				return m, nil
			}
			m.chat.interruptUntil, m.chat.steerUntil = time.Time{}, time.Time{}
			if q := m.chat.queueView; q != nil && q.edit != nil {
				if !m.chat.recallingQueuedPrompt() && !q.edit.discard && q.edit.input != nil {
					q.edit.input.insert(msg.Content)
				}
			} else if p := m.chat.palette; p != nil {
				if p.custom != nil {
					p.custom.insert(msg.Content)
				} else if p.searching {
					p.setQuery(p.query + plain(msg.Content))
				}
			} else if !m.chat.timeline && m.chat.queueView == nil && !m.chat.showShortcuts && !m.chat.completing && !m.chat.sidebarFocused {
				if m.chat.composerEditor != nil {
					m.chat.pasteComposerEditor(msg.Content)
				} else if !m.chat.vimNormalMode {
					m.chat.insert(msg.Content)
				}
			}
		} else if m.form != nil && !m.form.submitting {
			m.form.insertText(msg.Content)
		}
	case renamePreviewLoaded:
		if d := m.rename; d != nil && d == msg.dialog {
			d.previewLoading, d.preview, d.previewErr = false, msg.first, msg.err
		}
	case renameSuggestionLoaded:
		m.applyRenameSuggestion(msg)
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
		c.huddle.Archived = true
		c.disconnect()
		m.chat = nil
		return m.refreshHistory()
	case huddleHeadlessSet:
		m.settingHeadless = false
		m.closeHuddleMenu()
		if msg.err != nil {
			m.historyNotice = "Could not save Headless setting: " + msg.err.Error()
			return m, nil
		}
		if draft := m.drafts[msg.uid]; draft != nil {
			draft.huddle.Headless = msg.headless
		}
		m.historyNotice = "Headless off"
		if msg.headless {
			m.historyNotice = "Headless on"
		}
		if m.inCurrentHistory() && (m.headlessOnly && !msg.headless || !m.headlessOnly && !m.showHeadless && msg.headless) {
			m.historyNotice += " · vH to see both types"
		}
		m.selectUID = msg.uid
		return m.refreshHistory()
	case huddleArchived:
		m.archiving = false
		m.closeHuddleMenu()
		m.err = msg.err
		if msg.err == nil {
			if c := m.drafts[msg.uid]; c != nil {
				c.huddle.Archived = true
			}
			return m.refreshHistory()
		}
	case huddlesLoaded:
		return m.updateHuddlesLoaded(msg)
	case tea.MouseClickMsg:
		if m.chat != nil {
			m.chat.cancelAttentionJump()
			if m.chat.recentDialog != nil || m.chat.palette != nil && m.chat.palette.custom != nil || m.chat.questions != nil && m.chat.questions.focused {
				return m, nil
			}
		}
		if m.chat != nil && m.rename == nil && m.chat.subs == nil && m.chat.filePicker == nil {
			m.chat.interruptUntil, m.chat.steerUntil = time.Time{}, time.Time{}
			if q := m.chat.queueView; q == nil || q.edit == nil {
				m.clickSidebar(msg)
			}
		}
	case tea.MouseWheelMsg:
		if m.chat != nil && m.chat.recentDialog != nil {
			return m, nil
		}
		if m.chat != nil && !m.chat.timeline && m.rename == nil && m.chat.palette == nil && m.chat.filePicker == nil && !m.chat.sidebarDialog {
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
			} else if e := m.chat.questions; e != nil && e.focused {
				if e.review {
					e.reviewLine = clamp(e.reviewLine+delta, 0, max(0, e.reviewLen-1))
				}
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
		return m.updateHistoryKey(msg)
	}
	return m, nil
}

func (m *model) resizeLayout(size tea.WindowSizeMsg) tea.Cmd {
	wasNarrow := m.width < sidebarMinimumWidth
	m.terminalSize = size
	m.width, m.height = size.Width, size.Height
	if m.focusView {
		m.width = min(m.width, focusViewMaxWidth)
		m.height = min(m.height, focusViewMaxHeight)
	}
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
		cmd = tea.Batch(cmd, m.gitloom.update(tea.WindowSizeMsg{Width: m.width, Height: m.height}))
	}
	if m.chat != nil && m.chat.queueView != nil {
		cmd = tea.Batch(cmd, m.scrollQueue(0))
	}
	return cmd
}
