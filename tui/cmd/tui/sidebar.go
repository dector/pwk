package main

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"pwk/tui/internal/fantail"
)

const (
	sidebarMinimumWidth  = 75
	sidebarMinPanelWidth = 20
	sidebarMinChatWidth  = sidebarMinimumWidth - huddleSidebarWidth - huddleSidebarGap
	sidebarSkillsLabel   = "Skills"
	sidebarTitleGap      = 1
	sidebarTitleLeft     = 2
	sidebarTitleRight    = 1
	sidebarGitHeight     = 3
	sidebarButton        = "[*-*]"
	sidebarMenuButton    = "[Menu]"
	sidebarDialogOK      = "[OK]"
	sidebarDialogWidth   = 12
	sidebarLabelWidth    = 1 + len("Context") // Shared metadata label column, including its separator.
)

// First to hide when space runs out, independent of display order.
var sidebarMetadataHideOrder = [...]string{"Type", "ID", "Cwd", "Context", sidebarSkillsLabel}

func (c *chatScreen) sidebarMetadataFields() []string {
	if c.huddle.ForkSourceUID != "" {
		return sidebarMetadataHideOrder[:]
	}
	return sidebarMetadataHideOrder[1:]
}

type sidebarFooter struct {
	buttonRow, gitTop, modelRow, usageRow int
	hasGit                                bool
	model, usage, counts                  string
	title                                 []string
}

type sidebarLayout struct {
	sidebarFooter
	width int
	perch bool
	now   time.Time
}

var sidebarTitleStyle = ansi.NewStyle(1).
	ForegroundColor(ansi.RGBColor{R: 45, G: 33, B: 16}).
	BackgroundColor(ansi.RGBColor{R: 181, G: 154, B: 98})

var sidebarTitleDimStyle = ansi.NewStyle(1).
	ForegroundColor(ansi.RGBColor{R: 16, G: 11, B: 5}).
	BackgroundColor(ansi.RGBColor{R: 145, G: 121, B: 79})

func sidebarTitle(title string, room, width int) []string {
	title = strings.TrimSpace(plain(title))
	if title == "" {
		title = "Untitled huddle"
	}
	lines := strings.Split(ansi.Wrap(title, width, ""), "\n")
	if limit := min(2, room); len(lines) > limit {
		lines = lines[:limit]
		lines[limit-1] = strings.TrimSpace(ansi.Truncate(lines[limit-1], width-1, "")) + "…"
	}
	return lines
}

func (c *chatScreen) sidebarDraftIndicator(s *screen) string {
	switch {
	case c.draftSync.job != nil && c.draftSync.job.put:
		return s.muted("Syncing...")
	case c.draftSync.pending:
		if s.styled {
			return ansi.NewStyle(2).ForegroundColor(ansi.BrightBlack).Styled("*")
		}
		return "*"
	default:
		return ""
	}
}

func (c *chatScreen) sidebarTitleLine(s *screen, title string, width int, top, dim bool) string {
	title = ansi.Truncate(title, width, "…")
	padding := (width - ansi.StringWidth(title)) / 2
	band := strings.Repeat(" ", padding) + title
	var indicator string
	if top {
		indicator = c.sidebarDraftIndicator(s)
	}
	indicatorWidth := ansi.StringWidth(indicator)
	// Keep the indicator flush right without breaking the gold band behind it.
	overlap := max(0, indicatorWidth-sidebarTitleRight)
	space := width - overlap
	band = ansi.Truncate(band, space, "")
	band += strings.Repeat(" ", space-ansi.StringWidth(band))
	if overlap > 0 {
		band += ansi.Truncate(ansi.Strip(indicator), overlap, "")
	}
	if s.styled {
		style := sidebarTitleStyle
		if dim {
			style = sidebarTitleDimStyle
		}
		band = style.Styled(band)
	}
	right := strings.Repeat(" ", max(0, sidebarTitleRight-indicatorWidth)) + ansi.TruncateLeft(indicator, overlap, "")
	return strings.Repeat(" ", sidebarTitleLeft) + band + right
}

