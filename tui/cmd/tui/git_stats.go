package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type gitStats struct {
	Added   int  `json:"added"`
	Removed int  `json:"removed"`
	Ahead   *int `json:"ahead"`
	Behind  *int `json:"behind"`
}

type gitStatsSelection struct {
	stats   *gitStats
	request uint64
	cancel  context.CancelFunc
}

func (g *gitStatsSelection) stop() {
	if g.cancel != nil {
		g.cancel()
		g.cancel = nil
	}
	g.stats = nil
}

type gitStatsLoaded struct {
	request uint64
	stats   *gitStats
}

func (m *model) loadGitStats() tea.Cmd {
	m.git.stop()
	if len(m.sessions) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.git.cancel = cancel
	m.git.request++
	result := gitStatsLoaded{request: m.git.request}
	client := m.client
	endpoint := m.serverURL + "/sessions/" + url.PathEscape(m.sessions[m.selected].UID) + "/git-stats"
	return func() tea.Msg {
		// Avoid scanning repos for intermediate rows when scrolling quickly.
		timer := time.NewTimer(120 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil
		}
		result.stats = fetchGitStats(ctx, client, endpoint)
		return result
	}
}

func fetchGitStats(ctx context.Context, client *http.Client, endpoint string) *gitStats {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil
	}
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	var payload struct {
		Git *gitStats `json:"git"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4<<10)).Decode(&payload) != nil {
		return nil
	}
	return payload.Git
}

func (g *gitStats) appendToHeader(s *screen, heading string) string {
	if g == nil {
		return heading
	}
	badge := s.paint(fmt.Sprintf("+%d", g.Added), 32) + " " + s.paint(fmt.Sprintf("-%d", g.Removed), 31)
	if g.Ahead != nil && *g.Ahead > 0 {
		badge += fmt.Sprintf(" ↑%d", *g.Ahead)
	}
	if g.Behind != nil && *g.Behind > 0 {
		badge += fmt.Sprintf(" ↓%d", *g.Behind)
	}
	space := s.width - ansi.StringWidth(heading) - ansi.StringWidth(badge)
	if space < 2 {
		return heading
	}
	return heading + strings.Repeat(" ", space) + badge
}
