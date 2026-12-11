package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

func TestTimelineCopySelectedMessage(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	const text = "**Selected message**\n\n  with spacing and 世界\n"
	for _, tc := range []struct {
		name    string
		project string
		entry   string
	}{
		{name: "forkable", project: "project", entry: "entry"},
		{name: "missing fork entry", project: "project"},
		{name: "no project", entry: "entry"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &chatScreen{draft: "keep this", notice: "Prior notice", state: chatState{Messages: []chatMessage{
				{Role: "assistant", Content: text, Thinking: "not copied", ForkEntryID: tc.entry},
				{Role: "user", Content: "latest message"},
			}}}
			if tc.project != "" {
				c.huddle.Config = &pwkapi.HuddleConfig{ProjectUUID: tc.project}
			}
			m := model{chat: c, width: 80, height: 24}
			enter := tea.KeyPressMsg{Code: tea.KeyEnter}
			pressChatKeys(t, m, tea.KeyPressMsg{Code: 't', Mod: tea.ModAlt}, tea.KeyPressMsg{Code: 'k'}, enter)
			view := m.View().Content
			copyRow, forkRow := strings.Index(view, "Copy"), strings.Index(view, "Fork")
			canFork := tc.project != "" && tc.entry != ""
			if copyRow < 0 || !strings.Contains(strings.SplitN(view[copyRow:], "\n", 2)[0], " y") ||
				canFork != (forkRow >= 0) || (canFork && forkRow < copyRow) {
				t.Fatalf("unexpected message actions:\n%s", view)
			}
			if !canFork {
				pressChatKeys(t, m, tea.KeyPressMsg{Code: 'f'})
			}
			_, cmd := m.Update(tea.KeyPressMsg{Code: 'y'})
			if cmd == nil {
				t.Fatal("expected clipboard and expiry commands")
			}
			batch, ok := cmd().(tea.BatchMsg)
			if !ok || len(batch) != 2 || batch[0]() != tea.SetClipboard(text)() {
				t.Fatal("expected to copy the exact selected message text and schedule expiry")
			}
			deadline := c.timelineCopiedUntil
			m.Update(timelineCopyExpired{deadline.Add(-time.Millisecond)})
			if view := m.View().Content; !strings.Contains(view, "Copied.") || !strings.Contains(view, "Prior notice") {
				t.Fatalf("expected copy confirmation alongside the prior notice:\n%s", view)
			}
			m.Update(timelineCopyExpired{deadline})
			if view := m.View().Content; strings.Contains(view, "Copied.") || !strings.Contains(view, "Prior notice") {
				t.Fatalf("expected only the copy confirmation to expire:\n%s", view)
			}
			if c.timelineAction != nil || !c.timeline || c.timelineSelection != 1 || c.draft != "keep this" {
				t.Fatal("copy should close only the action menu without changing the selection or draft")
			}
			if canFork {
				pressChatKeys(t, m, enter)
				_, cmd = m.Update(tea.KeyPressMsg{Code: 'f'})
				if cmd == nil || c.forking == nil || c.forking.EntryID != tc.entry || c.forking.Role != "assistant" {
					t.Fatal("expected to fork from the selected message")
				}
			}
		})
	}
}
