package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const (
	menuKey     = "ctrl+,"
	menuWidth   = 47
	menuChevron = "›"
)

func isMenuKey(key tea.KeyPressMsg) bool {
	return key.String() == menuKey || key.Keystroke() == "alt+m"
}

func isCloseMenuKey(pressed string) bool {
	return pressed == "ctrl+esc" || pressed == "shift+esc"
}

type menuToggle uint8

const (
	menuToggleNone menuToggle = iota
	menuToggleOff
	menuToggleOn
)

type menuItem struct {
	label, hotkey, group string
	opensMenu, italic    bool
	disabled             bool
	toggle               menuToggle
	toggleChange         string
}

type menuSearch struct {
	query   string
	editing bool
}

// menuView draws the shared popup. Callers own actions, search state, and hotkey matching.
type menuView struct {
	items                             []menuItem
	selected                          int
	title, section, status, extraHint string
	showHints                         bool
	confirmation                      []string
	search                            *menuSearch
}

func menuConfirmationKey(key string, selected *int) (submit, yes bool) {
	switch strings.ToLower(key) {
	case "h":
		*selected = 0
	case "l":
		*selected = 1
	case "n":
		return true, false
	case "y":
		return true, true
	case "enter":
		return true, *selected == 1
	}
	return false, false
}

func menuConfirmationButtons(s *screen, width, selected int) string {
	labels, gap := [2]string{"[ No ]", "[ Yes ]"}, "  "
	if width < 16 {
		labels, gap = [2]string{"N", "Y"}, " "
	}
	labels[selected] = menuChevron + labels[selected]
	if width < 4 {
		return labels[selected]
	}
	if s.styled {
		labels[selected] = ansi.NewStyle().ForegroundColor(ansi.BrightWhite).
			BackgroundColor(ansi.RGBColor{}).Styled(labels[selected])
	}
	buttons := strings.Join(labels[:], gap)
	return strings.Repeat(" ", max(0, (width-ansi.StringWidth(buttons))/2)) + buttons
}

func moveMenuSelection(key string, selected *int, count int) bool {
	if count == 0 {
		return false
	}
	switch key {
	case "j", "down":
		*selected = (*selected + 1) % count
	case "k", "up":
		*selected = (*selected + count - 1) % count
	default:
		return false
	}
	return true
}

