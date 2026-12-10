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
	job      *draftSyncJob
}

type draftSyncJob struct {
	uid      string
	put      bool
	text     string
	revision int64
	done     chan draftSyncResult

	review           *draftReview
	previousRecovery *string
}

type draftExchangeKind uint8

const (
	draftRead draftExchangeKind = iota
	draftWriteAccepted
	draftWriteConflict
)

type draftExchange struct {
	kind    draftExchangeKind
	version draftVersion
}

func (e draftExchange) acceptedWrite(text string) bool {
	return e.kind == draftWriteAccepted && e.version.Text == text
}

type draftSyncResult struct {
	job      *draftSyncJob
	exchange draftExchange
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
	return m.runDraftSync(job)
}

func (m model) runDraftSync(job *draftSyncJob) tea.Cmd {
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
	if m.draftStore == "" || c.huddle.UID == "" || s.job != nil || c.draftReview != nil || c.draftErr != nil && !c.draftDirty {
		return nil
	}
	if put && (!s.pending || s.conflict != nil || len(c.draft) > maxDraftText) {
		return nil
	}
	job := &draftSyncJob{
		uid: c.huddle.UID, put: put, text: c.draft, revision: s.revision, done: make(chan draftSyncResult, 1),
	}
	s.job = job
	return job
}

func (m model) requestDraft(ctx context.Context, job *draftSyncJob) draftSyncResult {
	exchange, err := m.exchangeDraft(ctx, job)
	return draftSyncResult{job: job, exchange: exchange, err: err}
}

func (m model) exchangeDraft(ctx context.Context, job *draftSyncJob) (draftExchange, error) {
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
			return draftExchange{}, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return draftExchange{}, err
	}
	if job.put {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := m.client.Do(req)
	if err != nil {
		return draftExchange{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK && !(job.put && res.StatusCode == http.StatusConflict) {
		return draftExchange{}, fmt.Errorf("server returned %s", res.Status)
	}
	var data struct {
		Text     *string `json:"text"`
		Revision *int64  `json:"revision"`
	}
	decoder := json.NewDecoder(io.LimitReader(res.Body, 6*maxDraftText+1024))
	if err := decoder.Decode(&data); err != nil {
		return draftExchange{}, err
	}
	if data.Text == nil || data.Revision == nil || *data.Revision < 0 || len(*data.Text) > maxDraftText ||
		strings.ContainsFunc(*data.Text, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
		return draftExchange{}, fmt.Errorf("invalid draft response")
	}
	kind := draftRead
	if job.put {
		kind = draftWriteAccepted
		if res.StatusCode == http.StatusConflict {
			kind = draftWriteConflict
		}
	}
	return draftExchange{kind: kind, version: draftVersion{Text: *data.Text, Revision: *data.Revision}}, nil
}

func (m *model) finishDraftSync(result draftSyncResult) {
	c := m.drafts[result.job.uid]
	if c == nil || c.draftSync.job != result.job {
		return
	}
	s := &c.draftSync
	s.job = nil
	if result.job.review != nil {
		m.finishDraftReview(c, result)
		return
	}
	if result.err != nil {
		return
	}
	m.applyDraftExchange(c, result.job, result.exchange)
}

func (m *model) applyDraftExchange(c *chatScreen, job *draftSyncJob, exchange draftExchange) {
	s := &c.draftSync
	remote := exchange.version
	switch {
	case exchange.acceptedWrite(job.text):
		// Advance only from our own accepted write, even if the user has
		// typed more or cleared the composer while it was in flight.
		s.revision, s.pending, s.conflict = remote.Revision, c.draft != remote.Text, nil
		m.saveDraft(c)
		return
	case c.recallingQueuedPrompt():
		// The composer must stay empty until the queued prompt arrives.
		return
	case exchange.kind == draftRead && c.pending != nil && c.pending.matchesDraft(c.draft) && s.revision != remote.Revision:
		// An acknowledgement can clear the composer. Don't change its
		// base to a newer remote revision while that send is outstanding.
		return
	case s.pending && c.draft != remote.Text:
		if exchange.kind != draftRead || s.revision != remote.Revision {
			s.conflict = &remote
		} else {
			s.conflict = nil
		}
		return
	}

	changed := c.draft != remote.Text
	if changed {
		c.replaceDraft(remote.Text)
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

func (s draftSyncState) warning(text string) string {
	switch {
	case s.conflict != nil:
		return "Draft conflict · Ctrl+, then d r to resolve"
	case len(text) > maxDraftText && s.pending:
		return "Draft too large to sync"
	default:
		return ""
	}
}
