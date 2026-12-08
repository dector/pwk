package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

const (
	draftSyncInterval = 3 * time.Second
	draftSyncTimeout  = 2 * time.Second
	maxDraftText      = 64 << 10
)

type draftVersion struct {
	Text     string `json:"text"`
	Revision int64  `json:"revision"`
}

type draftSyncState struct {
	revision int64
	pending  bool
	conflict *draftVersion
	err      error
	job      *draftSyncJob
}

type draftSyncJob struct {
	uid      string
	put      bool
	text     string
	revision int64
	done     chan draftSyncResult
}

type draftSyncResult struct {
	job      *draftSyncJob
	version  draftVersion
	accepted bool
	err      error
}

type draftSyncTick struct{}

func nextDraftSyncTick() tea.Cmd {
	return tea.Tick(draftSyncInterval, func(time.Time) tea.Msg { return draftSyncTick{} })
}

func (m model) startDraftSync(c *chatScreen, put bool) tea.Cmd {
	job := m.newDraftSyncJob(c, put)
	if job == nil {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), draftSyncTimeout)
		defer cancel()
		result := m.requestDraft(ctx, job)
		job.done <- result
		return result
	}
}

func (m model) newDraftSyncJob(c *chatScreen, put bool) *draftSyncJob {
	s := &c.draftSync
	if m.draftStore == "" || c.huddle.UID == "" || s.job != nil || c.draftErr != nil && !c.draftDirty {
		return nil
	}
	if put {
		if !s.pending || s.conflict != nil {
			return nil
		}
		if len(c.draft) > maxDraftText {
			s.err = fmt.Errorf("draft exceeds the 64 KiB sync limit")
			return nil
		}
	}
	job := &draftSyncJob{
		uid: c.huddle.UID, put: put, text: c.draft, revision: s.revision, done: make(chan draftSyncResult, 1),
	}
	s.job = job
	return job
}

func (m model) requestDraft(ctx context.Context, job *draftSyncJob) draftSyncResult {
	result := draftSyncResult{job: job}
	result.version, result.accepted, result.err = m.exchangeDraft(ctx, job)
	return result
}

func (m model) exchangeDraft(ctx context.Context, job *draftSyncJob) (draftVersion, bool, error) {
	endpoint := m.serverURL + "/huddles/" + url.PathEscape(job.uid) + "/draft"
	method := http.MethodGet
	var body io.Reader
	if job.put {
		method = http.MethodPut
		data, err := json.Marshal(struct {
			Text         string `json:"text"`
			BaseRevision int64  `json:"base_revision"`
		}{job.text, job.revision})
		if err != nil {
			return draftVersion{}, false, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return draftVersion{}, false, err
	}
	if job.put {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := m.client.Do(req)
	if err != nil {
		return draftVersion{}, false, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && !(job.put && res.StatusCode == http.StatusConflict) {
		return draftVersion{}, false, fmt.Errorf("server returned %s", res.Status)
	}
	var data struct {
		Text     *string `json:"text"`
		Revision *int64  `json:"revision"`
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 6*maxDraftText+1024))
	if err := decoder.Decode(&data); err != nil {
		return draftVersion{}, false, err
	}
	if data.Text == nil || data.Revision == nil || *data.Revision < 0 || len(*data.Text) > maxDraftText ||
		strings.ContainsFunc(*data.Text, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
		return draftVersion{}, false, fmt.Errorf("invalid draft response")
	}
	return draftVersion{Text: *data.Text, Revision: *data.Revision}, job.put && res.StatusCode == http.StatusOK, nil
}

func (m *model) finishDraftSync(result draftSyncResult) {
	c := m.drafts[result.job.uid]
	if c == nil || c.draftSync.job != result.job {
		return
	}
	s := &c.draftSync
	s.job, s.err = nil, result.err
	if result.err != nil {
		return
	}
	remote := result.version
	if result.accepted && remote.Text == result.job.text {
		// Advance only from our own accepted write, even if the user has
		// typed more or cleared the composer while it was in flight.
		s.revision, s.pending, s.conflict = remote.Revision, c.draft != remote.Text, nil
		m.saveDraft(c)
		return
	}
	if !result.job.put && c.pending != nil && c.pending.Type != "toggle_preset" && c.pending.Content == c.draft && s.revision != remote.Revision {
		// An acknowledgement can clear the composer. Don't change its
		// base to a newer remote revision while that send is outstanding.
		return
	}
	if s.pending && c.draft != remote.Text {
		if result.job.put || s.revision != remote.Revision {
			s.conflict = &remote
		} else {
			s.conflict = nil
		}
		return
	}
	changed := c.draft != remote.Text
	if changed {
		c.draft, c.cursor = remote.Text, len([]rune(remote.Text))
		c.composerTop, c.composerManualScroll = 0, false
	}
	persist := changed || s.revision != remote.Revision || s.pending || c.draftDirty
	s.revision, s.pending, s.conflict = remote.Revision, false, nil
	if persist {
		m.saveDraft(c)
	}
}

func (m *model) flushDrafts() {
	ctx, cancel := context.WithTimeout(context.Background(), draftSyncTimeout)
	defer cancel()
	flush := func(c *chatScreen) {
		if job := c.draftSync.job; job != nil {
			// Do not race an older in-flight write with the final snapshot.
			select {
			case result := <-job.done:
				m.finishDraftSync(result)
			case <-ctx.Done():
				return
			}
		}
		if ctx.Err() == nil {
			if job := m.newDraftSyncJob(c, true); job != nil {
				m.finishDraftSync(m.requestDraft(ctx, job))
			}
		}
	}
	if m.chat != nil && m.chat.draftSync.pending {
		flush(m.chat)
	}
	for _, c := range m.drafts {
		if c != m.chat && c.draftSync.pending {
			flush(c)
		}
	}
}

func (s draftSyncState) status(text string) string {
	switch {
	case s.conflict != nil:
		return "Draft conflict"
	case len(text) > maxDraftText && s.pending:
		return "Draft too large to sync"
	case s.job != nil && s.pending:
		return "Syncing draft…"
	case s.err != nil && s.pending:
		return "Draft not synced"
	case s.pending:
		return "Draft waiting to sync"
	case s.revision != 0 && text != "":
		return "Draft synced"
	default:
		return ""
	}
}
