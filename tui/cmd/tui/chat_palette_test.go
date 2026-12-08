package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/coder/websocket"
)

var toggleChatPalette = tea.KeyPressMsg{Code: ',', Mod: tea.ModCtrl}

func pressChatKeys(t *testing.T, m model, keys ...tea.KeyPressMsg) {
	t.Helper()
	for _, key := range keys {
		if _, cmd := m.Update(key); cmd != nil {
			t.Fatalf("palette key %s unexpectedly started a command", key)
		}
	}
}

func TestChatPaletteStashAndRestore(t *testing.T) {
	const draft = "  first line\n第二行\n"
	c := &chatScreen{
		draft: draft, cursor: 15, composerManualScroll: true,
		session: session{Lifecycle: "created"}, ready: true, conn: &websocket.Conn{},
	}
	m := model{chat: c, width: 80, height: 24}
	s, r := tea.KeyPressMsg{Code: 's', Text: "s"}, tea.KeyPressMsg{Code: 'r', Text: "r"}
	pressChatKeys(t, m, toggleChatPalette, s, s)
	if c.palette != nil || c.draft != "" || c.cursor != 0 || c.composerManualScroll || c.stash.text != draft {
		t.Fatalf("did not move draft out of composer: draft %q, stash %+v", c.draft, c.stash)
	}
	m.Update(tea.PasteMsg{Content: "/start"})
	pressChatKeys(t, m, toggleChatPalette, s, s)
	pressChatKeys(t, m, toggleChatPalette, s, r)
	if c.draft != "/start" || c.stash.text != draft {
		t.Fatal("an occupied composer or stash was overwritten")
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil || c.pending == nil || c.pending.Type != "start" || c.pending.Content != "/start" {
		t.Fatal("expected to send /start, not the stashed text")
	}
	m.Update(socketEvent{event: serverEvent{Type: "ack", RequestID: c.pending.RequestID}})
	pressChatKeys(t, m, toggleChatPalette, s, r)
	if c.palette != nil || c.draft != draft || c.cursor != 15 || c.stash.text != "" {
		t.Fatalf("did not restore exact draft and cursor: draft %q, cursor %d, stash %+v", c.draft, c.cursor, c.stash)
	}
}

func TestChatPaletteNavigationAndSearch(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{draft: "keep this", cursor: 3}
	m := model{chat: c, width: 80, height: 24}
	esc, enter := tea.KeyPressMsg{Code: tea.KeyEscape}, tea.KeyPressMsg{Code: tea.KeyEnter}
	pressChatKeys(t, m, toggleChatPalette)
	if v := m.View(); v.Cursor != nil || !strings.Contains(v.Content, "│ Stash >") || !strings.Contains(v.Content, "s │") {
		t.Fatalf("missing palette item or hotkey:\n%s", v.Content)
	}
	m.Update(tea.PasteMsg{Content: "ignored"})
	pressChatKeys(t, m, enter, tea.KeyPressMsg{Code: 'j'})
	if c.palette.index != 1 {
		t.Fatal("j did not select Restore")
	}
	pressChatKeys(t, m, tea.KeyPressMsg{Code: 'k'})
	if c.palette.index != 0 {
		t.Fatal("k did not select Save")
	}
	pressChatKeys(t, m, tea.KeyPressMsg{Code: '/', Text: "/"}, tea.KeyPressMsg{Code: 'k', Text: "k"})
	if c.palette.query != "k" || !strings.Contains(m.View().Content, "No matching actions") {
		t.Fatal("search treated k as navigation or did not handle zero matches")
	}
	pressChatKeys(t, m, enter, tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.Update(tea.PasteMsg{Content: "RESTORE"})
	if v := m.View().Content; !strings.Contains(v, "Restore draft...") || strings.Contains(v, "Save draft...") {
		t.Fatalf("search did not filter submenu actions:\n%s", v)
	}
	pressChatKeys(t, m, esc, esc)
	if c.palette == nil || len(c.palette.levels) != 1 || c.palette.query != "" {
		t.Fatal("Esc did not return to the root menu")
	}
	pressChatKeys(t, m, esc)
	if c.palette != nil || c.draft != "keep this" || c.cursor != 3 || m.View().Cursor == nil {
		t.Fatal("palette input escaped into the composer or Esc did not restore focus")
	}
}

func TestChatPaletteSmallTerminal(t *testing.T) {
	m := model{chat: &chatScreen{}}
	pressChatKeys(t, m, toggleChatPalette, tea.KeyPressMsg{Code: 's'}, tea.KeyPressMsg{Code: '/', Text: "/"})
	m.Update(tea.PasteMsg{Content: strings.Repeat("草", 40)})
	for _, size := range [][2]int{{38, 6}, {20, 3}, {10, 4}, {4, 2}, {1, 1}} {
		m.width, m.height = size[0], size[1]
		lines := strings.Split(strings.TrimSuffix(m.View().Content, "\n"), "\n")
		if len(lines) > m.height {
			t.Errorf("%v: palette is too tall: %q", size, lines)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > m.width {
				t.Errorf("%v: palette line is too wide: %q", size, line)
			}
		}
	}
}
