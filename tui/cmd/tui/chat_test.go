package main

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/dector/pwk/api"
)

func TestChatComposerBorder(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{draft: "abcdef界gh", cursor: 7}
	for _, tc := range []struct {
		width, height int
		want          string
		cursor        tea.Position
	}{
		{10, 7, "╭━━━━━━━━╮\n┃ abcdef ┃\n┃ ↪ 界gh ┃\n╰━━━━━━━━╯", tea.Position{X: 6, Y: 5}},
		{5, 7, "╭━━━╮\n┃ … ▓\n┃ g ░\n╰━━━╯", tea.Position{X: 2, Y: 5}},
		{4, 7, "> …░\n> g░\n> h▓", tea.Position{X: 2, Y: 5}},
		{10, 6, "> abcdef\n> ↪ 界gh", tea.Position{X: 6, Y: 5}},
	} {
		m := model{chat: c, width: tc.width, height: tc.height}
		view := m.chatView()
		if !strings.Contains(view.Content, tc.want) {
			t.Errorf("at %dx%d: expected %q in:\n%s", tc.width, tc.height, tc.want, view.Content)
		}
		if cursor := view.Cursor; cursor == nil || cursor.Shape != tea.CursorBar || cursor.Position != tc.cursor {
			t.Errorf("at %dx%d: expected bar cursor at %+v, got %+v", tc.width, tc.height, tc.cursor, cursor)
		}
		if rows := strings.Count(view.Content, "\n"); rows != tc.height {
			t.Errorf("at %dx%d: got %d rows", tc.width, tc.height, rows)
		}
	}
}

func TestChatComposerModelLabel(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{huddle: huddle{wireHuddle: wireHuddle{Config: &huddleConfig{
		Provider: "example", Model: "test-model", ThinkingLevel: "medium",
	}}}}
	for _, tc := range []struct {
		width int
		left  string
		right string
	}{
		{53, "╭━╾  (RAW)  ╼", "╾  example/test-model · medium ╼━╮"},
		{37, "╭", "╾  example/test-model · medium ╼━╮"},
		{26, "╭", "╾ example/test-model ╼━╮"},
		{18, "╭", "╾ test-model ╼━╮"},
		{14, "╭", "╾ test-… ╼━╮"},
		{9, "╭", "╮"},
	} {
		m := model{chat: c, width: tc.width, height: 7}
		view := m.chatView().Content
		want := tc.left + strings.Repeat("━", tc.width-ansi.StringWidth(tc.left+tc.right)) + tc.right
		if !strings.Contains(view, "\n"+want+"\n") {
			t.Errorf("at %d columns: expected top border %q in:\n%s", tc.width, want, view)
		}
	}
}

