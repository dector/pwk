package main

import (
	"fmt"
	"math"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var composerGold = ansi.RGBColor{R: 217, G: 164, B: 65}      // #D9A441
var composerLavender = ansi.RGBColor{R: 184, G: 160, B: 240} // #B8A0F0
var composerTeal = ansi.RGBColor{R: 92, G: 205, B: 184}      // #5CCDB8
var composerLime = ansi.RGBColor{R: 181, G: 214, B: 106}     // #B5D66A
var composerMutedGold = mutedComposerColor(composerGold)
var composerLabelColor = ansi.RGBColor{R: 145, G: 137, B: 120}         // #918978
var composerAlertColor = ansi.RGBColor{R: 255, G: 95, B: 92}           // #FF5F5C
var composerCommandColor = ansi.RGBColor{R: 143, G: 191, B: 120}       // #8FBF78
var composerTemplateColor = ansi.RGBColor{R: 245, G: 211, B: 79}       // #F5D34F
var composerBashColor = ansi.RGBColor{R: 240, G: 107, B: 154}          // #F06B9A
var composerInvisibleBashColor = ansi.RGBColor{R: 115, G: 191, B: 255} // #73BFFF

func composerInputAccent(input string) ansi.RGBColor {
	_, shell, private := parseShellInput(input)
	switch {
	case private:
		return composerInvisibleBashColor
	case shell:
		return composerBashColor
	case strings.HasPrefix(strings.TrimSpace(input), "/"):
		return composerCommandColor
	case strings.HasPrefix(strings.TrimSpace(input), templateActivationMarker),
		strings.HasPrefix(strings.TrimSpace(input), templateSearchMarker):
		return composerTemplateColor
	default:
		return ansi.RGBColor{}
	}
}

func mutedComposerColor(accent ansi.RGBColor) ansi.RGBColor {
	// Blend 60% accent with 40% dark blue, preserving the original muted RAW gold.
	blend := func(base, shade uint8) uint8 {
		return uint8((3*int(base) + 2*int(shade) + 2) / 5)
	}
	return ansi.RGBColor{R: blend(accent.R, 20), G: blend(accent.G, 24), B: blend(accent.B, 45)}
}

func composerToneColors(tone chatTone) (accent, muted ansi.RGBColor) {
	switch tone {
	case toneIterate:
		accent = composerLavender
	case toneTell:
		accent = composerTeal
	case toneAskMe, toneAskMeMk2:
		accent = composerLime
	default:
		return composerGold, composerMutedGold
	}
	return accent, mutedComposerColor(accent)
}

const (
	composerWaveCells  = 9
	composerWaveRadius = composerWaveCells / 2
	composerWavePeriod = 2 * composerWaveRadius
)

func composerWave(frame int) string {
	shades := [...]rune{'█', '▓', '░'}
	frame %= composerWavePeriod
	head := min(frame, composerWavePeriod-frame)
	cells := make([]rune, composerWaveCells)
	for x := range cells {
		distance := max(x-composerWaveRadius, composerWaveRadius-x)
		shade := max(distance-head, head-distance)
		cells[x] = '·'
		if shade < len(shades) && (head != 0 || distance <= 1) {
			cells[x] = shades[shade]
		}
	}
	return string(cells)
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

func (v composerViewport) inputGeometry(width int, scrollbar bool) (prefix string, available int) {
	if v.boxed {
		return "┃ ", width - 4 // Two borders and one space on each side.
	}
	available = width
	if scrollbar {
		available--
	}
	// Keep the wrapped composer's prefix stable with or without a scrollbar.
	if available > 2 && !(v.softWrap && width == 3) {
		prefix = "> "
	}
	return prefix, available - len(prefix)
}

func (s *screen) composer(v composerViewport, config *huddleConfig, usage *contextUsage, usageLabel string, modelInSidebar, dimBorder bool) *tea.Cursor {
	toneAccent, muted := composerToneColors(v.tone)
	accent := toneAccent
	if v.inputAccent != (ansi.RGBColor{}) {
		accent, muted = v.inputAccent, mutedComposerColor(v.inputAccent)
	}
	badgeColor := accent
	if v.boxed && dimBorder {
		badgeColor = muted
	}
	borderColor := badgeColor
	if v.vimNormalMode {
		borderColor = ansi.RGBColor{R: 128, G: 128, B: 128}
	}
	borderStyle := ansi.NewStyle().ForegroundColor(borderColor)
	paint := func(text string) string {
		if !s.styled {
			return text
		}
		return borderStyle.Styled(text)
	}
	scrollbar := len(v.lines) > v.rows && s.width > 1
	prefix, available := v.inputGeometry(s.width, scrollbar)
	textWidth := available
	if v.softWrap {
		textWidth = v.wrapWidth(s.width)
	}
	suffix := ""
	if v.boxed {
		prefix, suffix = paint(prefix), paint(" ")
	}

	thumbStart, thumbSize := 0, 0
	if scrollbar {
		thumbSize = max(1, v.rows*v.rows/len(v.lines))
		thumbStart = v.top * (v.rows - thumbSize) / (len(v.lines) - v.rows)
	}
	y := v.y
	var context string
	if v.boxed {
		var trackCells int
		context, trackCells = s.composerContextLabel(usage)
		if v.edited && s.width >= 3+composerLabelCapsWidth+len("Edited") {
			context, trackCells = s.metadataValue("Edited"), 0
		}
		if v.label != "" {
			label := ansi.Truncate(v.label, max(0, s.width-3-composerLabelCapsWidth), "…")
			s.line(s.composerBorder("╭", "╮", s.composerModelStyle(label), "", 0, paint))
		} else {
			badge := v.toneBadge
			if badge != "" && s.styled {
				if v.vimNormalMode {
					badgeColor = borderColor
				} else if v.toneLoading {
					badgeColor = accent
				}
				badge = ansi.NewStyle().ForegroundColor(badgeColor).Styled(badge)
			}
			s.composerTopBorder(config, modelInSidebar, badge, trackCells, v.toneLoading, paint)
		}
		y++
	}
	var cursor *tea.Cursor
	if v.editor != nil {
		var lines []string
		lines, cursor = v.editor.draw(available, v.rows, s.styled)
		if cursor != nil {
			cursor.X += ansi.StringWidth(prefix)
			cursor.Y += y
		}
		edge := ""
		if v.boxed {
			edge = paint("┃")
		}
		for _, line := range lines {
			s.line(prefix + line + suffix + edge)
		}
	}
	for row := 0; v.editor == nil && row < v.rows; row++ {
		index := v.top + row
		var line composerLine
		if index < len(v.lines) {
			line = v.lines[index]
		}
		var content, marker string
		var column int
		if v.softWrap {
			marker = v.lineMarker(line)
			content = ansi.Truncate(line.text, textWidth-ansi.StringWidth(marker), "…")
			if index == v.cursorRow {
				column = min(textWidth, ansi.StringWidth(marker+line.text[:v.cursorColumn]))
			}
		} else if index == v.cursorRow {
			content, column = composerCursorLine(line.text[:v.cursorColumn], line.text[v.cursorColumn:], available)
		} else {
			content = ansi.Truncate(line.text, available, "")
		}
		if v.templateExact && s.styled {
			start := len(content) - len(strings.TrimLeftFunc(content, unicode.IsSpace))
			end := len(strings.TrimRightFunc(content, unicode.IsSpace))
			if start < end {
				color := ansi.NewStyle().ForegroundColor(composerTemplateColor)
				content = content[:start] + color.Styled(content[start:end]) + content[end:]
			}
		}
		content = s.muted(marker) + content
		if index == v.cursorRow && !v.vimNormalMode {
			cursor = tea.NewCursor(min(s.width-1, ansi.StringWidth(prefix)+column), y+row)
			cursor.Shape, cursor.Blink = tea.CursorBar, false
			if s.styled && v.boxed {
				cursor.Color = toneAccent
			}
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
		// Reserve both corners and at least one stroke between the labels.
		available := s.width - 3 - composerLabelCapsWidth
		if context != "" {
			available -= composerLabelCapsWidth + ansi.StringWidth(context)
		}
		if ansi.StringWidth(usageLabel) > available {
			usageLabel = ""
		}
		s.line(s.composerBorder("╰", "╯", context, s.metadataValue(usageLabel), 0, paint))
	}
	return cursor
}

const composerLabelCapsWidth = 5

func (s *screen) composerBorder(start, end, left, right string, leftInset int, paint func(string) string) string {
	gap := s.width - 2
	if left != "" {
		start = paint(start+strings.Repeat("━", 1+leftInset)+"╾ ") + left + paint(" ╼")
		gap -= leftInset + composerLabelCapsWidth + ansi.StringWidth(left)
	} else {
		start = paint(start)
	}
	if right != "" {
		end = paint("╾ ") + right + paint(" ╼━"+end)
		gap -= composerLabelCapsWidth + ansi.StringWidth(right)
	} else {
		end = paint(end)
	}
	return start + paint(strings.Repeat("━", gap)) + end
}

const composerModelIcon = " "

func (s *screen) composerModelStyle(text string) string {
	if !s.styled || text == "" {
		return text
	}
	return ansi.NewStyle().ForegroundColor(composerLabelColor).Styled(text)
}

func (s *screen) composerTopBorder(config *huddleConfig, modelInSidebar bool, badge string, trackCells int, loading bool, paint func(string) string) {
	labelWidth := composerModelWidth(s.width)
	var model string
	if !modelInSidebar {
		model = composerModelLabel(config, labelWidth)
		if model != "" && ansi.StringWidth(composerModelIcon+model) <= labelWidth {
			model = composerModelIcon + model
		}
		model = s.composerModelStyle(model)
	}

	badgeWidth := ansi.StringWidth(badge)
	leftInset := min(max(0, (trackCells-badgeWidth)/2), max(0, labelWidth-badgeWidth))
	if badge != "" && badgeWidth <= labelWidth &&
		(model == "" || badgeWidth+leftInset+composerLabelCapsWidth+ansi.StringWidth(model) <= labelWidth) {
		s.line(s.composerBorder("╭", "╮", badge, model, leftInset, paint))
		return
	}

	border := s.composerBorder("╭", "╮", "", model, 0, paint)
	if loading && badge != "" {
		// Paint the wave over the existing border without moving the model.
		if badgeWidth <= labelWidth {
			badge = paint(strings.Repeat("━", 1+leftInset)+"╾ ") + badge + paint(" ╼")
		} else {
			badge = ansi.Truncate(badge, s.width-2, "")
		}
		layers := lipgloss.NewCompositor(lipgloss.NewLayer(border), lipgloss.NewLayer(badge).X(1).Z(1))
		border = lipgloss.NewCanvas(s.width, 1).Compose(layers).Render()
	}
	s.line(border)
}

func (s *screen) composerContextLabel(usage *contextUsage) (label string, trackCells int) {
	if usage == nil {
		return "", 0
	}
	const minTrackCells, maxTrackCells = 8, 12
	percent := contextUsagePercent(usage)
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
	trackCells = min(maxTrackCells, width-ansi.StringWidth(value)-1)
	if trackCells < minTrackCells {
		label := s.muted("Ctx") + " " + value
		if ansi.StringWidth(label) > width {
			return "", 0
		}
		return label, 0
	}
	position := int(math.Round(min(100, percent) * float64(trackCells-1) / 100))
	before := strings.Repeat("━", position)
	after := strings.Repeat("━", trackCells-1-position)
	return paintTrack(before) + marker + paintTrack(after) + " " + value, trackCells
}

func composerModelWidth(width int) int {
	return width - 3 - composerLabelCapsWidth // Two corners and at least one stroke.
}

func composerModelParts(config *huddleConfig) (model, name, reasoning string) {
	if config == nil {
		return
	}
	model = strings.TrimPrefix(strings.TrimSpace(plain(config.Model)), "pwk/")
	if model == "" {
		return
	}
	name = model
	if provider := strings.TrimSpace(plain(config.Provider)); provider != "" && provider != "pwk" && !strings.HasPrefix(model, provider+"/") {
		name = provider + "/" + model
	}
	if level := strings.TrimSpace(plain(config.ThinkingLevel)); level != "" {
		reasoning = " · " + level
	}
	return
}

func composerModelLabel(config *huddleConfig, width int) string {
	model, name, reasoning := composerModelParts(config)
	if model == "" || width < 1 {
		return ""
	}
	// Keep the model visible: drop reasoning, then provider as space shrinks.
	if ansi.StringWidth(name+reasoning) <= width {
		return name + reasoning
	}
	if ansi.StringWidth(name) <= width {
		return name
	}
	if width < 2 && ansi.StringWidth(model) > width {
		return ""
	}
	return ansi.Truncate(model, width, "…")
}
