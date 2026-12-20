package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

type questionPlacement struct {
	line       int
	start, end int
	cursor     *tea.Cursor
}

var (
	questionCoral      = ansi.NewStyle(1).ForegroundColor(ansi.RGBColor{R: 239, G: 155, B: 131})
	questionBlue       = ansi.NewStyle().ForegroundColor(ansi.RGBColor{R: 135, G: 186, B: 245})
	questionGreen      = ansi.NewStyle().ForegroundColor(ansi.RGBColor{R: 179, G: 202, B: 117})
	questionFocusBG    = ansi.RGBColor{R: 57, G: 41, B: 45}
	questionFocusStyle = questionCoral.BackgroundColor(questionFocusBG)
	questionFocusStar  = questionBlue.BackgroundColor(questionFocusBG)
)

func questionColor(s *screen, style ansi.Style, text string) string {
	if !s.styled || text == "" {
		return text
	}
	return style.Styled(text)
}

func questionAction(s *screen, key, label string) string {
	return questionColor(s, questionCoral, "["+key+"]") + " " + label
}

const (
	questionActionLabel = "[" + questionFocusLabel + "] Answer questions"
	questionSubmitTitle = "Submit answers?"
)

func renderQuestionSubmit(s *screen, background string, mainWidth, top, bottom int) string {
	width := min(mainWidth, len(questionSubmitTitle)+4)
	height := bottom - top
	boxed := width >= len(questionSubmitTitle)+4 && height >= 4
	inner := width
	if boxed {
		inner -= 4
	}
	row := func(text string) string {
		text = ansi.Truncate(text, inner, "…")
		gap := inner - ansi.StringWidth(text)
		text = strings.Repeat(" ", gap/2) + text + strings.Repeat(" ", gap-gap/2)
		if boxed {
			return s.accent("│") + " " + text + " " + s.accent("│")
		}
		return text
	}
	const keys = "y / n / e"
	var rows []string
	switch {
	case boxed:
		border := strings.Repeat("─", width-2)
		rows = []string{s.accent("╭" + border + "╮"), row(questionSubmitTitle), row(keys), s.accent("╰" + border + "╯")}
	case height >= 2:
		rows = []string{row(questionSubmitTitle), row(keys)}
	default:
		rows = []string{row(keys)}
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((mainWidth - width) / 2).Y(top + (height-len(rows))/2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}

func (e *questionEditor) renderControls(s *screen, height int) {
	action := func(key, label string) string { return questionAction(s, key, label) }
	position := fmt.Sprintf("Question %d/%d", e.question+1, len(e.answers))
	navigation := ""
	if len(e.answers) > 1 {
		navigation = action("←/→ or h/l", "Question") + "  "
	}
	var primary, secondary, title string
	switch {
	case e.confirmSubmit:
		title = questionSubmitTitle
		primary = action("y", "Send") + "  " + action("n", "Cancel") + "  " + action("e", "Edit")
	case e.review:
		title = "Review · " + position
		primary = navigation + action("Enter", "Send answers (all)")
		secondary = action("↑↓", "Scroll") + "  " + action("Esc", "Edit")
	case e.typing:
		title = "Custom answer · " + position
		primary = action("Enter", "Done")
	default:
		title = position
		primary = action("Enter", "Select")
		if e.question == len(e.answers)-1 {
			primary += "  " + action("Ctrl+Enter", "Submit")
		}
		if navigation != "" {
			primary += "  " + strings.TrimSpace(navigation)
		}
		secondary = action("Space", "Toggle") + "  " + action("↑↓", "Move") + "  " + action("Esc", "Back")
	}
	if height >= 3 {
		heading := "── " + title + " "
		s.line(questionColor(s, questionCoral, heading) + s.muted(strings.Repeat("─", max(0, s.width-ansi.StringWidth(heading)))))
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
	coral := func(text string) string { return questionColor(s, questionCoral, text) }
	blue := func(text string) string { return questionColor(s, questionBlue, text) }
	green := func(text string) string { return questionColor(s, questionGreen, text) }
	border := s.muted
	if pending || active {
		border = blue
	}
	current := 0
	if e != nil {
		current = e.question
	}
	var rows []string
	rail, edge := "", ""
	if width >= 8 {
		rail, edge = border("│ "), "╭─ "
	}
	inner := max(1, width-ansi.StringWidth(rail))
	addRows := func(prefix, text string, style func(string, string) string) {
		if inner-ansi.StringWidth(prefix) < 2 {
			prefix = strings.TrimRight(prefix, " ")
			prefix = ansi.Truncate(prefix, max(0, inner-2), "")
		}
		indent := ansi.StringWidth(prefix)
		for _, line := range toolTextLines(text, inner-indent) {
			rows = append(rows, rail+style(prefix, ansi.Truncate(line, inner-indent, "…")))
			prefix = strings.Repeat(" ", indent)
		}
	}
	add := func(prefix, text string, style func(string) string) {
		addRows(prefix, text, func(prefix, line string) string { return style(prefix + line) })
	}
	header := func(title string) {
		rows = append(rows, ansi.Truncate(border(edge)+coral(title), width, "…"))
	}
	closeCard := func() {
		if rail != "" {
			rows = append(rows, border("╰"+strings.Repeat("─", width-1)))
		}
	}

	position := fmt.Sprintf(" · %d/%d", current+1, len(batch.Questions))
	if active && e.review {
		header("Review answers" + position)
		add(fmt.Sprintf("%d. ", current+1), batch.Questions[current].Prompt, blue)
		add("", e.answerDetails(current), func(text string) string { return text })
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
	paged := pending || active
	if paged && len(batch.Questions) > 1 {
		title += position
	}
	header(title)
	if pending && !active {
		add("", questionActionLabel, coral)
		rows = append(rows, rail)
	}
	var placement *questionPlacement
	for i, q := range batch.Questions {
		if paged && i != current {
			continue
		}
		if !paged && i > 0 {
			rows = append(rows, rail)
		}
		add(fmt.Sprintf("%d. ", i+1), q.Prompt, blue)
		reason := q.Reason
		for j := 0; j <= len(q.Options); j++ {
			custom := j == len(q.Options)
			recommended := !custom && slices.Contains(q.Recommended, j)
			label := "Custom answer…"
			if !custom {
				label = q.Options[j]
			}
			selected := active && e.question == i && e.option == j
			checked := e != nil && e.answers[i].checked[j]
			if custom && checked && e.answers[i].custom != "" && !(selected && e.typing) {
				label = "Custom: " + plain(e.answers[i].custom)
			}
			pointer, box := "  ", "[ ] "
			style := func(text string) string { return text }
			switch {
			case selected:
				pointer = "› "
				style = func(text string) string { return questionColor(s, questionFocusStyle, text) }
				placement = &questionPlacement{line: len(rows)}
			case checked:
				style = green
			case custom:
				style = s.muted
			}
			if checked {
				box = "[x] "
			}
			if inner < 8 {
				pointer = strings.TrimSuffix(pointer, " ")
				box = strings.TrimSuffix(box, " ")
			}
			prefix := pointer + box
			if recommended {
				prefix += "★ "
			}
			addRows(prefix, label, func(prefix, line string) string {
				if selected && s.styled {
					line += strings.Repeat(" ", max(0, inner-ansi.StringWidth(prefix+line)))
				}
				if before, after, starred := strings.Cut(prefix, "★"); starred {
					star := questionBlue
					if selected {
						star = questionFocusStar
					}
					return style(before) + questionColor(s, star, "★") + style(after+line)
				}
				return style(prefix + line)
			})
			if recommended && reason != "" {
				add(strings.Repeat(" ", ansi.StringWidth(pointer)), reason, s.metadataValue)
				reason = ""
			}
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
		if reason != "" {
			add("  ", reason, s.metadataValue)
		}
		for _, assumption := range q.Assumptions {
			add("  Assumes: ", assumption, s.metadataValue)
		}
	}
	closeCard()
	return rows, placement
}
