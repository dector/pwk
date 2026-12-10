package main

import (
	"fmt"
	"math"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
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

var scrollBadgeStyle = ansi.NewStyle().
	BackgroundColor(composerLabelColor).
	ForegroundColor(ansi.RGBColor{R: 28, G: 25, B: 21})

func (s *screen) scrollBadge(lines int) string {
	label := fmt.Sprintf("↓ %d", lines)
	if !s.styled {
		return label
	}
	return scrollBadgeStyle.Styled(" " + label + " ")
}

var messageNumberStyle = ansi.NewStyle().ForegroundColor(ansi.RGBColor{R: 112, G: 112, B: 112})

// Use a muted background with a matching foreground for contrast on both terminal themes.
var userMessageForeground = ansi.RGBColor{R: 184, G: 184, B: 184}
var userMessageStyle = ansi.NewStyle().
	BackgroundColor(ansi.RGBColor{R: 28, G: 28, B: 28}).
	ForegroundColor(userMessageForeground)

// Leave space for at least one wide character after the number.
func messageNumberPrefix(number, width int) string {
	prefix := fmt.Sprintf("[%d] ", number)
	if len(prefix)+2 > width {
		return ""
	}
	return prefix
}

// Make each row safe to render independently of its neighbors.
func isolateStyledLines(text string) string {
	if strings.IndexByte(text, ansi.ESC) < 0 {
		return text
	}
	var rows strings.Builder
	w := lipgloss.NewWrapWriter(&rows)
	_, _ = w.Write([]byte(text))
	_ = w.Close()
	return rows.String()
}

func (s *screen) numberMessage(lines []string, number, width int, numberStyle ansi.Style) []string {
	prefix := messageNumberPrefix(number, width)
	if prefix == "" {
		return lines
	}
	if s.styled {
		prefix = numberStyle.Styled(prefix)
	}
	// Glamour pads some lines. Don't wrap that padding onto a new row.
	first := prefix + lines[0]
	if ansi.StringWidth(strings.TrimRight(ansi.Strip(first), " ")) <= width {
		first = ansi.Truncate(first, width, "")
	} else {
		first = isolateStyledLines(ansi.Hardwrap(first, width, true))
	}
	// The markdown cache owns lines, so only decorate a fresh slice.
	return append(strings.Split(first, "\n"), lines[1:]...)
}

func (s *screen) userMessageLines(text string, number, width int, numberStyle ansi.Style, maxLines int) []string {
	inner := width
	var prefix, blankRow string
	var lines []string
	if s.styled {
		// Shrink the side padding on narrow terminals to leave room for wide characters.
		padding := min(1, max(0, (width-2)/2))
		inner -= 2 * padding
		prefix = strings.Repeat(" ", padding)
		blankRow = userMessageStyle.Styled(strings.Repeat(" ", width))
		lines = append(lines, blankRow)
	} else if width >= 4 {
		prefix = "> "
		inner -= len(prefix)
	}
	appendRow := func(text string) {
		row := prefix + text
		if s.styled {
			row += strings.Repeat(" ", width-ansi.StringWidth(row))
			row = userMessageStyle.Styled(row)
		}
		lines = append(lines, row)
	}
	const wrapMarker = "↪ "
	markerWidth := ansi.StringWidth(wrapMarker)
	showMarker := inner-markerWidth >= 2
	marker := wrapMarker
	if s.styled {
		// Reset intensity without resetting the block's background.
		marker = ansi.NewStyle(2).String() + marker + ansi.NewStyle(22).String()
	}
	numberPrefix := messageNumberPrefix(number, inner)
	parts := strings.Split(text, "\n")
	bodyLines := 0
body:
	for i, line := range parts {
		line = plain(line)
		if i == 0 {
			line = numberPrefix + line
		}
		var rows []string
		if showMarker {
			// The first row uses the full width; only continuations need room for the marker.
			first := ansi.Truncate(line, inner, "")
			rows = append(rows, first)
			if rest := line[len(first):]; rest != "" {
				rows = append(rows, strings.Split(ansi.Hardwrap(rest, inner-markerWidth, true), "\n")...)
			}
		} else {
			rows = strings.Split(ansi.Hardwrap(line, inner, true), "\n")
		}
		for j, wrapped := range rows {
			if j > 0 && showMarker {
				wrapped = marker + wrapped
			}
			wrapped = ansi.Truncate(wrapped, inner, "…")
			bodyLines++
			if i == 0 && j == 0 && s.styled && numberPrefix != "" {
				// Restore only the foreground so the block keeps its background.
				wrapped = numberStyle.String() + numberPrefix +
					ansi.NewStyle().ForegroundColor(userMessageForeground).String() + strings.TrimPrefix(wrapped, numberPrefix)
			}
			appendRow(wrapped)
			if maxLines > 0 && bodyLines == maxLines {
				if j+1 < len(rows) || i+1 < len(parts) {
					appendRow(timelineEllipsis(inner))
				}
				break body
			}
		}
	}
	if s.styled {
		lines = append(lines, blankRow)
	}
	return lines
}

var composerGold = ansi.RGBColor{R: 217, G: 164, B: 65}        // #D9A441
var composerMutedGold = ansi.RGBColor{R: 138, G: 108, B: 57}   // #8A6C39
var composerLabelColor = ansi.RGBColor{R: 145, G: 137, B: 120} // #918978
var composerAlertColor = ansi.RGBColor{R: 255, G: 95, B: 92}   // #FF5F5C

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

func (s *screen) metadataValue(text string) string {
	if !s.styled || text == "" {
		return text
	}
	return ansi.NewStyle().ForegroundColor(ansi.RGBColor{R: 148, G: 148, B: 148}).Styled(text)
}

func (s *screen) composer(v composerViewport, config *huddleConfig, glyphColor ansi.RGBColor, working bool, usage *contextUsage, usageLabel string, modelInSidebar, dimBorder bool) *tea.Cursor {
	borderColor := composerGold
	if v.boxed && dimBorder {
		borderColor = composerMutedGold
	}
	borderStyle := ansi.NewStyle().ForegroundColor(borderColor)
	paint := func(text string) string {
		if !s.styled {
			return text
		}
		return borderStyle.Styled(text)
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
		if v.label != "" {
			label := ansi.Truncate(v.label, max(0, s.width-3-composerLabelCapsWidth), "…")
			s.composerBorder("╭", "╮", s.composerModelStyle(label), "", paint)
		} else {
			s.composerTopBorder(config, glyphColor, working, modelInSidebar, paint)
		}
		y++
	}
	var cursor *tea.Cursor
	for row := 0; row < v.rows; row++ {
		index := v.top + row
		var line string
		if index < len(v.lines) {
			line = v.lines[index]
		}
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
		context := s.composerContextLabel(usage)
		if v.edited && s.width >= 3+composerLabelCapsWidth+len("Edited") {
			context = s.metadataValue("Edited")
		}
		// Reserve both corners and at least one stroke between the labels.
		available := s.width - 3 - composerLabelCapsWidth
		if context != "" {
			available -= composerLabelCapsWidth + ansi.StringWidth(context)
		}
		if ansi.StringWidth(usageLabel) > available {
			usageLabel = ""
		}
		s.composerBorder("╰", "╯", context, s.metadataValue(usageLabel), paint)
	}
	return cursor
}

const composerLabelCapsWidth = 5

func (s *screen) composerBorder(start, end, left, right string, paint func(string) string) {
	gap := s.width - 2
	if left != "" {
		start = paint(start+"━╾ ") + left + paint(" ╼")
		gap -= composerLabelCapsWidth + ansi.StringWidth(left)
	} else {
		start = paint(start)
	}
	if right != "" {
		end = paint("╾ ") + right + paint(" ╼━"+end)
		gap -= composerLabelCapsWidth + ansi.StringWidth(right)
	} else {
		end = paint(end)
	}
	s.line(start + paint(strings.Repeat("━", gap)) + end)
}

const composerModelIcon = " "

func (s *screen) composerModelStyle(text string) string {
	if !s.styled || text == "" {
		return text
	}
	return ansi.NewStyle().ForegroundColor(composerLabelColor).Styled(text)
}

func (s *screen) composerTopBorder(config *huddleConfig, glyphColor ansi.RGBColor, working, modelInSidebar bool, paint func(string) string) {
	const sparkle = "󰙴" // Nerd Font glyph from reference.txt.
	const workingLabel = sparkle + " [working]"
	// Reserve two corners and at least one stroke between the labels.
	labelWidth := s.width - 3 - composerLabelCapsWidth
	modelWidth := labelWidth
	model := composerModelLabel(config, modelWidth)
	var indicator string
	if working {
		glyphColor = composerAlertColor
		if ansi.StringWidth(workingLabel) <= labelWidth {
			indicator = workingLabel
		} else if ansi.StringWidth(sparkle) <= labelWidth {
			indicator = sparkle
		}
	} else if modelInSidebar || model != "" {
		idleWidth := ansi.StringWidth(sparkle)
		if !modelInSidebar {
			idleWidth += composerLabelCapsWidth + 2
		}
		if idleWidth <= labelWidth {
			indicator = sparkle
		}
	}
	if modelInSidebar {
		model = ""
	} else if indicator != "" {
		modelWidth -= composerLabelCapsWidth + ansi.StringWidth(indicator)
		model = composerModelLabel(config, modelWidth)
	}
	if model != "" && ansi.StringWidth(composerModelIcon+model) <= modelWidth {
		model = composerModelIcon + model
	}
	if s.styled && indicator != "" {
		indicator = ansi.NewStyle().ForegroundColor(glyphColor).Styled(indicator)
	}
	s.composerBorder("╭", "╮", indicator, s.composerModelStyle(model), paint)
}

func (s *screen) composerContextLabel(usage *contextUsage) string {
	if usage == nil {
		return ""
	}
	const minTrackCells, maxTrackCells = 8, 12
	percent := usage.percent()
	shown := math.Round(percent)
	// Don't round up into the next color band.
	if (shown == 20 || shown == 30 || shown == 40) && percent < shown {
		shown--
	}
	value, marker := fmt.Sprintf("%.0f%%", shown), "◉"
	paintTrack := s.muted
	if s.styled {
		style := ansi.NewStyle()
		switch {
		case percent < 20:
			style = style.ForegroundColor(composerLabelColor)
			paintTrack = style.Styled
		case percent < 30:
			style = style.ForegroundColor(ansi.RGBColor{R: 255, G: 174, B: 66})
		case percent < 40:
			style = style.ForegroundColor(ansi.RGBColor{R: 217, G: 74, B: 72})
		default:
			style = style.ForegroundColor(composerAlertColor).Bold()
		}
		value, marker = style.Styled(value), style.Styled(marker)
	}
	width := s.width - 3 - composerLabelCapsWidth
	trackCells := min(maxTrackCells, width-ansi.StringWidth(value)-1)
	if trackCells < minTrackCells {
		label := s.muted("Ctx") + " " + value
		if ansi.StringWidth(label) > width {
			return ""
		}
		return label
	}
	position := int(math.Round(min(100, percent) * float64(trackCells-1) / 100))
	before := strings.Repeat("━", position)
	after := strings.Repeat("━", trackCells-1-position)
	return paintTrack(before) + marker + paintTrack(after) + " " + value
}

func composerModelLabel(config *huddleConfig, width int) string {
	if config == nil || width < 2 {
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
	reasoning := strings.TrimSpace(plain(config.ThinkingLevel))
	if reasoning != "" {
		reasoning = " · " + reasoning
	}
	// Keep the model visible: drop reasoning, then provider as space shrinks.
	if ansi.StringWidth(name+reasoning) <= width {
		return name + reasoning
	}
	if ansi.StringWidth(name) <= width {
		return name
	}
	return ansi.Truncate(model, width, "…")
}

func (s *screen) view() tea.View {
	view := tea.NewView(s.String())
	view.AltScreen = true
	view.ReportFocus = true
	return view
}
