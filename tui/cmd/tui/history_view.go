package main

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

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