func TestChatComposerAnimationFollowsAgentStatus(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	c := &chatScreen{
		conn: &pwkapi.ChatConn{}, generation: 1,
		huddle: huddle{wireHuddle: wireHuddle{Config: &huddleConfig{Model: "test-model", ThinkingLevel: "medium"}}},
	}
	m := model{chat: c, width: 53, height: 7}
	if !m.View().ReportFocus {
		t.Fatal("the terminal should be asked to report focus changes")
	}
	setStatus := func(status string, revision uint64) {
		event := serverEvent{Type: "snapshot", Revision: revision, State: chatState{Status: status}}
		_, _ = m.Update(socketEvent{generation: c.generation, event: event})
	}

	badgeStyle := ansi.NewStyle().ForegroundColor(composerGold)
	modelLabel := ansi.NewStyle().ForegroundColor(composerLabelColor).Styled(" test-model · medium")
	setStatus("idle", 0)
	idle := m.View().Content
	if !strings.Contains(idle, badgeStyle.Styled(" (RAW) ")) || !strings.Contains(idle, modelLabel) {
		t.Fatal("idle should show the padded RAW badge in the border color")
	}

	setStatus("running", 1)
	if !c.animationPending || c.animationFrame != 0 {
		t.Fatal("running should schedule the wave animation")
	}
	if _, cmd := m.Update(composerAnimationTick{generation: 0}); cmd != nil || c.animationFrame != 0 {
		t.Fatal("tick from an old connection should not advance the animation")
	}
	tick := composerAnimationTick{generation: c.generation}
	frames := []string{
		"···▓█▓···", "·░▓█▓█▓░·", "░▓█▓░▓█▓░", "▓█▓░·░▓█▓",
		"█▓░···░▓█", "▓█▓░·░▓█▓", "░▓█▓░▓█▓░", "·░▓█▓█▓░·",
	}
	firstWave := badgeStyle.Styled(" " + frames[0] + " ")
	running := m.View().Content
	if !strings.Contains(running, firstWave) || !strings.Contains(running, modelLabel) {
		t.Fatal("running should show the wave in the badge and an unchanged model label")
	}
	for _, frame := range frames {
		badge := badgeStyle.Styled(" " + frame + " ")
		if want := strings.Replace(running, firstWave, badge, 1); m.View().Content != want {
			t.Fatalf("only the wave should change on frame %d", c.animationFrame)
		}
		if _, cmd := m.Update(tick); cmd == nil {
			t.Fatal("running tick should schedule another frame")
		}
	}
	if c.animationFrame != 0 {
		t.Fatal("animation should wrap after the last wave frame")
	}
	_, _ = m.Update(tick)

	blurred, cmd := m.Update(tea.BlurMsg{})
	m = blurred.(model)
	if cmd != nil || c.animationFrame != 1 {
		t.Fatal("blur should freeze the animation on the current frame")
	}
	frozenWave := badgeStyle.Styled(" " + frames[1] + " ")
	if view := m.View().Content; !strings.Contains(view, frozenWave) || !strings.Contains(view, modelLabel) {
		t.Fatal("while blurred and running, the frozen wave should stay gold without recoloring the model")
	}
	narrow := m
	narrow.width = 31
	if view := ansi.Strip(narrow.View().Content); !strings.Contains(view, frames[1]) || !strings.Contains(view, "medium ╼━╮") {
		t.Fatalf("the wave should cover the model only where they overlap:\n%s", view)
	}
	if _, cmd := m.Update(tick); cmd != nil || c.animationPending || c.animationFrame != 1 {
		t.Fatal("a pending tick should not advance or restart the animation while blurred")
	}
	setStatus("running", 2)
	if c.animationPending || c.revision != 2 {
		t.Fatal("socket updates should still apply without scheduling an animation while blurred")
	}
	focused, cmd := m.Update(tea.FocusMsg{})
	m = focused.(model)
	if cmd == nil || !c.animationPending || !strings.Contains(m.View().Content, frozenWave) {
		t.Fatal("focus should resume the animation from the frozen frame")
	}
	setStatus("idle", 3)
	if _, cmd := m.Update(tick); cmd != nil || c.animationFrame != 0 || c.animationPending || m.View().Content != idle {
		t.Fatal("idle should restore the RAW badge and stop ticking")
	}
	mutedBadge := ansi.NewStyle().ForegroundColor(composerMutedGold).Styled(" (RAW) ")
	if blurred, _ := m.Update(tea.BlurMsg{}); !strings.Contains(blurred.View().Content, mutedBadge) {
		t.Fatal("blur while idle should show the dimmed RAW badge")
	}
	t.Setenv("NO_COLOR", "1")
	setStatus("running", 4)
	if c.animationPending {
		t.Fatal("NO_COLOR should disable the animation")
	}
	if blurred, _ := m.Update(tea.BlurMsg{}); !strings.Contains(blurred.View().Content, frames[0]+"  ╼") {
		t.Fatal("NO_COLOR should show a static wave")
	}
}

func TestChatFooterOmitsRoutineStatus(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{ready: true, huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "started"}}}
	m := model{chat: c, width: 65, height: 12}
	for _, status := range []string{"idle", "running"} {
		c.state.Status = status
		view := m.chatView().Content
		if strings.Contains(view, "\n"+status+"\n") {
			t.Errorf("unexpected routine status in the footer: %s", status)
		}
	}
	c.pending = &command{}
	c.state.Error = "Huddle failed"
	const detail = "unacknowledged request (Alt+R retry) · Huddle failed"
	if view := m.chatView().Content; !strings.Contains(view, "\n"+detail+"\n") {
		t.Fatalf("expected retry and error details in the footer:\n%s", view)
	}
	c.pending, c.state.Error, c.ready = nil, "", false
	if view := m.chatView().Content; !strings.Contains(view, "\noffline\n") {
		t.Fatalf("expected the offline status in the footer:\n%s", view)
	}
}

