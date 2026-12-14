package main

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

var historyPreviewColor = ansi.RGBColor{R: 168, G: 132, B: 74}
var historyPreviewStyle = ansi.NewStyle(1).ForegroundColor(historyPreviewColor)

func historyPreviewAccent(s *screen, text string) string {
	if !s.styled {
		return text
	}
	return historyPreviewStyle.Styled(text)
}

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
	first, last, latest := m.preview.First, m.preview.Last, m.preview.Activity
	if live := m.preview.live; live != nil {
		latest = live.Activity
		if live.Last != nil && m.selectedHuddleWorking() {
			last = live.Last
		}
	}
	if last == nil {
		first, last = nil, first
	}
	var activity []string
	if latest != nil && m.selectedHuddleWorking() {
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
