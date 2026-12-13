package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dector/pwk/api"
)

func TestDraftSyncAppliesOnlyCurrentJob(t *testing.T) {
	for _, tc := range []struct {
		name                                   string
		put, stale, dirty                      bool
		status                                 int
		remote                                 draftVersion
		wantRevision                           int64
		wantPending, wantConflict, wantPersist bool
	}{
		{"accepted write with newer local edits", true, false, false, http.StatusOK, draftVersion{Text: "sent", Revision: 2}, 2, true, false, true},
		{"write conflict preserves edits", true, false, false, http.StatusConflict, draftVersion{Text: "remote", Revision: 2}, 1, true, true, false},
		{"stale write result", true, true, false, http.StatusOK, draftVersion{Text: "sent", Revision: 2}, 1, true, false, false},
		{"unchanged remote retries dirty local save", false, false, true, http.StatusOK, draftVersion{Text: "edited", Revision: 1}, 1, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set(pwkapi.ProtocolVersionHeader, pwkapi.ProtocolVersion)
				method := http.MethodGet
				if tc.put {
					method = http.MethodPut
				}
				if r.Method != method || r.URL.Path != "/huddles/chat/draft" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				w.WriteHeader(tc.status)
				if err := json.NewEncoder(w).Encode(tc.remote); err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			job := &draftSyncJob{uid: "chat", put: tc.put, text: "sent", revision: 1}
			current := job
			if tc.stale {
				current = &draftSyncJob{uid: "chat"}
			}
			c := &chatScreen{huddle: huddle{wireHuddle: wireHuddle{UID: "chat"}}, draft: "edited", draftDirty: tc.dirty, draftSync: draftSyncState{revision: 1, pending: tc.put, job: current}}
			m := model{serverURL: server.URL, client: testAPIClient(t, server.URL), draftStore: draftStore(t.TempDir()), drafts: map[string]*chatScreen{"chat": c}}
			m.finishDraftSync(m.requestDraft(t.Context(), job))
			s := c.draftSync
			if c.draft != "edited" || s.revision != tc.wantRevision || s.pending != tc.wantPending || (s.conflict != nil) != tc.wantConflict {
				t.Fatalf("draft=%q revision=%d pending=%v conflict=%+v", c.draft, s.revision, s.pending, s.conflict)
			}
			if s.conflict != nil && *s.conflict != tc.remote {
				t.Fatalf("conflict = %+v, want %+v", s.conflict, tc.remote)
			}
			if (tc.stale && s.job != current) || (!tc.stale && s.job != nil) {
				t.Fatal("wrong in-flight job after completion")
			}
			if tc.wantPersist {
				m.drainDraftWrites()
				saved, err := readLocalDraft(m.draftStore.filename("chat"))
				if err != nil || c.draftDirty || saved.Text != c.draft || saved.Revision != tc.wantRevision || saved.Pending != tc.wantPending {
					t.Fatalf("saved draft = %+v, %v; dirty=%v", saved, err, c.draftDirty)
				}
			}
		})
	}
}
