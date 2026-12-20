package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

func questionTestChat() (*chatScreen, *pwkapi.QuestionBatch) {
	batch := &pwkapi.QuestionBatch{ID: "test-batch", Questions: []pwkapi.Question{
		{Prompt: "Pick a topic", Options: []string{"A game 🎮", "A project"}, Recommended: []int{0}, Reason: "Easy to try"},
		{Prompt: "When?", Options: []string{"Today"}},
	}}
	c := &chatScreen{ready: true, draft: "Draft stays here", state: chatState{
		PendingQuestionID: batch.ID,
		Messages:          []chatMessage{{Role: "assistant", QuestionBatch: batch, ToolCalls: []toolCall{{Name: "ask_user", ResultEntryID: batch.ID}}}},
	}}
	return c, batch
}

func TestQuestionViewFlow(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c, batch := questionTestChat()
	m := model{chat: c, width: 60, height: 20}
	assertView := func(want ...string) tea.View {
		t.Helper()
		v := m.chatBodyView()
		for _, text := range want {
			if !strings.Contains(v.Content, text) {
				t.Fatalf("expected %q in view:\n%s", text, v.Content)
			}
		}
		return v
	}
	assertView("╭─ Agent questions · Reply requested", questionActionLabel, "[ ] ★ A game 🎮", "Draft stays here")
	if !c.focusQuestions() {
		t.Fatal("could not focus questions")
	}
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	v := assertView("│ › [x] ★ A game 🎮\n│   Easy to try", "Question 1/2", "[Enter] Select", "[Space] Toggle")
	if strings.Contains(v.Content, "Draft stays here") || v.Cursor != nil {
		t.Fatal("focused question view still shows the draft editor")
	}
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	assertView("› [x] ★ A game", "Question 1/2")
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyRight})
	v = assertView("When?", "Question 2/2", "[Ctrl+Enter] Submit")
	if strings.Contains(v.Content, "Pick a topic") {
		t.Fatal("picker shows both questions")
	}
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	assertView("› [x] ★ A game", "Question 1/2")
	c.questions.move(1)
	c.questions.move(1)
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	v = assertView("Type your answer…", "[Enter] Done")
	if v.Cursor == nil || !strings.Contains(strings.Split(v.Content, "\n")[v.Cursor.Y], "Type your answer…") {
		t.Fatalf("cursor not placed on the custom answer: %+v", v.Cursor)
	}
	c.questions.answers[0].insert("My own topic")
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	assertView("My own topic", "[Enter] Done")
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter}) // Finish typing.
	assertView("› [x] Custom: My own topic", "Question 1/2", "[Enter] Select")
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyRight})
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	assertView("Submit answers?", "y / n / e")
	c.updateQuestionKey(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if strings.Contains(assertView("When?", "[Ctrl+Enter] Submit").Content, "y / n / e") {
		t.Fatal("cancel did not dismiss the confirmation")
	}
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	c.updateQuestionKey(tea.KeyPressMsg{Code: 'e', Text: "e"})
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyLeft})
	v = assertView("╭─ Review answers", "[Enter] Send answers", "- A game", "- Custom: My own topic")
	if strings.Contains(v.Content, "When?") {
		t.Fatal("review shows both questions")
	}
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyRight})
	assertView("When?", "- Skipped", "Question 2/2")
	if strings.Contains(v.Content, batch.ID) || c.draft != "Draft stays here" {
		t.Fatal("review exposed the internal batch ID or changed the draft")
	}
	want := pwkapi.QuestionAnswerPrefix + batch.ID + "\n\n1. Pick a topic\n- A game 🎮\n- Custom: My own topic\n\n2. When?\n- Skipped"
	c.conn = &pwkapi.ChatConn{}
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	c.updateQuestionKey(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModCtrl})
	cmd := c.updateQuestionKey(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if cmd == nil || c.pending == nil || c.questions.confirmSubmit {
		t.Fatal("confirm did not queue answers for immediate sending")
	}
	if got := c.pending.Content; got != want {
		t.Fatalf("wire answer changed: %q, want %q", got, want)
	}
}

func TestQuestionCardFitsNarrowWidths(t *testing.T) {
	c, batch := questionTestChat()
	if !c.focusQuestions() {
		t.Fatal("could not focus questions")
	}
	c.questions.option = 2
	c.questions.answers[0].checked[2] = true
	c.questions.typing = true
	c.questions.answers[0].insert("例🎮custom answer")
	for _, styled := range []bool{false, true} {
		for width := 1; width <= 32; width++ {
			rows, p := c.questionRows(&screen{width: width, styled: styled}, batch, width)
			for _, row := range rows {
				if ansi.StringWidth(row) > width {
					t.Fatalf("row overflows width %d: %q", width, row)
				}
			}
			if p == nil || p.cursor == nil || p.cursor.X >= width || p.cursor.Y != p.line || p.line >= len(rows) {
				t.Fatalf("invalid custom cursor at width %d: %+v", width, p)
			}
		}
	}
}

func TestSkippedQuestionView(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c, batch := questionTestChat()
	m := model{chat: c, width: 60, height: 20}
	if !c.focusQuestions() {
		t.Fatal("could not focus questions")
	}
	skipped := *batch
	skipped.Skipped = true
	messages := append([]chatMessage(nil), c.state.Messages...)
	messages[0].QuestionBatch = &skipped
	messages = append(messages, chatMessage{Role: "user", Content: "Let's move on"})
	m.applySocketState(serverEvent{Type: "update", Revision: 1, State: chatState{Messages: messages}})
	view := m.chatBodyView().Content
	if c.questions != nil || c.focusQuestions() || strings.Contains(view, questionFocusLabel) {
		t.Fatalf("skipped picker is still actionable:\n%s", view)
	}
	for _, text := range []string{"Agent questions · Skipped", "Pick a topic", "Draft stays here"} {
		if !strings.Contains(view, text) {
			t.Fatalf("expected %q in view:\n%s", text, view)
		}
	}
}
