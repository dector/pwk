package main

import (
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

func (s *screen) mutedItalic(text string) string { return s.paint(text, 2, 3) }
func (s *screen) thinkingLines(text string, width int, compact bool) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		line = plain(line)
		if inner, ok := strings.CutPrefix(strings.TrimSpace(line), "**"); ok {
			if inner, ok := strings.CutSuffix(inner, "**"); ok {
				line = inner
			}
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		prefix, indent := "", ""
		if width >= 4 {
			prefix, indent = "· ", "  "
		}
		if compact {
			return []string{s.mutedItalic(ansi.Truncate(prefix+line, width, "…"))}
		}
		for _, wrapped := range strings.Split(ansi.Hardwrap(line, width-len(indent), true), "\n") {
			lines = append(lines, s.mutedItalic(prefix+wrapped))
			prefix = indent
		}
	}
	return lines
}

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

// Use a muted background with a matching foreground for contrast on both terminal themes.
var userMessageStyle = ansi.NewStyle().
	BackgroundColor(ansi.RGBColor{R: 28, G: 28, B: 28}).
	ForegroundColor(ansi.RGBColor{R: 184, G: 184, B: 184})

func (s *screen) userMessageLines(text string, width int) []string {
	inner := width
	var prefix, blankRow string
	var lines []string
	if s.styled {
		// Shrink the side padding on narrow terminals to leave room for wide characters.
		padding := min(2, max(0, (width-2)/2))
		inner -= 2 * padding
		prefix = strings.Repeat(" ", padding)
		blankRow = userMessageStyle.Styled(strings.Repeat(" ", width))
		lines = append(lines, blankRow)
	} else if width >= 4 {
		prefix = "> "
		inner -= len(prefix)
	}
	for _, line := range strings.Split(text, "\n") {
		for _, wrapped := range strings.Split(ansi.Hardwrap(plain(line), inner, true), "\n") {
			row := prefix + ansi.Truncate(wrapped, inner, "…")
			if s.styled {
				row += strings.Repeat(" ", width-ansi.StringWidth(row))
				row = userMessageStyle.Styled(row)
			}
			lines = append(lines, row)
		}
	}
	if s.styled {
		lines = append(lines, blankRow)
	}
	return lines
}

var composerGold = ansi.RGBColor{R: 217, G: 164, B: 65}        // #D9A441
var composerLabelColor = ansi.RGBColor{R: 145, G: 137, B: 120} // #918978

var composerRainbow = [...]ansi.RGBColor{
	{R: 255, G: 92, B: 92},   // Red
	{R: 255, G: 153, B: 72},  // Orange
	{R: 247, G: 220, B: 83},  // Yellow
	{R: 106, G: 214, B: 104}, // Green
	{R: 73, G: 211, B: 227},  // Cyan
	{R: 107, G: 152, B: 255}, // Blue
	{R: 201, G: 112, B: 255}, // Violet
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

func (s *screen) composer(v composerViewport, config *sessionConfig, glyphColor ansi.RGBColor, backgroundWorking bool) *tea.Cursor {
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
		s.composerTopBorder(config, glyphColor, backgroundWorking, paint)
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

func (s *screen) composerTopBorder(config *sessionConfig, glyphColor ansi.RGBColor, backgroundWorking bool, paint func(string) string) {
	const topLeft, topRight = "╭━╾ ", " ╼"
	const sparkle = "󰙴" // Nerd Font glyph from reference.txt.
	const working = "[working]"
	// Leave room for the label caps, one horizontal stroke, and the corner.
	labelWidth := s.width - ansi.StringWidth(topLeft+topRight) - 2
	var indicator, label string
	if markerWidth := ansi.StringWidth(sparkle + " " + working); backgroundWorking && markerWidth <= labelWidth {
		// Keep the working marker intact before fitting the model into the remaining space.
		indicator, label = sparkle+" ", working
		if _, model := composerModelLabel(config, labelWidth-markerWidth-1, ""); model != "" {
			label += " " + model
		}
	} else {
		indicator, label = composerModelLabel(config, labelWidth, sparkle+" ")
	}
	if label == "" {
		s.line(paint("╭" + strings.Repeat("━", s.width-2) + "╮"))
		return
	}
	tail := strings.Repeat("━", 1+labelWidth-ansi.StringWidth(indicator+label))
	if s.styled {
		if indicator != "" {
			indicator = ansi.NewStyle().ForegroundColor(glyphColor).Styled(sparkle) + " "
		}
		label = ansi.NewStyle().ForegroundColor(composerLabelColor).Styled(label)
	}
	s.line(paint(topLeft) + indicator + label + paint(topRight+tail+"╮"))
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
