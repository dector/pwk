package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

func TestHistoryPreviewFollowsSelection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		if r.URL.Path != "/huddles/two/history-preview" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		io.WriteString(w, `{"first":{"role":"user","text":"Second huddle prompt"}}`)
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: testAPIClient(t, server.URL), width: 90, height: 24}
	updated, first := m.Update(huddlesLoaded{huddles: []huddle{{wireHuddle: wireHuddle{UID: "one"}}, {wireHuddle: wireHuddle{UID: "two"}}}})
	m = updated.(model)
	old := m.preview.request
	updated, second := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m = updated.(model)
	if m.selected != 1 || m.preview.cancel == nil || !strings.Contains(m.View().Content, "Loading preview") {
		t.Fatal("moving the selection did not load a new preview")
	}
	for _, cmd := range first().(tea.BatchMsg) {
		if got := cmd(); got != nil {
			t.Fatalf("superseded selection request ran: %#v", got)
		}
	}
	updated, _ = m.Update(historyPreviewLoaded{request: old, preview: historyPreview{First: &historyExcerpt{Text: "Stale prompt"}}})
	m = updated.(model)
	if m.preview.First != nil || m.preview.cancel == nil {
		t.Fatal("a stale response replaced the pending preview")
	}
	updated, _ = m.Update(second().(tea.BatchMsg)[0]())
	m = updated.(model)
	if !strings.Contains(m.View().Content, "Second huddle prompt") || m.preview.cancel != nil {
		t.Fatal("preview did not settle on the new selection")
	}
}

