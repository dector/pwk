package main

import "testing"

func TestChatToneCycle(t *testing.T) {
	c := chatScreen{}
	if got := c.toneBadge(); got != "(RAW)" {
		t.Fatalf("initial badge = %q, want (RAW)", got)
	}
	for _, want := range []string{">ITERATE<", ">TELL<", "(RAW)"} {
		c.cycleTone()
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
	c.cycleTone()
	if got := c.toneBadge(); got != ">RAW<" {
		t.Fatalf("badge after cycling from TELL = %q, want >RAW<", got)
	}
}
