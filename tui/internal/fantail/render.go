package fantail

import (
	"image/color"
	"strings"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

var fantailPalette = map[byte]ansi.RGBColor{
	'w': {R: 245, G: 231, B: 205},
	'd': {R: 83, G: 75, B: 79},
	'h': {R: 108, G: 91, B: 83},
	'b': {R: 150, G: 112, B: 82},
	'c': {R: 226, G: 179, B: 119},
	'k': {R: 15, G: 13, B: 16},
	'o': {R: 230, G: 151, B: 59},
	's': {R: 128, G: 187, B: 220},
	'a': {R: 186, G: 195, B: 205},
	'g': {R: 142, G: 204, B: 139},
	'p': {R: 248, G: 157, B: 181},
	'r': {R: 242, G: 116, B: 116},
	'u': {R: 81, G: 163, B: 232},
	'v': {R: 175, G: 139, B: 232},
	'y': {R: 255, G: 215, B: 105},
}

func (a Animation) Perch(content string, width, top, left int, state ViewState) string {
	// Shift the art down by one pixel so only the feet enter the border row.
	const perchRows = Rows + 1
	lines := strings.Split(content, "\n")
	buffer := uv.NewScreenBuffer(width, perchRows)
	buffer.Method = ansi.GraphemeWidth
	uv.NewStyledString(strings.Join(lines[top:top+perchRows], "\n")).Draw(buffer, buffer.Bounds())

	frame := a.behavior().frame()
	switch {
	case state.WaitingToHatch, state.Hatch == HatchPending && !a.hatching:
		frame = fantailHatchingSteps[0].frame
	case state.Blurred && state.Busy:
		frame = fantailThinkingSteps[fantailFullThought].frame
	case state.Blurred && a.finishedWhileBlurred:
		frame = fantailBalancingPose
	}
	// Only feet may interrupt the wire; keep books, resting poses, and labels clear of it.
	shift := 1
	for x := range Width {
		pixel := frame[len(frame)-1][x]
		if pixel != '.' && (pixel != 'o' || buffer.CellAt(left+x, Rows).Content != "━") {
			shift = 0
			break
		}
	}
	var pixels [2 * perchRows]string
	blank := strings.Repeat(".", Width)
	for i := range pixels {
		pixels[i] = blank
	}
	copy(pixels[shift:], frame[:])
	for y := range Rows + shift {
		for x := range Width {
			upper, lower := pixels[2*y][x], pixels[2*y+1][x]
			if upper == '.' && lower == '.' {
				continue
			}
			col := left + x
			cell := fantailPixelCell(upper, lower, buffer.CellAt(col, y).Style.Bg, fantailPalette)
			buffer.SetCell(col, y, &cell)
		}
		lines[top+y] = buffer.Line(y).Render()
	}
	return strings.Join(lines, "\n")
}

// fantailPixelCell draws two vertical pixels into one terminal cell.
func fantailPixelCell(upper, lower byte, background color.Color, palette map[byte]ansi.RGBColor) uv.Cell {
	cell := uv.Cell{Width: 1}
	cell.Style.Bg = background
	switch {
	case upper == '.':
		cell.Content, cell.Style.Fg = "▄", palette[lower]
	case lower == '.':
		cell.Content, cell.Style.Fg = "▀", palette[upper]
	case upper == lower:
		cell.Content, cell.Style.Fg = "█", palette[upper]
	default:
		cell.Content = "▀"
		cell.Style.Fg, cell.Style.Bg = palette[upper], palette[lower]
	}
	return cell
}

// SleepFrame is the current frame of a repeating sleep animation. The zero value starts the loop.
type SleepFrame int

func (f SleepFrame) Next() SleepFrame {
	return (f + 1) % SleepFrame(len(fantailSleepingSteps))
}

func (f SleepFrame) Delay() time.Duration {
	return fantailSleepingSteps[f].delay
}

type SleepRenderer struct {
	background ansi.RGBColor
	palette    map[byte]ansi.RGBColor
}

func NewSleepRenderer(background ansi.RGBColor) SleepRenderer {
	// Blend the bird into the dark room, keeping a little of its original color.
	shade := func(pixel, background uint8) uint8 { return uint8((int(pixel) + 3*int(background)) / 4) }
	palette := make(map[byte]ansi.RGBColor, len(fantailPalette))
	for pixel, c := range fantailPalette {
		palette[pixel] = ansi.RGBColor{
			R: shade(c.R, background.R),
			G: shade(c.G, background.G),
			B: shade(c.B, background.B),
		}
	}
	return SleepRenderer{background: background, palette: palette}
}

func (r SleepRenderer) Draw(buffer *uv.ScreenBuffer, index SleepFrame, left, top int) {
	frame := fantailSleepingSteps[index].frame
	for y := range Rows {
		for x := range Width {
			upper, lower := frame[2*y][x], frame[2*y+1][x]
			if upper == '.' && lower == '.' {
				continue
			}
			cell := fantailPixelCell(upper, lower, r.background, r.palette)
			buffer.SetCell(left+x, top+y, &cell)
		}
	}
}
