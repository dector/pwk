package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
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
		huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "created"}}, ready: true, conn: &pwkapi.ChatConn{},
	}
	m := model{chat: c, width: 80, height: 24}
	n := tea.KeyPressMsg{Code: 'n', Text: "n"}
	s, r := tea.KeyPressMsg{Code: 's', Text: "s"}, tea.KeyPressMsg{Code: 'r', Text: "r"}
	pressChatKeys(t, m, toggleChatPalette, n, s)
	if c.palette != nil || c.draft != "" || c.cursor != 0 || c.composerManualScroll || c.stash.text != draft {
		t.Fatalf("did not move draft out of composer: draft %q, stash %+v", c.draft, c.stash)
	}
	m.Update(tea.PasteMsg{Content: "/start"})
	pressChatKeys(t, m, toggleChatPalette, n, s)
	pressChatKeys(t, m, toggleChatPalette, n, r)
	if c.draft != "/start" || c.stash.text != draft {
		t.Fatal("an occupied composer or stash was overwritten")
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd == nil || c.pending == nil || c.pending.Type != "start" || c.pending.Content != "/start" {
		t.Fatal("expected to send /start, not the stashed text")
	}
	m.Update(socketEvent{event: serverEvent{Type: "ack", RequestID: c.pending.RequestID}})
	pressChatKeys(t, m, toggleChatPalette, n, r)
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
	if v := m.View(); v.Cursor != nil || !strings.Contains(v.Content, "› Notes ›") || !strings.Contains(v.Content, "n ··   ┃") {
		t.Fatalf("missing palette item or hotkey:\n%s", v.Content)
	}
	m.Update(tea.PasteMsg{Content: "ignored"})
	pressChatKeys(t, m, enter)
	for _, keys := range [][2]rune{{tea.KeyDown, tea.KeyUp}, {'j', 'k'}} {
		pressChatKeys(t, m, tea.KeyPressMsg{Code: keys[0]})
		if c.palette.index != 1 {
			t.Fatalf("key %v did not select Restore", keys[0])
		}
		pressChatKeys(t, m, tea.KeyPressMsg{Code: keys[1]})
		if c.palette.index != 0 {
			t.Fatalf("key %v did not select Save", keys[1])
		}
	}
	pressChatKeys(t, m, tea.KeyPressMsg{Code: '/', Text: "/"}, tea.KeyPressMsg{Code: 'k', Text: "k"})
	if content := m.View().Content; c.palette.query != "k" || !strings.Contains(content, "Actions / Search") || !strings.Contains(content, "No matching actions") {
		t.Fatal("search treated k as navigation or did not handle zero matches")
	}
	pressChatKeys(t, m, enter, tea.KeyPressMsg{Code: tea.KeyBackspace})
	m.Update(tea.PasteMsg{Content: "RESTORE"})
	if v := m.View().Content; !strings.Contains(v, "Restore draft") || strings.Contains(v, "Save draft") {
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

func TestChatPaletteHuddleGroups(t *testing.T) {
	c := &chatScreen{
		huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "started", Config: &huddleConfig{DirectoryKey: "workspace"}}},
		ready:  true,
		conn:   &pwkapi.ChatConn{},
		state:  chatState{Status: "running"},
	}
	m := model{chat: c, width: 80, height: 24}
	s := &screen{width: m.width}
	pressChatKeys(t, m, toggleChatPalette, tea.KeyPressMsg{Code: 'h'})
	content := m.renderChatPalette(s, "")
	rest := content
	for _, text := range []string{
		"RUN", "› Queue", "Interrupt",
		"INSPECT", "Timeline", "Sub-huddles", "Log",
		"MANAGE", "Rename", "Export ›", "Archive ›",
	} {
		_, after, found := strings.Cut(rest, text)
		if !found {
			t.Fatalf("missing or out-of-order %q:\n%s", text, content)
		}
		rest = after
	}

	c.huddle.Config = nil
	c.state.Status = "idle"
	content = m.renderChatPalette(s, "")
	if strings.Contains(content, "RUN") || strings.Contains(content, "Queue") || strings.Contains(content, "Interrupt") ||
		!strings.Contains(content, "INSPECT") || !strings.Contains(content, "MANAGE") {
		t.Fatalf("expected the empty Run group to be hidden:\n%s", content)
	}
}