func TestChatReservesOneStatusRowAboveComposer(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{ready: true}
	m := model{chat: c, width: 40, height: 12}
	room, composer := m.chatLayout()
	check := func(want string) {
		t.Helper()
		view := m.chatView()
		rows := strings.Split(view.Content, "\n")
		if len(rows) != m.height+1 || view.Cursor == nil || view.Cursor.Y != composer.y+1 {
			t.Fatalf("unexpected view height or cursor: %q, %+v", view.Content, view.Cursor)
		}
		if got := rows[composer.y-1]; got != want {
			t.Fatalf("status row = %q, want %q", got, want)
		}
		if gotRoom, _ := m.chatLayout(); gotRoom != room {
			t.Fatalf("transcript height changed from %d to %d", room, gotRoom)
		}
	}

	check("")
	c.git.stats = &gitStats{Added: 2, Removed: 1, Sidebar: &pwkapi.GitSidebarStats{Branch: "main"}}
	const git = gitBranchIcon + " main 0 · +2 -1"
	gitLine := strings.Repeat(" ", m.width-ansi.StringWidth(git)) + git
	check(gitLine)
	const errorPrefix = "Could not send"
	c.state.Error = errorPrefix + "\n" + strings.Repeat("x", m.width)
	check(errorPrefix + " " + strings.Repeat("x", m.width-len(errorPrefix)-2) + "…")
	c.state.Error = ""
	check(gitLine)
	c.notice = "Connect failed"
	c.ready = false
	check("Connect failed · offline")
	c.notice, c.ready = "", true
	m.width = sidebarMinimumWidth
	check("") // Wide screens keep Git info in the sidebar instead.
}

func TestUserMessageTranscriptBackground(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	m := model{width: 75, height: 20, chat: &chatScreen{state: chatState{Messages: []chatMessage{
		{Role: "user", Content: strings.Repeat("界", 21) + "\n\n\x1b[31mhello\x1b[0m"},
		{Role: "assistant", Content: "reply"},
	}}}}
	const background = "48;2;28;28;28"
	view := m.chatView().Content
	if strings.Contains(view, "[user]") || strings.Contains(view, "[assistant]") {
		t.Fatalf("unexpected role labels:\n%s", view)
	}
	var rows []string
	for _, line := range strings.Split(view, "\n") {
		if !strings.Contains(line, background) {
			continue
		}
		left, right, reset := strings.Cut(line, "\x1b[m")
		if !strings.Contains(left, "38;2;184;184;184") {
			t.Fatalf("expected muted gray text on the user message: %q", line)
		}
		if !reset || ansi.StringWidth(left) != 53 || strings.Contains(right, background) {
			t.Fatalf("expected a full-width highlight ending before the sidebar: %q", line)
		}
		text := ansi.Strip(left)
		if !strings.HasPrefix(text, " ") || !strings.HasSuffix(text, " ") {
			t.Fatalf("expected padding on both sides: %q", text)
		}
		rows = append(rows, strings.TrimSpace(text))
	}
	want := "\n[1] " + strings.Repeat("界", 21) + "\n\nhello\n"
	if strings.Join(rows, "\n") != want || strings.Contains(view, "\x1b[31mhello") {
		t.Fatalf("unexpected highlighted rows: %q", rows)
	}

	t.Setenv("NO_COLOR", "1")
	view = m.chatView().Content
	if strings.Contains(view, "[user]") || strings.Contains(view, "\x1b[") || !strings.Contains(view, "> hello") {
		t.Fatalf("expected a plain quote marker with NO_COLOR:\n%s", view)
	}
}

func TestAssistantThinkingInTranscript(t *testing.T) {
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		thinking string
		want     []string
	}{
		{" **First **idea****\n\n**Second line**\n", []string{"· First **idea**", "· Second line"}},
		{"**Opening only\nClosing only**", []string{"· **Opening only", "· Closing only**"}},
		{"****", nil},
	} {
		m := model{width: 60, height: 14, chat: &chatScreen{state: chatState{Messages: []chatMessage{
			{Role: "assistant", Content: "Final reply", Thinking: tc.thinking},
		}}}}
		view := m.chatView().Content
		if strings.Contains(view, "[assistant]") || !strings.Contains(ansi.Strip(view), "Final reply") {
			t.Fatalf("expected an unlabeled assistant reply:\n%s", view)
		}
		var rows []string
		for _, line := range strings.Split(view, "\n") {
			if strings.HasPrefix(line, "\x1b[2;3m") {
				rows = append(rows, ansi.Strip(line))
			}
		}
		if !slices.Equal(rows, tc.want) {
			t.Errorf("thinking %q: got styled rows %q, want %q", tc.thinking, rows, tc.want)
		}
	}
}

