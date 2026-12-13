package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

func TestTranscriptReusesUnchangedRows(t *testing.T) {
	c := &chatScreen{state: chatState{Messages: []chatMessage{
		{Role: "user", Content: "Prompt", Timestamp: 1},
		{Role: "assistant", Content: "**Reply**", Thinking: "**Plan**", Timestamp: 3,
			ToolCalls: []toolCall{{Name: "read", Status: "succeeded", Arguments: map[string]json.RawMessage{"path": json.RawMessage(`"old.go"`)}}}},
	}}, workers: []workerEntry{{Timestamp: 2, Status: "running", Prompt: "worker prompt", Output: "worker output"}}}
	m, s := model{chat: c}, &screen{width: 40, styled: true}
	rows, _, _, _, _ := m.transcriptLines(s, c, 40, 20, false)
	first := slices.Clone(rows)
	user := &c.transcript.messages[0].body.rows[0]
	assistant := &c.transcript.messages[1]
	reply, thinking, tool := &assistant.body.rows[0], &assistant.thinking.rows[0], &assistant.tools[0].rows[0]
	worker := &c.transcript.workers[0].rows[0]

	rowsAgain, _, _, _, _ := m.transcriptLines(s, c, 40, 20, false)
	if &rows[0] != &rowsAgain[0] || !slices.Equal(first, rowsAgain) || reply != &assistant.body.rows[0] {
		t.Fatal("an unchanged render did not reuse the transcript and reply rows")
	}

	c.state.Messages[1].Content += "\n\nStreaming update\n\nAnother paragraph"
	rows, _, _, latest, _ := m.transcriptLines(s, c, 40, 20, false)
	if !strings.Contains(ansi.Strip(strings.Join(rows, "\n")), "Streaming update") || !strings.Contains(rows[latest], "old.go") {
		t.Fatalf("streamed reply or relocated tool summary missing: %q", rows)
	}
	if reply == &assistant.body.rows[0] || user != &c.transcript.messages[0].body.rows[0] || thinking != &assistant.thinking.rows[0] ||
		tool != &assistant.tools[0].rows[0] || worker != &c.transcript.workers[0].rows[0] {
		t.Fatal("growing the reply should only rerender its body")
	}

	// Tool arguments can change without replacing the containing slice or map.
	copy(c.state.Messages[1].ToolCalls[0].Arguments["path"], `"new.go"`)
	rows, _, _, latest, _ = m.transcriptLines(s, c, 40, 20, false)
	if !strings.Contains(rows[latest], "new.go") || tool == &assistant.tools[0].rows[0] {
		t.Fatalf("in-place argument edit did not invalidate the summary: %q", rows[latest])
	}
}

