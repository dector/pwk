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
		if strings.ContainsAny(view, "─│") {
			t.Errorf("%v: history should not draw dividers:\n%s", size, view)
		}
		if !strings.Contains(view, "┃") {
			t.Errorf("%v: selection isn't visible", size)
		}
		if m.width >= 49 {
			if !strings.Contains(view, "┃ Selected session") || !strings.Contains(view, "┃ /selected") {
				t.Errorf("%v: selection bar should mark both rows:\n%s", size, view)
			}
			if l := m.historyLayout(); l.listWidth < m.width {
				for i, line := range lines {
					lines[i] = ansi.TruncateLeft(line, l.listWidth+historyColumnGap, "")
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

func TestHistoryServerLabel(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, tc := range []struct{ url, want string }{
		{"http://localhost:10789", ":10789"},
		{"https://localhost", ":443"},
		{"https://example.com:8443/pwk", "example.com:8443/pwk"},
		{"http://[2001:db8::1]:10789", "[2001:db8::1]:10789"},
	} {
		m := model{serverURL: tc.url, width: 90, height: 24}
		view := m.View().Content
		if !strings.HasPrefix(view, "✧ /pwk ("+tc.want+")\n") || strings.Count(view, tc.want) != 1 || strings.Contains(view, tc.url) {
			t.Errorf("expected %q only beside the logo, got:\n%s", tc.want, view)
		}
	}
}

func TestHistoryMarksOnlyWorkingSessions(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sessions/working" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		io.WriteString(w, `["one"]`)
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: server.Client(), width: 70, height: 24,
		sessions: []session{{UID: "one", Title: "First session"}, {UID: "two", Title: "Second session"}},
	}
	_, poll := m.Update(historyWorkingTick{})
	updated, nextTick := m.Update(poll())
	m = updated.(model)
	view := m.View().Content
	if nextTick == nil || !strings.Contains(view, "┃ ● First session\n") || strings.Count(view, "●") != 1 || !strings.Contains(view, "\n  Second session\n") {
		t.Fatalf("expected one dot for the running session and no label for idle:\n%s", view)
	}
	updated, _ = m.Update(historyWorkingLoaded{})
	if view := updated.(model).View().Content; strings.Contains(view, "●") {
		t.Fatalf("working markers should clear when no sessions are reported:\n%s", view)
	}
}

func TestHistoryPreviewRefreshesWorkingActivity(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sessions/one/history-preview" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		io.WriteString(w, `{"first":{"role":"user","text":"Prompt"},"last":{"role":"assistant","text":"Latest reply"},"activity":{"toolCall":{"name":"read","status":"running","arguments":{"path":"file"}}}}`)
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: server.Client(), width: 100, height: 24,
		sessions: []session{{UID: "one", Lifecycle: "started"}},
	}
	m.preview.Last = &historyExcerpt{Role: "assistant", Text: "Prior reply"}
	updated, batch := m.Update(historyWorkingLoaded{sessions: map[string]bool{"one": true}})
	m = updated.(model)
	if view := m.View().Content; !strings.Contains(view, "Prior reply") || strings.Contains(view, "Loading preview") {
		t.Fatalf("background refresh should keep the old preview visible:\n%s", view)
	}
	updated, _ = m.Update(batch().(tea.BatchMsg)[1]())
	m = updated.(model)
	check := func(rows int, want string) {
		t.Helper()
		lines := m.historyPreviewLines(newScreen(50), 50, rows, true)
		if len(lines) < 3 || len(lines) > rows || !strings.Contains(lines[len(lines)-3], "Latest reply") || lines[len(lines)-2] != "" || lines[len(lines)-1] != want {
			t.Fatalf("expected one blank line between the latest reply and %q, got %q", want, lines)
		}
	}
	check(16, "· read file")
	check(4, "· read file")
	m.preview.Activity = &historyActivity{Thinking: "**Checking results**"}
	check(16, "· Checking results")
	updated, _ = m.Update(historyWorkingLoaded{})
	if view := updated.(model).View().Content; strings.Contains(view, "Checking results") {
		t.Fatal("activity should disappear when the session stops working")
	}
}
