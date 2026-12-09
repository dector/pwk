package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	sidebarMinimumWidth = 75
	sidebarTopRows      = 5
	sidebarGitHeight    = 3
	sidebarButton       = "[*-*]"
	sidebarButtonInset  = (huddleSidebarWidth - len(sidebarButton)) / 2
	sidebarDialogOK     = "[OK]"
	sidebarDialogWidth  = 12
)

type sidebarFooter struct {
	buttonRow, gitTop, modelRow int
	hasGit                      bool
	model                       string
}

func (c *chatScreen) sidebarFooter(room int) sidebarFooter {
	f := sidebarFooter{buttonRow: room - 1, modelRow: room - 1}
	// Reserve the button's row regardless of focus so the stats don't jump.
	bottom := room
	if room >= sidebarTopRows+2 {
		f.model = sidebarModelLabel(c.huddle.Config)
		if f.model != "" {
			bottom--
		}
	}
	gitBottom := bottom
	if f.model != "" {
		gitBottom--
	} // Blank line between Git and the model.
	if c.git.stats.hasSidebarStats() && gitBottom-sidebarGitHeight-1 >= sidebarTopRows {
		f.hasGit = true
		f.gitTop = gitBottom - sidebarGitHeight
		f.buttonRow = f.gitTop - 1
	} else if f.model != "" {
		f.buttonRow = bottom - 1
	}
	return f
}

func (m model) chatSidebarFooter(room int, composer composerViewport, sidebarVisible bool) (sidebarFooter, bool) {
	perch := m.fantailEnabled && terminalStylesEnabled() && m.fantailFits(composer)
	if !sidebarVisible {
		return sidebarFooter{}, perch
	}
	footer := m.chat.sidebarFooter(room)
	available := footer.buttonRow - sidebarTopRows
	shift := 0
	if perch {
		// Clear enough room for the fantail below the footer.
		shift = max(0, room-(composer.y-fantailRows))
		if shift > available {
			perch, shift = false, 0
		}
	}
	if footer.hasGit || footer.model != "" {
		shift += min(2, max(0, available-shift))
	}
	footer.buttonRow -= shift
	footer.gitTop -= shift
	footer.modelRow -= shift
	return footer, perch
}

func sidebarModelLabel(config *huddleConfig) string {
	if config == nil {
		return ""
	}
	model := strings.TrimSpace(plain(config.Model))
	if model == "" {
		return ""
	}
	name := model
	if provider := strings.TrimSpace(plain(config.Provider)); provider != "" {
		name = provider + "/" + model
	}
	var reasoning string
	if level := strings.TrimSpace(plain(config.ThinkingLevel)); level != "" {
		reasoning = " · " + level
	}
	width := huddleSidebarWidth - ansi.StringWidth(composerModelIcon)
	if ansi.StringWidth(name+reasoning) <= width {
		return composerModelIcon + name + reasoning
	}
	if reasonWidth := ansi.StringWidth(reasoning); width-reasonWidth >= 5 {
		return composerModelIcon + ansi.Truncate(model, width-reasonWidth, "…") + reasoning
	}
	return composerModelIcon + ansi.Truncate(model, width, "…")
}

func (m model) sidebarFits(room int) bool {
	c := m.chat
	return m.width >= sidebarMinimumWidth && room > 0 && !c.showInfo && !c.showHelp && !c.showTools
}

func (m model) sidebarVisible(room int) bool {
	c := m.chat
	// Focus reveals the sidebar without changing its saved visibility.
	return (!c.sidebarHidden || c.sidebarFocused) && m.sidebarFits(room)
}

func (c *chatScreen) blurSidebar() {
	c.sidebarFocused, c.sidebarDialog = false, false
}

func toggleChatSidebar(m model) tea.Cmd {
	c := m.chat
	c.sidebarHidden = !c.sidebarHidden || c.sidebarFocused
	c.blurSidebar()
	c.palette = nil
	return nil
}

func toggleSidebarFocus(m model) tea.Cmd {
	c := m.chat
	if c.sidebarFocused {
		c.blurSidebar()
	} else {
		room, _ := m.chatLayout()
		if !m.sidebarFits(room) {
			return nil
		}
		c.sidebarFocused = true
	}
	c.palette = nil
	return nil
}

func (m model) handleSidebarKey(key string) bool {
	c := m.chat
	switch key {
	case "tab":
		toggleChatSidebar(m)
		return true
	case "shift+tab":
		toggleSidebarFocus(m)
		return true
	}
	if !c.sidebarFocused {
		return false
	}
	switch key {
	case "esc":
		c.blurSidebar()
	case "enter":
		c.sidebarDialog = true
	case "ctrl+q":
		return false
	}
	return true
}

func (m model) sidebarDialogPosition() (x, y int) {
	return (m.width - sidebarDialogWidth) / 2, (m.height - 4) / 2
}

func (m model) clickSidebar(msg tea.MouseClickMsg) {
	c := m.chat
	if msg.Button != tea.MouseLeft || !c.sidebarFocused || c.palette != nil || c.showShortcuts {
		return
	}
	if c.sidebarDialog {
		x, y := m.sidebarDialogPosition()
		x += (sidebarDialogWidth - len(sidebarDialogOK)) / 2
		if msg.Y == y+2 && msg.X >= x && msg.X < x+len(sidebarDialogOK) {
			c.sidebarDialog = false
		}
		return
	}
	room, composer := m.chatLayout()
	sidebarVisible := m.sidebarVisible(room)
	footer, _ := m.chatSidebarFooter(room, composer, sidebarVisible)
	x := m.width - huddleSidebarWidth + sidebarButtonInset
	if sidebarVisible && msg.Y == footer.buttonRow && msg.X >= x && msg.X < x+len(sidebarButton) {
		c.sidebarDialog = true
	}
}

func (m model) renderSidebarDialog(s *screen, background string) string {
	const inner = sidebarDialogWidth - 2
	row := func(text string, button bool) string {
		left := (inner - len(text)) / 2
		right := inner - len(text) - left
		if button {
			text = s.paint(text, 7)
		}
		return s.accent("│") + strings.Repeat(" ", left) + text + strings.Repeat(" ", right) + s.accent("│")
	}
	bar := strings.Repeat("─", inner)
	content := strings.Join([]string{s.accent("╭" + bar + "╮"), row("0_0", false), row(sidebarDialogOK, true), s.accent("╰" + bar + "╯")}, "\n")
	x, y := m.sidebarDialogPosition()
	popup := lipgloss.NewLayer(content).X(x).Y(y).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}
