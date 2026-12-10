package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (c *chatScreen) configLines() []string {
	mode := "preview"
	if c.huddle.Lifecycle == "started" {
		mode = "started (model and reasoning adjustable)"
	}
	lines := []string{"Lifecycle: " + c.huddle.Lifecycle, "Configuration: " + mode}
	config := c.huddle.Config
	if config == nil {
		return append(lines, "Configuration unavailable")
	}
	names := func(values []string) string {
		if len(values) == 0 {
			return "none"
		}
		return strings.Join(values, ", ")
	}
	agentMode := config.Mode
	if agentMode == "" {
		agentMode = "mini"
	}
	prompt := config.SystemPrompt
	skills := names(config.Skills)
	if c.huddle.Lifecycle == "created" && agentMode == "normal" {
		prompt = "AGENTS.md instructions will be loaded at /start"
		if slices.Contains(config.Tools, "read") {
			skills = "discover ~/.agents/skills at /start (server)"
		}
	} else if prompt == "" {
		prompt = "none (no custom prompt)"
	}
	return append(lines,
		"Mode: "+agentMode,
		"Model: "+config.Provider+"/"+config.Model,
		"Endpoint: "+config.BaseURL,
		"Working directory: "+config.CWD,
		"Tools: "+names(config.Tools),
		"Skills: "+skills,
		"System prompt: "+prompt,
		"Reasoning: "+config.ThinkingLevel)
}

const (
	huddleSidebarWidth = 30
	huddleSidebarGap   = 2
)

func compactTokens(tokens int64) string {
	switch {
	case tokens >= 1_000_000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1_000_000), ".0") + "M"
	case tokens >= 1000:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(tokens)/1000), ".0") + "k"
	default:
		return fmt.Sprint(tokens)
	}
}

func (c *chatScreen) visibleContextUsage() *contextUsage {
	u := c.state.ContextUsage
	if c.huddle.Lifecycle == "created" || c.huddle.Lifecycle == "preview" || u == nil || u.ContextWindow <= 0 || u.Tokens < 0 {
		return nil
	}
	return u
}

func (u *contextUsage) percent() float64 {
	return 100 * float64(u.Tokens) / float64(u.ContextWindow)
}

func sidebarCWD(cwd string) string {
	rest, ok := strings.CutPrefix(cwd, "/home/")
	if !ok {
		return cwd
	}
	user, path, _ := strings.Cut(rest, "/")
	if user == "" || user == "." || user == ".." {
		return cwd
	}
	return "~/" + path
}

func (c *chatScreen) sessionUsageLabel() string {
	u := c.state.SessionUsage
	if u == nil || c.huddle.Lifecycle == "created" || c.huddle.Lifecycle == "preview" {
		return ""
	}
	label := fmt.Sprintf("↑%s ↓%s", compactTokens(u.Input), compactTokens(u.Output))
	if u.CacheRead != nil && u.Input > 0 && *u.CacheRead >= 0 && *u.CacheRead <= u.Input {
		hit := 100 * float64(*u.CacheRead) / float64(u.Input)
		label += fmt.Sprintf(" ↺%s ·%.0f%%", compactTokens(*u.CacheRead), hit)
	}
	return label
}

func (c *chatScreen) huddleSidebar(s *screen, limits []string, fieldRoom, valueWidth int) []string {
	hidden := sidebarMetadataHideOrder[:max(0, len(sidebarMetadataHideOrder)-fieldRoom)]
	var rows []string
	appendField := func(label, value string) {
		if slices.Contains(hidden, label) {
			return
		}
		if value == "" {
			value = "—"
		}
		value = ansi.Truncate(plain(value), valueWidth, "…")
		padding := strings.Repeat(" ", valueWidth-ansi.StringWidth(value))
		rows = append(rows, padding+s.metadataValue(value)+" "+s.muted(label))
	}
	var skills string
	if config := c.huddle.Config; config != nil {
		skills = fmt.Sprint(len(config.Skills))
		if c.huddle.Lifecycle == "created" && config.Mode == "normal" && slices.Contains(config.Tools, "read") {
			skills = "pending /start"
		}
	}
	var usage string
	if u := c.visibleContextUsage(); u != nil {
		usage = fmt.Sprintf("~%s / %s", compactTokens(u.Tokens), compactTokens(u.ContextWindow))
		withPercent := fmt.Sprintf("%s (%.0f%%)", usage, u.percent())
		if ansi.StringWidth(withPercent) <= valueWidth {
			usage = withPercent
		}
	}
	appendField("ID", c.huddle.UID)
	appendField("Cwd", sidebarCWD(c.huddle.CWD))
	appendField(sidebarSkillsLabel, skills)
	rows = append(rows, limits...)
	appendField("Context", usage)
	return rows
}

