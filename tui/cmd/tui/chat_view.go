package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m model) chatView() tea.View {
	view := m.chatBodyView()
	view.Content = m.overlayNotificationBadge(view.Content)
	return view
}

func (m model) chatBodyView() tea.View {
	c := m.chat
	s := newScreen(m.width)
	if c.runLog != nil {
		return m.renderHuddleLog(s)
	}
	if m.sidebarExclusive() {
		return m.renderExclusiveSidebar(s)
	}
	room, composer := m.chatLayout()
	answering := c.questions != nil && c.questions.focused
	if !answering && !c.timeline && !c.composerListOpen() {
		c.composerTop = composer.top
	}
	showTranscript := answering || c.timeline || c.composerListOpen() || c.composerSize != composerMax
	fullPanel := !c.timeline && (c.showInfo || c.showHelp || c.showTools)
	mainWidth := s.width
	sidebarVisible := m.sidebarVisible(room)
	layout := m.chatSidebarLayout(room, composer, sidebarVisible)
	var sidebar []string
	if sidebarVisible {
		mainWidth -= layout.width + huddleSidebarGap
		sidebar = m.sidebarRows(s, layout, room)
	}

	var lines []string
	selectedFirst, selectedEnd, latestEntry := -1, -1, -1
	var replyToFollow followReply
	if showTranscript && !fullPanel {
		lines, selectedFirst, selectedEnd, latestEntry, replyToFollow = m.transcriptLines(s, c, mainWidth, room, false)
	}
	if showTranscript && fullPanel && (c.showInfo || c.showHelp) {
		lines = nil
		info := append([]string{"Huddle info — Esc closes", "", "ID: " + c.huddle.UID}, c.configLines()...)
		if c.showHelp {
			info = []string{"Available commands — " + c.helpState + " — Esc closes", ""}
			for _, command := range c.help {
				info = append(info, command.Command+" — "+command.Description, "")
			}
		}
		for _, line := range info {
			for _, part := range strings.Split(line, "\n") {
				lines = append(lines, strings.Split(ansi.Hardwrap(plain(part), mainWidth, true), "\n")...)
			}
		}
	}
	if showTranscript && fullPanel && c.showTools {
		lines = c.toolPanelLines(m.width)
		if c.tools.follow {
			c.infoScroll = max(0, c.tools.selectedLine-min(2, max(0, room-1)))
			c.tools.follow = false
		}
	}
	if showTranscript && fullPanel {
		c.infoScroll = min(c.infoScroll, max(0, len(lines)-room))
	} else if showTranscript && !c.timeline && room > 0 {
		c.resolveTranscriptScroll(max(0, len(lines)-room), latestEntry, replyToFollow)
		c.revealForkPoint()
	}
	end := max(0, len(lines)-c.scroll)
	start := max(0, end-room)
	if fullPanel {
		// Panels start at the top; chat keeps its bottom-anchored scroll position.
		start = min(c.infoScroll, max(0, len(lines)-room))
		end = min(len(lines), start+room)
	} else if c.timeline {
		maxTop := max(0, len(lines)-room)
		start = maxTop
		if selectedFirst >= 0 {
			// Center the message within the transcript. If it doesn't fit,
			// keep its number visible instead of centering the clipped block.
			messageRows := selectedEnd - selectedFirst
			start = clamp(selectedFirst-max(0, (room-messageRows)/2), 0, maxTop)
		}
		// Clamp the offset too, so reversing at either edge takes one keypress.
		c.timelineScroll = clamp(c.timelineScroll, -start, maxTop-start)
		start += c.timelineScroll
		end = min(len(lines), start+room)
	}
	var answerCursor *tea.Cursor
	if answering && !fullPanel && !c.timeline && room > 0 && c.transcript.question != nil {
		p := c.transcript.question
		cardHeight := p.end - p.start
		if cardHeight <= room {
			// Center a short card in the transcript, with messages around it.
			start = clamp(p.start-(room-cardHeight)/2, 0, max(0, len(lines)-room))
		} else {
			top := p.line
			if !c.questions.review {
				top -= room / 2
			}
			start = clamp(top, p.start, p.end-room)
		}
		end = min(len(lines), start+room)
		if p.cursor != nil && p.cursor.Y >= start && p.cursor.Y < end {
			answerCursor = p.cursor
			answerCursor.Y -= start
		}
	}
	badge, badgeCol := "", 0
	if !answering && showTranscript && !fullPanel && !c.timeline && room > 0 && end < len(lines) {
		badge = s.scrollBadge(len(lines) - end)
		badgeCol = mainWidth - ansi.StringWidth(badge)
		if badgeCol < 0 {
			badge = ""
		}
	}
	for row := 0; row < room; row++ {
		var line string
		if start+row < end {
			line = lines[start+row]
		}
		if badge != "" && row == room-1 {
			clipped := ansi.Truncate(line, badgeCol, "")
			// Truncate can leave some graphemes wider than the requested cut.
			// Keep the original row if the badge still would not fit.
			if padding := badgeCol - ansi.StringWidth(clipped); padding >= 0 {
				if s.styled && strings.IndexByte(clipped, ansi.ESC) >= 0 && !strings.HasSuffix(clipped, ansi.ResetStyle) {
					clipped += ansi.ResetStyle
				}
				line = clipped + strings.Repeat(" ", padding) + badge
			}
		}
		if sidebarVisible {
			line = ansi.Truncate(line, mainWidth, "…")
			if sidebarLine := sidebar[row]; sidebarLine != "" {
				padding := mainWidth + huddleSidebarGap - ansi.StringWidth(line)
				// The gap and sidebar must not inherit the transcript's style.
				if s.styled && strings.IndexByte(line, ansi.ESC) >= 0 && !strings.HasSuffix(line, ansi.ResetStyle) {
					line += ansi.ResetStyle
				}
				line += strings.Repeat(" ", padding) + ansi.Truncate(sidebarLine, layout.width, "…")
			}
		}
		s.line(line)
	}
	if composer.startHint {
		s.line(c.startHint.startHint(s.width, s.styled))
	}
	if composer.statusRow {
		s.line(m.chatStatusLine(s, layout))
	}
	var cursor *tea.Cursor
	if c.timeline {
		// Keep the same chat and sidebar geometry; only the composer is hidden.
		for range composer.height {
			s.line("")
		}
		if composer.actionFeedback {
			s.line("")
		}
	} else if answering {
		c.questions.renderControls(s, composer.height)
		cursor = answerCursor
	} else if c.queueView != nil {
		cursor = c.renderQueue(s, composer)
	} else if c.subs != nil {
		m.renderChatSubHuddles(s, composer)
	} else {
		composer.vimNormalMode = c.vimNormalMode
		composer.tone = c.selectedTone()
		composer.inputAccent = composerInputAccent(c.draft)
		_, composer.templateExact = m.templates.exact(c.draft)
		toneBadge := c.toneBadge()
		composer.toneLoading = c.composerBusy()
		if composer.toneLoading {
			toneBadge = composerWave(c.animationFrame)
		}
		composer.toneBadge = " " + toneBadge + " "
		var usageLabel string
		if layout.usage == "" {
			usageLabel = c.sessionUsageLabel()
		}
		cursor = s.composer(composer, c.huddle.Config, c.visibleContextUsage(), usageLabel, layout.model != "", m.terminalBlurred)
	}
	if !c.timeline && composer.actionFeedback {
		if c.showSteerWarning() {
			s.line(s.paint("⚠ Ctrl+Enter to steer", ansi.AttrBrightYellowForegroundColor))
		} else {
			s.line(c.interruptFeedbackLine(s))
		}
	}
	view := s.view()
	if layout.perch {
		view.Content = m.perchFantail(view.Content, composer, layout.width)
	}
	if p := c.transcript.question; answering && c.questions.confirmSubmit && p != nil && !fullPanel && !c.timeline && room > 0 {
		top, bottom := max(0, p.start-start), min(end, p.end)-start
		view.Content = renderQuestionSubmit(s, view.Content, mainWidth, top, bottom)
	}
	return m.finishChatView(s, view, cursor)
}

