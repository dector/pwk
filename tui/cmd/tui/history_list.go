package main

import (
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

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
		lines = append(lines, historyListRow(s, l.listWidth, title, "", date, selected, false, m.workingHuddles[item.UID], m.failedHuddles[item.UID], item.NeedsAttention, hasDraft, item.ChainID != "", m.queuedPrompts[item.UID], item.ChildCount))
		if l.entryRows > 1 {
			clock := ""
			if date != "" && !item.UpdatedAt.IsZero() {
				clock = item.UpdatedAt.In(location).Format("15:04")
			}
			project := ""
			if item.Config != nil {
				project = strings.TrimSpace(plain(item.Config.ProjectName))
			}
			path := plain(homeRelativePath(item.CWD))
			lines = append(lines, historyListRow(s, l.listWidth, project, path, clock, selected, true, false, false, false, false, false, 0, 0))
		}
	}
	return lines
}

var (
	historySelectionBackground = ansi.RGBColor{R: 70, G: 58, B: 44}
	historySelectionEdge       = ansi.NewStyle().ForegroundColor(historySelectionBackground)
)

func historyListRow(s *screen, width int, text, path, stamp string, selected, detail, working, failed, attention, hasDraft, inChain bool, queued, children int) string {
	hasProject := detail && text != ""
	if detail && !hasProject {
		text, path = path, ""
	}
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
	chain := ""
	if inChain {
		label := historyChainIcon + " "
		if cells := ansi.StringWidth(label); textWidth > cells {
			chain = label
			textWidth -= cells
		}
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
	pathSuffix := ""
	if room := textWidth - ansi.StringWidth(text) - 1; path != "" && room >= 2 {
		pathSuffix = " " + ansi.Truncate(path, room, "…")
	}
	gap := ""
	if stamp != "" || (selected && s.styled) {
		gap = strings.Repeat(" ", width-len(padding)-ansi.StringWidth(badge+ready+draft+chain+text+pathSuffix+counts+marker)-len(stamp))
	}
	if !s.styled {
		return padding + badge + ready + draft + chain + text + pathSuffix + counts + marker + gap + stamp
	}

	textStyle := ansi.NewStyle().ForegroundColor(composerGold)
	stampStyle := ansi.NewStyle(2)
	if hasProject {
		textStyle = ansi.NewStyle()
	} else if detail {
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
		paint(draft, ansi.NewStyle(2)) + paint(chain, stampStyle) + paint(text, textStyle) + paint(pathSuffix, ansi.NewStyle(2)) +
		paint(counts, stampStyle) + paint(gap, nil) + paint(stamp, stampStyle)
}

const (
	historyRunningIcon   = "\ueba6" // nf-cod-play_circle
	historyFailedIcon    = "!"
	historyAttentionIcon = "✓"
	historyChildrenIcon  = "\U000f04aa" // nf-md-sitemap
	historyChainIcon     = "\U000f0337" // nf-md-link
	historyQueueIcon     = "\U000f012d"
	historyRobotIcon     = "\U000f06a9" // nf-md-robot
	previewUserLabel     = "\uf007 You"
	previewBotLabel      = historyRobotIcon + " Assistant"
)
