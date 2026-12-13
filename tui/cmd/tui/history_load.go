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
	request    uint64
	cancel     context.CancelFunc
	refreshing bool
	err        error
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
	m.preview.historyPreview, m.preview.err = historyPreview{}, nil
	return m.requestHistoryPreview(false)
}

func (m *model) requestHistoryPreview(refresh bool) tea.Cmd {
	if m.preview.cancel != nil || len(m.huddles) == 0 || m.huddles[m.selected].Lifecycle == "created" {
		return nil
	}
	if refresh && m.historyLayout().previewRows == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.preview.cancel = cancel
	m.preview.refreshing = refresh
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
		result.preview, result.err = client.HistoryPreview(ctx, uid)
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

type historyWorkingTick struct{}

type historyWorkingLoaded struct {
	huddles            map[string]bool
	attention          map[string]bool
	failures           map[string]bool
	queues             map[string]int
	queueEpoch         uint64
	children           map[string]int
	runningChildren    map[string]int
	repoHuddleIDs      map[string]bool
	repoHuddlesChecked time.Time
	failed             bool
}

func nextHistoryWorkingTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return historyWorkingTick{} })
}

func (m model) fetchWorkingHuddles() tea.Cmd {
	inRepoChat := m.chat != nil && huddleInRepo(m.chat.huddle, m.repoRoot)
	return func() tea.Msg {
		ctx := context.Background()
		fetch := m.client.WorkingHuddles
		useStream := m.queueStreamStarting || m.queueStreamLive
		if useStream {
			fetch = m.client.WorkingHuddlesWithoutQueue
		}
		status, err := fetch(ctx)
		if err != nil {
			return historyWorkingLoaded{failed: true}
		}
		if useStream {
			status.Queues = nil // This request was not a queue refresh.
		}
		asSet := func(ids []string) map[string]bool {
			set := make(map[string]bool, len(ids))
			for _, id := range ids {
				set[id] = true
			}
			return set
		}
		if status.Attention == nil { // Older servers only return the working IDs.
			return historyWorkingLoaded{huddles: asSet(status.Working)}
		}
		msg := historyWorkingLoaded{
			huddles: asSet(status.Working), attention: asSet(status.Attention), failures: asSet(status.Failed),
			queues: status.Queues, queueEpoch: m.queueStreamEpoch, children: status.Children, runningChildren: status.RunningChildren,
		}
		// The status feed has only IDs. Refresh eligibility less often than status,
		// and only while there's something to count in the chat sidebar.
		if inRepoChat && len(status.Attention)+len(status.Failed) > 0 && time.Since(m.repoHuddlesChecked) >= 10*time.Second {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			huddles, err := fetchHuddleList(ctx, m.client, pwkapi.ListHuddlesOptions{TopLevel: true})
			msg.repoHuddlesChecked = time.Now()
			if err == nil {
				msg.repoHuddleIDs = make(map[string]bool)
				for _, h := range huddles {
					if !h.Archived && h.ParentUID == "" && huddleInRepo(h, m.repoRoot) {
						msg.repoHuddleIDs[h.UID] = true
					}
				}
			}
		}
		return msg
	}
}
