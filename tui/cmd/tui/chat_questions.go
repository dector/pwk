package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

const questionFocusKey = "ctrl+alt+k"

type questionAnswer struct {
	checked      []bool // The last checkbox is Custom.
	custom       string
	customCursor int
}

type questionEditor struct {
	batch                 *pwkapi.QuestionBatch
	answers               []questionAnswer
	question, option      int
	focused, typing       bool
	review                bool
	reviewLine, reviewLen int
}

func (c *chatScreen) focusQuestions() bool {
	id := c.state.PendingQuestionID
	if id == "" || c.modelUnavailable() || c.huddle.Archived {
		return false
	}
	if c.questions == nil || c.questions.batch.ID != id {
		for _, msg := range c.state.Messages {
			if batch := msg.QuestionBatch; batch != nil && batch.ID == id {
				e := &questionEditor{batch: batch, answers: make([]questionAnswer, len(batch.Questions))}
				for i, q := range batch.Questions {
					e.answers[i].checked = make([]bool, len(q.Options)+1)
				}
				c.questions = e
				break
			}
		}
	}
	if c.questions == nil || c.questions.batch.ID != id {
		return false
	}
	c.questions.focused = true
	c.blurSidebar()
	c.showHelp, c.showInfo, c.showTools = false, false, false
	c.interruptUntil, c.steerUntil = time.Time{}, time.Time{}
	return true
}

func (e *questionEditor) move(delta int) {
	switch {
	case e.option+delta < 0 && e.question > 0:
		e.question--
		e.option = len(e.answers[e.question].checked) - 1
	case e.option+delta >= len(e.answers[e.question].checked) && e.question+1 < len(e.answers):
		e.question++
		e.option = 0
	default:
		e.option = clamp(e.option+delta, 0, len(e.answers[e.question].checked)-1)
	}
}

func (a *questionAnswer) insert(text string) {
	text = composerInputText(text)
	runes := []rune(a.custom)
	a.custom = string(runes[:a.customCursor]) + text + string(runes[a.customCursor:])
	a.customCursor += len([]rune(text))
}

func (a *questionAnswer) edit(key tea.KeyPressMsg) {
	runes := []rune(a.custom)
	switch key.Keystroke() {
	case "left":
		a.customCursor = max(0, a.customCursor-1)
	case "right":
		a.customCursor = min(len(runes), a.customCursor+1)
	case "home", "ctrl+a":
		a.customCursor = 0
	case "end", "ctrl+e":
		a.customCursor = len(runes)
	case "backspace":
		if a.customCursor > 0 {
			a.custom = string(runes[:a.customCursor-1]) + string(runes[a.customCursor:])
			a.customCursor--
		}
	case "delete":
		if a.customCursor < len(runes) {
			a.custom = string(runes[:a.customCursor]) + string(runes[a.customCursor+1:])
		}
	case "shift+enter":
		a.insert("\n")
	default:
		a.insert(key.Text)
	}
}

func (c *chatScreen) updateQuestionKey(key tea.KeyPressMsg) tea.Cmd {
	e := c.questions
	stroke := key.Keystroke()
	if key.IsRepeat && (stroke == "enter" || stroke == "ctrl+enter" || stroke == "space" && !e.typing || stroke == "esc" || stroke == questionFocusKey) {
		return nil
	}
	if e.review {
		switch stroke {
		case "enter", "ctrl+enter":
			return c.submitQuestionAnswers(e)
		case "esc":
			e.review = false
		case "down", "j":
			e.reviewLine = min(max(0, e.reviewLen-1), e.reviewLine+1)
		case "up", "k":
			e.reviewLine = max(0, e.reviewLine-1)
		}
		return nil
	}
	if stroke == "ctrl+enter" {
		e.typing, e.review, e.reviewLine = false, true, 0
		return nil
	}
	a := &e.answers[e.question]
	if e.typing {
		switch stroke {
		case "enter", "esc":
			e.typing = false
		default:
			a.edit(key)
		}
		return nil
	}
	switch stroke {
	case "esc", questionFocusKey:
		e.focused = false
	case "down", "j":
		e.move(1)
	case "up", "k":
		e.move(-1)
	case "enter", "space":
		a.checked[e.option] = !a.checked[e.option]
		e.typing = a.checked[e.option] && e.option == len(a.checked)-1
	default:
		// With Custom selected, typing can reopen a checked answer for editing.
		if e.option == len(a.checked)-1 && key.Text != "" {
			a.checked[e.option], e.typing = true, true
			a.insert(key.Text)
		}
	}
	return nil
}

