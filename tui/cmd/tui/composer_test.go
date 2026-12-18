package main

import (
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

func TestChatComposerNewlineAndSubmit(t *testing.T) {
	c := &chatScreen{draft: "界world", cursor: 1, ready: true, conn: &pwkapi.ChatConn{}}
	m := model{chat: c, width: 80, height: 24}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, Mod: tea.ModShift})
	if cmd != nil || c.pending != nil || c.draft != "界\nworld" || c.cursor != 2 {
		t.Fatalf("Shift+Enter should only insert a newline: draft=%q cursor=%d pending=%+v", c.draft, c.cursor, c.pending)
	}
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || c.pending == nil || c.pending.Type != "submit" || c.pending.Content != "界\nworld" {
		t.Fatalf("Enter should submit the multiline draft: pending=%+v", c.pending)
	}
}

func TestChatComposerMultilinePasteAndEdit(t *testing.T) {
	c := &chatScreen{}
	m := model{chat: c}
	m.Update(tea.PasteMsg{Content: "abc\r\n界x\n\x1b[31mlast\x1b[0m\a"})
	if c.draft != "abc\n界x\nlast " {
		t.Fatalf("paste should preserve newlines and sanitize controls, got %q", c.draft)
	}
	for _, tc := range []struct {
		key rune
		pos int
	}{
		{tea.KeyUp, 6},
		{tea.KeyHome, 4},
		{tea.KeyUp, 0},
		{tea.KeyDown, 4},
		{tea.KeyEnd, 6},
	} {
		m.Update(tea.KeyPressMsg{Code: tc.key})
		if c.cursor != tc.pos {
			t.Fatalf("after %v: cursor=%d, want %d", tc.key, c.cursor, tc.pos)
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	if c.draft != "abc\n界xlast " {
		t.Fatalf("deleting a newline should join its lines, got %q", c.draft)
	}
}

func TestChatComposerInputAccent(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}

	c := &chatScreen{}
	c.state.Tone = toneTell
	m := model{chat: c, width: 80, height: 24}
	for _, tc := range []struct {
		draft string
		color ansi.RGBColor
	}{
		{"/", ansi.RGBColor{R: 143, G: 191, B: 120}},
		{"!", ansi.RGBColor{R: 240, G: 107, B: 154}},
		{"!!", ansi.RGBColor{R: 115, G: 191, B: 255}},
		{"  !! echo hello", ansi.RGBColor{R: 115, G: 191, B: 255}},
		{"! ! echo hello", ansi.RGBColor{R: 240, G: 107, B: 154}},
		{"plain / ! !!", composerTeal},
		{"", composerTeal},
	} {
		c.replaceDraft(tc.draft)
		for _, blurred := range []bool{false, true} {
			m.terminalBlurred = blurred
			color := tc.color
			if blurred {
				color = mutedComposerColor(color)
			}
			style := ansi.NewStyle().ForegroundColor(color)
			view := m.View()
			if !strings.Contains(view.Content, style.Styled("┃ ")) || !strings.Contains(view.Content, style.Styled(" (TELL) ")) {
				t.Errorf("draft %q (blurred=%v): border and badge should use %v", tc.draft, blurred, color)
			}
			if view.Cursor == nil || view.Cursor.Color != composerTeal {
				t.Errorf("draft %q (blurred=%v): cursor should keep the tone color", tc.draft, blurred)
			}
		}
	}
}

func TestChatComposerViewport(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{}
	m := model{chat: c, width: 20, height: 24}
	c.insert("line 1\nline 2\nline 3\nline 4\nline 5\nline 6\nline 7")
	if view := m.View().Content; strings.Count(view, "┃ line ") != 7 || strings.ContainsAny(view, "▓░") {
		t.Fatalf("seven lines should fit without a scrollbar:\n%s", view)
	}
	c.insert("\nline 8\nline 9\nline 10")
	view := m.View().Content
	if strings.Count(view, "┃ line ") != 7 || strings.Contains(view, "┃ line 3 ") ||
		!strings.Contains(view, "┃ line 4"+strings.Repeat(" ", 11)+"░") ||
		!strings.Contains(view, "┃ line 10"+strings.Repeat(" ", 10)+"▓") {
		t.Fatalf("composer should show the last seven rows and a bottom-aligned thumb:\n%s", view)
	}
	_, v := m.chatLayout()
	m.Update(tea.MouseWheelMsg{Y: v.y + 1, Button: tea.MouseWheelUp})
	if view := m.View(); !strings.Contains(view.Content, "┃ line 1"+strings.Repeat(" ", 11)+"▓") || strings.Contains(view.Content, "line 10") || view.Cursor != nil {
		t.Fatalf("wheel over composer should reveal the first rows and hide the offscreen cursor:\n%s", view.Content)
	}
	m.Update(tea.MouseWheelMsg{Y: v.y - 3, Button: tea.MouseWheelUp})
	if c.scroll != 3 || c.composerTop != 0 {
		t.Fatal("wheel outside the composer should scroll the transcript")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if view := m.View(); view.Cursor == nil || view.Cursor.Position != (tea.Position{X: 8, Y: 22}) || !strings.HasPrefix(strings.Split(view.Content, "\n")[22], "┃ line 9 ") {
		t.Fatalf("navigating the draft should bring the cursor back into view:\n%s", view.Content)
	}
	m.Update(tea.KeyPressMsg{Code: 'a', Mod: tea.ModCtrl})
	if view := m.View(); view.Cursor == nil || view.Cursor.Position != (tea.Position{X: 2, Y: 16}) || !strings.HasPrefix(strings.Split(view.Content, "\n")[16], "┃ line 1 ") {
		t.Fatalf("moving to the start of the draft should scroll to the first row:\n%s", view.Content)
	}
	for height := 1; height <= 16; height++ {
		for _, width := range []int{1, 4, 5, 20} {
			m.height, m.width = height, width
			view := m.View()
			cursor := view.Cursor
			if strings.Count(view.Content, "\n") != height || cursor == nil || cursor.X < 0 || cursor.X >= width || cursor.Y < 0 || cursor.Y >= height {
				t.Fatalf("at %dx%d: composer should fit and keep the cursor visible:\n%s", width, height, view.Content)
			}
			for _, line := range strings.Split(view.Content, "\n") {
				if ansi.StringWidth(line) > width {
					t.Fatalf("at %dx%d: line too wide: %q", width, height, line)
				}
			}
		}
	}
}

func TestChatComposerDeleteShortcuts(t *testing.T) {
	for _, tc := range []struct {
		name, draft, want  string
		key                rune
		cursor, wantCursor int
	}{
		{"kill to line end", "first\n界tail\nlast", "first\n界\nlast", 'k', 7, 7},
		{"delete newline at line end", "one\ntwo", "onetwo", 'k', 3, 3},
		{"delete word prefix", "one 界界tail", "one tail", 'w', 6, 4},
		{"skip trailing whitespace", "one 界界\u2003 rest", "one rest", 'w', 8, 4},
		{"start of draft", "one", "one", 'w', 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &chatScreen{draft: tc.draft, cursor: tc.cursor}
			m := model{chat: c}
			_, cmd := m.Update(tea.KeyPressMsg{Code: tc.key, Mod: tea.ModCtrl})
			if cmd != nil || c.draft != tc.want || c.cursor != tc.wantCursor {
				t.Fatalf("got draft=%q cursor=%d; want %q at %d", c.draft, c.cursor, tc.want, tc.wantCursor)
			}
		})
	}
}

func TestChatComposerDeleteWordChunks(t *testing.T) {
	for _, tc := range []struct {
		draft string
		steps []string
	}{
		{"goo/bar", []string{"goo/", "goo", ""}},
		{`goo\bar`, []string{`goo\`, "goo"}},
		{"some-file_name.txt", []string{"some-file_name.", "some-file_name", "some-file_", "some-file", "some-", "some"}},
		{"https://host", []string{"https://", "https"}},
		{"name@host", []string{"name@", "name"}},
		{"goo/界\u2003", []string{"goo/", "goo"}},
	} {
		t.Run(tc.draft, func(t *testing.T) {
			c := &chatScreen{draft: tc.draft, cursor: len([]rune(tc.draft))}
			m := model{chat: c}
			key := tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl}
			for i, want := range tc.steps {
				_, cmd := m.Update(key)
				if wantCursor := len([]rune(want)); cmd != nil || c.draft != want || c.cursor != wantCursor {
					t.Fatalf("press %d: got draft=%q cursor=%d; want %q at %d", i+1, c.draft, c.cursor, want, wantCursor)
				}
			}
		})
	}
}

func TestChatComposerClearAndQuitShortcuts(t *testing.T) {
	c := &chatScreen{draft: " \n", cursor: 2, ready: true, composerTop: 1, composerManualScroll: true}
	m := model{chat: c}
	ctrlC := tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	if _, cmd := m.Update(ctrlC); cmd != nil || !c.ready || c.draft != "" || c.cursor != 0 || c.composerTop != 0 || c.composerManualScroll {
		t.Fatal("Ctrl+C should clear the composer without disconnecting or quitting")
	}
	if _, cmd := m.Update(ctrlC); cmd != nil || !c.ready {
		t.Fatal("Ctrl+C should not quit even when the draft is empty")
	}
	c.draft, c.cursor = " \n", 2
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	if cmd == nil || c.ready || c.draft != " \n" {
		t.Fatal("Ctrl+D should disconnect and quit without clearing the draft")
	}
	if msg := cmd(); msg != (tea.QuitMsg{}) {
		t.Fatalf("expected a quit message, got %T", msg)
	}
}
