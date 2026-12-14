package main

import (
	"context"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

type historyExcerpt = pwkapi.HistoryExcerpt

type historyPreview = pwkapi.HistoryPreview

type historySelection struct {
	historyPreview
	request     uint64
	cancel      context.CancelFunc
	refreshing  bool
	watch       pwkapi.PreviewWatch
	live        *pwkapi.StatusPreview
	triedCommit string
	err         error
}

func (p *historySelection) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.refreshing = false
}

type historyPreviewLoaded struct {
	request uint64
	preview historyPreview
	err     error
}

func (m *model) loadHistoryPreview() tea.Cmd {
	m.preview.stop()
	m.preview.historyPreview, m.preview.err, m.preview.triedCommit = historyPreview{}, nil, ""
	return m.requestHistoryPreview(false)
}

func (m *model) requestHistoryPreview(refresh bool) tea.Cmd {
	if m.client == nil || m.preview.cancel != nil || len(m.huddles) == 0 || m.huddles[m.selected].Lifecycle == "created" {
		return nil
	}
	if refresh && m.historyLayout().previewRows == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.preview.cancel = cancel
	m.preview.refreshing = refresh
	if m.preview.live != nil {
		m.preview.triedCommit = m.preview.live.Commit
	}
	m.preview.request++
	request := m.preview.request
	client := m.client
	uid := m.huddles[m.selected].UID
	return func() tea.Msg {
		if !refresh {
			// Holding down a navigation key should not fetch every intermediate row.
			timer := time.NewTimer(120 * time.Millisecond)
			defer timer.Stop()
			select {
			case <-timer.C:
			case <-ctx.Done():
				return nil
			}
		}
		result := historyPreviewLoaded{request: request}
		result.preview, result.err = client.HistoryExcerpts(ctx, uid)
		return result
	}
}

type draftHistoriesLoaded struct {
	chatGeneration uint64
	hasMessages    map[string]bool
}

func (m *model) stopDraftHistoryLoad() {
	if m.draftHistoryCancel != nil {
		m.draftHistoryCancel()
		m.draftHistoryCancel = nil
	}
}

// Classify only ambiguous draft rows, after the list is visible. Snapshot UIDs
// here rather than letting workers read or mutate the live model.
func (m *model) loadDraftHistories() tea.Cmd {
	var candidates []string
	for _, h := range m.historyCandidates {
		if h.hasMessages == nil && !h.unstarted() && strings.TrimSpace(m.historyDraftText(h.UID)) != "" {
			candidates = append(candidates, h.UID)
		}
	}
	if len(candidates) == 0 {
		return nil
	}
	loadCtx, cancel := context.WithCancel(context.Background())
	m.draftHistoryCancel = cancel
	client, request, chatGeneration := m.client, m.historyLoadRequest, m.generation
	return func() tea.Msg {
		if loadCtx.Err() != nil {
			return nil
		}
		ctx, cancel := context.WithTimeout(loadCtx, 6*time.Second)
		defer cancel()
		// Each worker owns distinct result slots; only the command builds the map.
		results := make([]*bool, len(candidates))
		var pending sync.WaitGroup
		workers := min(4, len(candidates))
		for worker := range workers {
			pending.Go(func() {
				for i := worker; i < len(candidates) && ctx.Err() == nil; i += workers {
					if preview, err := client.HistoryPreview(ctx, candidates[i]); err == nil {
						results[i] = preview.HasMessages
						if results[i] == nil {
							// Older servers only expose excerpts and live activity.
							results[i] = new(preview.First != nil || preview.Last != nil || preview.Activity != nil)
						}
					}
				}
			})
		}
		pending.Wait()
		if loadCtx.Err() != nil {
			return nil
		}
		classified := make(map[string]bool)
		for i, known := range results {
			if known != nil {
				classified[candidates[i]] = *known
			}
		}
		return huddlesLoaded{request: request, draftHistories: &draftHistoriesLoaded{
			chatGeneration: chatGeneration, hasMessages: classified,
		}}
	}
}

func (m *model) syncHistoryPreviewWatch() {
	if m.previewWatch == nil {
		return
	}
	var uid string
	if m.err == nil && m.chat == nil && m.form == nil && !m.loading && !m.draftRecovery &&
		m.gitloom == nil && m.selected < len(m.huddles) && m.huddles[m.selected].Lifecycle != "created" &&
		m.historyLayout().previewRows > 0 {
		uid = m.selectedHuddleUID()
	}
	if uid == m.preview.watch.UID {
		return
	}
	m.preview.watch = pwkapi.PreviewWatch{UID: uid, WatchID: m.preview.watch.WatchID + 1}
	m.preview.live, m.preview.triedCommit = nil, ""
	m.previewWatch.set(m.preview.watch)
}

func (m *model) applyHistoryPreviewUpdate(update *pwkapi.StatusPreview) tea.Cmd {
	if update.PreviewWatch != m.preview.watch || m.chat != nil || m.selectedHuddleUID() != update.UID {
		return nil
	}
	m.preview.live = update
	return m.refreshCommittedPreview()
}

func (m *model) refreshCommittedPreview() tea.Cmd {
	live := m.preview.live
	if live == nil || live.Commit == "" || live.Commit == m.preview.Commit || live.Commit == m.preview.triedCommit {
		return nil
	}
	// If a read is in flight, its completion compares against the latest commit.
	return m.requestHistoryPreview(true)
}
