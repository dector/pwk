package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

func TestCreatedHuddleVisibleAfterClosingChat(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		if r.Method == http.MethodGet && r.URL.Path == "/huddles/new/git-stats" {
			fmt.Fprint(w, `{"git":{"added":1,"removed":0}}`)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/huddles" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusCreated)
		fmt.Fprint(w, `{"uid":"new","title":"project","cwd":"/workspace/project","lifecycle":"created","config":{"model":"test-model"}}`)
	}))
	t.Cleanup(server.Close)

	m := model{
		serverURL: server.URL,
		client:    testAPIClient(t, server.URL),
		width:     80,
		height:    11,
		huddles:   []huddle{{wireHuddle: wireHuddle{UID: "first"}}, {wireHuddle: wireHuddle{UID: "second"}}},
		selected:  1,
		offset:    1,
		form:      &createForm{cwd: "project"},
	}
	updated, submit := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	updated, connect := updated.Update(submit())
	m = updated.(model)
	if m.form != nil || m.chat == nil || connect == nil {
		t.Fatal("creation should close the form and open chat")
	}
	t.Cleanup(m.chat.disconnect)
	if s := m.chat.huddle; s.UID != "new" || s.Config == nil || s.Config.Model != "test-model" {
		t.Fatalf("chat did not open with the server response: %+v", s)
	}

	updated, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m = updated.(model)
	if m.chat != nil || m.loading || cmd == nil {
		t.Fatal("Ctrl+Q should return to the list immediately and refresh Git stats")
	}
	if result, ok := cmd().(gitStatsLoaded); !ok || result.stats == nil || result.stats.Added != 1 {
		t.Fatalf("expected a Git stats refresh for the new huddle, got %+v", result)
	}
	if len(m.huddles) != 3 || m.selected != 0 || m.offset != 0 || m.huddles[0].UID != "new" {
		t.Fatalf("new huddle should be selected at the top: selected=%d offset=%d huddles=%+v", m.selected, m.offset, m.huddles)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, " project") || !strings.Contains(view, " /workspace/project") {
		t.Fatalf("list did not show the server title and directory: %s", view)
	}
}

func TestCreateFormUsesRoundedInputsAndTracksFocus(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := model{
		width: 80, height: 24, serverURL: "http://localhost:10789",
		form: &createForm{cwd: "/work/app", cursor: len("/work/app")},
	}
	view := m.createFormView()
	for _, text := range []string{"New chat", "╭─ Working directory* ─", "/work/app", "╭─ Title ─", "Name this chat", "Enter Start chat", "Tab Next field", "Esc Cancel", m.serverURL} {
		if !strings.Contains(view.Content, text) {
			t.Errorf("form is missing %q", text)
		}
	}
	if strings.ContainsAny(view.Content, ">›▏\x1b") {
		t.Fatalf("expected plain text and no focus markers, got %q", view.Content)
	}
	if strings.Count(view.Content, "*") != 1 || strings.Contains(view.Content, "optional") {
		t.Errorf("only the required field should be marked: %q", view.Content)
	}
	if border := "╰" + strings.Repeat("─", 54) + "╯"; strings.Count(view.Content, border) != 2 {
		t.Errorf("expected both inputs to have a rounded border: %q", view.Content)
	}
	if view.Cursor == nil || view.Cursor.Position.X != 12+1+2+len("/work/app") {
		t.Fatalf("cursor should follow the directory: %+v", view.Cursor)
	}
	firstRow := view.Cursor.Position.Y
	updated, _ := m.updateCreateForm(tea.KeyPressMsg{Code: tea.KeyTab})
	view = updated.(model).createFormView()
	if view.Cursor == nil || view.Cursor.Position != (tea.Position{X: 15, Y: firstRow + 4}) {
		t.Fatalf("cursor should move to the title input: %+v", view.Cursor)
	}
}

func TestCreateFormFitsNarrowTerminal(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	path := "/workspace/" + strings.Repeat("界", 20)
	m := model{
		width: 20, height: 8,
		form: &createForm{cwd: path, cursor: len([]rune(path))},
	}
	view := m.createFormView()
	lines := strings.Split(view.Content, "\n")
	if len(lines) > m.height {
		t.Fatalf("form is too tall: %q", view.Content)
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > m.width {
			t.Errorf("line is too wide: %q", line)
		}
	}
	if view.Cursor == nil || view.Cursor.Position.X >= m.width || !strings.HasSuffix(lines[view.Cursor.Position.Y], "界") {
		t.Fatalf("end of the directory and cursor should be visible: %+v\n%s", view.Cursor, view.Content)
	}
	for _, action := range []string{"Enter Start chat", "Tab Next field", "Esc Cancel"} {
		if !strings.Contains(view.Content, action) {
			t.Errorf("action did not fit: %q", action)
		}
	}

	m.height = 11
	view = m.createFormView()
	lines = strings.Split(view.Content, "\n")
	if !strings.Contains(view.Content, "…* ─") {
		t.Errorf("required marker should survive truncation: %q", view.Content)
	}
	if view.Cursor == nil {
		t.Fatal("expected a cursor inside the rounded input")
	}
	input := lines[view.Cursor.Position.Y]
	if ansi.StringWidth(input) != m.width || !strings.HasPrefix(input, "│") || !strings.HasSuffix(input, "│") || !strings.Contains(input, "界") || view.Cursor.Position.X >= m.width-1 {
		t.Fatalf("wide path and cursor should stay inside the rounded input: %q, %+v", input, view.Cursor)
	}

	m.form.submitting = true
	view = m.createFormView()
	if view.Cursor != nil || !strings.Contains(view.Content, "Starting chat…") || strings.Contains(view.Content, "Enter Start chat") {
		t.Fatalf("expected only the progress state, got %q", view.Content)
	}
}

func testAPIClient(t *testing.T, baseURL string) *pwkapi.Client {
	t.Helper()
	client, err := pwkapi.NewClient(baseURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	return client
}