func (m model) finishChatView(s *screen, view tea.View, cursor *tea.Cursor) tea.View {
	c := m.chat
	view.KeyboardEnhancements.ReportEventTypes = true
	if m.rename != nil {
		return m.renderRenameDialog(s, view)
	}
	if c.palette != nil && c.palette.custom != nil {
		return c.palette.custom.render(s, m.height, view)
	}
	if q := c.queueView; q != nil && q.edit != nil && q.edit.discard {
		view.Content = m.renderQueueDiscard(s, view.Content)
	} else if c.timelineAction != nil {
		view.Content = m.renderTimelineDialog(s, view.Content)
	} else if c.palette != nil {
		view.Content = m.renderChatPalette(s, view.Content)
	} else if c.filePicker != nil {
		view.Content = c.filePicker.render(s, m.height, view.Content)
	} else if c.recentDialog != nil {
		view.Content = m.renderRecentHuddles(s, view.Content)
	} else if c.showShortcuts {
		view.Content = m.renderShortcutDialog(s, view.Content)
	} else if c.sidebarDialog {
		view.Content = m.renderSidebarDialog(s, view.Content)
	} else if !c.sidebarFocused || c.queueView != nil {
		view.Cursor = cursor
	}
	return view
}

func (m model) footerLines() (string, string) {
	c := m.chat
	status := c.state.Status
	// The composer already signals whether the assistant is working.
	if status == "idle" || status == "running" || status == "created" ||
		(status == "failed" && c.state.UsageLimitResetAtUnix > 0) {
		status = ""
	}
	if !c.ready {
		status = "offline"
		if c.connecting {
			status = "connecting"
		}
	}
	if c.modelUnavailable() {
		status = "Read-only · Ctrl+, → Models"
	}
	if c.activity == "preparing" {
		status = "preparing"
	}
	var statusParts []string
	if status != "" {
		statusParts = append(statusParts, status)
	}
	if c.pending != nil {
		if c.shellRunning() {
			statusParts = append(statusParts, "running Bash…")
		} else if c.activity == "preparing" {
			statusParts = append(statusParts, "validating settings and initializing")
		} else {
			statusParts = append(statusParts, "unacknowledged request (Alt+R retry)")
		}
	}
	if c.activeWorker() != "" {
		statusParts = append(statusParts, "worker running · Ctrl+X to cancel")
	}
	if c.ready && c.state.Status == "running" && c.state.Retry != nil {
		statusParts = append(statusParts, modelRetryStatus(*c.state.Retry, time.Now()))
	} else if resetAt := c.state.UsageLimitResetAtUnix; resetAt > 0 {
		statusParts = append(statusParts, usageLimitStatus(resetAt, time.Now(), m.config.displayLocation()))
	} else if c.state.Error != "" && !c.modelUnavailable() {
		statusParts = append(statusParts, c.state.Error)
	}
	if c.canContinue() {
		statusParts = append([]string{"Alt+R to continue"}, statusParts...)
	}
	if m.statusDisconnected {
		statusParts = append(statusParts, "Live status disconnected")
	}
	status = strings.Join(statusParts, " · ")
	notice := c.notice
	if notice == "" && c.modelUnavailable() {
		notice = c.state.Error
	}
	if q := c.queueView; q != nil && q.notice != "" {
		notice = q.notice
	}
	if warning := c.draftSync.warning(c.draft); warning != "" {
		if notice == "" {
			notice = warning
		} else {
			notice = warning + " · " + notice
		}
	}
	if c.draftErr != nil {
		status, notice = c.draftErr.Error(), ""
	}
	if c.ready && c.state.SteeringQueued {
		steering := "Steering... (waiting for command to finish)"
		if notice == "" || notice == "Accepted" {
			notice = steering
		} else {
			notice = steering + " · " + notice
		}
	}
	if !c.timelineCopiedUntil.IsZero() {
		if notice == "" {
			notice = "Copied."
		} else {
			notice = "Copied. · " + notice
		}
	}
	return status, notice
}

