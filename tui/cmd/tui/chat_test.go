package main

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/coder/websocket"
)

func TestChatComposerBorder(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{draft: "abcdef界gh", cursor: 7}
	for _, tc := range []struct {
		width, height int
		want          string
	}{
		{10, 7, "╭━━━━━━━━╮\n┃ def界▏ ┃\n╰━━━━━━━━╯"},
		{5, 7, "╭━━━╮\n┃ ▏ ┃\n╰━━━╯"},
		{4, 7, "> ▏g"},
		{10, 6, "> bcdef界▏"},
	} {
		m := model{chat: c, width: tc.width, height: tc.height}
		view := m.chatView().Content
		if !strings.Contains(view, tc.want) {
			t.Errorf("at %dx%d: expected %q in:\n%s", tc.width, tc.height, tc.want, view)
		}
		if rows := strings.Count(view, "\n"); rows != tc.height {
			t.Errorf("at %dx%d: got %d rows", tc.width, tc.height, rows)
		}
	}
}

func TestSessionSidebarResizesWithTranscript(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	message := strings.Repeat("界", 30)
	c := &chatScreen{
		session: session{Lifecycle: "started", CWD: "/workspace", Config: &sessionConfig{
			Provider: "example", Model: "test-model", ThinkingLevel: "medium",
		}},
		state: chatState{
			Messages:     []chatMessage{{Role: "user", Content: message}},
			ContextUsage: &contextUsage{Tokens: 24_000, ContextWindow: 128_000},
		},
	}
	m := model{chat: c, height: 14}
	for _, width := range []int{74, 75, 120, 74} {
		m.width = width
		view := m.chatView().Content
		if width < 75 {
			if strings.Contains(view, "│") || !strings.Contains(view, message) {
				t.Errorf("at %d columns: expected full-width chat without the sidebar\n%s", width, view)
			}
			continue
		}
		for _, want := range []string{"Session info", "Status: started", "Model: example/test-model", "Reasoning: medium", "Context: ~24k / 128k (19%)", "Directory: /workspace"} {
			if !strings.Contains(view, "│ "+want) {
				t.Errorf("at %d columns: missing sidebar field %q", width, want)
			}
		}
		for _, line := range strings.Split(view, "\n") {
			if left, _, ok := strings.Cut(line, "│"); ok && ansi.StringWidth(left) != width-32 {
				t.Errorf("at %d columns: misplaced divider on %q", width, line)
			}
			if ansi.StringWidth(line) > width {
				t.Errorf("at %d columns: line exceeds terminal width: %q", width, line)
			}
		}
		if strings.Contains(view, message) != (width == 120) {
			t.Errorf("at %d columns: transcript did not wrap to the available width", width)
		}
	}
}

func TestSidebarContextFollowsState(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{session: session{Lifecycle: "started"}, conn: &websocket.Conn{}}
	m := model{chat: c, width: 100, height: 14}
	for _, tc := range []struct {
		event string
		want  string
	}{
		{`{"type":"snapshot","revision":1,"state":{"contextUsage":{"tokens":0,"contextWindow":128000}}}`, "~0 / 128k (0%)"},
		{`{"type":"update","revision":2,"state":{"contextUsage":{"tokens":24500,"contextWindow":1000000}}}`, "~24.5k / 1M (2%)"},
		{`{"type":"update","revision":3,"state":{}}`, "—"},
	} {
		var event serverEvent
		if err := json.Unmarshal([]byte(tc.event), &event); err != nil {
			t.Fatal(err)
		}
		_, _ = m.updateSocket(socketEvent{event: event})
		if view := m.chatView().Content; !strings.Contains(view, "│ Context: "+tc.want) {
			t.Errorf("after %s, expected context %q in:\n%s", tc.event, tc.want, view)
		}
	}
	c.session.Lifecycle = "created"
	c.state.ContextUsage = &contextUsage{Tokens: 1000, ContextWindow: 128_000}
	if view := m.chatView().Content; !strings.Contains(view, "│ Context: —") {
		t.Errorf("preview should not display context usage:\n%s", view)
	}
}

