package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

func TestChatModelCatalog(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/models" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		_, _ = w.Write([]byte(`{"models":["favorite","pwk/sol-6.2+auto","other"]}`))
	}))
	defer server.Close()
	c := &chatScreen{ready: true, conn: &pwkapi.ChatConn{}, draft: "keep me"}
	m := model{chat: c, client: testAPIClient(t, server.URL), config: userConfig{Models: []string{"pwk/favorite"}}}
	pressChatKeys(t, m, toggleChatPalette)
	_, load := m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	if load == nil {
		t.Fatal("opening Models did not request the server catalog")
	}
	pressChatKeys(t, m, tea.KeyPressMsg{Code: tea.KeyUp}) // Custom model, before the catalog arrives.
	m.Update(load())
	items := c.palette.items()
	want := []string{"Default", "pwk/favorite", "pwk/sol-6.2+auto", "other", "Custom model…"}
	if len(items) != len(want) || c.palette.index != len(want)-1 {
		t.Fatalf("unexpected items or selection after discovery: %+v, index %d", items, c.palette.index)
	}
	for i, label := range want {
		if items[i].label != label {
			t.Fatalf("item %d: got %q, want %q", i, items[i].label, label)
		}
	}
	_, send := m.Update(tea.KeyPressMsg{Code: '2', Text: "2"})
	if send == nil || c.pending == nil || c.pending.Type != "set" || c.pending.Content != "/set model-id pwk/sol-6.2+auto" || c.draft != "keep me" {
		t.Fatalf("did not select the exact advertised model without touching draft: %+v", c.pending)
	}
}

func TestCustomChatModelInput(t *testing.T) {
	c := &chatScreen{ready: true, conn: &pwkapi.ChatConn{}, draft: "keep me"}
	m := model{chat: c, width: 80, height: 24}
	models, custom := tea.KeyPressMsg{Code: 'm', Text: "m"}, tea.KeyPressMsg{Code: 'c', Text: "c"}
	enter, esc := tea.KeyPressMsg{Code: tea.KeyEnter}, tea.KeyPressMsg{Code: tea.KeyEscape}
	pressChatKeys(t, m, toggleChatPalette, models, custom, enter)
	if v := m.View(); v.Cursor == nil || !strings.Contains(v.Content, "Custom model") || !strings.Contains(v.Content, "without spaces") {
		t.Fatalf("missing focused input or validation message:\n%s", v.Content)
	}
	m.Update(tea.PasteMsg{Content: "discard me"})
	pressChatKeys(t, m, esc, custom)
	m.Update(tea.PasteMsg{Content: "other/special+auto!"})
	pressChatKeys(t, m, tea.KeyPressMsg{Code: tea.KeyBackspace})
	_, send := m.Update(enter)
	if send == nil || c.palette != nil || c.pending == nil || c.pending.Content != "/set model other/special+auto" || !c.pending.keepDraft || c.draft != "keep me" {
		t.Fatalf("custom model was not submitted as a setting: %+v, draft %q", c.pending, c.draft)
	}
}

func TestChatModelCatalogUnavailableKeepsLocalChoices(t *testing.T) {
	c := &chatScreen{}
	m := model{chat: c, config: userConfig{Models: []string{"local"}}}
	pressChatKeys(t, m, toggleChatPalette, tea.KeyPressMsg{Code: 'm', Text: "m"})
	m.Update(chatModelsLoaded{catalog: c.palette.models, err: &pwkapi.HTTPError{StatusCode: 404}})
	items := c.palette.items()
	if len(items) != 4 || items[1].label != "local" || !items[2].isDisabled(c) || items[3].label != "Custom model…" {
		t.Fatalf("server failure should not hide local or custom choices: %+v", items)
	}
}
