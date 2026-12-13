package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

func draftWriteTestModel(store draftStore) model {
	c := &chatScreen{huddle: huddle{wireHuddle: wireHuddle{UID: "chat"}}}
	return model{draftStore: store, chat: c, drafts: map[string]*chatScreen{"chat": c}, width: 80, height: 24}
}

func requireLocalDraft(t *testing.T, store draftStore, uid, text string) localDraft {
	t.Helper()
	saved, err := store.load(uid)
	if err != nil || saved.Text != text {
		t.Fatalf("draft on disk = %+v, %v; want text %q", saved, err, text)
	}
	return saved
}

func TestDraftWritesCoalesceOutsideUpdate(t *testing.T) {
	store := draftStore(t.TempDir())
	if err := store.save(localDraft{UID: "chat", Text: "old"}); err != nil {
		t.Fatal(err)
	}
	m := draftWriteTestModel(store)
	m.loadDraft(m.chat, "chat")
	next, tick := m.Update(tea.PasteMsg{Content: " edit"})
	m = next.(model)
	next, cmd := m.Update(tea.PasteMsg{Content: " again"})
	m = next.(model)
	if tick == nil || cmd != nil || m.savedDrafts["chat"] != "old edit again" || len(m.draftWrites.queued) != 1 {
		t.Fatal("edits should update the cache and share one scheduled write")
	}
	other := &chatScreen{huddle: huddle{wireHuddle: wireHuddle{UID: "other"}}, draft: "second huddle"}
	m.drafts[other.huddle.UID] = other
	m.saveDraft(other)
	if recovery := m.localRecoveryHuddles(store.index(true).recovery); len(recovery) != 2 {
		t.Fatalf("offline recovery is missing the queued draft: %+v", recovery)
	}
	m.applyDraftIndex(store.index(false))
	if m.savedDrafts["chat"] != "old edit again" {
		t.Fatal("a stale disk index replaced the live draft")
	}
	// Use a synthetic tick so the tests do not depend on timer timing.
	next, write := m.Update(draftWriteTick{})
	m = next.(model)
	requireLocalDraft(t, store, "chat", "old")
	requireLocalDraft(t, store, "other", "")
	if write == nil {
		t.Fatal("write tick did not produce a command")
	}
	next, _ = m.Update(write())
	m = next.(model)
	requireLocalDraft(t, store, "chat", "old edit again")
	requireLocalDraft(t, store, "other", "second huddle")

	next, _ = m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	m = next.(model)
	if _, ok := m.savedDrafts["chat"]; ok {
		t.Fatal("clear did not remove the cached text")
	}
	if recovery := m.localRecoveryHuddles(store.index(true).recovery); len(recovery) != 1 || recovery[0].UID != "other" {
		t.Fatalf("offline recovery includes a cleared live draft: %+v", recovery)
	}
	// Offline clears keep their sync metadata, not the previous text.
	m.drainDraftWrites()
	if saved := requireLocalDraft(t, store, "chat", ""); !saved.Pending || saved.UID != "chat" {
		t.Fatalf("offline clear lost its metadata: %+v", saved)
	}
}

func TestDraftWritesShutdownOrdersActiveAndQueuedSnapshots(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		name := "command starts after shutdown"
		if concurrent {
			name = "command runs concurrently with shutdown"
		}
		t.Run(name, func(t *testing.T) {
			store := draftStore(t.TempDir())
			m := draftWriteTestModel(store)
			c := m.chat
			c.draft, c.recoveryCopy = "old", new("old backup")
			m.saveDraft(c)
			write := m.startDraftWrites()
			done := make(chan tea.Msg, 1)
			if concurrent {
				go func() { done <- write() }()
			}
			c.draft, *c.recoveryCopy = "new", "new backup"
			m.saveDraft(c)
			if err := m.shutdownDrafts(); err != nil {
				t.Fatal(err)
			}
			if !concurrent {
				done <- write()
			}
			m.Update(<-done)
			if saved := requireLocalDraft(t, store, "chat", "new"); saved.Recovery == nil || *saved.Recovery != "new backup" {
				t.Fatalf("latest recovery copy not saved: %+v", saved)
			}
		})
	}
}

