package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk-api"
)

func TestGitStatsFollowUnstartedSelection(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		switch r.URL.Path {
		case "/huddles/two/git-stats":
			io.WriteString(w, `{"git":{"added":7,"removed":3,"ahead":2,"behind":0}}`)
		case "/huddles/one/git-stats":
			io.WriteString(w, `{"git":null}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: testAPIClient(t, server.URL), width: 90, height: 24}
	next, stale := m.Update(huddlesLoaded{huddles: []huddle{{wireHuddle: wireHuddle{UID: "one", Lifecycle: "created"}}, {wireHuddle: wireHuddle{UID: "two", Lifecycle: "created"}}}})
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
	lines := strings.Split(m.View().Content, "\n")
	preview := lines[:3]
	for i := range preview {
		preview[i] = ansi.TruncateLeft(preview[i], m.historyLayout().listWidth+historyColumnGap, "")
	}
	if !strings.HasSuffix(preview[0], historyServerLabel(server.URL)) || strings.Join(preview[1:], "\n") != "+7 -3 ↑2\nNo messages yet" {
		t.Fatalf("expected the badge on the second row of the preview, got %q", preview)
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
	got := g.badge(&screen{styled: true})
	if ansi.Strip(got) != "+2 -4 ↓1" || !strings.Contains(got, "\x1b[32m+2") ||
		!strings.Contains(got, "\x1b[31m-4") || !strings.Contains(got, "\x1b[91m↓1\x1b[m") {
		t.Fatalf("incorrect Git badge: %q", got)
	}
}
