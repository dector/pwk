package main

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	historyColumnGap     = 5
	historyEntryGap      = 1
	historyBrandGap      = "  "
	historyWordmarkWidth = len("/pwk")
)

type historyLayout struct {
	listWidth     int
	headerRows    int
	bodyRows      int
	previewRows   int
	entryRows     int
	largeLogo     bool
	showMotto     bool
	contextLabel  string
	contextIsPath bool
	logoTextStart int // Nonzero when the wordmark and context label sit beside a left-aligned logo.
}

func (m model) historyLayout() historyLayout {
	l := historyLayout{listWidth: m.width, entryRows: 2}
	wide := m.width >= 76 && m.height >= 8
	if wide {
		l.listWidth = min(50, m.width*2/5)
	}
	if m.inCurrentHistory() && !m.showAllRepos && !m.showActiveOnly &&
		!m.draftsOnly && !m.includeDraftOnly && !m.headlessOnly && !m.showHeadless {
		l.contextLabel = m.localProjectName
		if l.contextLabel == "" {
			l.contextLabel = m.launchDir
			l.contextIsPath = true
		}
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
			start := mainPageGraphic.cols + len(historyBrandGap)
			if l.contextLabel != "" && l.listWidth > start+historyWordmarkWidth+len(historyBrandGap) {
				l.logoTextStart = start
				if l.showMotto {
					l.headerRows-- // The motto shares the last logo row.
				}
			}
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
	center := func(line string, width int) string {
		if line == "" {
			return ""
		}
		line = ansi.Truncate(line, width, "…")
		return strings.Repeat(" ", max(0, width-ansi.StringWidth(line))/2) + line
	}
	contextLabel := func(room int) string {
		width := room - len(historyBrandGap)
		if l.contextLabel == "" || width <= 0 {
			return ""
		}
		label := l.contextLabel
		if !l.contextIsPath {
			label = ansi.Truncate(label, width, "…")
		} else if size := ansi.StringWidth(label); size > width {
			// If the cut lands inside a wide glyph, move it past that glyph.
			for drop := size - width + 1; ; drop++ {
				suffix := ansi.TruncateLeft(label, drop, "")
				if ansi.StringWidth(suffix) < width {
					label = "…" + suffix
					break
				}
			}
		}
		return strings.Repeat(" ", room-ansi.StringWidth(label)) + s.muted(label)
	}
	firstRowWidth := l.listWidth
	if l.listWidth == m.width {
		if address := historyServerLabel(m.serverURL); address != "" {
			firstRowWidth -= ansi.StringWidth(address) + 2
		}
	}
	var header []string
	mottoStart, mottoEnd := 0, l.listWidth
	title := s.slashedWordmark()
	if l.largeLogo {
		groupWidth := mainPageGraphic.cols + len(historyBrandGap) + historyWordmarkWidth
		if l.logoTextStart != 0 {
			label := contextLabel(firstRowWidth - groupWidth)
			if label == "" {
				label = contextLabel(l.listWidth - groupWidth)
			}
			header = mainPageGraphic.slotRows(s, "", m.kittyMainLogoReady, m.kittyLogoFailed)
			header[0] += historyBrandGap + title + label
			mottoStart = l.logoTextStart
		} else {
			indent := strings.Repeat(" ", (l.listWidth-groupWidth)/2)
			header = mainPageGraphic.slotRows(s, indent, m.kittyMainLogoReady, m.kittyLogoFailed)
			header[len(header)/2] += historyBrandGap + title
		}
	} else {
		const logo = "✧"
		title = s.brandPurple(logo) + " " + title
		if l.headerRows == 1 && detail != "" {
			title += s.muted(" · " + detail)
		}
		if label := contextLabel(firstRowWidth - ansi.StringWidth(title)); label != "" {
			header = append(header, title+label)
			mottoStart, mottoEnd = ansi.StringWidth(logo)+1, firstRowWidth
		} else {
			header = append(header, center(title, l.listWidth))
		}
	}
	if l.showMotto {
		width := mottoEnd - mottoStart
		if l.logoTextStart != 0 {
			lines := strings.Split(ansi.Wrap(m.historyMotto, width, ""), "\n")
			if len(lines) > 2 {
				lines = lines[:2]
				lines[1] = ansi.Truncate(lines[1]+"…", width, "…")
			}
			styled := strings.Split(s.rainbowMotto(strings.Join(lines, "\n")), "\n")
			for i, line := range styled {
				header[len(header)-len(styled)+i] += historyBrandGap + center(line, width)
			}
		} else {
			motto := center(s.rainbowMotto(ansi.Truncate(m.historyMotto, width, "…")), width)
			header = append(header, strings.Repeat(" ", mottoStart)+motto)
		}
	}
	if len(header) < l.headerRows {
		header = append(header, center(s.muted(detail), l.listWidth))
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
	} else if m.gitloom != nil && m.gitloom.child == nil {
		s.line(s.muted("Checking Git Loom… · Esc cancel"))
	} else if m.historyNotice != "" {
		s.line(s.muted(plain(m.historyNotice)))
	} else if m.gitloomNotice != "" {
		s.line(s.muted(plain(m.gitloomNotice)))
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
	if m.statusDisconnected {
		footer = "Live status disconnected · " + footer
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
