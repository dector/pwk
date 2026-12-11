package main

import (
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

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
				if !c.timeline && (message.ToneChange == toneRaw || message.ToneChange == toneIterate) {
					appendGap()
					appendEntry([]string{s.muted(ansi.Truncate("TONE: "+message.ToneChange.label(), mainWidth, "…"))})
				}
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
