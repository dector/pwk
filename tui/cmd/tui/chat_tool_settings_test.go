package main

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestChatCodemodeShortcuts(t *testing.T) {
	c := &chatScreen{
		huddle:            huddle{wireHuddle: wireHuddle{Config: &huddleConfig{Tools: []string{codemodeJS, codemodePy}}}},
		commands:          []helpCommand{{Command: "/tool <+codemode_js|-codemode_js|+codemode_py|-codemode_py|+web_fetch|-web_fetch>"}},
		toolChangesOnSend: true,
	}
	c.palette = &chatPalette{chat: c, levels: []*chatPaletteLevel{&chatToolActions}}
	m := model{chat: c}
	press := func(keys ...rune) {
		for _, key := range keys {
			msg := tea.KeyPressMsg{Code: key, Text: string(key)}
			if key == 'C' {
				msg.Mod = tea.ModShift
			}
			m.updatePalette(msg, &c.palette)
		}
	}
	want := func(expected ...string) {
		t.Helper()
		if got := stagedSwitchDiff(c.stagedTools); !slices.Equal(got, expected) {
			t.Fatalf("got staged tools %v, want %v", got, expected)
		}
	}
	if !slices.ContainsFunc(c.palette.items(), func(item chatAction) bool {
		return item.hotkey == "cp" && strings.Contains(item.label, "not sandboxed")
	}) {
		t.Fatal("Python menu row must warn that it is not sandboxed")
	}
	press('c')
	want()
	press('j')
	want("-codemode_js")
	press('C') // Python is still on, so turn both off.
	want("-codemode_js", "-codemode_py")
	press('C') // Both are staged off, so turn both back on.
	want()
	press('c', 'p')
	want("-codemode_py")
	press('c', 'p')
	want()
	c.huddle.Config.Tools = nil
	press('C')
	want("+codemode_js", "+codemode_py")
	press('C')
	want()
	press('w', 'f') // The existing web prefix still works.
	want("+web_fetch")
}
