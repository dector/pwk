package main

import (
	tea "charm.land/bubbletea/v2"
)

type draftReviewAction uint8

const (
	draftReviewUnselected draftReviewAction = iota
	draftReviewKeepMine
	draftReviewUseServer
	draftReviewMerge
)

type draftReview struct {
	selected draftReviewAction
	local    string
	base     int64
	remote   draftVersion
	recovery bool
	editor   *chatScreen
	merging  bool
	saving   bool
	offset   int
	notice   string
}

func (c *chatScreen) canReviewDraft() bool {
	return c.draftSync.conflict != nil && c.draftSync.job == nil && c.pending == nil
}

func (c *chatScreen) canReviewRecovery() bool {
	return c.recoveryCopy != nil && c.draftSync.job == nil && c.pending == nil
}

func reviewDraftConflict(m *model) tea.Cmd {
	c := m.chat
	if c.canReviewDraft() {
		c.palette = nil
		c.blurSidebar()
		c.draftReview = &draftReview{local: c.draft, base: c.draftSync.revision, remote: *c.draftSync.conflict}
	}
	return nil
}

func reviewDraftRecovery(m *model) tea.Cmd {
	c := m.chat
	if c.canReviewRecovery() {
		c.palette = nil
		c.blurSidebar()
		c.draftReview = &draftReview{local: c.draft, remote: draftVersion{Text: *c.recoveryCopy}, recovery: true}
	}
	return nil
}

func combineDrafts(local, remote string) string {
	switch {
	case local == "":
		return remote
	case remote == "", local == remote:
		return local
	default:
		return local + "\n\n" + remote
	}
}

func (m model) draftReviewFits() bool { return m.width >= 26 && m.height >= 12 }

func (m *model) updateDraftReview(key tea.KeyPressMsg) tea.Cmd {
	c := m.chat
	r := c.draftReview
	if r.saving {
		return nil
	}
	pressed := key.String()
	if pressed == "esc" {
		if r.merging {
			r.merging = false
		} else {
			c.draftReview = nil
		}
		return nil
	}
	if !m.draftReviewFits() {
		return nil
	}
	switch pressed {
	case "pgup":
		r.offset = max(0, r.offset-max(1, m.height/4))
		return nil
	case "pgdown":
		r.offset += max(1, m.height/4)
		return nil
	}
	if r.merging {
		switch pressed {
		case "ctrl+s":
			if !key.IsRepeat {
				return m.applyDraftReview(r.editor.draft, combineDrafts(r.local, r.remote.Text))
			}
		case "enter":
			r.editor.insert("\n")
		default:
			r.editor.editDraftKey(key)
		}
		return nil
	}
	if r.recovery {
		switch pressed {
		case "up":
			r.offset = max(0, r.offset-1)
		case "down":
			r.offset++
		case "enter":
			if !key.IsRepeat {
				m.restoreDraftRecovery()
			}
		}
		return nil
	}
	switch pressed {
	case "left":
		r.selected = draftReviewKeepMine
	case "right":
		r.selected = draftReviewUseServer
	case "down":
		r.selected = draftReviewMerge
	case "enter":
		if key.IsRepeat {
			return nil
		}
		switch r.selected {
		case draftReviewKeepMine:
			return m.applyDraftReview(r.local, r.remote.Text)
		case draftReviewUseServer:
			return m.applyDraftReview(r.remote.Text, r.local)
		case draftReviewMerge:
			if r.editor == nil {
				text := combineDrafts(r.local, r.remote.Text)
				r.editor = &chatScreen{draft: text, cursor: len([]rune(text))}
			}
			r.merging = true
		}
	}
	return nil
}

func (m *model) applyDraftReview(text, recovery string) tea.Cmd {
	c := m.chat
	r := c.draftReview
	if len(text) > maxDraftText {
		r.notice = "Draft exceeds the 64 KiB sync limit"
		return nil
	}
	job := &draftSyncJob{
		uid: c.huddle.UID, put: true, text: text, revision: r.remote.Revision,
		done: make(chan draftSyncResult, 1), review: r, previousRecovery: c.recoveryCopy,
	}
	// Back up the text being replaced before attempting a remote write. A
	// timeout can mean the server applied it but we did not get the response.
	snapshot := c.localDraft()
	if recovery != text || snapshot.Recovery == nil {
		snapshot.Recovery = &recovery
	}
	r.saving = true
	m.queueDraftWrite(c, snapshot, func(m *model, err error) tea.Cmd {
		r.saving = false
		if err != nil {
			r.notice = "Could not save the recovery copy; nothing applied"
			return nil
		}
		c.recoveryCopy = snapshot.Recovery
		if m.draftWrites.stopping {
			return nil // No new remote action after the event loop stops.
		}
		c.draftSync.job, r.saving = job, true
		return m.runDraftSync(job)
	})
	return nil
}

func (m *model) finishDraftReview(c *chatScreen, result draftSyncResult) {
	r := result.job.review
	r.saving = false
	if result.err != nil {
		r.notice = "Could not confirm the save; check the connection and retry"
		return
	}
	if !result.exchange.acceptedWrite(result.job.text) {
		r.remote, r.offset, r.selected = result.exchange.version, 0, draftReviewUnselected
		r.notice = "Server changed. Review the new version before applying."
		remote := r.remote
		c.draftSync.conflict = &remote
		// The rejected write didn't replace anything. Restore the prior copy.
		c.recoveryCopy = result.job.previousRecovery
		r.saving = true
		m.queueDraftWrite(c, c.localDraft(), func(_ *model, err error) tea.Cmd {
			r.saving = false
			if err != nil {
				r.notice = "Server changed; could not save the prior recovery copy"
			}
			return nil
		})
		return
	}
	c.draftSync.revision = result.exchange.version.Revision
	c.draftSync.pending, c.draftSync.conflict = false, nil
	c.replaceDraft(result.exchange.version.Text)
	c.draftReview = nil
	m.saveDraft(c)
}

func (m *model) restoreDraftRecovery() {
	c := m.chat
	r := c.draftReview
	if r.remote.Text == c.draft {
		c.draftReview = nil
		c.notice = "Recovery copy restored"
		return
	}
	snapshot := c.localDraft()
	snapshot.Recovery, snapshot.Text, snapshot.Pending = new(snapshot.Text), r.remote.Text, true
	r.saving = true
	m.queueDraftWrite(c, snapshot, func(_ *model, err error) tea.Cmd {
		r.saving = false
		if err != nil {
			r.notice = "Could not save the draft; nothing restored"
			return nil
		}
		c.replaceDraft(snapshot.Text)
		c.recoveryCopy, c.draftSync.pending = snapshot.Recovery, true
		c.draftReview = nil
		c.notice = "Recovery copy restored"
		return nil
	})
}

func (c *chatScreen) replaceDraft(text string) {
	c.draft, c.cursor = text, len([]rune(text))
	c.composerTop, c.composerManualScroll = 0, false
}
