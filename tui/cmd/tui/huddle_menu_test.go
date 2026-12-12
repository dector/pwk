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

func TestHuddleMenuKeys(t *testing.T) {
	m := model{huddles: []huddle{{wireHuddle: wireHuddle{UID: "one"}}, {wireHuddle: wireHuddle{UID: "two", Title: "Second huddle"}}}, selected: 1}
	press := func(key tea.KeyPressMsg) tea.Cmd {
		updated, cmd := m.Update(key)
		m = updated.(model)
		return cmd
	}
	toggle := tea.KeyPressMsg{Code: ',', Mod: tea.ModCtrl}
	press(tea.KeyPressMsg{Code: 'o', Mod: tea.ModCtrl})
	if m.menuUID != "" {
		t.Fatal("old shortcut still opens the menu")
	}
	press(toggle)
	if m.menuUID != "two" {
		t.Fatal("Ctrl+, did not open the menu for the selected huddle")
	}
	for i, key := range []tea.KeyPressMsg{{Code: 'j'}, {Code: 'k'}, {Code: tea.KeyUp}} {
		press(key)
		if m.selected != 1 || m.menuIndex != [...]int{1, 0, 1}[i] {
			t.Fatal("navigation should move through menu items, not the huddle list")
		}
	}
	if cmd := press(tea.KeyPressMsg{Code: tea.KeyEscape}); m.menuUID != "" || cmd != nil {
		t.Fatal("Esc did not close the menu")
	}
	huddleKey := tea.KeyPressMsg{Code: 'h', Text: "h"}
	for _, key := range []tea.KeyPressMsg{{Code: 'a', Text: "a"}, {Code: 'A', Text: "A"}, {Code: tea.KeyEnter}} {
		press(toggle)
		press(huddleKey)
		if key.Code == tea.KeyEnter {
			press(tea.KeyPressMsg{Code: tea.KeyDown})
		}
		if cmd := press(key); m.menuLevel != historyMenuArchive || cmd != nil {
			t.Fatalf("%s did not open confirmation without archiving", key)
		}
		if cmd := press(tea.KeyPressMsg{Code: tea.KeyEscape}); m.menuUID != "two" || m.menuLevel != historyMenuHuddle || cmd != nil {
			t.Fatal("Esc did not return to the Huddle menu")
		}
		press(toggle)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		if r.Method != http.MethodPost || r.URL.Path != "/huddles/two/archive" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	m.client, m.serverURL = testAPIClient(t, server.URL), server.URL
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	archive := tea.KeyPressMsg{Code: 'a', Text: "a"}
	press(toggle)
	press(huddleKey)
	press(archive)
	press(tea.KeyPressMsg{Code: 'l'})
	if m.menuIndex != 1 {
		t.Fatal("l did not select Yes")
	}
	press(huddleKey)
	if m.menuIndex != 0 {
		t.Fatal("h did not select No")
	}
	if cmd := press(enter); cmd != nil || m.menuUID != "" {
		t.Fatal("Enter on No did not close the menu without archiving")
	}
	press(toggle)
	press(huddleKey)
	press(archive)
	press(tea.KeyPressMsg{Code: 'l'})
	cmd := press(enter)
	if cmd == nil || !m.archiving {
		t.Fatal("Enter on Yes did not start archiving")
	}
	updated, refresh := m.Update(cmd())
	m = updated.(model)
	if refresh == nil || !m.loading || m.menuUID != "" || m.archiving || m.err != nil {
		t.Fatal("successful archive did not close the menu and refresh the list")
	}
}

func TestHuddleMenuOverlay(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := model{width: 90, height: 24, huddles: []huddle{{wireHuddle: wireHuddle{UID: "one", Title: "  Terminal setup  "}}}}
	base := strings.Split(m.View().Content, "\n")
	m.menuUID = "one"
	content := m.View().Content
	lines := strings.Split(content, "\n")
	if len(lines) != 24 || !strings.Contains(lines[11], "› Go ›") || !strings.Contains(lines[12], "Huddle ›") ||
		!strings.Contains(lines[12], "h ··   ┃") || strings.Contains(content, "Archive") {
		t.Fatalf("expected Go and Huddle at the top level, with Archive nested:\n%s", content)
	}
	if !strings.Contains(lines[13], "┃"+strings.Repeat(" ", menuWidth-2)+"┃") || !strings.Contains(lines[14], "┃   ↑/↓ Select") {
		t.Fatalf("expected a blank line before navigation hints:\n%s", content)
	}
	if strings.Index(lines[8], "╭") != (m.width-menuWidth)/2 || !strings.Contains(lines[8], "╾ Terminal s · one ╼") ||
		!strings.Contains(lines[10], "┃   TOOLS") || !strings.Contains(lines[15], "╯") {
		t.Fatalf("expected a centered popup with a truncated title and category:\n%s", content)
	}
	if strings.Contains(content, "Esc") || !strings.Contains(content, "Ctrl+, menu") || lines[0] != base[0] || lines[23] != base[23] {
		t.Fatal("menu did not preserve the history screen, or advertised the wrong keys")
	}
	m.menuLevel = historyMenuHuddle
	content = m.View().Content
	rename, archive := strings.Index(content, "› Rename"), strings.Index(content, "Archive ›")
	if rename < 0 || archive < rename || !strings.Contains(content, "a ··   ┃") {
		t.Fatalf("expected Rename before Archive with lowercase a:\n%s", content)
	}
	m.menuLevel, m.menuIndex = historyMenuArchive, 1
	content = m.View().Content
	if !strings.Contains(content, "Archive this huddle?") || !strings.Contains(content, "[ No ]  ›[ Yes ]") {
		t.Fatalf("expected horizontal confirmation buttons with Yes selected:\n%s", content)
	}

	for _, size := range [][2]int{{20, 3}, {10, 4}, {4, 2}, {1, 1}} {
		m.width, m.height = size[0], size[1]
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) > m.height {
			t.Errorf("%v: menu is too tall", size)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > m.width {
				t.Errorf("%v: menu line is too wide: %q", size, line)
			}
		}
	}
}

func TestHuddleMenuSelectionBackground(t *testing.T) {
	m := model{width: 90, height: 24}
	history := m.historyView().Content
	m.menuUID, m.menuLevel = "one", historyMenuArchive
	s := &screen{width: m.width, styled: true}
	const selectedBG = "48;2;0;0;0m"
	for i, button := range []string{"›[ No ]", "›[ Yes ]"} {
		m.menuIndex = i
		content := m.renderHuddleMenu(s, history)
		if !strings.Contains(content, "\x1b[97m╭") || strings.Count(content, selectedBG) != 1 ||
			!strings.Contains(content, selectedBG+button+"\x1b[") || strings.Count(content, "›") != 1 {
			t.Fatalf("wanted a white frame and black background on the %q button only, got %q", button, content)
		}
	}
}

func TestHuddleMenuTitleKeepsWholeGraphemes(t *testing.T) {
	m := model{menuUID: "target", huddles: []huddle{
		{wireHuddle: wireHuddle{UID: "other", Title: "Other huddle"}},
		{wireHuddle: wireHuddle{UID: "target", Title: "  123456789👩‍💻extra  "}},
	}}
	if got := m.huddleMenuTitle(); got != "123456789👩‍💻 · target" {
		t.Fatalf("expected the first ten characters of the target huddle, got %q", got)
	}
}
