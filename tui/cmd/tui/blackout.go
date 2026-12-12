package main

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"pwk/tui/internal/fantail"
)

var blackoutMenu = chatPaletteLevel{items: []chatAction{
	{label: "Go", hotkey: "g", submenu: &chatPaletteLevel{section: "Go", items: []chatAction{blackoutAction}}},
}}

var blackoutBackground = ansi.RGBColor{R: 7, G: 8, B: 11}

var blackoutPrimaryColor = ansi.RGBColor{R: 104, G: 104, B: 110}
var blackoutSecondaryColor = ansi.RGBColor{R: 76, G: 76, B: 82}

var blackoutBird = fantail.NewSleepRenderer(blackoutBackground)

type blackoutState struct {
	active  bool
	frame   fantail.SleepFrame
	epoch   uint64
	palette *chatPalette
}

type blackoutTick uint64

func toggleBlackout(m *model) tea.Cmd {
	if m.chat != nil {
		m.chat.palette = nil
	}
	b := &m.blackout
	b.palette = nil
	b.active = !b.active
	b.frame = 0
	return m.resetBlackoutAnimation()
}

func (m *model) resetBlackoutAnimation() tea.Cmd {
	// Discard any timer queued before a toggle or focus change.
	m.blackout.epoch++
	return m.nextBlackoutFrame()
}

func (m model) nextBlackoutFrame() tea.Cmd {
	if !m.blackout.active || m.terminalBlurred {
		return nil
	}
	return tea.Tick(m.blackout.frame.Delay(), func(time.Time) tea.Msg {
		return blackoutTick(m.blackout.epoch)
	})
}

func (m *model) updateBlackoutKey(key tea.KeyPressMsg) tea.Cmd {
	if m.blackout.palette == nil && isMenuKey(key) {
		m.blackout.palette = &chatPalette{levels: []*chatPaletteLevel{&blackoutMenu}}
		return nil
	}
	return m.updatePalette(key, &m.blackout.palette)
}

func (m model) blackoutView() tea.View {
	width, height := max(1, m.width), max(1, m.height)
	buffer := uv.NewScreenBuffer(width, height)
	const textWidth = ansi.WcWidth
	buffer.Method = textWidth
	buffer.Fill(&uv.Cell{Content: " ", Width: 1, Style: uv.Style{Bg: blackoutBackground}})

	// The top two rows hold the drifting Zs. Center the bird itself.
	left, top := (width-fantail.Width)/2, (height-3)/2-2
	blackoutBird.Draw(&buffer, m.blackout.frame, left, top)

	primary, secondary := textWidth.Truncate(m.localProjectName, width, "…"), ""
	labelRows := 1
	if m.chat != nil {
		labelRows = 2
		title := strings.TrimSpace(plain(m.chat.huddle.Title))
		if title == "" {
			title = "Untitled huddle"
		}
		var project string
		if config := m.chat.huddle.Config; config != nil {
			project = strings.TrimSpace(plain(config.ProjectName))
		}
		primary = textWidth.Truncate(title, width, "…")
		if project != "" {
			primary, secondary = textWidth.Truncate(project, width, "…"), primary
		} else {
			secondary = plain(blackoutHomePath(m.chat.huddle.CWD))
			if pathWidth := textWidth.StringWidth(secondary); pathWidth > width {
				// If the cut lands inside a wide glyph, move it past that glyph.
				room := width - textWidth.StringWidth("…")
				for drop := pathWidth - room; ; drop++ {
					suffix := textWidth.TruncateLeft(secondary, drop, "")
					if textWidth.StringWidth(suffix) <= room {
						secondary = "…" + suffix
						break
					}
				}
			}
		}
	}
	// Drop the gap first in a short terminal, without covering the bird.
	birdBottom := top + fantail.Rows
	labelTop := max(birdBottom, min(birdBottom+1, height-labelRows))
	for i, label := range []struct {
		text string
		fg   ansi.RGBColor
	}{
		{primary, blackoutPrimaryColor},
		{secondary, blackoutSecondaryColor},
	} {
		y := labelTop + i
		w := textWidth.StringWidth(label.text)
		if y >= 0 && y < height && w > 0 {
			style := ansi.NewStyle().ForegroundColor(label.fg).BackgroundColor(blackoutBackground)
			uv.NewStyledString(style.Styled(label.text)).Draw(buffer, uv.Rect((width-w)/2, y, w, 1))
		}
	}

	s := newScreen(width)
	content := buffer.Render()
	if p := m.blackout.palette; p != nil {
		title := "Menu"
		if m.chat != nil {
			title = "Huddle"
		}
		content = p.render(s, m.height, title, content)
	}
	s.WriteString(content)
	view := s.view()
	view.BackgroundColor = blackoutBackground
	view.ForegroundColor = ansi.RGBColor{R: 175, G: 175, B: 175}
	view.KeyboardEnhancements.ReportEventTypes = true
	return view
}

func blackoutHomePath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	home = filepath.Clean(home)
	if path == home {
		return "~"
	}
	sep := string(filepath.Separator)
	if suffix, ok := strings.CutPrefix(path, strings.TrimSuffix(home, sep)+sep); ok {
		return "~" + sep + suffix
	}
	return path
}
