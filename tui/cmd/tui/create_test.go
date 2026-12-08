package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestCreatedSessionVisibleAfterClosingChat(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/sessions/new/git-stats" {
			fmt.Fprint(w, `{"git":{"added":1,"removed":0}}`)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/sessions" {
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
		client:    server.Client(),
		width:     80,
		height:    11,
		sessions:  []session{{UID: "first"}, {UID: "second"}},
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
	if s := m.chat.session; s.UID != "new" || s.Config == nil || s.Config.Model != "test-model" {
		t.Fatalf("chat did not open with the server response: %+v", s)
	}

	updated, cmd := m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	m = updated.(model)
	if m.chat != nil || m.loading || cmd == nil {
		t.Fatal("Ctrl+Q should return to the list immediately and refresh Git stats")
	}
	if result, ok := cmd().(gitStatsLoaded); !ok || result.stats == nil || result.stats.Added != 1 {
		t.Fatalf("expected a Git stats refresh for the new session, got %+v", result)
	}
	if len(m.sessions) != 3 || m.selected != 0 || m.offset != 0 || m.sessions[0].UID != "new" {
		t.Fatalf("new session should be selected at the top: selected=%d offset=%d sessions=%+v", m.selected, m.offset, m.sessions)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "┃ project") || !strings.Contains(view, "┃ /workspace/project") {
		t.Fatalf("list did not show the server title and directory: %s", view)
	}
}