func (m model) transcriptLines(s *screen, c *chatScreen, mainWidth, room int, peek bool) ([]string, int, int, int, followReply) {
	var lines []string
	selectedFirst, selectedEnd := -1, -1
	latestEntry := -1
	var replyToFollow followReply
	finishedPrefix := c.followFinishedPrefix()
	appendEntry := func(entry []string) {
		if len(entry) > 0 {
			latestEntry = len(lines)
			lines = append(lines, entry...)
		}
	}
	if !peek {
		lines = append(lines, "")
		for _, line := range m.startupBanner(s, mainWidth, room-1) {
			lines = append(lines, ansi.Truncate(line, mainWidth, "…"))
		}
		if len(c.state.Messages) > 0 || (!c.timeline && (c.huddle.Lifecycle == "created" || len(c.huddle.Notices) > 0 || len(c.privateShell) > 0 || len(c.workers) > 0 || c.ghost != "" || c.huddle.ProjectWarning != "")) {
			lines = append(lines, "")
		}
		if !c.timeline && c.huddle.Lifecycle == "created" {
			lines = append(lines, m.startupLines(s, mainWidth)...)
		}
	}
	c.markdown.prepare(mainWidth, s.styled, len(c.state.Messages))
	// User blocks and assistant replies share a separator when adjacent.
	appendGap := func() {
		if len(lines) == 0 || lines[len(lines)-1] != "" {
			lines = append(lines, "")
		}
	}
	appendBlock := func(block []string) {
		if len(block) == 0 {
			return
		}
		appendGap()
		appendEntry(block)
		appendGap()
	}
	selected, previewRows := 0, 0
	if c.timeline {
		selected, previewRows = c.timelineSelected(c.timelineMessageCount()), timelinePreviewRows
	}
	noticeIndex, messageNumber := 0, 0
	numberStyle := func() ansi.Style {
		if messageNumber == selected {
			return timelineNumberStyle
		}
		return messageNumberStyle
	}
	appendMessage := func(block []string, padding int) {
		appendBlock(block)
		latestEntry += padding
		if messageNumber == selected {
			selectedFirst = latestEntry
			selectedEnd = latestEntry + len(block) - 2*padding
		}
	}
	appendLabeledEntry := func(label, content string) {
		appendEntry([]string{s.muted(ansi.Truncate(label, mainWidth, "…"))})
		lines = append(lines, toolTextLines(content, mainWidth)...)
	}
	privateIndex, workerIndex := 0, 0
	appendLocalEntries := func(until int64) {
		for {
			const end = 1<<63 - 1
			noticeTime, privateTime, workerTime := int64(end), int64(end), int64(end)
			if noticeIndex < len(c.huddle.Notices) {
				noticeTime = c.huddle.Notices[noticeIndex].CreatedAt.UnixMilli()
			}
			if privateIndex < len(c.privateShell) {
				privateTime = c.privateShell[privateIndex].Timestamp
			}
			if workerIndex < len(c.workers) {
				workerTime = c.workers[workerIndex].Timestamp
			}
			next := min(noticeTime, privateTime, workerTime)
			if next == end || next > until {
				return
			}
			switch next {
			case noticeTime:
				appendLabeledEntry("[system notice]", c.huddle.Notices[noticeIndex].Content)
				noticeIndex++
			case privateTime:
				appendLabeledEntry("[shell · private]", c.privateShell[privateIndex].Content)
				privateIndex++
			case workerTime:
				worker := c.workers[workerIndex]
				appendEntry([]string{s.muted(ansi.Truncate(worker.label(), mainWidth, "…"))})
				if worker.Output != "" {
					lines = append(lines, toolTextLines(worker.Output, mainWidth)...)
				}
				workerIndex++
			}
		}
	}
	for index, message := range c.state.Messages {
		// Merge by time without changing durable message order or cache indexes.
		if !c.timeline && message.Timestamp > 0 {
			appendLocalEntries(message.Timestamp)
		}
		if message.Role == "assistant" {
			if !c.timeline {
				appendEntry(s.thinkingLines(message.Thinking, mainWidth, false))
			}
			if strings.TrimSpace(message.Content) == "" {
				delete(c.markdown.entries, index)
			} else if reply := c.markdown.render(index, message.Content); len(reply) > 0 {
				messageNumber++
				block := s.numberMessage(reply, messageNumber, mainWidth, numberStyle())
				if previewRows > 0 && len(block) > previewRows {
					block = append(slices.Clone(block[:previewRows]), timelineEllipsis(mainWidth))
				}
				appendMessage(block, 0)
				if !peek && !c.timeline && c.followTarget(message, finishedPrefix) {
					replyToFollow = followReply{followAnchor{message.ID, message.Timestamp}, latestEntry}
				}
			}
		} else {
			delete(c.markdown.entries, index)
			if message.Role == "user" {
				messageNumber++
				topPadding := 0
				if s.styled {
					topPadding = 1
				}
				appendMessage(s.userMessageLines(message.Content, messageNumber, mainWidth, numberStyle(), previewRows), topPadding)
			} else if !c.timeline {
				appendLabeledEntry("["+plain(message.Role)+"]", message.Content)
			}
		}
		if !c.timeline {
			for _, call := range message.ToolCalls {
				appendEntry(s.toolSummaryLines(call, mainWidth))
			}
		}
	}
	if !c.timeline {
		appendLocalEntries(1<<63 - 1)
		if c.ghost != "" {
			appendLabeledEntry("[system notice · ghost]", c.ghost)
		}
		if c.huddle.ProjectWarning != "" {
			appendLabeledEntry("[system notice · ghost]", c.huddle.ProjectWarning)
		}
	}
	return lines, selectedFirst, selectedEnd, latestEntry, replyToFollow
}

