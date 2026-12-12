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
)

// First to hide when space runs out, independent of display order.
var sidebarMetadataHideOrder = [...]string{"ID", "Cwd", "Context", sidebarSkillsLabel}

type sidebarFooter struct {
	buttonRow, gitTop, modelRow int
	hasGit                      bool
	model, usage, counts        string
	title                       []string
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

func (c *chatScreen) sidebarTitleLine(s *screen, title string, width int, top, dim bool, updates, badgeOffset int) string {
	var indicator, badge, badgeLeft, badgeRight string
	if top {
		indicator = c.sidebarDraftIndicator(s)
	}
	indicatorWidth := ansi.StringWidth(indicator)
	// Keep the draft indicator flush right and reserve space for the bell badge.
	overlap := max(0, indicatorWidth-sidebarTitleRight)
	space := width - overlap
	if top && updates > 0 {
		badge = " \U000f009a " + strconv.Itoa(updates) + " " // nf-md-bell
		gap := 0
		if indicator != "" {
			gap = 1
		}
		// Reserve a column on each side so only the badge moves.
		badgeWidth := ansi.StringWidth(badge) + gap
		switch {
		case badgeWidth+2 < space:
			space -= badgeWidth + 2
			badgeLeft = strings.Repeat(" ", 1+badgeOffset)
			badgeRight = strings.Repeat(" ", 1-badgeOffset+gap)
		case badgeWidth < space:
			space -= badgeWidth
			badgeRight = strings.Repeat(" ", gap)
		default:
			badge = ""
		}
	}
	title = ansi.Truncate(title, width, "…")
	padding := (width - ansi.StringWidth(title)) / 2
	if badge != "" {
		title = ansi.Truncate(title, space, "…")
		padding = min(padding, space-ansi.StringWidth(title))
	}
	band := ansi.Truncate(strings.Repeat(" ", padding)+title, space, "")
	band += strings.Repeat(" ", space-ansi.StringWidth(band))
	draftOnBand := ansi.Truncate(ansi.Strip(indicator), overlap, "")
	if s.styled {
		style := sidebarTitleStyle
		if dim {
			style = sidebarTitleDimStyle
		}
		if badge == "" {
			band = style.Styled(band + draftOnBand)
		} else {
			badgeBackground := ansi.RGBColor{R: 43, G: 79, B: 132}
			if dim {
				badgeBackground = ansi.RGBColor{R: 36, G: 61, B: 98}
			}
			badgeStyle := style.BackgroundColor(badgeBackground).
				ForegroundColor(ansi.RGBColor{R: 244, G: 247, B: 252})
			band = style.Styled(band+badgeLeft) + badgeStyle.Styled(badge) + style.Styled(badgeRight+draftOnBand)
		}
	} else {
		band += badgeLeft + badge + badgeRight + draftOnBand
	}
	right := strings.Repeat(" ", max(0, sidebarTitleRight-indicatorWidth)) + ansi.TruncateLeft(indicator, overlap, "")
	return strings.Repeat(" ", sidebarTitleLeft) + band + right
}

func (c *chatScreen) sidebarFooter(room, width int) sidebarFooter {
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
	if bottom >= topRows+2 {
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
	if f.model != "" && bottom >= topRows+2 {
		if usage := c.sessionUsageLabel(); usage != "" && ansi.StringWidth(usage) <= width {
			f.usage = usage
			bottom--
		}
	}
	gitBottom := bottom
	if f.model != "" {
		gitBottom--
	} // Blank line between Git and the model footer.
	if c.git.stats.hasSidebarStats() && gitBottom-sidebarGitHeight-1 >= topRows {
		f.hasGit = true
		f.gitTop = gitBottom - sidebarGitHeight
		f.buttonRow = f.gitTop - 1
	} else if f.model != "" || f.counts != "" {
		f.buttonRow = bottom - 1
	}
	return f
}

func (m model) chatSidebarFooter(room int, composer composerViewport, sidebarVisible bool) (sidebarFooter, bool) {
	perch := m.fantailEnabled && terminalStylesEnabled() && m.fantailFits(composer)
	if !sidebarVisible {
		return sidebarFooter{}, perch
	}
	footer := m.chat.sidebarFooter(room, m.sidebarWidth())
	limitRows := len(m.chat.visibleRateLimits(time.Now()))
	available := footer.buttonRow - len(footer.title) - sidebarTitleGap - len(sidebarMetadataHideOrder) - limitRows
	shift := 0
	if perch {
		// Clear enough room for the fantail below the footer.
		shift = max(0, room-(composer.y-fantail.Rows))
		if shift > available {
			perch, shift = false, 0
		}
	}
	if footer.hasGit || footer.model != "" || footer.counts != "" {
		shift += min(2, max(0, available-shift))
	}
	footer.buttonRow -= shift
	footer.gitTop -= shift
	footer.modelRow -= shift
	return footer, perch
}

func (m model) sidebarRows(s *screen, footer sidebarFooter, room int) []string {
	c := m.chat
	width := m.sidebarWidth()
	valueWidth := width - 1 - len("Context") // Longest metadata label.
	metadataTop := len(footer.title) + sidebarTitleGap
	metadataRoom := max(0, footer.buttonRow-metadataTop)
	limits := c.sidebarRateLimitRows(s, time.Now(), valueWidth)
	limits = limits[:min(metadataRoom, len(limits))]
	metadata := c.huddleSidebar(s, limits, metadataRoom-len(limits), valueWidth)
	var git [sidebarGitHeight]string
	if footer.hasGit {
		git = c.git.stats.sidebarRows(s, width)
	}
	updates := m.sidebarBadgeCount()
	rows := make([]string, room)
	for row := range rows {
		metadataRow := row - metadataTop
		switch {
		case row < len(footer.title):
			rows[row] = c.sidebarTitleLine(s, footer.title[row], width-sidebarTitleLeft-sidebarTitleRight, row == 0, m.terminalBlurred, updates, c.sidebarBadgeOffset)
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
		case footer.usage != "" && row == footer.modelRow-1:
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

const (
	sidebarBadgeShakeInterval = 10 * time.Second
	sidebarBadgeShakeStep     = 120 * time.Millisecond
)

type sidebarBadgeTick time.Time

func (m model) sidebarBadgeCount() int {
	c := m.chat
	if len(m.repoHuddleUpdates) == 0 || c == nil || !huddleInRepo(c.huddle, m.repoRoot) {
		return 0
	}
	count := len(m.repoHuddleUpdates)
	if m.repoHuddleUpdates[c.huddle.UID] {
		count--
	}
	return count
}

func (m model) sidebarBadgeAnimating() bool {
	c := m.chat
	if m.terminalBlurred || m.blackout.active || m.gitloom != nil || m.sidebarBadgeCount() == 0 ||
		c.runLog != nil || c.draftReview != nil || c.subHuddlePeek() != nil {
		return false
	}
	if m.sidebarExclusive() {
		return m.height > 1
	}
	room, _ := m.chatLayout()
	return m.sidebarVisible(room)
}

func (m model) syncSidebarBadge() tea.Cmd {
	c := m.chat
	if c == nil {
		return nil
	}
	if !m.sidebarBadgeAnimating() {
		c.sidebarBadgeOffset = 0
		c.sidebarBadgeNext = time.Time{}
		return nil
	}
	if !c.sidebarBadgeNext.IsZero() {
		return nil
	}
	return c.scheduleSidebarBadgeTick(sidebarBadgeShakeInterval)
}

func (c *chatScreen) scheduleSidebarBadgeTick(delay time.Duration) tea.Cmd {
	c.sidebarBadgeNext = time.Now().Add(delay)
	tick := sidebarBadgeTick(c.sidebarBadgeNext)
	return tea.Tick(delay, func(time.Time) tea.Msg { return tick })
}

func (m model) updateSidebarBadge(msg sidebarBadgeTick) tea.Cmd {
	c := m.chat
	if c == nil || c.sidebarBadgeNext != time.Time(msg) || c.sidebarBadgeNext.IsZero() {
		return nil
	}
	switch c.sidebarBadgeOffset {
	case 0:
		c.sidebarBadgeOffset = -1
	case -1:
		c.sidebarBadgeOffset = 1
	case 1:
		c.sidebarBadgeOffset = 0
		return c.scheduleSidebarBadgeTick(sidebarBadgeShakeInterval - 2*sidebarBadgeShakeStep)
	}
	return c.scheduleSidebarBadgeTick(sidebarBadgeShakeStep)
}

func (m model) sidebarExclusive() bool {
	return !m.chat.timeline && m.width < sidebarMinimumWidth && m.chat.sidebarFocused
}

func (m model) exclusiveSidebarLayout() (room, left, clip int) {
	// Leave the last row for the shortcut back to chat.
	room = max(0, m.height-1)
	width := m.sidebarWidth()
	left = max(0, (m.width-width)/2)
	clip = max(0, (width-m.width)/2)
	return
}

func (m model) renderExclusiveSidebar(s *screen) tea.View {
	room, left, clip := m.exclusiveSidebarLayout()
	width := m.sidebarWidth()
	footer := m.chat.sidebarFooter(room, width)
	for row, line := range m.sidebarRows(s, footer, room) {
		if s.width < width {
			if row < len(footer.title) || row == footer.buttonRow {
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

func sidebarQueueLabel(count int, autoAdvance bool) string {
	icon := "\U000f03e4" // nf-md-pause
	if autoAdvance {
		icon = "\U000f040a" // nf-md-play
	}
	return icon + " Queue " + strconv.Itoa(count)
}

func (c *chatScreen) sidebarCountsLabel() string {
	var counts []string
	if c.huddle.Config.WorkspaceKey() != "" && c.queue.Count > 0 {
		counts = append(counts, sidebarQueueLabel(c.queue.Count, c.queue.AutoAdvance))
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
	if config == nil {
		return ""
	}
	model := strings.TrimSpace(plain(config.Model))
	if model == "" {
		return ""
	}
	name := model
	if provider := strings.TrimSpace(plain(config.Provider)); provider != "" {
		name = provider + "/" + model
	}
	var reasoning string
	if level := strings.TrimSpace(plain(config.ThinkingLevel)); level != "" {
		reasoning = " · " + level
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
	width := m.sidebarWidthPreference
	if width == 0 {
		width = huddleSidebarWidth
	}
	return min(width, m.maxSidebarWidth())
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