func (c *chatScreen) sidebarFooter(room, width int, showModel bool) sidebarFooter {
	f := sidebarFooter{buttonRow: room - 1, modelRow: room - 1}
	if room <= 0 {
		return f
	}
	f.title = sidebarTitle(c.huddle.Title, room, width-sidebarTitleLeft-sidebarTitleRight)
	topRows := len(f.title) + sidebarTitleGap
	if topRows >= room {
		f.buttonRow = -1
		return f
	}
	// Fit the footer before optional metadata. Reserve the button's row
	// regardless of focus so the stats don't jump.
	bottom := room
	if showModel && bottom >= topRows+2 {
		f.model = sidebarModelLabel(c.huddle.Config, width)
		if f.model != "" {
			bottom--
		}
	}
	if bottom >= topRows+2 {
		f.counts = c.sidebarCountsLabel()
		if f.counts != "" {
			f.modelRow--
			bottom--
		}
	}
	if (f.model != "" || !showModel) && bottom >= topRows+2 {
		if usage := c.sessionUsageLabel(); usage != "" && ansi.StringWidth(usage) <= width {
			f.usage = usage
			f.usageRow = bottom - 1
			bottom--
		}
	}
	gitBottom := bottom
	if f.model != "" || f.usage != "" {
		gitBottom--
	} // Blank line between Git and the usage/model footer.
	if c.git.stats.hasSidebarStats() && gitBottom-sidebarGitHeight-1 >= topRows {
		f.hasGit = true
		f.gitTop = gitBottom - sidebarGitHeight
		f.buttonRow = f.gitTop - 1
	} else if f.model != "" || f.counts != "" || f.usage != "" {
		f.buttonRow = bottom - 1
	}
	return f
}

func (m model) chatSidebarLayout(room int, composer composerViewport, visible bool) sidebarLayout {
	perch := m.fantailEnabled && terminalStylesEnabled() && m.fantailFits(composer)
	if !visible {
		return sidebarLayout{perch: perch}
	}
	c := m.chat
	_, name, reasoning := composerModelParts(c.huddle.Config)
	modelFits := composer.boxed && !c.timeline && !c.composerListOpen() && ansi.StringWidth(name+reasoning) <= composerModelWidth(m.width)
	now := time.Now()
	limitRows := len(c.visibleRateLimits(now))
	return m.fitSidebar(now, func(width int) (sidebarFooter, bool) {
		footer := c.sidebarFooter(room, width, !modelFits || name == "")
		return c.shiftSidebarFooter(footer, room, composer, limitRows, perch)
	})
}

func (c *chatScreen) shiftSidebarFooter(footer sidebarFooter, room int, composer composerViewport, limitRows int, perch bool) (sidebarFooter, bool) {
	available := footer.buttonRow - len(footer.title) - sidebarTitleGap - len(c.sidebarMetadataFields()) - limitRows
	shift := 0
	if perch {
		// Clear enough room for the fantail below the footer.
		shift = max(0, room-(composer.y-fantail.Rows))
		if shift > available {
			perch, shift = false, 0
		}
	}
	if footer.hasGit || footer.model != "" || footer.counts != "" || footer.usage != "" {
		shift += min(2, max(0, available-shift))
	}
	footer.buttonRow -= shift
	footer.gitTop -= shift
	footer.modelRow -= shift
	footer.usageRow -= shift
	return footer, perch
}

func (c *chatScreen) sidebarMetadataRows(s *screen, layout sidebarLayout, maxBarWidth int) []string {
	valueWidth := layout.width - sidebarLabelWidth
	metadataRoom := max(0, layout.buttonRow-len(layout.title)-sidebarTitleGap)
	if metadataRoom == 0 {
		return nil
	}
	limits := c.sidebarRateLimitRows(s, layout.now, valueWidth, maxBarWidth)
	limits = limits[:min(metadataRoom, len(limits))]
	return c.huddleSidebar(s, limits, metadataRoom-len(limits), valueWidth)
}

