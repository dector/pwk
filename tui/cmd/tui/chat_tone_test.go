package main

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/pwk/api"
)

func TestChatToneCycle(t *testing.T) {
	c := chatScreen{}
	if got := c.toneBadge(); got != "(RAW)" {
		t.Fatalf("initial badge = %q, want (RAW)", got)
	}
	for _, want := range []string{">ITERATE<", ">TELL<", "(RAW)"} {
		c.cycleTone(primaryTones)
		if got := c.toneBadge(); got != want {
			t.Fatalf("badge after cycling = %q, want %q", got, want)
		}
	}
	if c.toneSelection != "" {
		t.Fatalf("cycling back to RAW should clear the override, got %q", c.toneSelection)
	}

	c.state.Tone = toneTell
	if got := c.toneBadge(); got != "(TELL)" {
		t.Fatalf("active TELL badge = %q, want (TELL)", got)
	}
	c.cycleTone(primaryTones)
	if got := c.toneBadge(); got != ">RAW<" {
		t.Fatalf("badge after cycling from TELL = %q, want >RAW<", got)
	}
}

func TestChatSecondaryTone(t *testing.T) {
	c := &chatScreen{draft: "Help me plan", ready: true, conn: &pwkapi.ChatConn{}}
	c.state.Tone = toneRaw
	m := model{chat: c}
	primary := tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}
	secondary := tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl | tea.ModAlt}
	m.Update(secondary)
	if got := c.toneBadge(); got != ">ASKME<" || c.activeTone() != toneRaw {
		t.Fatalf("secondary shortcut should preview ASKME, got %q with active tone %q", got, c.activeTone())
	}
	m.Update(primary)
	if got := c.toneBadge(); got != "(RAW)" {
		t.Fatalf("primary shortcut should return to RAW, got %q", got)
	}
	m.Update(secondary)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if c.pending == nil || c.pending.Tone != toneAskMe {
		t.Fatalf("submit should carry ASKME: %+v (notice: %q)", c.pending, c.notice)
	}
	c.state.Tone = toneAskMe
	m.Update(secondary)
	if got := c.toneBadge(); got != ">ASKME-mk2<" {
		t.Fatalf("secondary shortcut should preview ASKME-mk2 from active ASKME, got %q", got)
	}
	m.Update(primary)
	if got := c.toneBadge(); got != ">RAW<" {
		t.Fatalf("primary shortcut from active ASKME should preview RAW, got %q", got)
	}
}