func (e *questionEditor) answerText() string {
	var text strings.Builder
	text.WriteString(pwkapi.QuestionAnswerPrefix + e.batch.ID)
	for i, q := range e.batch.Questions {
		fmt.Fprintf(&text, "\n\n%d. %s", i+1, q.Prompt)
		a := e.answers[i]
		answered := false
		for j, option := range q.Options {
			if a.checked[j] {
				fmt.Fprintf(&text, "\n- %s", option)
				answered = true
			}
		}
		if custom := strings.TrimSpace(a.custom); a.checked[len(q.Options)] && custom != "" {
			fmt.Fprintf(&text, "\n- Custom: %s", strings.ReplaceAll(custom, "\n", "\n  "))
			answered = true
		}
		if !answered {
			text.WriteString("\n- Skipped")
		}
	}
	return text.String()
}

func (c *chatScreen) submitQuestionAnswers(e *questionEditor) tea.Cmd {
	if !c.ready || c.conn == nil {
		c.notice = "Not connected; Ctrl+R reconnect"
		return nil
	}
	if c.pending != nil || c.writing || c.composerBusy() {
		c.notice = "Wait for the current request before sending answers"
		return nil
	}
	if c.modelUnavailable() || c.huddle.Archived || c.state.PendingQuestionID != e.batch.ID {
		c.notice = "These questions are no longer available to answer"
		return nil
	}
	cmd := command{wireCommand: wireCommand{Type: pwkapi.CommandSubmit, RequestID: newRequestID(), Content: e.answerText()}, keepDraft: true, questionBatchID: e.batch.ID}
	if data, err := json.Marshal(cmd.wireCommand); err != nil || len(data) > 64<<10 {
		c.notice = "Answers are too large (64 KiB limit); shorten the custom text"
		return nil
	}
	c.pending = &cmd
	c.notice = "Sending answers…"
	return writeSocket(c, cmd)
}

type questionPlacement struct {
	line   int
	cursor *tea.Cursor
}

func (c *chatScreen) questionRows(s *screen, batch *pwkapi.QuestionBatch, width int) ([]string, *questionPlacement) {
	e := c.questions
	active := e != nil && e.focused && e.batch.ID == batch.ID
	if active && e.review {
		rows := append([]string{s.bold("Review answers")}, toolTextLines(e.answerText(), width)...)
		e.reviewLen = len(rows)
		return rows, &questionPlacement{line: clamp(e.reviewLine, 0, len(rows)-1)}
	}
	header := "Agent questions"
	pending := batch.ID == c.state.PendingQuestionID
	if pending && !active && !c.modelUnavailable() && !c.huddle.Archived {
		header += " · Ctrl+Alt+K to answer"
	}
	rows := toolTextLines(header, width)
	rows[0] = s.bold(rows[0])
	var placement *questionPlacement
	for i, q := range batch.Questions {
		rows = append(rows, toolTextLines(fmt.Sprintf("%d. %s", i+1, q.Prompt), width)...)
		for j := 0; j <= len(q.Options); j++ {
			label := "Custom"
			custom := j == len(q.Options)
			var checked bool
			if !custom {
				label = q.Options[j]
				if slices.Contains(q.Recommended, j) {
					label += " ← Recommended"
				}
			}
			if e != nil && e.batch.ID == batch.ID {
				checked = e.answers[i].checked[j]
				if custom && checked && e.answers[i].custom != "" && !(active && e.typing && e.question == i) {
					label += ": " + plain(e.answers[i].custom)
				}
			}
			selected := active && e.question == i && e.option == j
			prefix := "  [ ] "
			if checked {
				prefix = "  [x] "
			}
			if selected {
				prefix = "›" + prefix[1:]
				placement = &questionPlacement{line: len(rows)}
			}
			lines := toolTextLines(prefix+label, width)
			if selected {
				lines[0] = s.accent(lines[0])
			}
			rows = append(rows, lines...)
			if selected && custom && e.typing {
				a := e.answers[i]
				runes := []rune(a.custom)
				before, after := plain(string(runes[:a.customCursor])), plain(string(runes[a.customCursor:]))
				pad := strings.Repeat(" ", min(4, width/2))
				value, col := composerCursorLine(before, after, max(1, width-len(pad)))
				if a.custom == "" {
					value = s.muted(ansi.Truncate("Type your answer…", width-len(pad), "…"))
				}
				placement.line = len(rows)
				placement.cursor = tea.NewCursor(min(width-1, col+len(pad)), len(rows))
				rows = append(rows, pad+value)
			}
		}
		if q.Reason != "" {
			rows = append(rows, toolTextLines("  Why: "+q.Reason, width)...)
		}
		for _, assumption := range q.Assumptions {
			rows = append(rows, toolTextLines("  Assumes: "+assumption, width)...)
		}
	}
	return rows, placement
}
