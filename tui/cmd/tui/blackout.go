package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

var blackoutMenu = chatPaletteLevel{items: []chatAction{
	{label: "Go", hotkey: "g", submenu: &chatPaletteLevel{section: "Go", items: []chatAction{blackoutAction}}},
}}

var blackoutBackground = ansi.RGBColor{R: 7, G: 8, B: 11}

var blackoutTitleColor = ansi.RGBColor{R: 104, G: 104, B: 110}
var blackoutPathColor = ansi.RGBColor{R: 76, G: 76, B: 82}

var blackoutBirdPalette = func() map[byte]ansi.RGBColor {
	// Blend the bird into the dark room, keeping a little of its original color.
	shade := func(pixel, background uint8) uint8 { return uint8((int(pixel) + 3*int(background)) / 4) }
	palette := make(map[byte]ansi.RGBColor, len(fantailPalette))
	for pixel, c := range fantailPalette {
		palette[pixel] = ansi.RGBColor{
			R: shade(c.R, blackoutBackground.R),
			G: shade(c.G, blackoutBackground.G),
			B: shade(c.B, blackoutBackground.B),
		}
	}
	return palette
}()

type blackoutState struct {
	active  bool
	frame   int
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
	return tea.Tick(fantailSleepingSteps[m.blackout.frame].delay, func(time.Time) tea.Msg {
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

	frame := fantailSleepingSteps[m.blackout.frame].frame
	// The top two rows hold the drifting Zs. Center the bird itself.
	left, top := (width-fantailWidth)/2, (height-3)/2-2
	for y := range fantailRows {
		for x := range fantailWidth {
			upper, lower := frame[2*y][x], frame[2*y+1][x]
			if upper == '.' && lower == '.' {
				continue
			}
			cell := fantailPixelCell(upper, lower, blackoutBackground, blackoutBirdPalette)
			buffer.SetCell(left+x, top+y, &cell)
		}
	}

	if m.chat != nil {
		title := strings.TrimSpace(plain(m.chat.huddle.Title))
		if title == "" {
			title = "Untitled huddle"
		}
		path := plain(m.chat.huddle.CWD)
		if pathWidth := textWidth.StringWidth(path); pathWidth > width {
			// If the cut lands inside a wide glyph, move it past that glyph.
			room := width - textWidth.StringWidth("…")
			for drop := pathWidth - room; ; drop++ {
				suffix := textWidth.TruncateLeft(path, drop, "")
				if textWidth.StringWidth(suffix) <= room {
					path = "…" + suffix
					break
				}
			}
		}
		// Drop the gap first in a short terminal, without covering the bird.
		birdBottom := top + fantailRows
		labelTop := max(birdBottom, min(birdBottom+1, height-2))
		for i, label := range []struct {
			text string
			fg   ansi.RGBColor
		}{
			{textWidth.Truncate(title, width, "…"), blackoutTitleColor},
			{path, blackoutPathColor},
		} {
			y := labelTop + i
			w := textWidth.StringWidth(label.text)
			if y >= 0 && y < height && w > 0 {
				style := ansi.NewStyle().ForegroundColor(label.fg).BackgroundColor(blackoutBackground)
				uv.NewStyledString(style.Styled(label.text)).Draw(buffer, uv.Rect((width-w)/2, y, w, 1))
			}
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