func TestSidebarSkillsFollowSessionConfig(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{conn: &websocket.Conn{}}
	m := model{chat: c, width: 100, height: 24}
	for _, tc := range []struct {
		session string
		want    string
	}{
		{`{"lifecycle":"created"}`, "—"},
		{`{"lifecycle":"created","config":{"mode":"mini"}}`, "0"},
		{`{"lifecycle":"created","config":{"mode":"normal","tools":["read"]}}`, "pending /start"},
		{`{"lifecycle":"started","config":{"mode":"normal","tools":["read"],"skills":["notes","review"]}}`, "2"},
		{`{"lifecycle":"started","config":{"mode":"normal","tools":["read"],"skills":[]}}`, "0"},
	} {
		var event serverEvent
		if err := json.Unmarshal([]byte(`{"type":"session","session":`+tc.session+`}`), &event); err != nil {
			t.Fatal(err)
		}
		_, _ = m.updateSocket(socketEvent{event: event})
		if view := m.chatView().Content; !strings.Contains(view, "│ Skills: "+tc.want+"\n") {
			t.Errorf("after %s, expected skills %q in:\n%s", tc.session, tc.want, view)
		}
	}
}

func TestSessionInfoRemainsFullWidth(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	prompt := strings.Repeat("x", 55)
	c := &chatScreen{
		session: session{Lifecycle: "started", Config: &sessionConfig{SystemPrompt: prompt}},
		draft:   "/info",
		cursor:  len("/info"),
	}
	m := model{chat: c, height: 24}
	m.updateChatKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, width := range []int{74, 75} {
		m.width = width
		view := m.chatView().Content
		if strings.Contains(view, "│") || !strings.Contains(view, "System prompt: "+prompt) {
			t.Errorf("at %d columns: /info should show full-width details without the sidebar\n%s", width, view)
		}
	}
	m.updateChatKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !strings.Contains(m.chatView().Content, "│ Session info") {
		t.Error("closing /info should restore the sidebar on a wide terminal")
	}
}

func TestPreviewPresetShortcut(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{
		session: session{Lifecycle: "created", Config: &sessionConfig{Model: "default-model"}},
		preset:  "Bare", ready: true, conn: &websocket.Conn{}, draft: "keep this draft", cursor: 4,
	}
	m := model{chat: c, width: 100, height: 24}
	key := tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	_, send := m.updateChatKey(key)
	if send == nil || c.pending == nil || c.pending.Type != "toggle_preset" || c.pending.Content != "" {
		t.Fatalf("expected a dedicated toggle request, got %+v", c.pending)
	}
	if !strings.Contains(m.chatView().Content, "Preset: Bare · Ctrl+P to switch") {
		t.Fatal("display should keep the last confirmed preset while switching")
	}
	m.updateSocket(writeResult{})
	m.updateSocket(socketEvent{event: serverEvent{Type: "ack", RequestID: c.pending.RequestID}})
	next := c.session
	next.Config = &sessionConfig{Mode: "normal", Model: "sol", Tools: []string{"read", "bash", "edit", "write"}, ThinkingLevel: "medium"}
	m.updateSocket(socketEvent{event: serverEvent{Type: "session", Session: next, Preset: "Basic"}})
	view := m.chatView().Content
	for _, want := range []string{"Preset: Basic · Ctrl+P to switch", "Mode: normal", "Model: /sol", "Tools: read, bash, edit, write", "Reasoning: medium"} {
		if !strings.Contains(view, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	if c.draft != "keep this draft" || c.cursor != 4 {
		t.Fatal("switching changed the draft")
	}
	c.session.Lifecycle = "started"
	_, send = m.updateChatKey(key)
	if send != nil || c.pending != nil {
		t.Fatal("switching should not be available after /start")
	}
}
