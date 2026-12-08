package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestGitStatsFollowUnstartedSelection(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sessions/two/git-stats":
			io.WriteString(w, `{"git":{"added":7,"removed":3,"ahead":2,"behind":0}}`)
		case "/sessions/one/git-stats":
			io.WriteString(w, `{"git":null}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: server.Client(), width: 90, height: 24}
	next, stale := m.Update(sessionsLoaded{sessions: []session{{UID: "one", Lifecycle: "created"}, {UID: "two", Lifecycle: "created"}}})
	m = next.(model)
	old := m.git.request
	next, fetch := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = next.(model)
	if stale() != nil {
		t.Fatal("superseded Git request was not canceled")
	}
	next, _ = m.Update(gitStatsLoaded{request: old, stats: &gitStats{Added: 999}})
	m = next.(model)
	if m.git.stats != nil || m.git.cancel == nil {
		t.Fatal("stale Git response replaced the new request")
	}
	next, _ = m.Update(fetch())
	m = next.(model)
	header, _, _ := strings.Cut(m.View().Content, "\n")
	if !strings.HasSuffix(header, "+7 -3 ↑2") || ansi.StringWidth(header) != m.width {
		t.Fatalf("expected a right-aligned badge, got %q", header)
	}
	next, fetch = m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	m = next.(model)
	if m.git.stats != nil {
		t.Fatal("previous badge was not cleared immediately")
	}
	next, _ = m.Update(fetch())
	if m = next.(model); m.git.stats != nil || m.git.cancel != nil {
		t.Fatal("null Git stats did not clear the pending request")
	}
}

func TestGitBadgeLayout(t *testing.T) {
	g := &gitStats{Added: 2, Removed: 4, Behind: new(1)}
	if got := g.appendToHeader(&screen{width: 10}, "heading"); got != "heading" {
		t.Fatalf("badge should be hidden when it can't fit: %q", got)
	}
	got := g.appendToHeader(&screen{width: 30, styled: true}, "heading")
	if ansi.StringWidth(got) != 30 || !strings.Contains(got, "\x1b[32m+2") ||
		!strings.Contains(got, "\x1b[31m-4") || !strings.HasSuffix(ansi.Strip(got), "+2 -4 ↓1") {
		t.Fatalf("incorrect Git badge: %q", got)
	}
}