func TestTranscriptCacheMatchesFreshRender(t *testing.T) {
	t.Setenv("TERM", "xterm-kitty")
	c := &chatScreen{motto: "Hello", ghost: "Ghost text", followFinishedID: 9, state: chatState{Messages: []chatMessage{
		{Role: "user", Content: strings.Repeat("Prompt\n", 8), Timestamp: 1, ToneChange: pwkapi.ToneTell},
		{Role: "assistant", Thinking: "Plan", Content: "   ", Timestamp: 2},
		{Role: "shell", Content: "Public shell", Timestamp: 3},
		{Role: "assistant", ID: "stream:reply", Content: "| column A | column B |\n| --- | --- |\n| data A | data B |", Timestamp: 4},
	}}, huddle: huddle{wireHuddle: wireHuddle{
		ProjectWarning: "Project warning",
		Notices:        []pwkapi.SystemNotice{{CreatedAt: time.UnixMilli(3), Content: "A notice"}},
	}}, privateShell: []chatMessage{{Timestamp: 3, Content: "Private shell"}},
		workers: []workerEntry{{Timestamp: 3, Status: "running", Prompt: "Worker prompt", Output: "Worker output"}}}
	m := model{chat: c, kittyLogo: true}
	check := func(width, room int, styled, peek bool) []string {
		t.Helper()
		s := &screen{width: width, styled: styled}
		rows, first, end, latest, reply := m.transcriptLines(s, c, width, room, peek)
		fresh := *c
		fresh.transcript, fresh.markdown = transcriptCache{}, markdownCache{}
		cold := m
		cold.chat = &fresh
		want, wantFirst, wantEnd, wantLatest, wantReply := cold.transcriptLines(s, &fresh, width, room, peek)
		if !slices.Equal(rows, want) || first != wantFirst || end != wantEnd || latest != wantLatest || reply != wantReply {
			t.Fatalf("cached result differs from fresh render (width=%d room=%d styled=%t peek=%t timeline=%t):\n%q\nwant:\n%q", width, room, styled, peek, c.timeline, rows, want)
		}
		if peek && reply.id != "" {
			t.Fatalf("peek unexpectedly tracks a reply: %+v", reply)
		}
		if c.timeline && c.timelineSelection == 1 {
			if first < 0 || end-first != timelinePreviewRows+1 || !strings.Contains(rows[first], "[1]") || !strings.Contains(rows[end-1], "...") {
				t.Fatalf("timeline selection should cover the numbered prompt and its ellipsis, got [%d:%d] in %q", first, end, rows)
			}
			if styled && !strings.Contains(rows[first], timelineNumberStyle.String()+"[1]") {
				t.Fatalf("selected number is missing its highlight: %q", rows[first])
			}
		}
		return rows
	}
	text := ansi.Strip(strings.Join(check(36, 12, true, false), "\n"))
	for _, pair := range [][2]string{{"A notice", "Private shell"}, {"Private shell", "Worker output"}, {"Worker output", "Public shell"}, {"Public shell", "[2]"}, {"Ghost text", "Project warning"}} {
		a, b := strings.Index(text, pair[0]), strings.Index(text, pair[1])
		if a < 0 || a >= b {
			t.Fatalf("expected %q before %q in %q", pair[0], pair[1], text)
		}
	}
	m.kittyLogoReady = true
	c.motto = "Updated motto"
	check(36, 12, true, false)
	check(36, 3, true, false) // Banner size changes; cached transcript shifts upward.
	check(36, 3, true, true)  // Peek has no banner or follow target.
	c.huddle.Notices[0].CreatedAt = time.UnixMilli(5)
	c.workers[0].Status, c.workers[0].Output = "done", ""
	c.privateShell = nil
	c.state.Messages[1].Content = "Newly visible reply" // Renumber the last reply.
	check(36, 12, true, false)
	c.timeline = true
	check(36, 12, true, false)
	c.timelineSelection = 1
	check(36, 12, true, false)
	check(16, 12, true, false)
	check(16, 12, false, false)
	c.timeline = false
	c.huddle.Lifecycle = "created"
	c.ghost, c.huddle.ProjectWarning = "", ""
	c.state.Messages = []chatMessage{{Role: "user", Content: "Replacement conversation"}}
	check(16, 12, false, false)
	c.huddle.Lifecycle = "running"
	c.state.Messages, c.workers, c.huddle.Notices = nil, nil, nil
	if rows := check(16, 12, false, true); len(rows) != 0 {
		t.Fatalf("empty peek retained rows: %q", rows)
	}
}

func TestTranscriptCachedFollowAndScroll(t *testing.T) {
	c := &chatScreen{state: chatState{Messages: []chatMessage{
		{Role: "user", Content: "Prompt"},
		{Role: "assistant", ID: "stream:reply", Timestamp: 123, Content: strings.Repeat("Reply row\n\n", 12)},
	}}}
	m := model{chat: c}
	const room = 6
	render := func() (int, int, followReply) {
		rows, _, _, latest, reply := m.transcriptLines(&screen{width: 40}, c, 40, room, false)
		maxScroll := max(0, len(rows)-room)
		c.resolveTranscriptScroll(maxScroll, latest, reply)
		return maxScroll, latest, reply
	}
	maxScroll, latest, reply := render()
	if c.followAnchor.id != "stream:reply" || c.scroll != maxScroll-reply.row || latest != reply.row || c.scroll == 0 {
		t.Fatalf("reply not pinned: scroll=%d latest=%d reply=%+v", c.scroll, latest, reply)
	}
	c.state.Messages[1].ID = "9:0"
	maxScroll, _, reply = render()
	if c.followAnchor.id != "9:0" || c.scroll != maxScroll-reply.row {
		t.Fatalf("commit did not preserve the pin: anchor=%+v scroll=%d", c.followAnchor, c.scroll)
	}
	c.setManualTranscriptScroll(c.scrollMax - 1)
	c.state.Messages[1].Content += "\nMore text\nAnother row"
	maxScroll, _, reply = render()
	if c.scrollMode != fixed || maxScroll-c.scroll != 1 || reply.id != "" {
		t.Fatalf("manual scroll moved while streaming: mode=%v top=%d reply=%+v", c.scrollMode, maxScroll-c.scroll, reply)
	}
	c.jumpToTop = true
	maxScroll, _, _ = render()
	if c.scroll != maxScroll || c.jumpToTop {
		t.Fatalf("jump to top did not use full scroll range: scroll=%d max=%d", c.scroll, maxScroll)
	}
	c.jumpToLatest = true
	maxScroll, latest, _ = render()
	if c.scroll != maxScroll-latest || c.jumpToLatest {
		t.Fatalf("jump to latest did not use cached row position: scroll=%d max=%d latest=%d", c.scroll, maxScroll, latest)
	}
}
