package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

func TestAttentionShortcutsLocalAndGlobal(t *testing.T) {
	for _, tc := range []struct {
		name, repo, query, want string
		key                     tea.KeyPressMsg
	}{
		{"repo", "/project", "top_level=true", "04-local", tea.KeyPressMsg{Code: 'i', Mod: tea.ModCtrl | tea.ModAlt}},
		{"workdir", "", "top_level=true", "04-local", tea.KeyPressMsg{Code: 'i', Mod: tea.ModCtrl | tea.ModAlt}},
		{"anywhere", "/project", "archived=all", "01-outside", tea.KeyPressMsg{Code: 'I', Mod: tea.ModCtrl | tea.ModAlt | tea.ModShift}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/huddles" || r.URL.RawQuery != tc.query {
					t.Errorf("unexpected attention request: %s", r.URL)
				}
				w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
				io.WriteString(w, `[
					{"uid":"01-outside","cwd":"/project-other","archived":true,"needs_attention":true},
					{"uid":"02-read","cwd":"/project/work","needs_attention":false},
					{"uid":"03-child","cwd":"/project/work","parent_uid":"current","needs_attention":true},
					{"uid":"04-local","cwd":"/project/work","needs_attention":true},
					{"uid":"current","cwd":"/project/work","needs_attention":true}
				]`)
			}))
			defer srv.Close()
			m := model{
				client: testAPIClient(t, srv.URL), repoRoot: tc.repo, launchCWD: "/project/work",
				chat: &chatScreen{huddle: huddle{wireHuddle: wireHuddle{UID: "current"}}},
			}
			m.applyHuddleActivity(&pwkapi.HuddleActivity{
				Attention: []string{"01-outside", "02-read", "03-child", "04-local", "current"},
				Failed:    []string{"failed-only"},
				RepoUpdates: map[string]string{
					"01-outside": "/project-other", "02-read": "/project/work", "04-local": "/project/work",
					"current": "/project/work", "failed-only": "/project/work",
				},
			})
			if count := m.notificationBadgeCount(); count != 2 {
				t.Fatalf("bell count = %d, want the two local unread huddles from the snapshot", count)
			}
			next, cmd := m.updateChatKey(tc.key)
			if cmd == nil {
				t.Fatal("expected attention lookup")
			}
			loaded := cmd().(attentionJumpLoaded)
			if loaded.err != nil {
				t.Fatal(loaded.err)
			}
			next, _ = next.(model).finishAttentionJump(loaded)
			if got := next.(model).chat.huddle.UID; got != tc.want {
				t.Fatalf("jumped to %q, want %q", got, tc.want)
			}
		})
	}
}

func TestRecentHuddleShortcut(t *testing.T) {
	m := model{chat: &chatScreen{}}
	_, cmd := m.updateChatKey(tea.KeyPressMsg{Code: 'i', Mod: tea.ModCtrl | tea.ModAlt})
	if cmd != nil || m.chat.recentDialog != nil {
		t.Fatal("Ctrl+Alt+I should not fall back to recents when the local queue is empty")
	}
	m.attentionQueue = []string{"unread"}
	m.localHuddleAttention = map[string]bool{"unread": true}
	for _, key := range []tea.KeyPressMsg{
		{Code: 'i', Mod: tea.ModAlt | tea.ModShift},
		{Code: 'I', Mod: tea.ModAlt | tea.ModShift},
		{Code: 'I', Mod: tea.ModAlt},
	} {
		_, cmd := m.updateChatKey(key)
		if cmd != nil || m.chat.recentDialog != nil || m.chat.attentionJump != nil {
			t.Fatalf("removed shortcut %s still triggers an action", key.Keystroke())
		}
	}
	key := tea.KeyPressMsg{Code: 'i', Mod: tea.ModAlt}
	m.updateChatKey(key)
	if m.chat.recentDialog == nil {
		t.Fatal("Alt+I did not open recents")
	}
	m.updateChatKey(key)
	if m.chat.recentDialog != nil {
		t.Fatal("Alt+I did not close recents")
	}
}
