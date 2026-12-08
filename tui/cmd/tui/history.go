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

type historyExcerpt struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type historyPreview struct {
	First *historyExcerpt `json:"first"`
	Last  *historyExcerpt `json:"last"`
}

type historySelection struct {
	historyPreview
	request uint64
	cancel  context.CancelFunc
	err     error
}

func (p *historySelection) stop() {
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
}

type historyPreviewLoaded struct {
	request uint64
	preview historyPreview
	err     error
}

func (m *model) loadHistoryPreview() tea.Cmd {
	m.preview.stop()
	m.preview.request++
	m.preview.historyPreview, m.preview.err = historyPreview{}, nil
	if len(m.sessions) == 0 || m.sessions[m.selected].Lifecycle == "created" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.preview.cancel = cancel
	request := m.preview.request
	client := m.client
	endpoint := m.serverURL + "/sessions/" + url.PathEscape(m.sessions[m.selected].UID) + "/history-preview"
	return func() tea.Msg {
		// Holding down a navigation key should not fetch every intermediate row.
		timer := time.NewTimer(120 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil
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

type historyWorkingTick struct{}

type historyWorkingLoaded struct{ sessions map[string]bool }

func nextHistoryWorkingTick() tea.Cmd {
	return tea.Tick(2*time.Second, func(time.Time) tea.Msg { return historyWorkingTick{} })
}

func (m model) fetchWorkingSessions() tea.Cmd {
	return func() tea.Msg {
		res, err := m.client.Get(m.serverURL + "/sessions/working")
		if err != nil {
			return historyWorkingLoaded{}
		}
		defer res.Body.Close()
		var ids []string
		if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&ids) != nil {
			return historyWorkingLoaded{}
		}
		working := make(map[string]bool, len(ids))
		for _, id := range ids {
			working[id] = true
		}
		return historyWorkingLoaded{sessions: working}
	}
}

const historyColumnGap = 3

type historyLayout struct {
	listWidth   int
	bodyRows    int
	previewRows int
	entryRows   int
}

func (m model) historyLayout() historyLayout {
	l := historyLayout{listWidth: m.width, bodyRows: max(1, m.height-4), entryRows: 2}
	switch {
	case m.width >= 76 && m.height >= 8:
		l.listWidth = min(50, m.width*2/5)
		l.previewRows = l.bodyRows
	case m.height >= 12:
		// Reserve two rows for the selected session. The preview uses up to
		// six rows, including a blank line on each side of the dots.
		l.previewRows = min(6, l.bodyRows-2)
	}
	if m.height < 10 {
		l.entryRows = 1
	}
	return l
}

func (l historyLayout) listRows(width int) int {
	if l.listWidth < width {
		return l.bodyRows
	}
	return l.bodyRows - l.previewRows
}

func (m model) pageSize() int {
	l := m.historyLayout()
	return max(1, l.listRows(m.width)/l.entryRows)
}

func historyServerLabel(serverURL string) string {
	u, err := url.Parse(serverURL)
	if err != nil || u.Host == "" {
		return ""
	}
	if !strings.EqualFold(u.Hostname(), "localhost") {
		return u.Host + u.EscapedPath()
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return ":" + port
}

func (m model) historyView() tea.View {
	s := newScreen(m.width)
	if m.height != 1 {
		heading := s.pwkLogo(m.kittyLogo && m.kittyLogoReady)
		if label := historyServerLabel(m.serverURL); label != "" {
			heading += s.muted(" (" + plain(label) + ")")
		}
		s.line(heading)
	}
	if m.height >= 7 {
		s.line("")
	}
	l := m.historyLayout()
	var list []string
	switch {
	case m.loading:
		list = []string{s.accent("◌ Loading sessions…")}
	case m.err != nil:
		list = []string{s.failure(m.err)}
	case len(m.sessions) == 0:
		list = []string{s.bold("No sessions yet"), s.muted("Press ") + s.accent("N") + s.muted(" to start a new session.")}
	default:
		list = m.historyList(s, l)
	}
	wide := l.listWidth < m.width
	hasSelection := !m.loading && m.err == nil && len(m.sessions) > 0
	var preview []string
	if hasSelection && l.previewRows > 0 {
		width := s.width
		if wide {
			width -= l.listWidth + historyColumnGap
		}
		preview = m.historyPreviewLines(s, width, l.previewRows, wide)
	}
	for row := 0; row < l.bodyRows; row++ {
		line := ""
		if row < len(list) {
			line = list[row]
		}
		if wide && hasSelection {
			line = ansi.Truncate(line, l.listWidth, "…")
			if row < len(preview) && preview[row] != "" {
				line += strings.Repeat(" ", l.listWidth+historyColumnGap-ansi.StringWidth(line)) + preview[row]
			}
		} else if i := row - l.listRows(m.width); hasSelection && i >= 0 && i < len(preview) {
			line = preview[i]
		}
		s.line(line)
	}
	if hasSelection {
		s.line(s.muted(fmt.Sprintf("%d of %d sessions", m.selected+1, len(m.sessions))))
	} else {
		s.line("")
	}
	s.line(s.muted("↑↓ move · Enter open · N new · Ctrl+, menu · r refresh · Ctrl+Q quit"))
	view := s.view()
	lines := strings.Split(strings.TrimSuffix(s.String(), "\n"), "\n")
	if m.height > 0 {
		lines = lines[:min(m.height, len(lines))]
	}
	view.Content = strings.Join(lines, "\n")
	if m.menuUID != "" {
		view.Content = m.renderSessionMenu(s, view.Content)
	}
	return view
}

func (m model) historyList(s *screen, l historyLayout) []string {
	var lines []string
	end := min(len(m.sessions), m.offset+m.pageSize())
	for i := m.offset; i < end; i++ {
		item := m.sessions[i]
		title := strings.TrimSpace(plain(item.Title))
		if title == "" {
			title = "Untitled session"
		}
		date, titleWidth := "", max(0, l.listWidth-2)
		if l.listWidth >= 28 && !item.CreatedAt.IsZero() {
			date = item.CreatedAt.Local().Format("02 Jan 06")
			titleWidth -= len(date) + 2
		}
		var indicator string
		if m.workingSessions[item.UID] && titleWidth >= 3 {
			indicator = s.paint("●", 32) + " "
			titleWidth -= 2
		}
		title = ansi.Truncate(title, titleWidth, "…")
		edge := "  "
		if i == m.selected {
			edge = s.accent("┃")
			if l.listWidth > 1 {
				edge += " "
			}
		}
		line := edge + indicator + title
		if date != "" {
			line += strings.Repeat(" ", l.listWidth-ansi.StringWidth(line)-len(date)) + s.muted(date)
		}
		lines = append(lines, line)
		if l.entryRows > 1 {
			lines = append(lines, edge+s.muted(ansi.Truncate(plain(item.CWD), max(1, l.listWidth-2), "…")))
		}
	}
	return lines
}

func (m model) historyPreviewLines(s *screen, width, rows int, wide bool) []string {
	lines := []string{s.paint("Conversation preview", 1, 33)}
	switch {
	case m.preview.cancel != nil:
		return append(lines, s.muted("Loading preview…"))
	case m.preview.err != nil:
		return append(lines, s.muted("Preview unavailable · r to retry"))
	}
	first, last := m.preview.First, m.preview.Last
	if first == nil && last == nil {
		return append(lines, s.muted("No messages yet"))
	}
	if first == nil {
		first, last = last, nil
	}
	budget := 1
	if last == nil {
		if wide && rows >= 6 {
			lines = append(lines, "")
			budget = min(5, rows-2)
		}
		return append(lines, previewExcerpt(s, first, width, budget)...)
	}
	separator := []string{s.muted("...")}
	if rows >= 6 {
		separator = []string{"", s.muted("..."), ""}
	}
	if wide && rows >= 9 {
		lines = append(lines, "")
		budget = min(5, (rows-len(lines)-len(separator))/2)
	}
	lines = append(lines, previewExcerpt(s, first, width, budget)...)
	lines = append(lines, separator...)
	return append(lines, previewExcerpt(s, last, width, budget)...)
}

func previewExcerpt(s *screen, excerpt *historyExcerpt, width, rows int) []string {
	label := "You  "
	if excerpt.Role == "assistant" {
		label = "Assistant  "
	}
	text := strings.Join(strings.Fields(plain(excerpt.Text)), " ")
	if rows == 1 {
		return []string{ansi.Truncate(s.accent(label)+text, width, "…")}
	}
	wrapped := strings.Split(ansi.Wrap(text, width, ""), "\n")
	if len(wrapped) > rows-1 {
		wrapped = wrapped[:rows-1]
		wrapped[rows-2] = ansi.Truncate(wrapped[rows-2], width-1, "") + "…"
	}
	return append([]string{s.accent(strings.TrimSpace(label))}, wrapped...)
}
