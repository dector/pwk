package main

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// A block owns its rendered rows. Its placement says where those rows were
// copied into the flattened transcript on the previous render.
type transcriptBlock[K comparable] struct {
	key       K
	rows      []string
	placement transcriptPlacement
	valid     bool
}

func (b *transcriptBlock[K]) render(key K, render func() []string) []string {
	if !b.valid || b.key != key {
		b.set(key, render())
	}
	return b.rows
}

func (b *transcriptBlock[K]) set(key K, rows []string) {
	*b = transcriptBlock[K]{key: key, rows: rows, valid: true}
}

type transcriptPlacement struct {
	frame uint64
	start int
}

type transcriptMessageRows struct {
	body          transcriptBlock[transcriptMessageKey]
	thinking      transcriptBlock[string]
	attempt       transcriptBlock[string]
	tone          transcriptBlock[chatTone]
	tools         []transcriptBlock[transcriptToolKey]
	timelineTools transcriptBlock[timelineToolCounts]
}

type transcriptMessageKey struct {
	role, content   string
	number          int
	focused, marked bool
}

type transcriptToolKey struct {
	name, status           string
	timeout, path, command string
}

// Match the fields consumed by toolSummaryLines. Copy raw argument bytes only
// on a miss so even in-place tool updates invalidate the summary.
func transcriptToolRows(b *transcriptBlock[transcriptToolKey], s *screen, call toolCall, width int) []string {
	a := call.Arguments
	if !b.valid || b.key.name != call.Name || b.key.status != call.Status ||
		b.key.timeout != string(a["timeout"]) || b.key.path != string(a["path"]) || b.key.command != string(a["command"]) {
		b.set(transcriptToolKey{call.Name, call.Status, string(a["timeout"]), string(a["path"]), string(a["command"])}, s.toolSummaryLines(call, width))
	}
	return b.rows
}

type timelineToolCounts struct {
	total, succeeded, failed int
}

func (counts *timelineToolCounts) add(calls []toolCall) {
	counts.total += len(calls)
	for _, call := range calls {
		switch call.Status {
		case "succeeded":
			counts.succeeded++
		case "failed", "interrupted":
			counts.failed++
		}
	}
}

func timelineToolRows(b *transcriptBlock[timelineToolCounts], s *screen, counts timelineToolCounts, width int) []string {
	return b.render(counts, func() []string {
		text := fmt.Sprintf("Tools: %d (%d succeeded, %d failed)", counts.total, counts.succeeded, counts.failed)
		rows := strings.Split(ansi.Wrap(text, max(1, width), ""), "\n")
		for i, row := range rows {
			rows[i] = s.muted(row)
		}
		return rows
	})
}

type transcriptBannerKey struct {
	motto               string
	logo, ready, failed bool
}

type transcriptCache struct {
	width    int
	styled   bool
	frame    uint64
	lines    []string
	question *questionPlacement

	banner   transcriptBlock[transcriptBannerKey]
	messages []transcriptMessageRows
	notices  []transcriptBlock[string]
	private  []transcriptBlock[string]
	workers  []transcriptBlock[workerEntry]
	ghost    transcriptBlock[string]
	warning  transcriptBlock[string]
}

func resizeTranscriptCache[T any](items []T, size int) []T {
	if size > len(items) {
		return append(items, make([]T, size-len(items))...)
	}
	clear(items[size:])
	return items[:size]
}

// Keep transcript indexes stable for selection and caches. The Tools panel
// reads the original state so a collapsed attempt's results stay inspectable.
func (c *chatScreen) visibleTranscriptMessages(yield func(int, chatMessage) bool) {
	var collapsed bool
	for i, message := range c.state.Messages {
		if message.Role == "user" {
			collapsed = message.AttemptStatus != "" && c.collapsedAttempts[message.ID]
		} else if collapsed {
			continue
		}
		if !yield(i, message) {
			return
		}
	}
}

func (c *chatScreen) attemptLabel(message chatMessage) string {
	if message.AttemptStatus == "" {
		return ""
	}
	collapsed := c.collapsedAttempts[message.ID]
	var label string
	switch message.AttemptStatus {
	case "failed":
		label = "Failed"
	case "interrupted":
		label = "Interrupted"
	}
	if collapsed {
		if label != "" {
			label += " · "
		}
		label += "Details collapsed"
	} else if label != "" && message.AttemptFailure != "" {
		label += ": " + message.AttemptFailure
	}
	if c.timeline {
		if label != "" {
			label += " · "
		}
		if collapsed {
			label += "c Expand details"
		} else {
			label += "c Collapse details"
		}
	}
	return label
}