func TestTranscriptSeparatesOnlyUserBlocksAndReplies(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := model{width: 65, height: 28, chat: &chatScreen{state: chatState{Messages: []chatMessage{
		{Role: "user", Content: "First prompt"},
		{Role: "assistant", Content: "\nFirst reply\n"},
		{Role: "user", Content: "Second prompt"},
		{Role: "assistant", Thinking: "**Plan**\n\n**Then act**", ToolCalls: []toolCall{{Name: "read", Status: "succeeded"}}},
		{Role: "assistant", ToolCalls: []toolCall{{Name: "edit", Status: "succeeded"}}},
		{Role: "assistant", Thinking: "**Recheck**"},
		{Role: "assistant", Content: "\nSecond reply\n\nAnother paragraph\n"},
		{Role: "assistant", ToolCalls: []toolCall{{Name: "write", Status: "succeeded"}}},
	}}}}
	view := m.chatView().Content
	rows := strings.Split(view, "\n")
	for i, row := range rows {
		rows[i] = strings.TrimRight(row, " ")
	}
	want := "\n> [1] First prompt\n\n  [2]\nFirst reply\n\n> [3] Second prompt\n\n· Plan\n· Then act\n✓ read\n✓ edit\n· Recheck\n\n  [4]\nSecond reply\n\nAnother paragraph\n\n✓ write\n"
	if !strings.Contains(strings.Join(rows, "\n"), want) {
		t.Fatalf("expected a single separator around user blocks and replies, and no gaps around thinking and tools:\n%s", view)
	}
}

func TestStartupBannerScrollsWithTranscript(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	const motto = "finish a thought, not a marathon"
	const banner = " ✧ /pwk · " + motto
	c := &chatScreen{
		huddle: huddle{wireHuddle: wireHuddle{UID: "huddle-id", Title: "Old header title", CWD: "/workspace", Lifecycle: "started"}},
		motto:  motto,
	}
	m := model{chat: c, width: 70, height: 12}
	if view := m.chatView().Content; !strings.HasPrefix(view, "\n"+banner+"\n") || strings.Contains(view, c.huddle.CWD) || strings.Contains(view, c.huddle.Title) || strings.Contains(view, c.huddle.UID) {
		t.Fatalf("expected the chat banner in place of the old huddle header:\n%s", view)
	}
	c.state.Messages = []chatMessage{{Role: "user", Content: strings.Repeat("First prompt\n", 12)}}
	if view := m.chatView().Content; strings.Contains(view, banner) {
		t.Fatalf("banner should scroll out of view with the oldest content:\n%s", view)
	}
	c.scrollBy(-100)
	if view := m.chatView().Content; !strings.HasPrefix(view, "\n"+banner+"\n\n> [1] First prompt\n") {
		t.Fatalf("scrolling to the top should show the banner before messages:\n%s", view)
	}
}

func TestChatScrollBadgeFitsTranscriptRow(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	const prefix = "0123456789"
	for _, tc := range []struct {
		name, suffix, want string
	}{
		{"fits after truncation", "xy", "> [1] " + prefix + "x↓ 1"},
		// x/ansi's truncation can count the keycap as one cell, but its measured width is two.
		{"keycap exceeds badge column", "1️⃣x", "> [1] " + prefix + "1️⃣x"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &chatScreen{state: chatState{Messages: []chatMessage{{Role: "user", Content: prefix + tc.suffix}}}}
			m := model{chat: c, width: 20, height: 3}
			m.chatView() // Set the scroll range before scrolling up to the message row.
			c.scrollBy(-1)
			row, _, _ := strings.Cut(m.chatView().Content, "\n")
			if row != tc.want {
				t.Fatalf("transcript row = %q, want %q", row, tc.want)
			}
		})
	}
}

func TestStartupMottoIsKeptWhenReopeningHuddle(t *testing.T) {
	m := model{serverURL: "http://localhost"}
	s := huddle{wireHuddle: wireHuddle{UID: "huddle-id"}}
	opened, _ := m.openHuddle(s)
	m = opened.(model)
	defer m.chat.disconnect()
	motto := m.chat.motto
	if !slices.Contains(startupMottos[:], motto) {
		t.Fatalf("selected motto %q is not in the startup motto list", motto)
	}
	reopened, _ := m.openHuddle(s)
	if got := reopened.(model).chat.motto; got != motto {
		t.Fatalf("reopening changed the motto from %q to %q", motto, got)
	}
}