func TestHistoryLayout(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, size := range [][2]int{{100, 24}, {49, 16}, {10, 7}, {1, 1}} {
		m := model{width: size[0], height: size[1], huddles: make([]huddle, 20), selected: 19}
		m.huddles[19] = huddle{wireHuddle: wireHuddle{Title: "Selected huddle", CWD: "/selected"}}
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
		if m.historyLayout().listWidth == m.width && strings.ContainsAny(view, "─│") {
			t.Errorf("%v: stacked history should not draw a preview connector:\n%s", size, view)
		}
		if !strings.Contains(view, "◆") {
			t.Errorf("%v: selection isn't visible", size)
		}
		if m.width >= 49 {
			if !strings.Contains(view, "Selected huddle ◆") || !strings.Contains(view, "/selected") {
				t.Errorf("%v: selected huddle and directory should be visible:\n%s", size, view)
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

func TestHistoryEmptyState(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	m := model{width: 80, height: 24}
	s := &screen{width: m.width, styled: true}
	lines := m.historyEmptyLines(s, m.historyLayout().bodyRows)
	for i, want := range []string{"No huddles available", "N - create", "vA - view archived"} {
		line := lines[8+i]
		if plain := ansi.Strip(line); plain != strings.Repeat(" ", (m.width-len(want))/2)+want {
			t.Errorf("empty state row %d not centered: %q", i, plain)
		}
	}
	if !strings.Contains(lines[9], "\x1b[94mN\x1b[m\x1b[2m - create") ||
		!strings.Contains(lines[10], "\x1b[94mvA\x1b[m\x1b[2m - view archived") {
		t.Fatalf("expected blue keys and muted labels: %q", lines)
	}
	t.Setenv("NO_COLOR", "1")
	if got := strings.Split(m.View().Content, "\n")[10:13]; strings.Join(got, "\n") != ansi.Strip(strings.Join(lines[8:11], "\n")) {
		t.Fatalf("empty state not shown in the middle of the history panel: %q", got)
	}
	m.width, m.height = 1, 1
	if got := m.View().Content; strings.Contains(got, "\n") || ansi.StringWidth(got) != 1 {
		t.Fatalf("expected a one-cell empty state, got %q", got)
	}
}

func TestHistoryViewArchivedShortcut(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		if r.URL.Path != "/huddles" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		if r.URL.Query().Get("archived") == "true" {
			io.WriteString(w, `[{"uid":"old","title":"Archived chat","lifecycle":"created"}]`)
			return
		}
		io.WriteString(w, `[]`)
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: testAPIClient(t, server.URL), width: 80, height: 24}
	press := func(code rune) tea.Cmd {
		next, cmd := m.Update(tea.KeyPressMsg{Code: code})
		m = next.(model)
		return cmd
	}
	if press('A') != nil || press('v') != nil || m.showArchived {
		t.Fatal("single keys should not switch to archived huddles")
	}
	press(tea.KeyDown)
	if press('A') != nil || m.showArchived {
		t.Fatal("an unrelated key should cancel the shortcut")
	}
	press('v')
	load := press('A')
	if load == nil || !m.showArchived || !m.loading {
		t.Fatal("vA should load archived huddles")
	}
	next, _ := m.Update(load())
	m = next.(model)
	if view := m.View().Content; !strings.Contains(view, "Archived chat") || !strings.Contains(view, "Esc back") {
		t.Fatalf("expected archived huddles and a way back:\n%s", view)
	}
	load = press(tea.KeyEscape)
	if load == nil || m.showArchived || !m.loading {
		t.Fatal("Esc should return to the active list")
	}
	next, _ = m.Update(load())
	m = next.(model)
	if view := m.View().Content; !strings.Contains(ansi.Strip(view), "No huddles available") {
		t.Fatalf("expected the active empty state:\n%s", view)
	}
	press('N')
	if m.form == nil {
		t.Fatal("N should open the create form from the empty state")
	}
}

func TestHistoryServerLabel(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, tc := range []struct{ url, want string }{
		{"http://localhost:10789", ":10789"},
		{"https://localhost", ":443"},
		{"https://example.com:8443/pwk", "example.com:8443"},
		{"http://[2001:db8::1]:10789", "[2001:db8::1]:10789"},
	} {
		m := model{serverURL: tc.url, width: 90, height: 24}
		view := m.View().Content
		header, _, _ := strings.Cut(view, "\n")
		if !strings.HasSuffix(header, " "+tc.want) ||
			ansi.StringWidth(header) != m.width || strings.Count(view, tc.want) != 1 || strings.Contains(view, tc.url) {
			t.Errorf("expected %q at the right edge of the first line, got:\n%s", tc.want, view)
		}
	}
}

func TestHistoryMarksOnlyWorkingHuddles(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := model{width: 70, height: 24,
		huddles: []huddle{{wireHuddle: wireHuddle{UID: "one", Title: "First huddle"}}, {wireHuddle: wireHuddle{UID: "two", Title: "Second huddle"}}},
	}
	updated, _ := m.Update(pwkapi.StatusUpdate{Activity: &pwkapi.HuddleActivity{Working: []string{"one"}}})
	m = updated.(model)
	view := m.View().Content
	if !strings.Contains(view, historyRunningIcon+" First huddle ◆\n") || strings.Count(view, historyRunningIcon) != 1 || !strings.Contains(view, "\n Second huddle\n") {
		t.Fatalf("expected one play-circle icon for the running huddle and no icon for idle:\n%s", view)
	}
	updated, _ = m.Update(pwkapi.StatusUpdate{Activity: &pwkapi.HuddleActivity{}})
	if view := updated.(model).View().Content; strings.Contains(view, historyRunningIcon) {
		t.Fatalf("working markers should clear when no huddles are reported:\n%s", view)
	}
}

func TestHistoryPreviewRefreshesWorkingActivity(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		if r.URL.Path != "/huddles/one/history-preview" || r.URL.Query().Get("activity") != "false" {
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
		io.WriteString(w, `{"first":{"role":"user","text":"Prompt"},"last":{"role":"assistant","text":"Latest reply"},"commit":"2:0"}`)
	}))
	defer server.Close()
	m := model{serverURL: server.URL, client: testAPIClient(t, server.URL), width: 100, height: 24,
		huddles: []huddle{{wireHuddle: wireHuddle{UID: "one", Lifecycle: "started"}}},
	}
	m.preview.Last = &historyExcerpt{Role: "assistant", Text: "Prior reply"}
	m.preview.watch = pwkapi.PreviewWatch{UID: "one", WatchID: 1}
	updated, _ := m.Update(pwkapi.StatusUpdate{Activity: &pwkapi.HuddleActivity{Working: []string{"one"}}})
	live := pwkapi.StatusPreview{PreviewWatch: m.preview.watch, Commit: "2:0", Activity: &pwkapi.HistoryActivity{
		ToolCall: &pwkapi.ToolCall{Name: "read", Status: "running", Arguments: map[string]json.RawMessage{"path": json.RawMessage(`"file"`)}},
	}}
	updated, refresh := updated.Update(pwkapi.StatusUpdate{Preview: &live})
	m = updated.(model)
	if view := m.View().Content; !strings.Contains(view, "Prior reply") || strings.Contains(view, "Loading preview") {
		t.Fatalf("background refresh should keep the old preview visible:\n%s", view)
	}
	updated, _ = m.Update(refresh())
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
	thinking := live
	thinking.Activity = &pwkapi.HistoryActivity{Thinking: "**Checking results**"}
	updated, _ = m.Update(pwkapi.StatusUpdate{Preview: &thinking})
	m = updated.(model)
	check(16, "· Checking results")
	updated, _ = m.Update(pwkapi.StatusUpdate{Activity: &pwkapi.HuddleActivity{}})
	if view := updated.(model).View().Content; strings.Contains(view, "Checking results") {
		t.Fatal("activity should disappear when the huddle stops working")
	}
}
