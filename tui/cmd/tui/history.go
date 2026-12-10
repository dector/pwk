package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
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

func (m model) selectedHuddleWorking() bool {
	return m.selected < len(m.huddles) && m.workingHuddles[m.huddles[m.selected].UID]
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

const (
	historyColumnGap = 5
	historyEntryGap  = 1
)

type historyLayout struct {
	listWidth   int
	headerRows  int
	bodyRows    int
	previewRows int
	entryRows   int
	largeLogo   bool
	showMotto   bool
}

func (m model) historyLayout() historyLayout {
	l := historyLayout{listWidth: m.width, entryRows: 2}
	wide := m.width >= 76 && m.height >= 8
	if wide {
		l.listWidth = min(50, m.width*2/5)
	}
	if m.height != 1 {
		l.headerRows = 1
		if m.height >= 7 {
			l.headerRows++ // Space below the branding, or the current history mode.
			l.showMotto = m.historyMotto != ""
			if l.showMotto {
				l.headerRows++
			}
		}
		l.largeLogo = m.kittyLogo && mainPageGraphic.fits(l.listWidth, m.height-l.headerRows-2)
		if l.largeLogo {
			l.headerRows += mainPageGraphic.rows - 1
		}
	}
	l.bodyRows = max(1, m.height-l.headerRows-2)
	switch {
	case wide:
		l.previewRows = l.headerRows + l.bodyRows
	case m.height >= 12:
		// Reserve two rows for the selected huddle in stacked mode.
		l.previewRows = min(7, l.bodyRows-2)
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
	return max(1, (l.listRows(m.width)+historyEntryGap)/(l.entryRows+historyEntryGap))
}

func historyServerLabel(serverURL string) string {
	u, err := url.Parse(serverURL)
	if err != nil || u.Host == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	if strings.EqualFold(u.Hostname(), "localhost") {
		return ":" + port
	}
	return net.JoinHostPort(u.Hostname(), port)
}

func (m *model) loadHistorySelection() tea.Cmd {
	if m.draftRecovery {
		return nil
	}
	return tea.Batch(m.loadHistoryPreview(), m.loadGitStats())
}

func (m model) selectedHuddleUID() string {
	if m.selected < len(m.huddles) {
		return m.huddles[m.selected].UID
	}
	return ""
}

func (m *model) setHistoryList(huddles []huddle, selectedUID string) {
	m.huddles = huddles
	for i, h := range huddles {
		if h.UID == selectedUID {
			m.selected = i
			break
		}
	}
	m.keepSelectionVisible()
}

func (m model) inCurrentHistory() bool {
	return !m.showArchived && !m.showCompleted && !m.draftRecovery && m.subHuddleParent() == ""
}

func (m model) inActiveView() bool {
	return m.showActiveOnly && m.inCurrentHistory()
}

func (m model) includesHuddle(h huddle) bool {
	if parent := m.subHuddleParent(); parent != "" {
		return h.ParentUID == parent
	}
	if h.ParentUID != "" || !m.includesRepoHuddle(h) {
		return false
	}
	switch {
	case m.showArchived || m.showCompleted:
		return true
	case m.headlessOnly:
		return h.Headless
	default:
		return m.showHeadless || !h.Headless
	}
}

func (m model) historyDraftText(uid string) string {
	if c := m.drafts[uid]; c != nil {
		return c.draft
	}
	return m.savedDrafts[uid]
}

func (h huddle) unstarted() bool {
	return h.Lifecycle == "created" || h.Lifecycle == "preview"
}

func (h huddle) withoutMessages() bool {
	if h.hasMessages != nil {
		return !*h.hasMessages
	}
	return h.unstarted()
}

func (m model) needsDraftHistory(uid string) bool {
	if strings.TrimSpace(m.historyDraftText(uid)) == "" {
		return false
	}
	for _, h := range m.historyCandidates {
		if h.UID == uid {
			return h.hasMessages == nil && !h.unstarted()
		}
	}
	return false
}

func (m model) visibleHistoryHuddles() []huddle {
	var visible []huddle
	for _, h := range m.historyCandidates {
		hasDraft := strings.TrimSpace(m.historyDraftText(h.UID)) != ""
		if m.draftsOnly {
			if !hasDraft {
				continue
			}
		} else if hasDraft && h.withoutMessages() && !m.includeDraftOnly {
			continue
		}
		if !m.inActiveView() || h.NeedsAttention || hasDraft {
			visible = append(visible, h)
		}
	}
	return visible
}

// Keep the same huddle selected when a poll adds or removes other rows.
func (m *model) applyHistoryFilter() bool {
	uid := m.selectedHuddleUID()
	m.setHistoryList(m.visibleHistoryHuddles(), uid)
	if m.menuUID != "" && !m.archiving && m.selectedHuddleUID() != m.menuUID {
		m.closeHuddleMenu()
	}
	return m.selectedHuddleUID() != uid
}

func (m model) refreshHistory() (tea.Model, tea.Cmd) {
	cmd := m.reloadHistory()
	return m, cmd
}

func (m *model) reloadHistory() tea.Cmd {
	m.loading, m.err, m.historyDirty = true, nil, false
	m.preview.stop()
	m.git.stop()
	return m.fetchHuddles()
}

func (m model) switchHistory(archived, completed bool) (tea.Model, tea.Cmd) {
	m.showArchived, m.showCompleted = archived, completed
	m.huddles, m.historyCandidates, m.selected, m.offset = nil, nil, 0, 0
	return m.refreshHistory()
}

func (m model) historyHeader(s *screen, l historyLayout) []string {
	if l.headerRows == 0 {
		return nil
	}
	var detail string
	switch {
	case m.subHuddleParent() != "":
		detail = "Sub-huddles · " + m.subHuddleParentLabel()
	case m.draftRecovery:
		detail = "Local draft recovery"
	case m.showArchived:
		detail = "Archived huddles"
	case m.showCompleted:
		detail = "Completed huddles"
	case m.inActiveView() && m.inRepoView():
		detail = "Attention or drafts · This repo"
	case m.inActiveView():
		detail = "Attention or drafts · All repos"
	case m.inRepoView():
		detail = "Repository huddles"
	case m.showAllRepos:
		detail = "All active huddles"
	}
	if m.inCurrentHistory() {
		var drafts string
		if m.draftsOnly {
			drafts = "Drafts only"
		} else if m.includeDraftOnly {
			drafts = "Including draft-only huddles"
		}
		if drafts != "" {
			if detail != "" {
				drafts += " · " + detail
			}
			detail = drafts
		}
		var scope string
		if m.headlessOnly {
			scope = "Headless only"
		} else if m.showHeadless {
			scope = "Including headless"
		}
		if scope != "" {
			if detail != "" {
				detail = scope + " · " + detail
			} else {
				detail = scope
			}
		}
	}
	center := func(line string) string {
		if line == "" {
			return ""
		}
		line = ansi.Truncate(line, l.listWidth, "…")
		return strings.Repeat(" ", max(0, l.listWidth-ansi.StringWidth(line))/2) + line
	}
	var header []string
	title := s.slashedWordmark()
	if l.largeLogo {
		const gap = "  "
		groupWidth := mainPageGraphic.cols + len(gap) + ansi.StringWidth(title)
		indent := strings.Repeat(" ", (l.listWidth-groupWidth)/2)
		header = mainPageGraphic.slotRows(s, indent, m.kittyMainLogoReady, m.kittyLogoFailed)
		header[len(header)/2] += gap + title
	} else {
		title = s.brandPurple("✧") + " " + title
		if l.headerRows == 1 && detail != "" {
			title += s.muted(" · " + detail)
		}
		header = append(header, center(title))
	}
	if l.showMotto {
		header = append(header, center(s.mottoColor(m.historyMotto)))
	}
	if len(header) < l.headerRows {
		header = append(header, center(s.muted(detail)))
	}
	return header
}

func (m model) historyView() tea.View {
	s := newScreen(m.width)
	l := m.historyLayout()
	header := m.historyHeader(s, l)
	var list []string
	switch {
	case m.loading:
		list = []string{s.accent("◌ Loading huddles…")}
	case m.err != nil && !m.draftRecovery:
		list = []string{s.failure(m.err)}
	case len(m.huddles) == 0:
		list = m.historyEmptyLines(s, l.bodyRows)
	default:
		list = m.historyList(s, l)
	}
	wide := l.listWidth < m.width
	hasSelection := !m.loading && (m.err == nil || m.draftRecovery) && len(m.huddles) > 0
	var preview []string
	if hasSelection && l.previewRows > 0 {
		width := s.width
		if wide {
			width -= l.listWidth + historyColumnGap
		}
		rows := l.previewRows
		// Leave at least three rows for the conversation and its spacing.
		badge := m.git.stats.badge(s)
		if m.draftRecovery || rows < 5 || ansi.StringWidth(badge) > width {
			badge = ""
		}
		if badge != "" {
			rows -= 2
		}
		preview = m.historyPreviewLines(s, width, rows, wide)
		if wide && len(preview) > 0 && preview[0] == "" {
			preview = preview[1:]
		}
		if badge != "" {
			preview = append([]string{"", badge}, preview...)
		}
	}
	selectedRow := l.headerRows + (m.selected-m.offset)*(l.entryRows+historyEntryGap) + l.entryRows - 1
	railEnd := min(l.previewRows, max(10, selectedRow+1, len(preview))) - 1
	address := plain(historyServerLabel(m.serverURL))
	for row := 0; row < l.headerRows+l.bodyRows; row++ {
		line := ""
		bodyRow := row - l.headerRows
		if bodyRow < 0 {
			line = header[row]
		} else if bodyRow < len(list) {
			line = list[bodyRow]
		}
		var previewLine string
		if wide && hasSelection && row <= railEnd {
			line = ansi.Truncate(line, l.listWidth, "…")
			padding := " "
			if s.styled && row > selectedRow-l.entryRows && row <= selectedRow {
				padding = historySelectionEdge.Styled("▌")
			}
			line += strings.Repeat(" ", l.listWidth-ansi.StringWidth(line)) + padding + historyConnector(s, row, selectedRow, railEnd)
			if row < len(preview) && preview[row] != "" {
				previewLine = " " + preview[row]
			}
		} else if i := bodyRow - l.listRows(m.width); !wide && hasSelection && i >= 0 && i < len(preview) {
			line = preview[i]
		}
		if row == 0 && len(header) > 0 && address != "" {
			// Keep the left header and connector intact; only shorten preview text.
			width := s.width - ansi.StringWidth(address) - ansi.StringWidth(line)
			if width >= 2 {
				previewLine = ansi.Truncate(previewLine, width-2, "…")
				previewLine += strings.Repeat(" ", width-ansi.StringWidth(previewLine)) + s.muted(address)
			}
		}
		s.line(line + previewLine)
	}
	views := ""
	if !m.loading && m.inCurrentHistory() {
		views = "vd drafts only · vD show draft-only"
		if m.draftsOnly {
			views = "vd exit drafts · vD show mixed"
		} else if m.includeDraftOnly {
			views = "vd drafts only · vD hide draft-only"
		}
		if m.inActiveView() {
			views += " · va full list"
		} else {
			views += " · va view active"
		}
		if m.inRepoView() {
			views += " · vr view all"
		} else if m.repoRoot != "" {
			views += " · vr view in repository"
		}
		views += " · vh headless only · vH mixed"
	}
	if m.viewPrefix {
		s.line(s.muted("vd drafts only · vD toggle draft-only · vh headless only · vH mixed · va attention · vr repo · vc completed · vA archived"))
	} else if m.noRepoNotice {
		s.line(s.muted("Not in a Git repository"))
	} else if hasSelection && m.draftRecovery {
		s.line(s.muted(fmt.Sprintf("Server unavailable · %d of %d local drafts", m.selected+1, len(m.huddles))))
	} else if hasSelection {
		position := fmt.Sprintf("%d of %d huddles", m.selected+1, len(m.huddles))
		item := m.huddles[m.selected]
		if m.failedHuddles[item.UID] {
			position += " · " + historyFailedIcon + " Run failed"
		}
		if item.NeedsAttention {
			position += " · " + historyAttentionIcon + " Reply ready"
		}
		if views != "" {
			position += " · " + views
		}
		s.line(s.muted(position))
	} else {
		s.line("")
	}
	footer := "Ctrl+, menu · Ctrl+R refresh · Ctrl+Q quit"
	if m.draftRecovery && hasSelection {
		footer = "↑↓ move · Enter recover · " + footer
	} else if m.subHuddleParent() != "" || m.showArchived || m.showCompleted {
		footer = "Esc back · " + footer
		if hasSelection {
			footer = "↑↓ move · Enter open · " + footer
		}
	} else if hasSelection {
		footer = "↑↓ move · Enter open · N new · vc completed · vA archived · " + footer
	} else if views != "" {
		footer += " · " + views
	}
	s.line(s.muted(footer))
	view := s.view()
	lines := strings.Split(strings.TrimSuffix(s.String(), "\n"), "\n")
	if m.height > 0 {
		lines = lines[:min(m.height, len(lines))]
	}
	view.Content = strings.Join(lines, "\n")
	if m.rename != nil {
		return m.renderRenameDialog(s, view)
	}
	if m.huddleMenuOpen() {
		view.Content = m.renderHuddleMenu(s, view.Content)
	}
	return view
}

func historyConnector(s *screen, row, selectedRow, end int) string {
	branch := row == selectedRow
	connector := "  │"
	switch {
	case row == 0 && branch:
		connector = "──┬"
	case row == end && branch:
		connector = "──┴"
	case row == 0:
		connector = "  ╭"
	case row == end:
		connector = "  ╰"
	case branch:
		connector = "──┤"
	}
	if !s.styled {
		return connector
	}
	return ansi.NewStyle(1).ForegroundColor(ansi.RGBColor{R: 128, G: 107, B: 84}).Styled(connector)
}

var historyPreviewColor = ansi.RGBColor{R: 168, G: 132, B: 74}
var historyPreviewStyle = ansi.NewStyle(1).ForegroundColor(historyPreviewColor)

func historyPreviewAccent(s *screen, text string) string {
	if !s.styled {
		return text
	}
	return historyPreviewStyle.Styled(text)
}

func (m model) historyEmptyLines(s *screen, rows int) []string {
	hint := func(key, label string) string {
		return s.paint(key, 94) + s.muted(" - "+label)
	}
	lines := []string{s.bold("No huddles available"), hint("N", "create"), hint("vA", "view archived"), hint("vc", "view completed")}
	if m.subHuddleParent() != "" {
		lines = []string{s.bold("No sub-huddles"), hint("Esc", "back")}
	} else if m.showArchived {
		lines = []string{s.bold("No archived huddles"), hint("Esc", "back")}
	} else if m.showCompleted {
		lines = []string{s.bold("No completed huddles"), hint("Esc", "back")}
	} else if m.inActiveView() {
		lines[0] = s.bold("No huddles with replies ready or drafts")
	} else if m.inRepoView() {
		lines[0] = s.bold("No huddles in this repository")
	}
	if m.inCurrentHistory() && m.draftsOnly {
		lines = []string{s.bold("No drafts match this view"), hint("vd", "exit drafts"), hint("vD", "show mixed list")}
	} else if m.inCurrentHistory() && m.headlessOnly {
		lines[0] = s.bold("No headless huddles match this view")
	}
	lines = lines[:min(rows, len(lines))]
	centered := make([]string, (rows-len(lines))/2)
	for _, line := range lines {
		line = ansi.Truncate(line, s.width, "…")
		centered = append(centered, strings.Repeat(" ", (s.width-ansi.StringWidth(line))/2)+line)
	}
	return centered
}

func (m model) historyList(s *screen, l historyLayout) []string {
	location := m.config.displayLocation()
	var lines []string
	end := min(len(m.huddles), m.offset+m.pageSize())
	for i := m.offset; i < end; i++ {
		if i > m.offset {
			lines = append(lines, make([]string, historyEntryGap)...)
		}
		item := m.huddles[i]
		title := strings.TrimSpace(plain(item.Title))
		if title == "" {
			title = "Untitled huddle"
		}
		if item.Completed {
			title += " [done]"
		}
		if item.Archived && m.subHuddleParent() != "" {
			title += " [archived]"
		}
		if item.Headless && m.subHuddleParent() == "" {
			title = "[Headless] " + title
		}
		hasDraft := strings.TrimSpace(m.historyDraftText(item.UID)) != ""
		if hasDraft && item.withoutMessages() {
			title = "[Draft] " + title
			hasDraft = false // The label replaces the draft marker for these rows.
		}
		date := ""
		if l.listWidth >= 28 && !item.CreatedAt.IsZero() {
			date = item.CreatedAt.In(location).Format("02 Jan 06")
		}
		selected := i == m.selected
		lines = append(lines, historyListRow(s, l.listWidth, title, date, selected, false, m.workingHuddles[item.UID], m.failedHuddles[item.UID], item.NeedsAttention, hasDraft, m.queuedPrompts[item.UID], item.ChildCount))
		if l.entryRows > 1 {
			clock := ""
			if date != "" && !item.UpdatedAt.IsZero() {
				clock = item.UpdatedAt.In(location).Format("15:04")
			}
			lines = append(lines, historyListRow(s, l.listWidth, plain(item.CWD), clock, selected, true, false, false, false, false, 0, 0))
		}
	}
	return lines
}

var (
	historySelectionBackground = ansi.RGBColor{R: 70, G: 58, B: 44}
	historySelectionEdge       = ansi.NewStyle().ForegroundColor(historySelectionBackground)
)

func historyListRow(s *screen, width int, text, stamp string, selected, detail, working, failed, attention, hasDraft bool, queued, children int) string {
	padding := ""
	if width >= 4 {
		padding = " "
	}
	textWidth := width - len(padding)
	if stamp != "" {
		textWidth -= len(stamp) + 2
	}
	marker := ""
	if selected && !s.styled && !detail {
		marker = "◆"
		if textWidth >= 3 {
			marker = " " + marker
		}
		textWidth -= ansi.StringWidth(marker)
	}
	badge, badgeColor := "", ansi.BrightBlue
	switch {
	case failed:
		badge, badgeColor = historyFailedIcon+" ", ansi.BrightRed
	case working:
		badge = historyRunningIcon + " "
	}
	if badgeWidth := ansi.StringWidth(badge); textWidth > badgeWidth {
		textWidth -= badgeWidth
	} else {
		badge = ""
	}
	ready := ""
	if attention && textWidth > 2 {
		ready = historyAttentionIcon + " "
		textWidth -= 2
	}
	draft := ""
	if hasDraft && textWidth > 2 {
		draft = "* "
		textWidth -= len(draft)
	}
	countBadge := func(icon string, count int) string {
		if count > 0 {
			label := " " + icon + " " + strconv.Itoa(count)
			if cells := ansi.StringWidth(label); textWidth > cells {
				textWidth -= cells
				return label
			}
		}
		return ""
	}
	counts := countBadge(historyQueueIcon, queued) + countBadge(historyChildrenIcon, children)
	text = ansi.Truncate(text, textWidth, "…")
	gap := ""
	if stamp != "" || (selected && s.styled) {
		gap = strings.Repeat(" ", width-len(padding)-ansi.StringWidth(badge+ready+draft+text+counts+marker)-len(stamp))
	}
	if !s.styled {
		return padding + badge + ready + draft + text + counts + marker + gap + stamp
	}

	textStyle := ansi.NewStyle().ForegroundColor(composerGold)
	stampStyle := ansi.NewStyle(2)
	if detail {
		textStyle = ansi.NewStyle(2)
	}
	if selected {
		if padding != "" {
			padding = historySelectionEdge.Styled("▐")
		}
		metadata := ansi.RGBColor{R: 201, G: 192, B: 176}
		textStyle = ansi.NewStyle(1).ForegroundColor(composerGold)
		stampStyle = ansi.NewStyle().ForegroundColor(metadata)
		if detail {
			textStyle = stampStyle
			stampStyle = ansi.NewStyle(1).ForegroundColor(metadata)
		}
	}
	paint := func(value string, style ansi.Style) string {
		if value == "" {
			return ""
		}
		if selected {
			style = style.BackgroundColor(historySelectionBackground)
		}
		return style.Styled(value)
	}
	return padding + paint(badge, ansi.NewStyle(1).ForegroundColor(badgeColor)) +
		paint(ready, ansi.NewStyle(1).ForegroundColor(ansi.BrightGreen)) +
		paint(draft, ansi.NewStyle(2)) + paint(text, textStyle) + paint(counts, stampStyle) + paint(gap, nil) + paint(stamp, stampStyle)
}

const (
	historyRunningIcon   = "\ueba6" // nf-cod-play_circle
	historyFailedIcon    = "!"
	historyAttentionIcon = "✓"
	historyChildrenIcon  = "\U000f04aa" // nf-md-sitemap
	historyQueueIcon     = "\U000f012d"
	historyRobotIcon     = "\U000f06a9" // nf-md-robot
	previewUserLabel     = "\uf007 You"
	previewBotLabel      = historyRobotIcon + " Assistant"
)

func (m model) historyPreviewLines(s *screen, width, rows int, wide bool) []string {
	draft := draftPreviewLines(m.historyDraftText(m.selectedHuddleUID()), width)
	if len(draft) == 0 {
		if m.draftRecovery {
			return nil
		}
		if lines := m.historyConversationLines(s, width, rows, wide); len(lines) > 0 {
			return lines
		}
		return []string{"", s.muted("No messages yet")}
	}

	if wide {
		rows++ // The side-by-side layout drops the leading blank.
	}
	limit := min(3, len(draft))
	var lines []string
	if !m.draftRecovery {
		// Reserve at least the leading blank and the latest message or status.
		lines = m.historyConversationLines(s, width, max(2, rows-limit), wide)
		for len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	if len(lines) == 0 || rows-len(lines) > limit {
		lines = append(lines, "")
	}
	if room := min(limit, rows-len(lines)); room > 0 {
		if len(draft) > room {
			draft = draft[:room]
			draft[room-1] = ansi.Truncate(draft[room-1], width-1, "") + "…"
		}
		for _, line := range draft {
			lines = append(lines, s.muted(line))
		}
	}
	return lines
}

func draftPreviewLines(text string, width int) []string {
	if width < 1 {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = plain(line)
	}
	if text = strings.TrimSpace(strings.Join(lines, "\n")); text == "" {
		return nil
	}
	return strings.Split(ansi.Wrap(text, width, ""), "\n")
}

func (m model) historyConversationLines(s *screen, width, rows int, wide bool) []string {
	switch {
	case m.preview.cancel != nil && !m.preview.refreshing:
		return []string{"", s.muted("Loading preview…")}
	case m.preview.err != nil:
		return []string{"", s.muted("Preview unavailable · Ctrl+R to retry")}
	}
	first, last := m.preview.First, m.preview.Last
	if last == nil {
		first, last = nil, first
	}
	var activity []string
	if latest := m.preview.Activity; latest != nil && m.selectedHuddleWorking() {
		if latest.ToolCall != nil {
			activity = s.toolSummaryLines(*latest.ToolCall, width)
		} else {
			activity = s.thinkingLines(latest.Thinking, width, true)
		}
		// Leave room for the latest excerpt (or Assistant label) and two blank rows.
		room := rows - 3
		if first != nil && rows > 5 {
			room -= 2 // Keep the first excerpt and the leading blank row.
		}
		activity = activity[:min(len(activity), max(0, room))]
	}
	if last == nil {
		if len(activity) != 0 {
			return append([]string{"", historyPreviewAccent(s, previewBotLabel), ""}, activity...)
		}
		return nil
	}

	rows -= len(activity)
	budget := 1
	var lines []string
	if first != nil && rows >= 5 {
		if wide && rows >= 9 {
			budget = min(5, (rows-5)/2) // Three separator rows and two outer blanks.
		}
		lines = append([]string{""}, previewExcerpt(s, first, width, budget)...)
		if rows >= 7 {
			lines = append(lines, "", s.muted("..."))
		}
	} else if wide && rows >= 6 {
		budget = min(5, rows-2)
	}
	lines = append(lines, "")
	lines = append(lines, previewExcerpt(s, last, width, budget)...)
	return append(append(lines, ""), activity...)
}

func previewExcerpt(s *screen, excerpt *historyExcerpt, width, rows int) []string {
	label := previewUserLabel
	if excerpt.Role == "assistant" {
		label = previewBotLabel
	}
	text := strings.Join(strings.Fields(plain(excerpt.Text)), " ")
	if rows == 1 {
		return []string{ansi.Truncate(historyPreviewAccent(s, label)+"  "+text, width, "…")}
	}
	wrapped := strings.Split(ansi.Wrap(text, width, ""), "\n")
	if len(wrapped) > rows-1 {
		wrapped = wrapped[:rows-1]
		wrapped[rows-2] = ansi.Truncate(wrapped[rows-2], width-1, "") + "…"
	}
	return append([]string{historyPreviewAccent(s, label)}, wrapped...)
}
