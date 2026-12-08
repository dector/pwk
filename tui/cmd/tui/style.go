package main

import (
	"math"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// Only locally generated styling reaches the terminal. Callers must sanitize
// external text with plain before combining it with styled content.
type screen struct {
	strings.Builder
	width  int
	styled bool
}

func newScreen(width int) *screen {
	return &screen{width: max(1, width), styled: terminalStylesEnabled()}
}

func terminalStylesEnabled() bool {
	_, noColor := os.LookupEnv("NO_COLOR")
	return !noColor && os.Getenv("TERM") != "dumb"
}

func (s *screen) paint(text string, attrs ...ansi.Attr) string {
	if !s.styled {
		return text
	}
	return ansi.NewStyle(attrs...).Styled(text)
}

func (s *screen) italic(text string) string { return s.paint(text, 3) }
func (s *screen) bold(text string) string   { return s.paint(text, 1) }
func (s *screen) muted(text string) string  { return s.paint(text, 2) }
func (s *screen) accent(text string) string { return s.paint(text, 1, 36) }
func (s *screen) failure(err error) string {
	return s.paint("! Error: "+plain(err.Error()), 1, 31)
}

func (s *screen) line(text string) {
	s.WriteString(ansi.Truncate(text, s.width, "…"))
	s.WriteByte('\n')
}

func (s *screen) header(title, serverURL string) {
	s.line(s.accent(title))
	s.line(s.muted(plain(serverURL)))
	s.line(s.muted(strings.Repeat("─", min(s.width, 80))))
	s.line("")
}

func (s *screen) help(items ...string) {
	var parts []string
	for i := 0; i+1 < len(items); i += 2 {
		parts = append(parts, s.accent(items[i])+" "+s.muted(items[i+1]))
	}
	s.line(strings.Join(parts, s.muted(" · ")))
}

func (s *screen) field(label, before, after string, focused bool) {
	border := s.muted
	if focused {
		border = s.accent
		label = "> " + label
	}
	// Keep the cursor visible when a path is wider than its input box.
	inner := max(1, min(s.width, 80)-4)
	content := plain(before)
	if focused {
		content = ansi.TruncateLeft(content, max(0, ansi.StringWidth(content)-(inner-1)), "")
		content += s.accent("▏")
	}
	if focused {
		content += ansi.Truncate(plain(after), max(0, inner-ansi.StringWidth(content)), "…")
	} else {
		content += plain(after)
	}
	content = ansi.Truncate(content, inner, "…")
	content += strings.Repeat(" ", max(0, inner-ansi.StringWidth(content)))
	s.line(border("╭─ " + label + " " + strings.Repeat("─", max(0, inner-ansi.StringWidth(label)-1)) + "╮"))
	s.line(border("│ ") + content + border(" │"))
	s.line(border("╰" + strings.Repeat("─", inner+2) + "╯"))
}

var composerGold = ansi.RGBColor{R: 217, G: 164, B: 65} // #D9A441

func composerLabelColor(frame int) ansi.RGBColor {
	muted := ansi.RGBColor{R: 133, G: 125, B: 108} // #857D6C
	// Ease in and out so neither end of the pulse changes abruptly.
	blend := (1 - math.Cos(2*math.Pi*float64(frame)/composerPulseFrames)) / 2
	mix := func(from, to uint8) uint8 {
		return uint8(math.Round(float64(from) + blend*(float64(to)-float64(from))))
	}
	return ansi.RGBColor{R: mix(muted.R, composerGold.R), G: mix(muted.G, composerGold.G), B: mix(muted.B, composerGold.B)}
}

func composerCursorLine(before, after string, width int) (content string, column int) {
	// Keep the cursor inside the input, even at the end of a full line.
	before = ansi.TruncateLeft(before, max(0, ansi.StringWidth(before)-(width-1)), "")
	if ansi.StringWidth(before) > width-1 {
		// The cut landed inside a wide grapheme. Drop it to make room for the cursor.
		first, _ := ansi.FirstGraphemeCluster(before, ansi.GraphemeWidth)
		before = before[len(first):]
	}
	column = ansi.StringWidth(before)
	return before + ansi.Truncate(after, width-column, ""), column
}

func (s *screen) composer(v composerViewport, config *sessionConfig, pulseFrame int, backgroundWorking bool) *tea.Cursor {
	gold := ansi.NewStyle().ForegroundColor(composerGold)
	paint := func(text string) string {
		if !s.styled {
			return text
		}
		return gold.Styled(text)
	}
	prefix, suffix := "> ", ""
	available := s.width
	scrollbar := len(v.lines) > v.rows && s.width > 1
	if v.boxed {
		prefix, suffix = paint("┃ "), paint(" ")
		available -= 4 // Two borders and one space on each side.
	} else {
		if scrollbar {
			available--
		}
		if available <= 2 {
			prefix = ""
		}
		available -= len(prefix)
	}

	thumbStart, thumbSize := 0, 0
	if scrollbar {
		thumbSize = max(1, v.rows*v.rows/len(v.lines))
		thumbStart = v.top * (v.rows - thumbSize) / (len(v.lines) - v.rows)
	}
	y := v.y
	if v.boxed {
		s.composerTopBorder(config, pulseFrame, backgroundWorking, paint)
		y++
	}
	var cursor *tea.Cursor
	for row := 0; row < v.rows; row++ {
		index := v.top + row
		line := v.lines[index]
		var content string
		if index == v.cursorRow {
			var column int
			content, column = composerCursorLine(line[:v.cursorColumn], line[v.cursorColumn:], available)
			cursor = tea.NewCursor(ansi.StringWidth(prefix)+column, y+row)
			cursor.Shape, cursor.Blink = tea.CursorBar, false
			if s.styled && v.boxed {
				cursor.Color = composerGold
			}
		} else {
			content = ansi.Truncate(line, available, "")
		}
		edge := ""
		if scrollbar {
			edge = "░"
			if row >= thumbStart && row < thumbStart+thumbSize {
				edge = "▓"
			}
		} else if v.boxed {
			edge = "┃"
		}
		if edge != "" {
			content += strings.Repeat(" ", available-ansi.StringWidth(content))
		}
		s.line(prefix + content + suffix + paint(edge))
	}
	if v.boxed {
		s.line(paint("╰" + strings.Repeat("━", s.width-2) + "╯"))
	}
	return cursor
}

func (s *screen) composerTopBorder(config *sessionConfig, pulseFrame int, backgroundWorking bool, paint func(string) string) {
	rule := strings.Repeat("━", s.width-2)
	const topLeft, topRight = "╭━╾ ", " ╼"
	// Leave room for the label caps, one horizontal stroke, and the corner.
	labelWidth := s.width - ansi.StringWidth(topLeft+topRight) - 2
	const sparkle = "󰙴 " // Nerd Font glyph from reference.txt.
	indicator := sparkle
	if backgroundWorking {
		indicator = "> "
	}
	if indicator, label := composerModelLabel(config, labelWidth, indicator); label != "" {
		tail := strings.Repeat("━", 1+labelWidth-ansi.StringWidth(indicator+label))
		if s.styled {
			labelStyle := ansi.NewStyle().ForegroundColor(composerLabelColor(pulseFrame))
			if backgroundWorking && indicator != "" {
				label = paint(indicator) + labelStyle.Styled(label)
			} else {
				label = labelStyle.Styled(indicator + label)
			}
		} else {
			label = indicator + label
		}
		s.line(paint(topLeft) + label + paint(topRight+tail+"╮"))
	} else {
		s.line(paint("╭" + rule + "╮"))
	}
}

func composerModelLabel(config *sessionConfig, width int, indicator string) (string, string) {
	if config == nil || width < 2 {
		return "", ""
	}
	model := strings.TrimSpace(plain(config.Model))
	if model == "" {
		return "", ""
	}
	name := model
	if provider := strings.TrimSpace(plain(config.Provider)); provider != "" {
		name = provider + "/" + model
	}
	reasoning := strings.TrimSpace(plain(config.ThinkingLevel))
	if reasoning != "" {
		reasoning = " · " + reasoning
	}
	// Keep the model visible: drop the indicator, reasoning, then provider as space shrinks.
	if ansi.StringWidth(indicator+name+reasoning) <= width {
		return indicator, name + reasoning
	}
	if ansi.StringWidth(name+reasoning) <= width {
		return "", name + reasoning
	}
	if ansi.StringWidth(name) <= width {
		return "", name
	}
	return "", ansi.Truncate(model, width, "…")
}

func (s *screen) view() tea.View {
	view := tea.NewView(s.String())
	view.AltScreen = true
	view.ReportFocus = true
	return view
}
