package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

func TestHistoryListLoadsBeforeDraftHistories(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		switch r.URL.Path {
		case "/huddles":
			io.WriteString(w, `[{"uid":"empty","lifecycle":"started"},{"uid":"legacy","lifecycle":"started"},{"uid":"keep","lifecycle":"created"}]`)
		case "/huddles/empty/history-preview":
			select {
			case <-release:
				io.WriteString(w, `{"hasMessages":false}`)
			case <-r.Context().Done():
			}
		case "/huddles/legacy/history-preview":
			io.WriteString(w, `{"first":{"role":"user","text":"Prompt"}}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
		}
	}))
	defer server.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	store := draftStore(t.TempDir())
	for _, uid := range []string{"empty", "legacy"} {
		if err := store.save(localDraft{UID: uid, Text: "Draft", Revision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	m := model{client: testAPIClient(t, server.URL), draftStore: store, loading: true, selectUID: "keep"}
	listed := make(chan tea.Msg, 1)
	load := m.fetchHuddles()
	go func() { listed <- load() }()
	var msg tea.Msg
	select {
	case msg = <-listed:
	case <-time.After(2 * time.Second):
		t.Fatal("list waited for the blocked history preview")
	}
	next, batch := m.Update(msg)
	m = next.(model)
	if m.loading || len(m.huddles) != 3 || m.selectedHuddleUID() != "keep" || m.historyDraftText("empty") != "Draft" {
		t.Fatal("expected the provisional list, its draft index and the requested selection")
	}

	// The selection gets its own Git stats command. Run only the enrichment.
	classify := batch().(tea.BatchMsg)[1]
	close(release)
	next, cmd := m.Update(classify())
	m = next.(model)
	if len(m.huddles) != 2 || m.huddles[0].UID != "legacy" || m.huddles[0].hasMessages == nil || !*m.huddles[0].hasMessages {
		t.Fatalf("expected the empty history hidden and the legacy history retained: %#v", m.huddles)
	}
	if m.selectedHuddleUID() != "keep" || m.selected != 1 || cmd != nil {
		t.Fatal("removing an earlier row should preserve selection without restarting it")
	}
	m.git.stop()
}

func TestDraftHistoryClassificationUsesCurrentFilters(t *testing.T) {
	for _, tc := range []struct {
		name   string
		filter rune
		want   string
	}{
		{"default", 0, "keep"},
		{"drafts only", 'd', "draft"},
		{"mixed", 'D', "draft"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := model{drafts: map[string]*chatScreen{"draft": {draft: "unsaved text"}}}
			next, _ := m.Update(huddlesLoaded{huddles: []huddle{
				{wireHuddle: wireHuddle{UID: "draft", Lifecycle: "started"}},
				{wireHuddle: wireHuddle{UID: "keep", Lifecycle: "created"}},
			}})
			m = next.(model)
			if tc.filter != 0 {
				next, _ = m.Update(tea.KeyPressMsg{Code: 'v'})
				next, _ = next.Update(tea.KeyPressMsg{Code: tc.filter})
				m = next.(model)
			}
			next, cmd := m.Update(huddlesLoaded{draftHistories: &draftHistoriesLoaded{hasMessages: map[string]bool{"draft": false}}})
			m = next.(model)
			if m.selectedHuddleUID() != tc.want || (cmd != nil) != (tc.filter == 0) {
				t.Fatalf("selection = %q, want %q; selection command = %v", m.selectedHuddleUID(), tc.want, cmd != nil)
			}
			if !m.historyCandidates[0].withoutMessages() {
				t.Fatal("expected empty history to be classified in every filter")
			}
			m.preview.stop()
			m.git.stop()
		})
	}
}

func TestHistoryIgnoresStaleLoadsAndProtectsChatSnapshots(t *testing.T) {
	m := model{drafts: map[string]*chatScreen{"draft": {draft: "text"}}}
	list := func(request uint64, title string) huddlesLoaded {
		return huddlesLoaded{request: request, huddles: []huddle{{wireHuddle: wireHuddle{UID: "draft", Title: title}}}}
	}
	next, batch := m.Update(list(0, "Old"))
	m = next.(model)
	oldEnrichment := batch().(tea.BatchMsg)[1]
	m.reloadHistory()
	if got := oldEnrichment(); got != nil {
		t.Fatal("obsolete enrichment should not fetch previews")
	}
	next, _ = m.Update(list(0, "Stale"))
	if m = next.(model); !m.loading || m.huddles[0].Title != "Old" || m.draftHistoryCancel != nil {
		t.Fatal("an obsolete list replaced the pending reload")
	}
	next, _ = m.Update(list(m.historyLoadRequest, "New"))
	m = next.(model)
	result := huddlesLoaded{draftHistories: &draftHistoriesLoaded{hasMessages: map[string]bool{"draft": false}}}
	next, _ = m.Update(result)
	if m = next.(model); m.huddles[0].Title != "New" || m.draftHistoryCancel == nil || m.historyCandidates[0].hasMessages != nil {
		t.Fatal("an obsolete classification modified the new list")
	}
	m.historyCandidates[0].hasMessages = new(true) // A newer chat snapshot.
	result.request = m.historyLoadRequest
	next, _ = m.Update(result)
	if m = next.(model); len(m.huddles) != 1 || m.historyCandidates[0].withoutMessages() || m.draftHistoryCancel != nil {
		t.Fatal("classification overwrote the new chat snapshot or did not settle")
	}
	m.preview.stop()
	m.git.stop()
}

func TestOfflineHistoryUsesDraftIndexFromListCommand(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		http.Error(w, "offline", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	store := draftStore(t.TempDir())
	for i, draft := range []localDraft{
		{UID: "pending", Text: "offline edit", Pending: true},
		{UID: "copy", Recovery: new("conflicting draft")},
		{UID: "clear", Revision: 2, Pending: true},
	} {
		if err := store.save(draft); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(int64(i)+100, 0)
		if err := os.Chtimes(store.filename(draft.UID), stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(store.filename("broken"), []byte("not json"), 0600); err != nil {
		t.Fatal(err)
	}
	m := model{client: testAPIClient(t, server.URL), draftStore: store, loading: true, draftRecovery: true}
	msg := m.fetchHuddles()()
	if err := os.RemoveAll(string(store)); err != nil {
		t.Fatal(err)
	}
	next, cmd := m.Update(msg)
	m = next.(model)
	if m.loading || !m.draftRecovery || cmd != nil || len(m.huddles) != 2 || m.huddles[0].UID != "copy" || m.huddles[1].UID != "pending" {
		t.Fatalf("expected sorted recovery rows, including a recovery-only draft: %#v", m.huddles)
	}
	if m.savedDrafts["pending"] != "offline edit" || m.drafts["pending"] == nil || m.drafts["clear"] == nil || !m.drafts["clear"].draftSync.pending {
		t.Fatal("index should preserve pending offline edits and clears")
	}
	if m.err == nil || !strings.Contains(m.err.Error(), "read local drafts") {
		t.Fatalf("expected the corrupt draft error alongside recovery rows, got %v", m.err)
	}
}
