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
	_, noColor := os.LookupEnv("NO_COLOR")
	return &screen{width: max(1, width), styled: !noColor && os.Getenv("TERM") != "dumb"}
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

func (s *screen) view() tea.View {
	view := tea.NewView(s.String())
	view.AltScreen = true
	return view
}
