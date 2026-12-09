package main

import (
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

var blackoutMenu = chatPaletteLevel{items: []chatAction{
	{label: "Go", hotkey: "g", submenu: &chatPaletteLevel{section: "Go", items: []chatAction{blackoutAction}}},
}}

var blackoutBackground = ansi.RGBColor{R: 7, G: 8, B: 11}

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
	active bool
	frame  int
	epoch  uint64
}

type blackoutTick uint64

func toggleBlackout(m *model) tea.Cmd {
	m.chat.palette = nil
	b := &m.blackout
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
	if m.chat.palette == nil {
		if key.String() == menuKey {
			m.chat.palette = &chatPalette{chat: m.chat, levels: []*chatPaletteLevel{&blackoutMenu}}
		}
		return nil
	}
	return m.updateChatPalette(key)
}

func (m model) blackoutView() tea.View {
	width, height := max(1, m.width), max(1, m.height)
	buffer := uv.NewScreenBuffer(width, height)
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

	s := newScreen(width)
	content := buffer.Render()
	if m.chat.palette != nil {
		content = m.renderChatPalette(s, content)
	}
	s.WriteString(content)
	view := s.view()
	view.BackgroundColor = blackoutBackground
	view.ForegroundColor = ansi.RGBColor{R: 175, G: 175, B: 175}
	view.KeyboardEnhancements.ReportEventTypes = true
	return view
}