func TestDraftWritesFailureAndQuitRetry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drafts")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	m := draftWriteTestModel(draftStore(path))
	c := m.chat
	c.draft, c.ready = "unsaved", true
	m.saveDraft(c)
	m.drainDraftWrites()
	if !c.draftDirty || c.draftErr == nil || !strings.Contains(c.draftErr.Error(), "save local draft") {
		t.Fatalf("save failure not reported: %v", c.draftErr)
	}
	quit := tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
	next, _ := m.Update(quit)
	m = next.(model)
	next, write := m.Update(draftWriteTick{})
	m = next.(model)
	next, cmd := m.Update(write())
	m = next.(model)
	if cmd != nil || !c.ready || !c.draftDirty {
		t.Fatal("quit should stay in chat after a failed retry")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	next, _ = m.Update(quit)
	m = next.(model)
	next, write = m.Update(draftWriteTick{})
	m = next.(model)
	_, cmd = m.Update(write())
	if cmd == nil || cmd() != (tea.QuitMsg{}) || c.ready || c.draftDirty || c.draftErr != nil {
		t.Fatal("successful retry should clear the error and quit")
	}
	requireLocalDraft(t, m.draftStore, "chat", "unsaved")
}

func TestDraftWritesShutdownPersistsServerRevision(t *testing.T) {
	store := draftStore(t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saved, err := store.load("chat")
		if err != nil || saved.Text != "pending" || !saved.Pending || r.Method != http.MethodPut {
			t.Errorf("unexpected shutdown request: %s, local draft %+v, %v", r.Method, saved, err)
		}
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		_ = json.NewEncoder(w).Encode(draftVersion{Text: "pending", Revision: 2})
	}))
	defer server.Close()
	m := draftWriteTestModel(store)
	m.client = testAPIClient(t, server.URL)
	m.chat.draft, m.chat.draftSync.pending = "pending", true
	m.saveDraft(m.chat)
	if err := m.shutdownDrafts(); err != nil {
		t.Fatal(err)
	}
	if saved := requireLocalDraft(t, store, "chat", "pending"); saved.Pending || saved.Revision != 2 {
		t.Fatalf("shutdown did not persist the server result: %+v", saved)
	}
}

func TestDraftWritesShutdownReportsPersistentFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drafts")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	m := draftWriteTestModel(draftStore(path))
	m.chat.draft = "unsaved"
	m.saveDraft(m.chat)
	if err := m.shutdownDrafts(); err == nil || !errors.Is(err, m.chat.draftErr) {
		t.Fatalf("shutdown did not report the failed write: %v", err)
	}
}

