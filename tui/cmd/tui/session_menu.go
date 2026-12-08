package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const sessionMenuKey = "ctrl+,"

type sessionArchived struct {
	uid string
	err error
}

func (m model) archiveSession(uid string) tea.Cmd {
	return func() tea.Msg { return m.postArchive(uid) }
}

func (m model) postArchive(uid string) sessionArchived {
	response, err := m.client.Post(m.serverURL+"/sessions/"+url.PathEscape(uid)+"/archive", "application/json", nil)
	if err != nil {
		return sessionArchived{uid: uid, err: err}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return sessionArchived{uid: uid, err: fmt.Errorf("archive failed: server returned %s", response.Status)}
	}
	return sessionArchived{uid: uid}
}

type sessionMenuAction int

const (
	confirmArchiveAction sessionMenuAction = iota
	cancelArchiveAction
	archiveAction
)

type sessionMenuItem struct {
	label, shortcut string
	action          sessionMenuAction
}

func (m model) sessionMenuItems() []sessionMenuItem {
	if m.confirmArchive {
		return []sessionMenuItem{{"Cancel", "N", cancelArchiveAction}, {"Archive", "Y", archiveAction}}
	}
	return []sessionMenuItem{{"Archive...", "A", confirmArchiveAction}}
}

func (m *model) closeSessionMenu() {
	m.menuUID, m.menuTitle = "", ""
	m.menuIndex, m.confirmArchive = 0, false
}

func (m model) updateSessionMenu(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	pressed := key.String()
	switch pressed {
	case "ctrl+c", "ctrl+q":
		return m, tea.Quit
	case "esc", sessionMenuKey:
		m.closeSessionMenu()
		return m, nil
	}
	if m.archiving {
		return m, nil
	}
	items := m.sessionMenuItems()
	switch pressed {
	case "j", "down":
		m.menuIndex = (m.menuIndex + 1) % len(items)
	case "k", "up":
		m.menuIndex = (m.menuIndex + len(items) - 1) % len(items)
	case "enter":
		return m.selectSessionMenuItem(items[m.menuIndex].action)
	default:
		for _, item := range items {
			if strings.EqualFold(pressed, item.shortcut) {
				return m.selectSessionMenuItem(item.action)
			}
		}
	}
	return m, nil
}

func (m model) selectSessionMenuItem(action sessionMenuAction) (tea.Model, tea.Cmd) {
	switch action {
	case confirmArchiveAction:
		m.menuIndex, m.confirmArchive = 0, true
	case cancelArchiveAction:
		m.closeSessionMenu()
	case archiveAction:
		m.archiving = true
		return m, m.archiveSession(m.menuUID)
	}
	return m, nil
}

func (m model) renderSessionMenu(s *screen, history string) string {
	width, height := min(38, s.width), max(1, m.height)
	boxed := width >= 8 && height >= 3
	inner := width
	if boxed {
		inner -= 4
	}

	items := m.sessionMenuItems()
	if m.archiving {
		items = []sessionMenuItem{{label: "Archiving…"}}
	}
	var rows []string
	capacity := height
	if boxed {
		edge := strings.Repeat("─", width-2)
		rows = append(rows, s.accent("╭"+edge+"╮"))
		capacity -= 2
	}
	row := func(text string, selected bool) string {
		text += strings.Repeat(" ", inner-ansi.StringWidth(text))
		if boxed {
			text = " " + text + " "
		}
		if selected {
			text = s.paint(text, 1, 30, 46) // Bold black on cyan, including the row padding.
		}
		if boxed {
			return s.accent("│") + text + s.accent("│")
		}
		return text
	}
	if boxed && capacity > len(items) {
		title := strings.TrimSpace(plain(m.menuTitle))
		if m.confirmArchive && !m.archiving {
			title = "Archive this session?"
		} else if title == "" {
			title = "Untitled session"
		}
		rows = append(rows, row(s.muted(ansi.Truncate(title, inner, "…")), false))
		capacity--
	}
	selected := min(m.menuIndex, len(items)-1)
	first := max(0, selected-capacity+1)
	for i := first; i < min(first+capacity, len(items)); i++ {
		active := i == selected && !m.archiving
		rows = append(rows, row(renderSessionMenuItem(s, items[i], inner, active), active))
	}
	if boxed {
		rows = append(rows, s.accent("╰"+strings.Repeat("─", width-2)+"╯"))
	}

	menu := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(history), menu).Render()
}

func renderSessionMenuItem(s *screen, item sessionMenuItem, width int, selected bool) string {
	label := item.label
	if hotkey := item.shortcut; hotkey != "" && width > len(hotkey)+1 {
		label = ansi.Truncate(label, width-len(hotkey)-1, "…")
		gap := strings.Repeat(" ", width-ansi.StringWidth(label)-len(hotkey))
		if selected {
			return label + gap + hotkey
		}
		return s.muted(label) + gap + s.accent(hotkey)
	}
	label = ansi.Truncate(label, width, "…")
	if selected {
		return label
	}
	return s.muted(label)
}