func wrapChatText(text string, width int) []string {
	var rows []string
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		rows = append(rows, strings.Split(ansi.Wrap(plain(line), max(1, width), ""), "\n")...)
	}
	return rows
}

func (m model) chatStatusLine(s *screen, layout sidebarLayout) string {
	c := m.chat
	status, notice := m.footerLines()
	status = strings.TrimSpace(plain(status))
	notice = strings.TrimSpace(plain(notice))
	var line string
	switch {
	case notice != "" && status != "":
		// Request failures can arrive as notices. Show them before routine status
		// so a narrow terminal doesn't cut them off.
		if c.draftErr != nil || c.state.Error != "" {
			line = s.accent(status) + " · " + s.muted(notice)
		} else {
			line = s.muted(notice) + " · " + s.accent(status)
		}
	case notice != "":
		line = s.muted(notice)
	case status != "":
		line = s.accent(status)
	case c.commandHintVisible():
		if hint := slashCommandHint(c.draft, c.commands); hint != "" {
			line = s.paint(plain(hint), ansi.AttrBrightBlackForegroundColor)
		}
	}
	if c.composerEditor == nil && c.composerHintVisible() && c.draftErr == nil && c.state.Error == "" {
		if hint := m.templates.hint(c.draft); hint != "" {
			if line != "" {
				line = " · " + line
			}
			line = s.paint(hint, ansi.AttrBrightBlackForegroundColor) + line
		}
	}
	if badge := c.stagedSettingsBadge(); badge != "" && !c.timeline && !c.composerListOpen() {
		if line != "" {
			line = " · " + line
		}
		line = s.accent(badge) + line
	}
	if c.hasAnswerableQuestions() && (c.questions == nil || !c.questions.focused) && !c.timeline && !c.composerListOpen() {
		action := questionColor(s, questionCoral, questionActionLabel)
		switch {
		case line == "":
			line = action
		case notice != "" || c.state.Error != "" || c.draftErr != nil:
			line += " · " + action
		default:
			line = action + " · " + line
		}
	}
	if line == "" && m.width < sidebarMinimumWidth && !c.timeline && !c.composerListOpen() && c.composerSize != composerMax && !c.showInfo && !c.showHelp && !c.showTools {
		return c.git.stats.compactRow(m.width).render(s)
	}
	if layout.perch {
		return ansi.Truncate(line, m.fantailLeft(layout.width), "…")
	}
	return line
}