func TestDraftReviewRequiresBackupBeforeServerWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drafts")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	store := draftStore(path)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saved, err := store.load("chat")
		if err != nil || saved.Text != "mine" || saved.Recovery == nil || *saved.Recovery != "mine" || r.Method != http.MethodPut {
			t.Errorf("server write started without backup: %s, %+v, %v", r.Method, saved, err)
		}
		w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
		_ = json.NewEncoder(w).Encode(draftVersion{Text: "server", Revision: 3})
	}))
	defer server.Close()
	m := draftWriteTestModel(store)
	m.client = testAPIClient(t, server.URL)
	c := m.chat
	r := &draftReview{local: "mine", remote: draftVersion{Text: "server", Revision: 2}, selected: draftReviewUseServer}
	c.draft, c.draftReview, c.recoveryCopy = "mine", r, new("previous")
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	next, _ := m.Update(enter)
	m = next.(model)
	if !r.saving || c.draftSync.job != nil {
		t.Fatal("review must wait for the local write before starting remote sync")
	}
	next, write := m.Update(draftWriteTick{})
	m = next.(model)
	next, syncCmd := m.Update(write())
	m = next.(model)
	if syncCmd != nil || r.saving || r.notice != "Could not save the recovery copy; nothing applied" || c.draft != "mine" || *c.recoveryCopy != "previous" {
		t.Fatal("a failed backup must leave the review, draft and recovery copy intact")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	next, _ = m.Update(enter)
	m = next.(model)
	next, write = m.Update(draftWriteTick{})
	m = next.(model)
	next, syncCmd = m.Update(write())
	m = next.(model)
	if syncCmd == nil || c.draftSync.job == nil {
		t.Fatal("successful backup did not start remote sync")
	}
	next, _ = m.Update(syncCmd())
	m = next.(model)
	if c.draftReview != nil || c.draft != "server" || c.draftErr != nil {
		t.Fatal("successful remote result did not update the composer")
	}
	m.drainDraftWrites()
	if saved := requireLocalDraft(t, store, "chat", "server"); saved.Revision != 3 || saved.Recovery == nil || *saved.Recovery != "mine" {
		t.Fatalf("remote result or recovery copy not saved: %+v", saved)
	}
}

func TestDraftRecoveryRestoreWaitsForLocalSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drafts")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	m := draftWriteTestModel(draftStore(path))
	c := m.chat
	c.draft, c.cursor, c.recoveryCopy = "mine", 2, new("backup")
	reviewDraftRecovery(&m)
	r := c.draftReview
	m.restoreDraftRecovery()
	if !r.saving || c.draft != "mine" {
		t.Fatal("restore changed the composer before the disk write")
	}
	m.drainDraftWrites()
	if r.saving || c.draftReview != r || r.notice != "Could not save the draft; nothing restored" || c.draft != "mine" || c.cursor != 2 || *c.recoveryCopy != "backup" || c.draftSync.pending {
		t.Fatal("failed restore changed the composer or lost its error")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	m.restoreDraftRecovery()
	m.drainDraftWrites()
	if c.draftReview != nil || c.draft != "backup" || *c.recoveryCopy != "mine" || !c.draftSync.pending || c.draftErr != nil {
		t.Fatal("successful restore did not apply the saved snapshot")
	}
	if saved := requireLocalDraft(t, m.draftStore, "chat", "backup"); saved.Recovery == nil || *saved.Recovery != "mine" || !saved.Pending {
		t.Fatalf("restored draft lost its recovery or pending state: %+v", saved)
	}
}

func TestDraftReviewRejectedWriteRestoresPreviousRecoveryCopy(t *testing.T) {
	store := draftStore(t.TempDir())
	if err := store.save(localDraft{UID: "chat", Text: "mine", Recovery: new("attempt backup")}); err != nil {
		t.Fatal(err)
	}
	m := draftWriteTestModel(store)
	c := m.chat
	r := &draftReview{saving: true}
	job := &draftSyncJob{uid: "chat", review: r, previousRecovery: new("original backup")}
	c.draft, c.recoveryCopy, c.draftReview, c.draftSync.job = "mine", new("attempt backup"), r, job
	next, _ := m.Update(draftSyncResult{job: job, exchange: draftExchange{
		kind: draftWriteConflict, version: draftVersion{Text: "new remote text", Revision: 5},
	}})
	m = next.(model)
	if !r.saving || r.remote.Revision != 5 || c.draftReview != r || c.draft != "mine" {
		t.Fatal("rejected write did not retain the draft and refresh the review")
	}
	if saved := requireLocalDraft(t, store, "chat", "mine"); saved.Recovery == nil || *saved.Recovery != "attempt backup" {
		t.Fatal("server result should not write directly in Update")
	}
	m.drainDraftWrites()
	if saved := requireLocalDraft(t, store, "chat", "mine"); saved.Recovery == nil || *saved.Recovery != "original backup" || r.saving {
		t.Fatalf("prior backup was not restored: %+v", saved)
	}
}
