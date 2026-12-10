package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSidebarResizeLimits(t *testing.T) {
	m := model{chat: &chatScreen{}, width: sidebarMinimumWidth + 7}
	resizeChatSidebar(100)(&m)
	if got, want := m.sidebarWidth(), huddleSidebarWidth+7; got != want {
		t.Fatalf("maximum width = %d, want %d", got, want)
	}
	resizeChatSidebar(-100)(&m)
	if got := m.sidebarWidth(); got != sidebarMinPanelWidth {
		t.Fatalf("minimum width = %d", got)
	}
}

func TestSidebarClickTargetMatchesRenderedButton(t *testing.T) {
	for _, tc := range []struct {
		width  int
		button string
	}{{100, sidebarButton}, {22, sidebarMenuButton}} {
		c := &chatScreen{sidebarFocused: true}
		m := model{chat: c, width: tc.width, height: 24}
		found := false
		for y, row := range strings.Split(m.chatView().Content, "\n") {
			row = ansi.Strip(row)
			before, _, ok := strings.Cut(row, tc.button)
			if !ok {
				continue
			}
			found = true
			x := ansi.StringWidth(before)
			m.clickSidebar(tea.MouseClickMsg{X: x - 1, Y: y, Button: tea.MouseLeft})
			if c.sidebarDialog || c.palette != nil {
				t.Fatalf("width %d: click outside button was handled", tc.width)
			}
			m.clickSidebar(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
			if (tc.button == sidebarButton && !c.sidebarDialog) || (tc.button == sidebarMenuButton && c.palette == nil) {
				t.Fatalf("width %d: rendered button did not react at (%d,%d)", tc.width, x, y)
			}
			break
		}
		if !found {
			t.Fatalf("width %d: button %q not rendered", tc.width, tc.button)
		}
	}
}