func TestChatPaletteArchive(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		if r.Method != http.MethodPost || r.URL.Path != "/huddles/current/archive" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	c := &chatScreen{huddle: huddle{wireHuddle: wireHuddle{UID: "current"}}, draft: "keep this", cursor: 3}
	m := model{chat: c, client: testAPIClient(t, server.URL), serverURL: server.URL, width: 80, height: 24}
	huddleKey := tea.KeyPressMsg{Code: 'h', Text: "h"}
	archiveKey := tea.KeyPressMsg{Code: 'a', Text: "a"}
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	yes := tea.KeyPressMsg{Code: 'y', Text: "y"}
	pressChatKeys(t, m, toggleChatPalette)
	if view := m.View().Content; !strings.Contains(view, "Huddle ›") || !strings.Contains(view, "h ··   ┃") {
		t.Fatalf("missing Huddle submenu and hotkey:\n%s", view)
	}
	pressChatKeys(t, m, huddleKey)
	if view := m.View().Content; len(c.palette.items()) != 7 || !strings.Contains(view, "Archive ›") || !strings.Contains(view, "a ··   ┃") || strings.Contains(view, "Archive this huddle?") {
		t.Fatalf("expected the Archive submenu with lowercase a:\n%s", view)
	}
	pressChatKeys(t, m, archiveKey)
	if view := m.View().Content; !strings.Contains(view, "Archive this huddle?") || !strings.Contains(view, "›[ No ]  [ Yes ]") {
		t.Fatalf("expected horizontal confirmation buttons with No selected:\n%s", view)
	}
	pressChatKeys(t, m, enter)
	if c.palette != nil || c.draft != "keep this" {
		t.Fatal("Enter should activate No by default without changing the draft")
	}
	pressChatKeys(t, m, toggleChatPalette, huddleKey, archiveKey)
	_, cmd := m.Update(yes)
	if cmd == nil || !c.palette.archiving || !strings.Contains(m.View().Content, "Archiving…") {
		t.Fatal("confirmed archive did not start")
	}
	pressChatKeys(t, m, yes) // Do not fire a duplicate request.
	updated, refresh := m.Update(cmd())
	if next := updated.(model); next.chat != nil || !next.loading || refresh == nil || c.palette != nil || c.draft != "keep this" {
		t.Fatal("successful archive should return to history without discarding the draft")
	}
}

func TestChatPaletteStyle(t *testing.T) {
	m := model{chat: &chatScreen{}, width: menuWidth, height: 14}
	pressChatKeys(t, m, toggleChatPalette)
	s := &screen{width: m.width, styled: true}
	content := m.renderChatPalette(s, "")
	lines := strings.Split(ansi.Strip(content), "\n")
	blank := "┃" + strings.Repeat(" ", menuWidth-2) + "┃"
	if len(lines) != 14 || !strings.HasPrefix(lines[0], "╭━╾ Actions ╼") ||
		!strings.HasPrefix(lines[1], "┃   INPUT") || !strings.HasPrefix(lines[2], "┃   › Notes ›") ||
		lines[5] != blank || !strings.HasPrefix(lines[6], "┃   TOOLS") || !strings.Contains(lines[9], "Panel ›") || !strings.Contains(lines[10], "Huddle ›") ||
		lines[11] != blank || !strings.Contains(lines[12], "↑/↓ Select · / Search") {
		t.Fatalf("expected title, grouped actions, and a spaced footer:\n%s", content)
	}
	if !strings.HasPrefix(content, "\x1b[97m╭") || !strings.Contains(content, "48;2;0;0;0m   › Notes") {
		t.Fatalf("expected a white frame and black selection: %q", content)
	}
	const dim = "\x1b[38;2;92;92;92m"
	const muted = "\x1b[38;2;125;125;125m"
	if !strings.Contains(content, dim+"INPUT") || !strings.Contains(content, dim+"TOOLS") ||
		!strings.Contains(content, dim+"h") || !strings.Contains(content, muted+"··") {
		t.Fatalf("expected night-dark colors for groups, unselected hotkeys, and dots: %q", content)
	}

	m.height = 9
	if compact := ansi.Strip(m.renderChatPalette(s, "")); !strings.Contains(compact, "Notes") || !strings.Contains(compact, "Huddle ›") || strings.Contains(compact, "↑/↓ Select") {
		t.Fatalf("expected actions and no footer when space is tight:\n%s", compact)
	}
}

func TestChatPaletteSmallTerminal(t *testing.T) {
	m := model{chat: &chatScreen{}}
	pressChatKeys(t, m, toggleChatPalette, tea.KeyPressMsg{Code: 'n'}, tea.KeyPressMsg{Code: '/', Text: "/"})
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