func (v menuView) render(s *screen, height int, background string) string {
	confirming := len(v.confirmation) != 0
	width, height := min(menuWidth, s.width), max(1, height)
	boxed := width >= 8 && height >= 3 && (!confirming || height >= 4)
	inner, capacity, padding := width, height, 0
	var rows []string
	border := func(text string) string { return s.paint(text, ansi.AttrBrightWhiteForegroundColor) }
	// Match the dim and muted foregrounds in pi-x's night-dark theme.
	dim, muted := ansi.NewStyle(), ansi.NewStyle()
	if s.styled {
		dim = dim.ForegroundColor(ansi.RGBColor{R: 92, G: 92, B: 92})        // #5C5C5C
		muted = muted.ForegroundColor(ansi.RGBColor{R: 125, G: 125, B: 125}) // #7D7D7D
	}
	if boxed {
		padding = min(3, (width-4)/4)
		inner -= 2 + 2*padding
		capacity -= 2
		top := border("╭" + strings.Repeat("━", width-2) + "╮")
		if width >= 16 {
			title := v.title
			if v.search != nil {
				title += " / Search"
			} else if v.section != "" {
				title += " / " + v.section
			}
			label := " " + ansi.Truncate(title, width-7, "…") + " "
			fill := strings.Repeat("━", width-5-ansi.StringWidth(label))
			top = border("╭━╾") + s.paint(label, 1, ansi.AttrBrightWhiteForegroundColor) + border("╼"+fill+"╮")
		}
		rows = append(rows, top)
	}
	pad := strings.Repeat(" ", padding)
	row := func(label, right string, selected bool) {
		rightWidth := ansi.StringWidth(right)
		if inner <= rightWidth+1 {
			right, rightWidth = "", 0
		}
		available := inner - rightWidth
		labelWidth := available
		if right != "" {
			labelWidth--
		}
		label = ansi.Truncate(label, labelWidth, "…")
		label += strings.Repeat(" ", available-ansi.StringWidth(label))
		text := pad + label + right + pad
		if selected && s.styled {
			text = ansi.NewStyle().ForegroundColor(ansi.BrightWhite).
				BackgroundColor(ansi.RGBColor{}).Styled(text)
		}
		if boxed {
			text = border("┃") + text + border("┃")
		}
		rows = append(rows, text)
	}
	itemCount := max(1, len(v.items))
	if confirming {
		for _, line := range v.confirmation {
			if capacity <= itemCount {
				break
			}
			row(s.muted(line), "", false)
			capacity--
		}
	} else if v.search != nil && capacity > 1 {
		query := v.search.query
		if v.search.editing && inner > 2 {
			query, _ = composerCursorLine(query, "", inner-2)
			query += "▏"
		}
		row(s.muted("/ ")+query, "", false)
		capacity--
		if boxed && capacity > itemCount {
			rows = append(rows, border("┣"+strings.Repeat("━", width-2)+"┫"))
			capacity--
		}
	}

	// Drop decoration before cutting action rows on short terminals.
	footer := (v.showHints || confirming) && capacity >= itemCount+2
	if footer {
		capacity -= 2
	}
	groupRows := 0
	previousGroup := ""
	if v.search == nil {
		for _, item := range v.items {
			if item.group != "" && item.group != previousGroup {
				if previousGroup != "" {
					groupRows++
				}
				groupRows++
				previousGroup = item.group
			}
		}
	}
	showGroups := groupRows > 0 && capacity >= itemCount+groupRows
	if showGroups {
		capacity -= groupRows
	}
	if boxed && v.search == nil && !confirming && v.status == "" && capacity > itemCount {
		row("", "", false)
		capacity--
	}
	switch {
	case v.status != "":
		row(s.muted(v.status), "", false)
	case confirming:
		row(menuConfirmationButtons(s, inner, v.selected), "", false)
	case len(v.items) == 0:
		row(s.muted("No matching actions"), "", false)
	default:
		selected := clamp(v.selected, 0, len(v.items)-1)
		first := max(0, selected-capacity+1)
		previousGroup = ""
		hasSubmenu, shortcutWidth := false, 0
		for _, item := range v.items {
			hasSubmenu = hasSubmenu || item.opensMenu
			shortcutWidth = max(shortcutWidth, ansi.StringWidth(item.hotkey))
		}
		showDots := hasSubmenu && inner > shortcutWidth+4
		for i := first; i < min(first+capacity, len(v.items)); i++ {
			item := v.items[i]
			if showGroups && item.group != "" && item.group != previousGroup {
				if previousGroup != "" {
					row("", "", false)
				}
				row(dim.Styled(strings.ToUpper(item.group)), "", false)
				previousGroup = item.group
			}
			active := i == selected && !item.disabled
			label, right := item.label, item.hotkey
			if item.italic && s.styled {
				label = ansi.NewStyle(ansi.AttrItalic).String() + label + ansi.NewStyle(ansi.AttrNoItalic).String()
			}
			if !active && right != "" {
				right = dim.Styled(right)
			}
			shortcut := right
			if item.opensMenu {
				label += " " + menuChevron
			}
			if showDots {
				if item.opensMenu {
					dots := "··"
					if !active {
						dots = muted.Styled(dots)
					}
					if right != "" {
						right += " "
					}
					right += dots
				} else if right != "" {
					right += "   "
				}
			}
			if inner >= 6 {
				if active {
					label = menuChevron + " " + label
				} else {
					label = "  " + label
				}
			}
			if item.disabled {
				label = dim.Styled(label)
			}
			switch item.toggle {
			case menuToggleOff:
				right = muted.Styled("●─")
			case menuToggleOn:
				if item.disabled {
					right = muted.Styled("─●")
				} else {
					right = s.paint("─●", ansi.AttrBrightGreenForegroundColor)
				}
			}
			if item.toggleChange != "" {
				right = s.paint(item.toggleChange, ansi.AttrBrightYellowForegroundColor) + " " + right
			}
			if item.toggle != menuToggleNone && shortcut != "" {
				right = shortcut + "  " + right
			}
			row(label, right, active)
		}
	}
	if footer {
		hints := "↑/↓ Select"
		if confirming {
			hints = "h/l Select · Y/N · Esc Back"
		} else if v.extraHint != "" {
			hints += " · " + v.extraHint
		}
		row("", "", false)
		row(s.muted(hints), "", false)
	}
	if boxed {
		rows = append(rows, border("╰"+strings.Repeat("━", width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(background), popup).Render()
}