// The result is a read-only view of the cache, valid until the next render of c.
func (m model) transcriptLines(s *screen, c *chatScreen, mainWidth, room int, peek bool) ([]string, int, int, int, followReply) {
	t := &c.transcript
	if t.width != mainWidth || t.styled != s.styled {
		*t = transcriptCache{width: mainWidth, styled: s.styled}
	}
	t.messages = resizeTranscriptCache(t.messages, len(c.state.Messages))
	t.notices = resizeTranscriptCache(t.notices, len(c.huddle.Notices))
	t.private = resizeTranscriptCache(t.private, len(c.privateShell))
	t.workers = resizeTranscriptCache(t.workers, len(c.workers))
	t.frame++
	t.question = nil
	end := 0
	appendRows := func(rows []string, p *transcriptPlacement) {
		start := end
		end += len(rows)
		// Earlier blocks only wrote rows before start. If this block hasn't
		// moved or changed, its rows are already in the right place.
		if p == nil || p.frame == 0 || p.frame != t.frame-1 || p.start != start {
			if end > len(t.lines) {
				t.lines = append(t.lines[:start], rows...)
			} else {
				copy(t.lines[start:end], rows)
			}
		}
		if p != nil {
			*p = transcriptPlacement{frame: t.frame, start: start}
		}
	}
	selectedFirst, selectedEnd := -1, -1
	latestEntry := -1
	var replyToFollow followReply
	finishedPrefix := c.followFinishedPrefix()
	appendEntry := func(entry []string, p *transcriptPlacement) {
		if len(entry) > 0 {
			latestEntry = end
			appendRows(entry, p)
		}
	}
	if !peek {
		appendRows([]string{""}, nil)
		key := transcriptBannerKey{motto: m.chat.motto}
		if m.kittyLogo && mascotGraphic.fits(mainWidth, room-1) {
			key.logo, key.ready, key.failed = true, m.kittyLogoReady, m.kittyLogoFailed
		}
		banner := t.banner.render(key, func() []string {
			rows := m.startupBanner(s, mainWidth, room-1)
			for i, line := range rows {
				rows[i] = ansi.Truncate(line, mainWidth, "…")
			}
			return rows
		})
		appendRows(banner, &t.banner.placement)
		if len(c.state.Messages) > 0 || (!c.timeline && (c.huddle.Lifecycle == "created" || len(c.huddle.Notices) > 0 || len(c.privateShell) > 0 || len(c.workers) > 0 || c.ghost != "" || c.huddle.ProjectWarning != "")) {
			appendRows([]string{""}, nil)
		}
		if !c.timeline && c.huddle.Lifecycle == "created" {
			appendRows(m.startupLines(s, mainWidth), nil)
		}
	}
	c.markdown.prepare(mainWidth, s.styled, len(c.state.Messages))
	// User blocks and assistant replies share a separator when adjacent.
	appendGap := func() {
		if end == 0 || t.lines[end-1] != "" {
			appendRows([]string{""}, nil)
		}
	}
	selected := 0
	if c.timeline {
		selected = c.timelineSelected(c.timelineMessageCount())
	}
	messageNumber := 0
	appendMessage := func(rows []string, placement *transcriptPlacement, padding int) {
		appendGap()
		appendEntry(rows, placement)
		appendGap()
		latestEntry += padding
		if messageNumber == selected {
			selectedFirst = latestEntry
			selectedEnd = latestEntry + len(rows) - 2*padding
		}
	}
	labeledLines := func(label, content string) []string {
		return append([]string{s.muted(ansi.Truncate(label, mainWidth, "…"))}, toolTextLines(content, mainWidth)...)
	}
	appendLabeledEntry := func(b *transcriptBlock[string], label, content string) {
		rows := b.render(content, func() []string { return labeledLines(label, content) })
		appendEntry(rows, &b.placement)
	}
	noticeIndex, privateIndex, workerIndex := 0, 0, 0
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
				appendLabeledEntry(&t.notices[noticeIndex], "[system notice]", c.huddle.Notices[noticeIndex].Content)
				noticeIndex++
			case privateTime:
				appendLabeledEntry(&t.private[privateIndex], "[shell · private]", c.privateShell[privateIndex].Content)
				privateIndex++
			case workerTime:
				worker := c.workers[workerIndex]
				b := &t.workers[workerIndex]
				rows := b.render(worker, func() []string {
					label := workerLabel(worker)
					if worker.Output == "" {
						return []string{s.muted(ansi.Truncate(label, mainWidth, "…"))}
					}
					return labeledLines(label, worker.Output)
				})
				appendEntry(rows, &b.placement)
				workerIndex++
			}
		}
	}
	var toolCounts timelineToolCounts
	var toolGroup *transcriptBlock[timelineToolCounts] // Cache on the first tool-bearing entry in the group.
	flushTimelineTools := func() {
		if toolGroup == nil {
			return
		}
		appendRows(timelineToolRows(toolGroup, s, toolCounts, mainWidth), &toolGroup.placement)
		appendGap()
		toolCounts, toolGroup = timelineToolCounts{}, nil
	}
	userPadding := 0
	if s.styled {
		userPadding = 1
	}
	for index, message := range c.visibleTranscriptMessages {
		cached := &t.messages[index]
		// Merge by time without changing durable message order or cache indexes.
		if !c.timeline && message.Timestamp > 0 {
			appendLocalEntries(message.Timestamp)
		}
		var reply []string
		if message.Role == "assistant" && strings.TrimSpace(message.Content) != "" {
			reply = c.markdown.render(index, message.Content)
		} else {
			delete(c.markdown.entries, index)
		}
		if message.Role == "assistant" && !c.timeline {
			rows := cached.thinking.render(message.Thinking, func() []string {
				return s.thinkingLines(message.Thinking, mainWidth, false)
			})
			appendEntry(rows, &cached.thinking.placement)
		} else if message.Role != "assistant" {
			cached.thinking = transcriptBlock[string]{}
		}

		switch {
		case message.Role == "user" || len(reply) > 0:
			flushTimelineTools()
			messageNumber++
			key := transcriptMessageKey{
				role: message.Role, content: message.Content, number: messageNumber,
				focused: messageNumber == selected, marked: c.timeline && c.timelineIsMarked(index, message),
			}
			rows := cached.body.render(key, func() []string {
				style := messageNumberStyle
				switch {
				case key.focused && key.marked:
					style = timelineFocusedMarkedStyle
				case key.focused:
					style = timelineNumberStyle
				case key.marked:
					style = timelineMarkedStyle
				}
				if message.Role == "user" {
					return s.userMessageLines(message.Content, messageNumber, mainWidth, style)
				}
				return s.assistantMessageLines(reply, messageNumber, mainWidth, style)
			})
			if message.Role == "user" {
				appendMessage(rows, &cached.body.placement, userPadding)
				if label := c.attemptLabel(message); label != "" {
					rows := cached.attempt.render(label, func() []string {
						rows := wrapChatText(label, mainWidth)
						for i := range rows {
							rows[i] = s.muted(rows[i])
						}
						return rows
					})
					appendRows(rows, &cached.attempt.placement)
					appendGap()
				}
				if validTone(message.ToneChange) {
					tone := cached.tone.render(message.ToneChange, func() []string {
						return []string{s.muted(ansi.Truncate("Tone: "+toneLabel(message.ToneChange), mainWidth, "…"))}
					})
					appendRows(tone, &cached.tone.placement)
					appendGap()
				}
			} else {
				appendMessage(rows, &cached.body.placement, 0)
				if !peek && !c.timeline && c.followTarget(message, finishedPrefix) {
					replyToFollow = followReply{followAnchor{message.ID, message.Timestamp}, latestEntry}
				}
			}
		case message.Role != "assistant" && !c.timeline:
			key := transcriptMessageKey{role: message.Role, content: message.Content}
			rows := cached.body.render(key, func() []string {
				return labeledLines("["+plain(message.Role)+"]", message.Content)
			})
			appendEntry(rows, &cached.body.placement)
		default:
			cached.body = transcriptBlock[transcriptMessageKey]{}
		}
		cached.tools = resizeTranscriptCache(cached.tools, len(message.ToolCalls))
		if c.timeline {
			if message.Role == "assistant" && len(message.ToolCalls) > 0 {
				if toolGroup == nil {
					toolGroup = &cached.timelineTools
				}
				toolCounts.add(message.ToolCalls)
			}
		} else {
			for i, call := range message.ToolCalls {
				if batch := message.QuestionBatch; batch != nil && call.ResultEntryID == batch.ID {
					appendGap()
					rows, placement := c.questionRows(s, batch, mainWidth)
					if placement != nil && !peek {
						placement.start, placement.end = end, end+len(rows)
						placement.line += end
						if placement.cursor != nil {
							placement.cursor.Y += end
						}
						t.question = placement
					}
					appendEntry(rows, nil)
					if !peek && c.followTarget(message, finishedPrefix) {
						replyToFollow = followReply{followAnchor{message.ID, message.Timestamp}, latestEntry}
					}
					appendGap()
					continue
				}
				b := &cached.tools[i]
				appendEntry(transcriptToolRows(b, s, call, mainWidth), &b.placement)
			}
		}
	}
	if c.timeline {
		flushTimelineTools()
	} else {
		appendLocalEntries(1<<63 - 1)
		if c.ghost != "" {
			appendLabeledEntry(&t.ghost, "[system notice · ghost]", c.ghost)
		} else {
			t.ghost = transcriptBlock[string]{}
		}
		if c.huddle.ProjectWarning != "" {
			appendLabeledEntry(&t.warning, "[system notice · ghost]", c.huddle.ProjectWarning)
		} else {
			t.warning = transcriptBlock[string]{}
		}
	}
	clear(t.lines[end:])
	t.lines = t.lines[:end]
	return t.lines, selectedFirst, selectedEnd, latestEntry, replyToFollow
}