func (m model) sidebarRows(s *screen, layout sidebarLayout, room int) []string {
	c := m.chat
	footer, width := layout.sidebarFooter, layout.width
	metadataTop := len(footer.title) + sidebarTitleGap
	metadata := c.sidebarMetadataRows(s, layout, sidebarRateLimitMaxBarWidth)
	var git [sidebarGitHeight]string
	if footer.hasGit {
		git = c.git.stats.sidebarRows(s, width)
	}
	rows := make([]string, room)
	for row := range rows {
		metadataRow := row - metadataTop
		switch {
		case row < len(footer.title):
			rows[row] = c.sidebarTitleLine(s, footer.title[row], width-sidebarTitleLeft-sidebarTitleRight, row == 0, m.terminalBlurred)
		case metadataRow < 0:
			// Blank line after the title.
		case c.sidebarFocused && row == footer.buttonRow:
			if m.sidebarExclusive() {
				rows[row] = strings.Repeat(" ", (width-len(sidebarMenuButton))/2) + s.paint(sidebarMenuButton, 7)
			} else {
				rows[row] = strings.Repeat(" ", (width-len(sidebarButton))/2) + s.paint(sidebarButton, 7)
			}
		case footer.hasGit && row >= footer.gitTop && row < footer.gitTop+len(git):
			rows[row] = git[row-footer.gitTop]
		case footer.usage != "" && row == footer.usageRow:
			if usageWidth := ansi.StringWidth(footer.usage); usageWidth <= s.width {
				rows[row] = strings.Repeat(" ", width-usageWidth) + s.metadataValue(footer.usage)
			}
		case footer.model != "" && row == footer.modelRow:
			padding := width - ansi.StringWidth(footer.model)
			rows[row] = strings.Repeat(" ", padding) + s.composerModelStyle(footer.model)
		case footer.counts != "" && row == footer.modelRow+1:
			label := ansi.Truncate(footer.counts, width, "…")
			padding := width - ansi.StringWidth(label)
			rows[row] = strings.Repeat(" ", padding) + s.metadataValue(label)
		case metadataRow < len(metadata):
			rows[row] = metadata[metadataRow]
		}
	}
	return rows
}

func (m model) sidebarExclusive() bool {
	return !m.chat.timeline && m.width < sidebarMinimumWidth && m.chat.sidebarFocused
}

func (m model) exclusiveSidebarLayout() (layout sidebarLayout, room, left, clip int) {
	// Leave the last row for the shortcut back to chat.
	room = max(0, m.height-1)
	layout = m.fitSidebar(time.Now(), func(width int) (sidebarFooter, bool) {
		return m.chat.sidebarFooter(room, width, true), false
	})
	left = max(0, (m.width-layout.width)/2)
	clip = max(0, (layout.width-m.width)/2)
	return
}

func (m model) renderExclusiveSidebar(s *screen) tea.View {
	layout, room, left, clip := m.exclusiveSidebarLayout()
	for row, line := range m.sidebarRows(s, layout, room) {
		if s.width < layout.width {
			if row < len(layout.title) || row == layout.buttonRow {
				line = ansi.TruncateLeft(line, clip, "")
			} else {
				// Keep the labels of right-aligned rows on very narrow screens.
				line = ansi.TruncateLeft(line, max(0, ansi.StringWidth(line)-s.width), "")
			}
		}
		s.line(strings.Repeat(" ", left) + line)
	}
	s.line(s.muted("Tab: Back to chat"))
	return m.finishChatView(s, s.view(), nil)
}

func sidebarQueueLabel(queue queueSummary) string {
	const (
		play  = "\U000f040a" // nf-md-play
		pause = "\U000f03e4" // nf-md-pause
	)
	var groups []string
	if queue.AutoSendCount > 0 {
		groups = append(groups, play+" "+strconv.Itoa(queue.AutoSendCount))
	}
	if regular := queue.Count - queue.AutoSendCount; regular > 0 {
		groups = append(groups, pause+" "+strconv.Itoa(regular))
	}
	return "Next " + strings.Join(groups, " · ")
}

func (c *chatScreen) sidebarCountsLabel() string {
	var counts []string
	if c.huddle.Config.WorkspaceKey() != "" && c.queue.Count > 0 {
		counts = append(counts, sidebarQueueLabel(c.queue))
	}
	if total := c.huddle.ChildCount; total > 0 {
		if c.runningSubHuddles == nil {
			counts = append(counts, "Subs "+strconv.Itoa(total))
		} else {
			running := min(*c.runningSubHuddles, total)
			counts = append(counts, "Sub "+strconv.Itoa(running)+"·"+strconv.Itoa(total-running))
		}
	}
	return strings.Join(counts, " · ")
}