func TestHuddleSidebarResizesWithTranscript(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	message := strings.Repeat("界", 30)
	c := &chatScreen{
		huddle: huddle{wireHuddle: wireHuddle{UID: "huddle-id", Lifecycle: "started", CWD: "/workspace", Config: &huddleConfig{
			Provider: "example", Model: "test-model", ThinkingLevel: "medium",
		}}},
		state: chatState{
			Messages:     []chatMessage{{Role: "user", Content: message}},
			ContextUsage: &contextUsage{Tokens: 24_000, ContextWindow: 128_000},
		},
	}
	m := model{chat: c, height: 14}
	for _, width := range []int{74, 75, 120, 74} {
		m.width = width
		view := m.chatView().Content
		if width < 75 {
			if strings.Contains(view, "huddle-id ID") || !strings.Contains(view, message) {
				t.Errorf("at %d columns: expected full-width chat without the sidebar\n%s", width, view)
			}
			continue
		}
		if id, cwd := strings.Index(view, "huddle-id ID\n"), strings.Index(view, "/workspace Cwd\n"); id < 0 || cwd < 0 || id >= cwd {
			t.Errorf("at %d columns: expected ID before Cwd in the sidebar:\n%s", width, view)
		}
		if strings.Count(view, "/workspace") != 1 {
			t.Errorf("at %d columns: expected the working directory only in the sidebar:\n%s", width, view)
		}
		if strings.Contains(view, "│") {
			t.Errorf("at %d columns: sidebar should not have a divider", width)
		}
		const sidebarWidth = 25 // The context row is the widest.
		var sidebar []string
		for _, line := range strings.Split(view, "\n") {
			sidebar = append(sidebar, ansi.TruncateLeft(line, width-sidebarWidth, ""))
			if ansi.StringWidth(line) > width {
				t.Errorf("at %d columns: line exceeds terminal width: %q", width, line)
			}
		}
		if label := " example/test-model · medium"; !strings.Contains(view, label+" ╼━╮") || strings.Count(view, label) != 1 {
			t.Errorf("at %d columns: expected the model only in the input border:\n%s", width, view)
		}
		for _, want := range []string{"~24k / 128k (19%) Context", "       /workspace Cwd"} {
			if !slices.Contains(sidebar, want) {
				t.Errorf("at %d columns: missing or misaligned sidebar field %q", width, want)
			}
		}
		if strings.Contains(view, message) != (width == 120) {
			t.Errorf("at %d columns: transcript did not wrap to the available width", width)
		}
	}
}

func TestSidebarContextFollowsState(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "started"}}, conn: &pwkapi.ChatConn{}}
	m := model{chat: c, width: 100, height: 14}
	for _, tc := range []struct {
		event string
		want  string
	}{
		{`{"type":"snapshot","revision":1,"state":{"contextUsage":{"tokens":0,"contextWindow":128000}}}`, "~0 / 128k (0%)"},
		{`{"type":"update","revision":2,"state":{"contextUsage":{"tokens":24500,"contextWindow":1000000}}}`, "~24.5k / 1M (2%)"},
		{`{"type":"update","revision":3,"state":{}}`, "—"},
	} {
		var event serverEvent
		if err := json.Unmarshal([]byte(tc.event), &event); err != nil {
			t.Fatal(err)
		}
		_, _ = m.updateSocket(socketEvent{event: event})
		if view := m.chatView().Content; !strings.Contains(view, " "+tc.want+" Context\n") {
			t.Errorf("after %s, expected context %q in:\n%s", tc.event, tc.want, view)
		}
	}
	c.huddle.Lifecycle = "created"
	c.state.ContextUsage = &contextUsage{Tokens: 1000, ContextWindow: 128_000}
	if view := m.chatView().Content; !strings.Contains(view, " — Context\n") {
		t.Errorf("preview should not display context usage:\n%s", view)
	}
}

func TestSidebarSkillsFollowHuddleConfig(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{conn: &pwkapi.ChatConn{}}
	m := model{chat: c, width: 100, height: 24}
	for _, tc := range []struct {
		huddle string
		want   string
	}{
		{`{"lifecycle":"created"}`, "—"},
		{`{"lifecycle":"created","config":{"mode":"mini"}}`, "0"},
		{`{"lifecycle":"created","config":{"mode":"normal","tools":["read"]}}`, "pending startup"},
		{`{"lifecycle":"started","config":{"mode":"normal","tools":["read"],"skills":["notes","review"]}}`, "2"},
		{`{"lifecycle":"started","config":{"mode":"normal","tools":["read"],"skills":[]}}`, "0"},
	} {
		var event serverEvent
		if err := json.Unmarshal([]byte(`{"type":"huddle","huddle":`+tc.huddle+`}`), &event); err != nil {
			t.Fatal(err)
		}
		_, _ = m.updateSocket(socketEvent{event: event})
		if view := m.chatView().Content; !strings.Contains(view, " "+tc.want+" Skills\n") {
			t.Errorf("after %s, expected skills %q in:\n%s", tc.huddle, tc.want, view)
		}
	}
}

