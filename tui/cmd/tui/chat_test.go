package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/coder/websocket"
)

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
