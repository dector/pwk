package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

const (
	questionFocusKey   = "ctrl+alt+k"
	questionFocusLabel = "Ctrl+Alt+K"
)

func (c *chatScreen) hasAnswerableQuestions() bool {
	return c.state.PendingQuestionID != "" && !c.modelUnavailable() && !c.huddle.Archived
}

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
	if !c.hasAnswerableQuestions() {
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
	return pwkapi.QuestionAnswerPrefix + e.batch.ID + "\n\n" + e.answerSummary()
}

func (e *questionEditor) answerSummary() string {
	var text strings.Builder
	for i, q := range e.batch.Questions {
		if i > 0 {
			text.WriteString("\n\n")
		}
		fmt.Fprintf(&text, "%d. %s", i+1, q.Prompt)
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