func TestHuddleInfoRemainsFullWidth(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	prompt := strings.Repeat("x", 55)
	c := &chatScreen{
		huddle: huddle{wireHuddle: wireHuddle{UID: "huddle-id", Lifecycle: "started", Config: &huddleConfig{SystemPrompt: prompt}}},
		draft:  "/info",
		cursor: len("/info"),
	}
	m := model{chat: c, height: 24}
	m.updateChatKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	for _, width := range []int{74, 75} {
		m.width = width
		view := m.chatView().Content
		if strings.Contains(view, "huddle-id ID") || strings.Contains(view, "/pwk") || !strings.Contains(view, "ID: huddle-id") || !strings.Contains(view, "System prompt: "+prompt) {
			t.Errorf("at %d columns: /info should show full-width details without the sidebar\n%s", width, view)
		}
	}
	m.updateChatKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if !strings.Contains(m.chatView().Content, "huddle-id ID") {
		t.Error("closing /info should restore the sidebar on a wide terminal")
	}
}

func TestPreviewPresetShortcut(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	c := &chatScreen{
		huddle: huddle{wireHuddle: wireHuddle{Lifecycle: "created", Config: &huddleConfig{Model: "default-model"}}},
		ready:  true, conn: &pwkapi.ChatConn{}, draft: "keep this draft", cursor: 4,
	}
	m := model{chat: c, width: 100, height: 24}
	key := tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl}
	_, send := m.updateChatKey(key)
	if send == nil || c.pending == nil || c.pending.Type != "toggle_preset" || c.pending.Content != "" {
		t.Fatalf("expected a dedicated toggle request, got %+v", c.pending)
	}
	if !strings.Contains(m.chatView().Content, "Model:      default-model") {
		t.Fatal("display should keep the last confirmed model while switching")
	}
	m.updateSocket(writeResult{})
	m.updateSocket(socketEvent{event: serverEvent{Type: "ack", RequestID: c.pending.RequestID}})
	next := c.huddle
	next.Config = &huddleConfig{Mode: "normal", Model: "sol", Tools: []string{"read", "bash", "edit", "write", "codemode_js"}, ThinkingLevel: "medium"}
	m.updateSocket(socketEvent{event: serverEvent{Type: "huddle", Huddle: next.wireHuddle}})
	view := m.chatView().Content
	for _, want := range []string{"Model:      sol · medium", "Tools:      read, bash, edit, write, codemode_js"} {
		if !strings.Contains(view, want) {
			t.Errorf("preview missing %q", want)
		}
	}
	if c.draft != "keep this draft" || c.cursor != 4 {
		t.Fatal("switching changed the draft")
	}
	c.huddle.Lifecycle = "started"
	_, send = m.updateChatKey(key)
	if send != nil || c.pending != nil {
		t.Fatal("switching should not be available after /start")
	}
}

func TestChatRetryStatus(t *testing.T) {
	now := time.Unix(100, 0)
	retry := pwkapi.ChatModelRetry{Attempt: 1, MaxAttempts: 3, RetryAtUnixMs: now.Add(1500 * time.Millisecond).UnixMilli()}
	if got := modelRetryStatus(retry, now); got != "Retrying… 1/3 (in 2s)" {
		t.Fatalf("waiting retry: %s", got)
	}
	retry.RetryAtUnixMs = 0
	c := &chatScreen{ready: true}
	c.state.Status, c.state.Retry = "running", &retry
	m := model{chat: c}
	if got, _ := m.footerLines(); got != "Retrying… 1/3" {
		t.Fatalf("active retry: %s", got)
	}
	c.state.Status, c.state.Retry, c.state.ContinueFailureID = "failed", nil, "run"
	if got, _ := m.footerLines(); !strings.Contains(got, "Alt+R to continue") || strings.Contains(got, "Retrying") {
		t.Fatalf("failed retry: %s", got)
	}
}
