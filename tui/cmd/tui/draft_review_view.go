package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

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
