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
	left := draftReviewPane{title: "This device", revision: fmt.Sprintf("base r%d", r.base), text: r.local}
	right := draftReviewPane{title: "Server", revision: fmt.Sprintf("r%d", r.remote.Revision), text: r.remote.Text}
	title := "Draft conflict"
	if r.recovery {
		title = "Draft recovery"
		left.title, left.revision = "Current draft", ""
		right.title, right.revision = "Recovery copy", ""
	}
	s.line(reviewGold(s, "◆ "+title))
	if !m.draftReviewFits() {
		if m.height > 1 {
			s.line(s.muted("Resize to review · Esc back"))
		}
		return s.view()
	}
	headerRows := 1
	if m.height >= 17 {
		s.line("")
		headerRows++
	}
	wide := s.width >= 60
	var hints []string
	switch {
	case r.recovery:
		hints = []string{reviewKey(s, "Enter") + " Restore copy", s.muted("PgUp/PgDn scroll · Esc back")}
	case r.merging:
		hints = []string{reviewKey(s, "Ctrl+S") + " Apply  " + s.muted("Enter new line"), s.muted("PgUp/PgDn scroll · Esc back")}
	default:
		hints = r.actionHints(s, wide)
	}
	compareRows := m.height - headerRows - 1 - len(hints) // Leave one row for feedback.
	var editor composerViewport
	if r.merging {
		minCompare := 3
		if !wide {
			minCompare = 6 // Two framed panes with at least one row of text each.
		}
		borderRows := 0
		if compareRows-minCompare >= 4 {
			borderRows = 2
		}
		editor = r.editor.draftViewport(1, min(5, m.height/3, compareRows-minCompare-1-borderRows))
		editor.boxed = borderRows != 0
		r.editor.composerTop = editor.top
		compareRows -= editor.rows + 1 + borderRows
	}
	r.renderComparison(s, left, right, compareRows, wide)
	var cursor *tea.Cursor
	if r.merging {
		s.line(reviewGold(s, "Merged result"))
		editor.y = headerRows + compareRows + 1
		cursor = s.composer(editor, nil, composerLabelColor, false, nil, "", false, false)
	}
	if r.saving {
		s.line(s.muted("Applying…"))
	} else {
		s.line(reviewGold(s, r.notice))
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

func reviewGold(s *screen, text string) string {
	if !s.styled || text == "" {
		return text
	}
	return ansi.NewStyle(1).ForegroundColor(composerGold).Styled(text)
}

func reviewKey(s *screen, key string) string {
	return s.muted("[") + s.bold(key) + s.muted("]")
}

func (r *draftReview) actionHints(s *screen, wide bool) []string {
	button := func(action draftReviewAction, key, label string) string {
		if r.selected != action {
			return "  " + reviewKey(s, key) + " " + s.muted(label) + " "
		}
		text := "› [" + key + "] " + label + " "
		if !s.styled {
			return text
		}
		return ansi.NewStyle(1).ForegroundColor(composerGold).BackgroundColor(historySelectionBackground).Styled(text)
	}
	buttons := []string{
		button(draftReviewKeepMine, "←", "Keep mine"),
		button(draftReviewMerge, "↓", "Merge…"),
		button(draftReviewUseServer, "→", "Use server"),
	}
	confirm := reviewKey(s, "Enter") + " confirm"
	if wide {
		bar := strings.Join(buttons, "  ")
		return []string{bar, confirm + s.muted("  ·  PgUp/PgDn scroll  ·  Esc back")}
	}
	return append(buttons, confirm+s.muted(" · PgUp/Dn · Esc"))
}

type draftReviewPane struct {
	title, revision, text string
	width, height         int
	lines                 []string
	selected              bool
}

func (p *draftReviewPane) layout(s *screen, width, height int) {
	p.width, p.height = width, height
	if p.text == "" {
		p.lines = []string{s.muted("(empty)")}
		return
	}
	for _, line := range strings.Split(p.text, "\n") {
		p.lines = append(p.lines, strings.Split(ansi.Hardwrap(plain(line), width-4, true), "\n")...)
	}
}

func (p draftReviewPane) maxOffset() int {
	return max(0, len(p.lines)-(p.height-2))
}

func (p draftReviewPane) render(s *screen, offset int) []string {
	inner := p.width - 2
	title := " " + s.bold(p.title) + " "
	var revision string
	if p.revision != "" {
		revision = " " + s.muted(ansi.Truncate(p.revision, inner-ansi.StringWidth(title)-4, "…")) + " "
	}
	tl, tr, bl, br, horizontal, vertical := "╭", "╮", "╰", "╯", "─", "│"
	border := s.muted
	if p.selected {
		border = func(text string) string { return reviewGold(s, text) }
		if !s.styled {
			tl, tr, bl, br, horizontal, vertical = "╔", "╗", "╚", "╝", "═", "║"
		}
	}
	fill := strings.Repeat(horizontal, inner-2-ansi.StringWidth(title+revision))
	rows := []string{border(tl+horizontal) + title + border(fill) + revision + border(horizontal+tr)}
	offset = min(offset, p.maxOffset())
	for i := offset; i < offset+p.height-2; i++ {
		var content string
		if i < len(p.lines) {
			content = ansi.Truncate(p.lines[i], inner-2, "…")
		}
		rows = append(rows, border(vertical)+" "+content+strings.Repeat(" ", inner-1-ansi.StringWidth(content))+border(vertical))
	}
	var position string
	if p.maxOffset() > 0 {
		position = fmt.Sprintf(" %d–%d / %d ", offset+1, offset+p.height-2, len(p.lines))
		position = ansi.Truncate(position, inner-2, "…")
	}
	rows = append(rows, border(bl+strings.Repeat(horizontal, inner-ansi.StringWidth(position)))+s.muted(position)+border(br))
	return rows
}

func (r *draftReview) renderComparison(s *screen, left, right draftReviewPane, rows int, wide bool) {
	const gap = 2
	left.selected = r.selected == draftReviewKeepMine
	right.selected = r.selected == draftReviewUseServer
	if wide {
		leftWidth := (s.width - gap) / 2
		left.layout(s, leftWidth, rows)
		right.layout(s, s.width-gap-leftWidth, rows)
	} else {
		left.layout(s, s.width, rows/2)
		right.layout(s, s.width, rows-rows/2)
	}
	r.offset = min(r.offset, max(left.maxOffset(), right.maxOffset()))
	a, b := left.render(s, r.offset), right.render(s, r.offset)
	if wide {
		for i, line := range a {
			s.line(line + "  " + b[i])
		}
		return
	}
	for _, line := range a {
		s.line(line)
	}
	for _, line := range b {
		s.line(line)
	}
}
