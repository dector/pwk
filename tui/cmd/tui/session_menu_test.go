package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSessionMenuKeys(t *testing.T) {
	m := model{sessions: []session{{UID: "one"}, {UID: "two", Title: "Second session"}}, selected: 1}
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
		t.Fatal("Ctrl+, did not open the menu for the selected session")
	}
	for _, key := range []tea.KeyPressMsg{{Code: 'j'}, {Code: 'k'}, {Code: tea.KeyUp}} {
		press(key)
		if m.selected != 1 || m.menuIndex != 0 {
			t.Fatal("navigation should stay on the only menu item, not move the session list")
		}
	}
	if cmd := press(tea.KeyPressMsg{Code: tea.KeyEscape}); m.menuUID != "" || cmd != nil {
		t.Fatal("Esc did not close the menu")
	}
	for _, key := range []tea.KeyPressMsg{{Code: 'a', Text: "a"}, {Code: 'A', Text: "A"}, {Code: tea.KeyEnter}} {
		press(toggle)
		if cmd := press(key); !m.confirmArchive || cmd != nil {
			t.Fatalf("%s did not open confirmation without archiving", key)
		}
		if cmd := press(tea.KeyPressMsg{Code: tea.KeyEscape}); m.menuUID != "" || m.confirmArchive || cmd != nil {
			t.Fatal("Esc did not dismiss confirmation")
		}
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/sessions/two/archive" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	m.client, m.serverURL = server.Client(), server.URL
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	press(toggle)
	press(enter)
	press(tea.KeyPressMsg{Code: 'j'})
	if m.menuIndex != 1 {
		t.Fatal("j did not select Archive")
	}
	press(tea.KeyPressMsg{Code: 'k'})
	if m.menuIndex != 0 {
		t.Fatal("k did not select Cancel")
	}
	if cmd := press(enter); cmd != nil || m.menuUID != "" {
		t.Fatal("Enter on Cancel did not close the menu without archiving")
	}
	press(toggle)
	press(enter)
	press(tea.KeyPressMsg{Code: 'j'})
	cmd := press(enter)
	if cmd == nil || !m.archiving {
		t.Fatal("Enter on Archive did not start archiving")
	}
	updated, refresh := m.Update(cmd())
	m = updated.(model)
	if refresh == nil || !m.loading || m.menuUID != "" || m.archiving || m.err != nil {
		t.Fatal("successful archive did not close the menu and refresh the list")
	}
}

func TestSessionMenuOverlay(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := model{width: 90, height: 24, sessions: []session{{UID: "one", Title: "Session title"}}}
	base := strings.Split(m.View().Content, "\n")
	m.menuUID, m.menuTitle = "one", "Session title"
	content := m.View().Content
	lines := strings.Split(content, "\n")
	if len(lines) != 24 || !strings.Contains(lines[12], "│ Archive...") || !strings.Contains(lines[12], "A │") {
		t.Fatalf("missing archive action or shortcut:\n%s", content)
	}
	if strings.Index(lines[10], "╭") != 26 || !strings.Contains(lines[13], "╯") {
		t.Fatal("menu is not centered")
	}
	if strings.Contains(content, "Esc") || !strings.Contains(content, "Ctrl+, menu") || lines[0] != base[0] || lines[23] != base[23] {
		t.Fatal("menu did not preserve the history screen, or advertised the wrong keys")
	}
	m.confirmArchive, m.menuIndex = true, 1
	content = m.View().Content
	if !strings.Contains(content, "Archive this session?") || !strings.Contains(content, "│ Archive") || !strings.Contains(content, "│ Cancel") {
		t.Fatalf("missing confirmation choices:\n%s", content)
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

func TestSessionMenuSelectionBackground(t *testing.T) {
	m := model{width: 90, height: 24}
	history := m.historyView().Content
	m.menuUID, m.confirmArchive = "one", true
	s := &screen{width: m.width, styled: true}
	for i, item := range m.sessionMenuItems() {
		m.menuIndex = i
		content := m.renderSessionMenu(s, history)
		gap := strings.Repeat(" ", 34-len(item.label)-len(item.shortcut))
		selected := " " + item.label + gap + item.shortcut + " "
		if strings.Count(content, ";46m") != 1 || !strings.Contains(content, ";46m"+selected+"\x1b[") || strings.Contains(content, "›") {
			t.Fatalf("wanted a background across the %q row only, got %q", item.label, content)
		}
	}
}
