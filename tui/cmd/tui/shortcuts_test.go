package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestChatShortcutDialogTogglesWithoutEditingDraft(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{draft: "unfinished", cursor: 4, showTools: true}
	m := model{chat: c, width: 80, height: 24}
	before := m.View()
	if strings.Contains(before.Content, "Shift+Enter") || strings.Contains(before.Content, "PgUp") {
		t.Fatal("keyboard hints should not appear under the composer")
	}
	for _, key := range []tea.KeyPressMsg{
		{Code: '?', Mod: tea.ModCtrl},
		{Code: '?', BaseCode: '/', Mod: tea.ModCtrl | tea.ModShift},
		{Code: tea.KeyF1},
	} {
		m.Update(key)
		view := m.View()
		if !c.showShortcuts || view.Cursor != nil || !strings.Contains(view.Content, "Keyboard shortcuts") ||
			!strings.Contains(view.Content, "Shift+Enter") || !strings.Contains(view.Content, "open selected tool") {
			t.Fatalf("expected the shortcuts dialog with no composer cursor:\n%s", view.Content)
		}
		m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
		m.Update(tea.PasteMsg{Content: "paste"})
		if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || c.draft != "unfinished" || c.cursor != 4 {
			t.Fatal("the dialog should capture keys and paste without editing or sending the draft")
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		if view := m.View(); c.showShortcuts || !c.showTools || view.Content != before.Content || view.Cursor == nil {
			t.Fatal("Esc should close only the shortcuts dialog and restore the composer cursor")
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF1})
	if c.showShortcuts {
		t.Fatal("pressing the shortcut twice should close the dialog")
	}
}

func TestChatShortcutDialogScrollsInShortTerminals(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{showShortcuts: true}
	m := model{chat: c, width: 40, height: 8}
	if view := m.View().Content; strings.Contains(view, "/tools") || !strings.Contains(view, "↑/↓ Scroll") {
		t.Fatalf("expected a scrollable shortcut list:\n%s", view)
	}
	for range len(chatShortcuts) {
		m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
	}
	if view := m.View().Content; !strings.Contains(view, "/tools") || c.scroll != 0 {
		t.Fatalf("expected to scroll to the last shortcut without scrolling chat:\n%s", view)
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 3, Height: 2}, {Width: 80, Height: 24}} {
		updated, _ := m.Update(size)
		m = updated.(model)
		rows := strings.Split(strings.TrimSuffix(m.View().Content, "\n"), "\n")
		if len(rows) > size.Height {
			t.Fatalf("dialog exceeds terminal height: %q", rows)
		}
		for _, row := range rows {
			if ansi.StringWidth(row) > size.Width {
				t.Fatalf("dialog exceeds terminal width: %q", row)
			}
		}
	}
}
