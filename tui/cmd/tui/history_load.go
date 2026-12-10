package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
)

type historyExcerpt struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type historyActivity struct {
	Thinking string    `json:"thinking"`
	ToolCall *toolCall `json:"toolCall"`
}

type historyPreview struct {
	First       *historyExcerpt  `json:"first"`
	Last        *historyExcerpt  `json:"last"`
	Activity    *historyActivity `json:"activity"`
	HasMessages *bool            `json:"hasMessages"`
}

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
	endpoint := m.serverURL + "/huddles/" + url.PathEscape(m.huddles[m.selected].UID) + "/history-preview"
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
		result.err = fetchHistoryPreview(ctx, client, endpoint, &result.preview)
		return result
	}
}

func fetchHistoryPreview(ctx context.Context, client *http.Client, endpoint string, preview *historyPreview) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("history preview: server returned %s", res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(preview)
}

// Only huddles with drafts need a history check. Keep those requests bounded so
// a large list or an unavailable worker cannot stall the startup screen.
func (m model) checkDraftHistories(huddles []huddle, drafts map[string]string) {
	var candidates []int
	for i, h := range huddles {
		if !h.unstarted() && m.includesHuddle(h) && strings.TrimSpace(drafts[h.UID]) != "" {
			candidates = append(candidates, i)
		}
	}
	if len(candidates) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var pending sync.WaitGroup
	workers := min(4, len(candidates))
	for worker := range workers {
		pending.Go(func() {
			for idx := worker; idx < len(candidates) && ctx.Err() == nil; idx += workers {
				h := &huddles[candidates[idx]]
				endpoint := m.serverURL + "/huddles/" + url.PathEscape(h.UID) + "/history-preview"
				var preview historyPreview
				if fetchHistoryPreview(ctx, m.client, endpoint, &preview) == nil {
					h.hasMessages = preview.HasMessages
					if h.hasMessages == nil {
						// Older servers only expose excerpts and live activity.
						h.hasMessages = new(preview.First != nil || preview.Last != nil || preview.Activity != nil)
					}
				}
			}
		})
	}
	pending.Wait()
}

type historyWorkingTick struct{}

type historyWorkingLoaded struct {
	huddles   map[string]bool
	attention map[string]bool
	failures  map[string]bool
	queues    map[string]int
	children  map[string]int
	failed    bool
}

func nextHistoryWorkingTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return historyWorkingTick{} })
}

func (m model) fetchWorkingHuddles() tea.Cmd {
	return func() tea.Msg {
		res, err := m.client.Get(m.serverURL + "/huddles/working?attention=true&queue=true&children=true")
		if err != nil {
			return historyWorkingLoaded{failed: true}
		}
		defer res.Body.Close()
		var payload json.RawMessage
		if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&payload) != nil {
			return historyWorkingLoaded{failed: true}
		}
		asSet := func(ids []string) map[string]bool {
			set := make(map[string]bool, len(ids))
			for _, id := range ids {
				set[id] = true
			}
			return set
		}
		if payload[0] == '[' { // Older servers only return the working IDs.
			var ids []string
			if json.Unmarshal(payload, &ids) != nil {
				return historyWorkingLoaded{failed: true}
			}
			return historyWorkingLoaded{huddles: asSet(ids)}
		}
		var status struct {
			Working   []string       `json:"working"`
			Failed    []string       `json:"failed"`
			Attention []string       `json:"needs_attention"`
			Queues    map[string]int `json:"queue_counts"`
			Children  map[string]int `json:"child_counts"`
		}
		if json.Unmarshal(payload, &status) != nil || status.Attention == nil {
			return historyWorkingLoaded{failed: true}
		}
		return historyWorkingLoaded{huddles: asSet(status.Working), attention: asSet(status.Attention), failures: asSet(status.Failed), queues: status.Queues, children: status.Children}
	}
}
