package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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

func reviewDraftConflict(m model) tea.Cmd {
	c := m.chat
	if c.canReviewDraft() {
		c.palette = nil
		c.blurSidebar()
		c.draftReview = &draftReview{local: c.draft, base: c.draftSync.revision, remote: *c.draftSync.conflict}
	}
	return nil
}

func reviewDraftRecovery(m model) tea.Cmd {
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
	if recovery != text || c.recoveryCopy == nil {
		c.recoveryCopy = &recovery
	}
	m.saveDraft(c)
	if c.draftErr != nil {
		c.recoveryCopy = job.previousRecovery
		r.notice = "Could not save the recovery copy; nothing applied"
		return nil
	}
	c.draftSync.job, r.saving = job, true
	return m.runDraftSync(job)
}

func (m *model) finishDraftReview(c *chatScreen, result draftSyncResult) {
	r := result.job.review
	r.saving = false
	if result.err != nil {
		r.notice = "Could not confirm the save; check the connection and retry"
		return
	}
	if !result.accepted || result.version.Text != result.job.text {
		r.remote, r.offset, r.selected = result.version, 0, draftReviewUnselected
		r.notice = "Server changed. Review the new version before applying."
		remote := r.remote
		c.draftSync.conflict = &remote
		// The rejected write didn't replace anything. Restore the prior copy.
		c.recoveryCopy = result.job.previousRecovery
		m.saveDraft(c)
		if c.draftErr != nil {
			r.notice = "Server changed; could not save the prior recovery copy"
		}
		return
	}
	c.draftSync.revision = result.version.Revision
	c.draftSync.pending, c.draftSync.conflict = false, nil
	c.replaceDraft(result.version.Text)
	c.draftReview = nil
	m.saveDraft(c)
}

func (m *model) restoreDraftRecovery() {
	c := m.chat
	r := c.draftReview
	oldDraft, oldCursor, oldTop, oldScroll := c.draft, c.cursor, c.composerTop, c.composerManualScroll
	oldCopy, oldPending := c.recoveryCopy, c.draftSync.pending
	if r.remote.Text != c.draft {
		c.replaceDraft(r.remote.Text)
		c.recoveryCopy, c.draftSync.pending = &oldDraft, true
		m.saveDraft(c)
		if c.draftErr != nil {
			c.draft, c.cursor, c.composerTop, c.composerManualScroll = oldDraft, oldCursor, oldTop, oldScroll
			c.recoveryCopy, c.draftSync.pending = oldCopy, oldPending
			r.notice = "Could not save the draft; nothing restored"
			return
		}
	}
	c.draftReview = nil
	c.notice = "Recovery copy restored"
}

func (c *chatScreen) replaceDraft(text string) {
	c.draft, c.cursor = text, len([]rune(text))
	c.composerTop, c.composerManualScroll = 0, false
}

func (m model) draftReviewView() tea.View {
	r := m.chat.draftReview
	s := newScreen(m.width)
	left, right := fmt.Sprintf("This device · base r%d", r.base), fmt.Sprintf("Server · r%d", r.remote.Revision)
	title := "Draft conflict"
	if r.recovery {
		title, left, right = "Restore draft recovery copy", "Current draft", "Recovery copy"
	}
	s.line(s.bold(title))
	if !m.draftReviewFits() {
		if m.height > 1 {
			s.line(s.muted("Resize to review · Esc back"))
		}
		return s.view()
	}
	wide := s.width >= 60
	var hints []string
	switch {
	case r.recovery:
		hints = []string{s.muted("Enter Restore copy"), s.muted("↑/↓ or PgUp/PgDn Scroll · Esc Back")}
	case r.merging:
		hints = []string{s.muted("Ctrl+S Apply · Enter Newline"), s.muted("PgUp/PgDn Compare · Esc Back")}
	default:
		hints = r.actionHints(s, wide)
	}
	compareRows := m.height - 2 - len(hints) // Title and a status row.
	var editor composerViewport
	if r.merging {
		minCompare := 2
		if !wide {
			minCompare = 4 // A heading and at least one row per draft.
		}
		editor = r.editor.draftViewport(min(5, m.height/3, compareRows-minCompare-1))
		r.editor.composerTop = editor.top
		compareRows -= editor.rows + 1
	}
	m.renderDraftComparison(s, left, right, compareRows, wide)
	var cursor *tea.Cursor
	if r.merging {
		s.line(s.bold("Merged result"))
		editor.y = 2 + compareRows
		cursor = s.composer(editor, nil, composerLabelColor, false, nil, false)
	}
	if r.saving {
		s.line(s.muted("Applying…"))
	} else {
		s.line(s.muted(r.notice))
	}
	for _, hint := range hints {
		s.line(hint)
	}
	view := s.view()
	view.MouseMode = tea.MouseModeCellMotion
	if !r.saving {
		view.Cursor = cursor
	}
	return view
}

func (r *draftReview) actionHints(s *screen, wide bool) []string {
	button := func(action draftReviewAction, label string) string {
		if r.selected == action {
			return s.accent("[" + label + "]")
		}
		return s.muted(" " + label + " ")
	}
	buttons := []string{
		button(draftReviewKeepMine, "← Keep mine"),
		button(draftReviewUseServer, "→ Use server"),
		button(draftReviewMerge, "↓ Merge…"),
	}
	if wide {
		return []string{strings.Join(buttons, "  "), s.muted("Enter confirm · PgUp/PgDn scroll · Esc back")}
	}
	return append(buttons, s.muted("Enter confirm · Esc back"), s.muted("PgUp/PgDn scroll"))
}

func (m model) renderDraftComparison(s *screen, left, right string, rows int, wide bool) {
	r := m.chat.draftReview
	wrap := func(text string, width int) []string {
		if text == "" {
			return []string{s.muted("(empty)")}
		}
		var lines []string
		for _, line := range strings.Split(text, "\n") {
			lines = append(lines, strings.Split(ansi.Hardwrap(plain(line), width, true), "\n")...)
		}
		return lines
	}
	lineAt := func(lines []string, i, width int) string {
		if i >= len(lines) {
			return ""
		}
		return ansi.Truncate(lines[i], width, "…")
	}
	if wide {
		lw := (s.width - 3) / 2
		rw := s.width - 3 - lw
		row := func(a, b string) {
			a, b = ansi.Truncate(a, lw, "…"), ansi.Truncate(b, rw, "…")
			s.line(a + strings.Repeat(" ", lw-ansi.StringWidth(a)) + s.muted(" │ ") + b)
		}
		a, b := wrap(r.local, lw), wrap(r.remote.Text, rw)
		r.offset = min(r.offset, max(0, max(len(a), len(b))-(rows-1)))
		row(s.bold(left), s.bold(right))
		for i := r.offset; i < r.offset+rows-1; i++ {
			row(lineAt(a, i, lw), lineAt(b, i, rw))
		}
		return
	}
	a, b := wrap(r.local, s.width), wrap(r.remote.Text, s.width)
	ar, br := rows/2-1, rows-rows/2-1
	r.offset = min(r.offset, max(0, len(a)-ar, len(b)-br))
	s.line(s.bold(left))
	for i := r.offset; i < r.offset+ar; i++ {
		s.line(lineAt(a, i, s.width))
	}
	s.line(s.bold(right))
	for i := r.offset; i < r.offset+br; i++ {
		s.line(lineAt(b, i, s.width))
	}
}
