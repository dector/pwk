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

func TestHistoryPreviewFollowsSelection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sessions/two/history-preview" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		io.WriteString(w, `{"first":{"role":"user","text":"Second session prompt"}}`)
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: server.Client(), width: 90, height: 24}
	updated, first := m.Update(sessionsLoaded{sessions: []session{{UID: "one"}, {UID: "two"}}})
	m = updated.(model)
	old := m.preview.request
	updated, second := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = updated.(model)
	if m.selected != 1 || m.preview.cancel == nil || !strings.Contains(m.View().Content, "Loading preview") {
		t.Fatal("moving the selection did not load a new preview")
	}
	if got := first(); got != nil {
		t.Fatalf("superseded preview ran: %#v", got)
	}
	updated, _ = m.Update(historyPreviewLoaded{request: old, preview: historyPreview{First: &historyExcerpt{Text: "Stale prompt"}}})
	m = updated.(model)
	if m.preview.First != nil || m.preview.cancel == nil {
		t.Fatal("a stale response replaced the pending preview")
	}
	updated, _ = m.Update(second())
	m = updated.(model)
	if !strings.Contains(m.View().Content, "Second session prompt") || m.preview.cancel != nil {
		t.Fatal("preview did not settle on the new selection")
	}
}

func TestHistoryLayout(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, size := range [][2]int{{100, 24}, {49, 16}, {10, 7}, {1, 1}} {
		m := model{width: size[0], height: size[1], sessions: make([]session, 20), selected: 19}
		m.sessions[19] = session{Title: "Selected session", CWD: "/selected"}
		m.preview.First = &historyExcerpt{Role: "user", Text: "First\n  \x1b[31mprompt\x1b[0m"}
		m.preview.Last = &historyExcerpt{Role: "assistant", Text: "Latest reply"}
		m.keepSelectionVisible()
		view := m.View().Content
		lines := strings.Split(view, "\n")
		if len(lines) > m.height {
			t.Errorf("%v: view has %d rows", size, len(lines))
		}
		for _, line := range lines {
			if ansi.StringWidth(line) > m.width {
				t.Errorf("%v: line too wide: %q", size, line)
			}
		}
		if !strings.Contains(view, "┃") {
			t.Errorf("%v: selection isn't visible", size)
		}
		if m.width >= 49 {
			if !strings.Contains(view, "┃ Selected session") || !strings.Contains(view, "┃ /selected") {
				t.Errorf("%v: selection bar should mark both rows:\n%s", size, view)
			}
			for i, line := range lines {
				if _, right, ok := strings.Cut(line, " │ "); ok {
					lines[i] = right
				}
			}
			preview := strings.Join(lines, "\n")
			first, last := strings.Index(preview, "First prompt"), strings.Index(preview, "Latest reply")
			if first < 0 || last <= first || !strings.Contains(preview[first:last], "\n\n...\n\n") || strings.Contains(view, "\x1b") {
				t.Errorf("%v: unexpected preview:\n%s", size, view)
			}
		}
	}
}
