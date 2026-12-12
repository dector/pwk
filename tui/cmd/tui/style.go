package main

import (
	"fmt"
	"os"
	"path/filepath"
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

func homeRelativePath(path string) string {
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

const softWrapMarker = "↪ "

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
	markerWidth := ansi.StringWidth(softWrapMarker)
	showMarker := inner-markerWidth >= 2
	marker := softWrapMarker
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

func (s *screen) metadataValue(text string) string {
	if !s.styled || text == "" {
		return text
	}
	return ansi.NewStyle().ForegroundColor(ansi.RGBColor{R: 148, G: 148, B: 148}).Styled(text)
}

func (s *screen) view() tea.View {
	view := tea.NewView(s.String())
	view.AltScreen = true
	view.ReportFocus = true
	return view
}
