package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

const gitBranchIcon = ""

type gitStats pwkapi.GitStats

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
	uid := c.huddle.UID
	client := m.client
	return func() tea.Msg {
		if stats, err := client.GitStats(ctx, uid, true); err == nil {
			result.stats = (*gitStats)(stats)
		}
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
	uid := m.huddles[m.selected].UID
	return func() tea.Msg {
		// Avoid scanning repos for intermediate rows when scrolling quickly.
		timer := time.NewTimer(120 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil
		}
		if stats, err := client.GitStats(ctx, uid, false); err == nil {
			result.stats = (*gitStats)(stats)
		}
		return result
	}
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

type compactGitRow struct {
	branch, files, added, removed string
}

func (g *gitStats) compactRow(width int) compactGitRow {
	if !g.hasSidebarStats() {
		return compactGitRow{}
	}
	r := compactGitRow{
		branch:  gitBranchIcon,
		added:   "+" + strconv.Itoa(g.Added),
		removed: "-" + strconv.Itoa(g.Removed),
	}
	branch := strings.TrimSpace(plain(g.Sidebar.Branch))
	branchMin := 0
	if branch != "" {
		branchMin = 2 // A space and at least one cell for the name.
	}
	remaining := width - ansi.StringWidth(r.branch) - len(r.added) - len(r.removed) - 2
	if remaining < branchMin {
		return compactGitRow{}
	}
	files := strconv.Itoa(g.Sidebar.Added+g.Sidebar.Removed+g.Sidebar.Modified) + " · "
	if filesWidth := ansi.StringWidth(files); remaining-filesWidth >= branchMin {
		r.files = files
		remaining -= filesWidth
	}
	if branch != "" {
		r.branch += " " + ansi.Truncate(branch, remaining-1, "…")
	}
	return r
}

func (r compactGitRow) render(s *screen) string {
	if r.branch == "" {
		return ""
	}
	line := s.muted(r.branch+" "+r.files) + s.paint(r.added, 32) + " " + s.paint(r.removed, 31)
	return strings.Repeat(" ", s.width-ansi.StringWidth(line)) + line
}

func (g *gitStats) sidebarRows(s *screen, panelWidth int) [sidebarGitHeight]string {
	var divergence string
	if g.Ahead != nil && *g.Ahead > 0 {
		divergence += " " + s.paint("↑"+sidebarCount(*g.Ahead, 7), 94)
	}
	if g.Behind != nil && *g.Behind > 0 {
		divergence += " " + s.paint("↓"+sidebarCount(*g.Behind, 7), 91)
	}
	branch := plain(g.Sidebar.Branch)
	if room := panelWidth - 1 - ansi.StringWidth(gitBranchIcon+divergence); branch != "" && room > 0 {
		branch = " " + middleEllipsis(branch, room)
	} else {
		branch = ""
	}
	branchLine := s.muted(gitBranchIcon+branch) + divergence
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
