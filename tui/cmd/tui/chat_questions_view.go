package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

type questionPlacement struct {
	line   int
	cursor *tea.Cursor
}

func questionAction(s *screen, key, label string) string {
	return s.bold("["+key+"]") + " " + label
}

const questionActionLabel = "[" + questionFocusLabel + "] Answer questions"

func (e *questionEditor) renderControls(s *screen, height int) {
	action := func(key, label string) string { return questionAction(s, key, label) }
	var primary, secondary, title string
	switch {
	case e.review:
		title = "Review answers"
		primary = action("Enter", "Send answers")
		secondary = action("Esc", "Edit") + "  " + action("↑↓", "Scroll")
	case e.typing:
		title = "Custom answer"
		primary = action("Enter", "Done")
		secondary = action("Ctrl+Enter", "Review")
	default:
		title = fmt.Sprintf("Question %d/%d", e.question+1, len(e.answers))
		primary = action("Ctrl+Enter", "Review")
		secondary = action("Space", "Toggle") + "  " + action("↑↓", "Move") + "  " + action("Esc", "Back")
	}
	if height >= 3 {
		heading := "── " + title + " "
		s.line(reviewGold(s, heading+strings.Repeat("─", max(0, s.width-ansi.StringWidth(heading)))))
		s.line(primary)
		s.line(secondary)
	} else if height == 2 {
		s.line(primary)
		s.line(secondary)
	} else if height == 1 {
		s.line(primary + "  " + secondary)
	}
}

func (c *chatScreen) questionRows(s *screen, batch *pwkapi.QuestionBatch, width int) ([]string, *questionPlacement) {
	e := c.questions
	if e != nil && e.batch.ID != batch.ID {
		e = nil
	}
	active := e != nil && e.focused
	pending := batch.ID == c.state.PendingQuestionID && c.hasAnswerableQuestions()
	border := s.muted
	if pending || active {
		border = func(text string) string { return reviewGold(s, text) }
	}
	var rows []string
	rail, edge := "", ""
	if width >= 8 {
		rail, edge = border("│ "), "╭─ "
	}
	inner := max(1, width-ansi.StringWidth(rail))
	add := func(prefix, text string, style func(string) string) {
		if inner-ansi.StringWidth(prefix) < 2 {
			prefix = strings.TrimRight(prefix, " ")
			prefix = ansi.Truncate(prefix, max(0, inner-2), "")
		}
		indent := ansi.StringWidth(prefix)
		for _, line := range toolTextLines(text, inner-indent) {
			rows = append(rows, rail+style(ansi.Truncate(prefix+line, inner, "…")))
			prefix = strings.Repeat(" ", indent)
		}
	}
	header := func(title string) {
		rows = append(rows, ansi.Truncate(border(edge)+s.bold(title), width, "…"))
	}
	closeCard := func() {
		if rail != "" {
			rows = append(rows, border("╰"+strings.Repeat("─", width-1)))
		}
	}

	if active && e.review {
		header("Review answers")
		add("", e.answerSummary(), func(text string) string { return text })
		closeCard()
		e.reviewLen = len(rows)
		return rows, &questionPlacement{line: clamp(e.reviewLine, 0, len(rows)-1)}
	}
	title := "Agent questions"
	if batch.Skipped {
		title += " · Skipped"
	} else if pending && !active {
		title += " · Reply requested"
	}
	header(title)
	if pending && !active {
		add("", questionActionLabel, s.accent)
		rows = append(rows, rail)
	}
	var placement *questionPlacement
	for i, q := range batch.Questions {
		if i > 0 {
			rows = append(rows, rail)
		}
		add(fmt.Sprintf("%d. ", i+1), q.Prompt, s.bold)
		for j := 0; j <= len(q.Options); j++ {
			custom := j == len(q.Options)
			label := "Custom answer…"
			if !custom {
				label = q.Options[j]
				if slices.Contains(q.Recommended, j) {
					label += " · ★ Recommended"
				}
			}
			selected := active && e.question == i && e.option == j
			checked := e != nil && e.answers[i].checked[j]
			if custom && checked && e.answers[i].custom != "" && !(selected && e.typing) {
				label = "Custom: " + plain(e.answers[i].custom)
			}
			pointer, box := "  ", "[ ] "
			style := func(text string) string { return text }
			if checked {
				box = "[x] "
				style = s.bold
			}
			if selected {
				pointer = "› "
				style = func(text string) string {
					return s.paint(text, 1, ansi.AttrReverse)
				}
				placement = &questionPlacement{line: len(rows)}
			}
			if inner < 8 {
				pointer = strings.TrimSuffix(pointer, " ")
				box = "○ "
				if checked {
					box = "✓ "
				}
			}
			add(pointer+box, label, style)
			if selected && custom && e.typing {
				a := e.answers[i]
				runes := []rune(a.custom)
				before, after := plain(string(runes[:a.customCursor])), plain(string(runes[a.customCursor:]))
				pad := strings.Repeat(" ", min(6, inner/2))
				available := inner - len(pad)
				value, col := composerCursorLine(before, after, available)
				if a.custom == "" {
					value = s.muted(ansi.Truncate("Type your answer…", available, "…"))
				}
				placement.line = len(rows)
				placement.cursor = tea.NewCursor(ansi.StringWidth(rail)+len(pad)+col, len(rows))
				rows = append(rows, rail+pad+value)
			}
		}
		if q.Reason != "" {
			add("  Why: ", q.Reason, s.muted)
		}
		for _, assumption := range q.Assumptions {
			add("  Assumes: ", assumption, s.muted)
		}
	}
	closeCard()
	return rows, placement
}