func sidebarModelLabel(config *huddleConfig, width int) string {
	model, name, reasoning := composerModelParts(config)
	if model == "" {
		return ""
	}
	width -= ansi.StringWidth(composerModelIcon)
	if ansi.StringWidth(name+reasoning) <= width {
		return composerModelIcon + name + reasoning
	}
	if reasonWidth := ansi.StringWidth(reasoning); width-reasonWidth >= 5 {
		return composerModelIcon + ansi.Truncate(model, width-reasonWidth, "…") + reasoning
	}
	return composerModelIcon + ansi.Truncate(model, width, "…")
}

func (m model) sidebarFits(room int) bool {
	c := m.chat
	return c.composerSize == composerNormal && m.width >= sidebarMinimumWidth && room > 0 && !c.showInfo && !c.showHelp && !c.showTools
}

func (m model) sidebarVisible(room int) bool {
	c := m.chat
	// Focus reveals the sidebar without changing its saved visibility.
	return (!c.sidebarHidden || c.sidebarFocused) && m.sidebarFits(room)
}

func (m model) maxSidebarWidth() int {
	if m.width < sidebarMinimumWidth {
		// The exclusive panel can use the whole terminal. Keep its default
		// width on very narrow screens, where it is already clipped.
		return max(huddleSidebarWidth, m.width)
	}
	return m.width - sidebarMinChatWidth - huddleSidebarGap
}

func (m model) sidebarWidth() int {
	if m.sidebarExclusive() {
		layout, _, _, _ := m.exclusiveSidebarLayout()
		return layout.width
	}
	room, composer := m.chatLayout()
	return m.chatSidebarLayout(room, composer, true).width
}

func (m model) fitSidebar(now time.Time, footerAt func(int) (sidebarFooter, bool)) sidebarLayout {
	width := m.sidebarWidthPreference
	if width != 0 {
		width = min(width, m.maxSidebarWidth())
	} else {
		width = huddleSidebarWidth
	}
	// Lay out the visible rows at the cap first, then remove unused width.
	footer, perch := footerAt(width)
	layout := sidebarLayout{sidebarFooter: footer, width: width, perch: perch, now: now}
	if m.sidebarWidthPreference == 0 {
		if contentWidth := m.chat.sidebarContentWidth(layout); contentWidth < width {
			layout.width = contentWidth
			layout.sidebarFooter, layout.perch = footerAt(contentWidth)
		}
	}
	return layout
}

func (c *chatScreen) sidebarContentWidth(layout sidebarLayout) int {
	s := &screen{width: layout.width}
	width := max(sidebarMinPanelWidth, ansi.StringWidth(layout.model), ansi.StringWidth(layout.usage), ansi.StringWidth(layout.counts))
	for i, line := range layout.title {
		lineWidth := ansi.StringWidth(line)
		if i == 0 {
			// The indicator overlays the right edge of the centered title band.
			overlap := max(0, ansi.StringWidth(c.sidebarDraftIndicator(s))-sidebarTitleRight)
			lineWidth += max(0, 2*overlap-1)
		}
		width = max(width, lineWidth+sidebarTitleLeft+sidebarTitleRight)
	}
	// Count the timed usage bar as one cell, but keep the shared label column.
	for _, row := range c.sidebarMetadataRows(s, layout, 1) {
		indent := len(row) - len(strings.TrimLeft(row, " "))
		width = max(width, layout.width-indent)
	}
	if layout.hasGit {
		for _, row := range c.git.stats.sidebarRows(s, layout.width) {
			width = max(width, ansi.StringWidth(strings.TrimLeft(row, " ")))
		}
	}
	return min(width, layout.width)
}

func (m model) sidebarDialogPosition() (x, y int) {
	return (m.width - sidebarDialogWidth) / 2, (m.height - 4) / 2
}

func (m model) renderSidebarDialog(s *screen, background string) string {
	const inner = sidebarDialogWidth - 2
	row := func(text string, button bool) string {
		left := (inner - len(text)) / 2
		right := inner - len(text) - left
		if button {
			text = s.paint(text, 7)
		}
		return s.accent("│") + strings.Repeat(" ", left) + text + strings.Repeat(" ", right) + s.accent("│")
	}
	bar := strings.Repeat("─", inner)
	content := strings.Join([]string{s.accent("╭" + bar + "╮"), row("0_0", false), row(sidebarDialogOK, true), s.accent("╰" + bar + "╯")}, "\n")
	x, y := m.sidebarDialogPosition()
	popup := lipgloss.NewLayer(content).X(x).Y(y).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}
