package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type textField struct {
	label, placeholder, value string
	required                  bool
}

// textFieldRows returns the field and a cursor relative to its top-left corner.
func (s *screen) textFieldRows(field textField, width int, boxed, focused bool, position int) ([]string, *tea.Cursor) {
	gold := ansi.NewStyle().ForegroundColor(composerGold)
	inputWidth, labelWidth := width, width
	border := s.muted
	if focused && s.styled {
		border = gold.Styled
	}
	if boxed {
		inputWidth -= 2
		labelWidth -= 6 // Leave room for both corners, gaps, and at least one stroke on each side.
	}
	var marker string
	if field.required {
		marker = s.paint("*", 31)
		labelWidth--
	}
	label := ansi.Truncate(field.label, labelWidth, "…")
	if focused && s.styled {
		label = gold.Bold().Styled(label)
	} else {
		label = s.bold(label)
	}
	label += marker
	if boxed {
		tail := strings.Repeat("─", width-5-ansi.StringWidth(label))
		label = border("╭─ ") + label + border(" "+tail+"╮")
	}
	padding := min(2, (inputWidth-1)/2)
	inner := inputWidth - 2*padding
	content := ansi.Truncate(plain(field.value), inner, "…")
	var cursor *tea.Cursor
	if focused {
		runes := []rune(field.value)
		before, after := plain(string(runes[:position])), plain(string(runes[position:]))
		var column int
		content, column = composerCursorLine(before, after, inner)
		cursor = tea.NewCursor((width-inputWidth)/2+padding+column, 1)
		cursor.Shape, cursor.Blink = tea.CursorBar, false
		if s.styled {
			cursor.Color = composerGold
		}
	}
	if field.value == "" {
		content = s.muted(ansi.Truncate(field.placeholder, inner, "…"))
	}
	input := strings.Repeat(" ", padding) + content
	if boxed {
		input += strings.Repeat(" ", inputWidth-ansi.StringWidth(input))
		return []string{label, border("│") + input + border("│"), border("╰" + strings.Repeat("─", inputWidth) + "╯")}, cursor
	}
	return []string{label, input}, cursor
}