func (m model) chatView() tea.View {
	c := m.chat
	s := newScreen(m.width)
	if m.sidebarExclusive() {
		return m.renderExclusiveSidebar(s)
	}
	room, composer := m.chatLayout()
	if !c.timeline && !c.composerListOpen() {
		c.composerTop = composer.top
	}
	showTranscript := c.timeline || c.composerListOpen() || c.composerSize != composerMax
	fullPanel := !c.timeline && (c.showInfo || c.showHelp || c.showTools)
	mainWidth := s.width
	sidebarVisible := m.sidebarVisible(room)
	sidebarWidth := m.sidebarWidth()
	footer, perch := m.chatSidebarFooter(room, composer, sidebarVisible)
	var sidebar []string
	if sidebarVisible {
		mainWidth -= sidebarWidth + huddleSidebarGap
		sidebar = m.sidebarRows(s, footer, room)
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
	status, notice := m.footerLines()
	if status != "" {
		status = s.accent(status)
	}
	if notice != "" {
		notice = s.muted(notice)
	}
	transcriptRoom := room
	var feedback []string
	if !c.timeline && showTranscript && c.huddle.Lifecycle == "created" && !fullPanel && m.height >= 3 {
		for _, line := range []string{status, notice} {
			if line != "" {
				feedback = append(feedback, line)
			}
		}
		// Use the two reserved footer rows for the hint and its blank separator.
		// On very short screens, keep status and notices visible instead.
		if len(feedback) <= room {
			transcriptRoom -= len(feedback)
			status, notice = c.startHint.startHint(s.width, s.styled), ""
		} else {
			feedback = nil
		}
	}
	if showTranscript && fullPanel {
		c.infoScroll = min(c.infoScroll, max(0, len(lines)-room))
	} else if showTranscript && !c.timeline && transcriptRoom > 0 {
		c.resolveTranscriptScroll(max(0, len(lines)-transcriptRoom), latestEntry, replyToFollow)
	}
	end := max(0, len(lines)-c.scroll)
	start := max(0, end-transcriptRoom)
	if fullPanel {
		// Panels start at the top; chat keeps its bottom-anchored scroll position.
		start = min(c.infoScroll, max(0, len(lines)-room))
		end = min(len(lines), start+room)
	} else if c.timeline {
		maxTop := max(0, len(lines)-transcriptRoom)
		start = maxTop
		if selectedFirst >= 0 {
			// Center the message within the transcript. If it doesn't fit,
			// keep its number visible instead of centering the clipped block.
			messageRows := selectedEnd - selectedFirst
			start = clamp(selectedFirst-max(0, (transcriptRoom-messageRows)/2), 0, maxTop)
		}
		end = min(len(lines), start+transcriptRoom)
	}
	badge, badgeCol := "", 0
	if showTranscript && !fullPanel && !c.timeline && transcriptRoom > 0 && end < len(lines) {
		badge = s.scrollBadge(len(lines) - end)
		badgeCol = mainWidth - ansi.StringWidth(badge)
		if badgeCol < 0 {
			badge = ""
		}
	}
	for row := 0; row < room; row++ {
		var line string
		if row >= transcriptRoom {
			line = feedback[row-transcriptRoom]
		} else if start+row < end {
			line = lines[start+row]
		}
		if badge != "" && row == transcriptRoom-1 {
			line = ansi.Truncate(line, badgeCol, "")
			padding := badgeCol - ansi.StringWidth(line)
			if s.styled && strings.IndexByte(line, ansi.ESC) >= 0 && !strings.HasSuffix(line, ansi.ResetStyle) {
				line += ansi.ResetStyle
			}
			line += strings.Repeat(" ", padding) + badge
		}
		if sidebarVisible {
			line = ansi.Truncate(line, mainWidth, "…")
			if sidebarLine := sidebar[row]; sidebarLine != "" {
				padding := mainWidth + huddleSidebarGap - ansi.StringWidth(line)
				// The gap and sidebar must not inherit the transcript's style.
				if s.styled && strings.IndexByte(line, ansi.ESC) >= 0 && !strings.HasSuffix(line, ansi.ResetStyle) {
					line += ansi.ResetStyle
				}
				line += strings.Repeat(" ", padding) + ansi.Truncate(sidebarLine, sidebarWidth, "…")
			}
		}
		s.line(line)
	}
	feedbackRows := composer.y - room
	if c.composerSize == composerMax || c.composerListOpen() {
		for _, line := range []string{status, notice} {
			if line != "" && feedbackRows > 0 {
				s.line(line)
				feedbackRows--
			}
		}
	} else {
		if feedbackRows == 2 {
			s.line(status)
		}
		if feedbackRows > 0 {
			s.line(notice)
		}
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
	} else if c.queueView != nil {
		cursor = c.renderQueue(s, composer)
	} else if c.subs != nil {
		m.renderChatSubHuddles(s, composer)
	} else {
		glyphColor := composerLabelColor
		if m.composerAnimating() {
			glyphColor = composerRainbow[c.animationFrame]
		}
		var usageLabel string
		if footer.usage == "" {
			usageLabel = c.sessionUsageLabel()
		}
		cursor = s.composer(composer, c.huddle.Config, glyphColor, m.composerWorking(), c.visibleContextUsage(), usageLabel, footer.model != "", m.terminalBlurred)
	}
	if !c.timeline && composer.actionFeedback {
		if c.showSteerWarning() {
			s.line(s.paint("⚠ Ctrl+Enter to steer", ansi.AttrBrightYellowForegroundColor))
		} else {
			s.line(c.interruptFeedbackLine(s))
		}
	}
	view := s.view()
	if perch {
		view.Content = m.perchFantail(view.Content, composer, sidebarVisible)
	}
	return m.finishChatView(s, view, cursor)
}

func (m model) finishChatView(s *screen, view tea.View, cursor *tea.Cursor) tea.View {
	c := m.chat
	view.KeyboardEnhancements.ReportEventTypes = true
	if m.rename != nil {
		return m.renderRenameDialog(s, view)
	}
	if q := c.queueView; q != nil && q.edit != nil && q.edit.discard {
		view.Content = m.renderQueueDiscard(s, view.Content)
	} else if c.timelineFork != nil {
		view.Content = m.renderTimelineDialog(s, view.Content)
	} else if c.palette != nil {
		view.Content = m.renderChatPalette(s, view.Content)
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
			statusParts = append(statusParts, "unacknowledged request (Ctrl+T retry)")
		}
	}
	if c.activeWorker() != "" {
		statusParts = append(statusParts, "worker running · Ctrl+X to cancel")
	}
	if resetAt := c.state.UsageLimitResetAtUnix; resetAt > 0 {
		statusParts = append(statusParts, usageLimitStatus(resetAt, time.Now(), m.config.displayLocation()))
	} else if c.state.Error != "" {
		statusParts = append(statusParts, c.state.Error)
	}
	status = plain(strings.Join(statusParts, " · "))
	notice := plain(c.notice)
	if q := c.queueView; q != nil && q.notice != "" {
		notice = plain(q.notice)
	}
	if warning := c.draftSync.warning(c.draft); warning != "" {
		if notice == "" {
			notice = warning
		} else {
			notice = warning + " · " + notice
		}
	}
	if c.draftErr != nil {
		status, notice = plain(c.draftErr.Error()), ""
	}
	if c.ready && c.state.SteeringQueued {
		steering := "Steering... (waiting for command to finish)"
		if notice == "" || notice == "Accepted" {
			notice = steering
		} else {
			notice = steering + " · " + notice
		}
	}
	return status, notice
}
