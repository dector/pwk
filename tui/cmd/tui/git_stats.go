package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type gitStats struct {
	Added   int              `json:"added"`
	Removed int              `json:"removed"`
	Ahead   *int             `json:"ahead"`
	Behind  *int             `json:"behind"`
	Sidebar *gitSidebarStats `json:"sidebar"`
}

type gitSidebarStats struct {
	Branch   string `json:"branch"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Modified int    `json:"modified"`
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

type sidebarGitLoaded struct {
	generation, request uint64
	stats               *gitStats
}

func (m model) loadSidebarGit() tea.Cmd {
	c := m.chat
	if m.client == nil || c.ctx == nil || c.huddle.CWD == "" {
		return nil
	}
	if c.git.cancel != nil {
		c.git.cancel()
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.git.cancel = cancel
	c.git.request++
	result := sidebarGitLoaded{generation: c.generation, request: c.git.request}
	endpoint := m.serverURL + "/huddles/" + url.PathEscape(c.huddle.UID) + "/git-stats?view=sidebar"
	client := m.client
	return func() tea.Msg {
		result.stats = fetchGitStats(ctx, client, endpoint)
		return result
	}
}

type gitStatsLoaded struct {
	request uint64
	stats   *gitStats
}

func (m *model) loadGitStats() tea.Cmd {
	m.git.stop()
	if len(m.huddles) == 0 {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.git.cancel = cancel
	m.git.request++
	result := gitStatsLoaded{request: m.git.request}
	client := m.client
	endpoint := m.serverURL + "/huddles/" + url.PathEscape(m.huddles[m.selected].UID) + "/git-stats"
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

func (g *gitStats) badge(s *screen) string {
	if g == nil {
		return ""
	}
	badge := s.paint(fmt.Sprintf("+%d", g.Added), 32) + " " + s.paint(fmt.Sprintf("-%d", g.Removed), 31)
	if g.Ahead != nil && *g.Ahead > 0 {
		badge += " " + s.paint(fmt.Sprintf("↑%d", *g.Ahead), 94)
	}
	if g.Behind != nil && *g.Behind > 0 {
		badge += " " + s.paint(fmt.Sprintf("↓%d", *g.Behind), 91)
	}
	return badge
}

func (g *gitStats) hasSidebarStats() bool {
	return g != nil && g.Sidebar != nil
}

func (g *gitStats) sidebarRows(s *screen, panelWidth int) [sidebarGitHeight]string {
	const branchIcon = ""
	var divergence string
	if g.Ahead != nil && *g.Ahead > 0 {
		divergence += " " + s.paint("↑"+sidebarCount(*g.Ahead, 7), 94)
	}
	if g.Behind != nil && *g.Behind > 0 {
		divergence += " " + s.paint("↓"+sidebarCount(*g.Behind, 7), 91)
	}
	branch := plain(g.Sidebar.Branch)
	if room := panelWidth - 1 - ansi.StringWidth(branchIcon+divergence); branch != "" && room > 0 {
		branch = " " + middleEllipsis(branch, room)
	} else {
		branch = ""
	}
	branchLine := s.muted(branchIcon+branch) + divergence
	branchLine = strings.Repeat(" ", panelWidth-ansi.StringWidth(branchLine)) + branchLine

	const labelWidth = len("Files")
	const labelGap = "  "
	type styledCount struct {
		text  string
		color ansi.Attr
	}
	formatCounts := func(digitWidth int, values ...int) []styledCount {
		counts := make([]styledCount, len(values))
		for i, value := range values {
			color := [...]ansi.Attr{32, 31, 33}[i]
			if value == 0 {
				color = 90
			}
			counts[i] = styledCount{string("+-~"[i]) + sidebarCount(value, digitWidth), color}
		}
		return counts
	}
	var files, lines []styledCount
	var columns [3]int
	var width int
	measure := func(digitWidth int) {
		files = formatCounts(digitWidth, g.Sidebar.Added, g.Sidebar.Removed, g.Sidebar.Modified)
		lines = formatCounts(digitWidth, g.Added, g.Removed)
		columns = [3]int{max(len(files[0].text), len(lines[0].text)), max(len(files[1].text), len(lines[1].text)), len(files[2].text)}
		width = columns[0] + columns[1] + columns[2] + 2 // Two spaces between the three columns.
	}
	countRoom := panelWidth - labelWidth - len(labelGap)
	measure(countRoom)
	if width > countRoom {
		// Each column also needs a sign, plus two spaces between columns.
		measure(min(5, (countRoom-5)/3))
	}
	indent := strings.Repeat(" ", countRoom-width)
	row := func(label string, counts []styledCount) string {
		out := indent + s.muted(label) + labelGap
		for i, count := range counts {
			if i > 0 {
				out += " "
			}
			out += strings.Repeat(" ", columns[i]-len(count.text))
			out += s.paint(count.text, count.color)
		}
		return out
	}
	return [sidebarGitHeight]string{
		branchLine,
		row("Files", files),
		row("Lines", lines),
	}
}

func middleEllipsis(text string, width int) string {
	if width <= 0 {
		return ""
	}
	size := ansi.StringWidth(text)
	if size <= width {
		return text
	}
	left := width / 2
	right := width - 1 - left
	suffix := ansi.TruncateLeft(text, size-right, "")
	if ansi.StringWidth(suffix) > right {
		// TruncateLeft can retain a wide grapheme that straddles the cut.
		suffix = ansi.TruncateLeft(suffix, 1, "")
	}
	return ansi.Truncate(text, left, "") + "…" + suffix
}

// Keep ordinary counts exact; abbreviate only when they would crowd the sidebar.
func sidebarCount(n, width int) string {
	text := strconv.Itoa(n)
	if len(text) <= width {
		return text
	}
	for _, unit := range "kMBTPE" {
		n /= 1000
		if text = strconv.Itoa(n) + string(unit); len(text) <= width {
			return text
		}
	}
	return text
}
