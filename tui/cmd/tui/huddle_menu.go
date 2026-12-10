package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type huddleArchived struct {
	uid string
	err error
}

func (m model) archiveHuddle(uid string) tea.Cmd {
	return func() tea.Msg { return m.postArchive(uid) }
}

func (m model) postArchive(uid string) huddleArchived {
	response, err := m.client.Post(m.serverURL+"/huddles/"+url.PathEscape(uid)+"/archive", "application/json", nil)
	if err != nil {
		return huddleArchived{uid: uid, err: err}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return huddleArchived{uid: uid, err: fmt.Errorf("archive failed: server returned %s", response.Status)}
	}
	return huddleArchived{uid: uid}
}

type huddleMenuAction int

const (
	confirmArchiveAction huddleMenuAction = iota
	cancelArchiveAction
	archiveAction
	renameAction
	openGoAction
	toggleBlackoutAction
	openSubHuddlesAction
)

type huddleMenuItem struct {
	label, shortcut string
	action          huddleMenuAction
}

func (m model) huddleMenuItems() []huddleMenuItem {
	if m.confirmArchive {
		return []huddleMenuItem{{"Cancel", "N", cancelArchiveAction}, {"Archive", "Y", archiveAction}}
	}
	if m.menuGo {
		return []huddleMenuItem{{blackoutAction.label, blackoutAction.hotkey, toggleBlackoutAction}}
	}
	goItem := huddleMenuItem{"Go", "g", openGoAction}
	if m.menuUID == "" {
		return []huddleMenuItem{goItem}
	}
	var items []huddleMenuItem
	h, found := m.menuHuddle()
	if (m.subHuddleParent() == "" && !m.showArchived) || (m.subHuddleParent() != "" && found && !h.Archived) {
		items = append(items, huddleMenuItem{"Rename", "r", renameAction}, huddleMenuItem{"Archive", "A", confirmArchiveAction})
	}
	if found && h.ChildCount > 0 {
		items = append(items, huddleMenuItem{"Sub-huddles", "s", openSubHuddlesAction})
	}
	return append(items, goItem)
}

func (m model) huddleMenuOpen() bool {
	return m.generalMenu || m.menuUID != ""
}

func (m *model) closeHuddleMenu() {
	m.menuUID = ""
	m.menuIndex, m.confirmArchive, m.menuGo, m.generalMenu = 0, false, false, false
}

func (m model) updateHuddleMenu(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	pressed := key.String()
	switch {
	case pressed == "ctrl+c" || pressed == "ctrl+q":
		return m, tea.Quit
	case pressed == "esc" && m.menuGo:
		m.menuGo = false
		m.menuIndex = len(m.huddleMenuItems()) - 1
		return m, nil
	case pressed == "esc" || isMenuKey(key):
		m.closeHuddleMenu()
		return m, nil
	}
	if m.archiving {
		return m, nil
	}
	items := m.huddleMenuItems()
	m.menuIndex = min(m.menuIndex, len(items)-1)
	if moveMenuSelection(pressed, &m.menuIndex, len(items)) {
		return m, nil
	}
	switch pressed {
	case "enter":
		return m.selectHuddleMenuItem(items[m.menuIndex].action)
	default:
		for _, item := range items {
			if strings.EqualFold(pressed, item.shortcut) {
				return m.selectHuddleMenuItem(item.action)
			}
		}
	}
	return m, nil
}

func (m model) selectHuddleMenuItem(action huddleMenuAction) (tea.Model, tea.Cmd) {
	switch action {
	case openSubHuddlesAction:
		if h, ok := m.menuHuddle(); ok {
			cmd := m.enterSubHuddles(h, false)
			return m, cmd
		}
	case openGoAction:
		m.menuIndex, m.menuGo = 0, true
	case toggleBlackoutAction:
		m.closeHuddleMenu()
		cmd := toggleBlackout(&m)
		return m, cmd
	case confirmArchiveAction:
		m.menuIndex, m.confirmArchive = 0, true
	case cancelArchiveAction:
		m.closeHuddleMenu()
	case archiveAction:
		m.archiving = true
		return m, m.archiveHuddle(m.menuUID)
	case renameAction:
		for _, h := range m.huddles {
			if h.UID == m.menuUID {
				m.openRenameDialog(h)
				break
			}
		}
		m.closeHuddleMenu()
	}
	return m, nil
}

func (m model) renderHuddleMenu(s *screen, history string) string {
	v := menuView{title: "Menu", selected: m.menuIndex}
	if m.menuUID != "" {
		v.title = m.huddleMenuTitle()
	}
	if m.menuGo {
		v.section = chatGoActions.section
	}
	if m.confirmArchive && !m.archiving {
		v.prompt = "Archive this huddle?"
	}
	if m.archiving {
		v.status = "Archiving…"
	} else {
		for _, item := range m.huddleMenuItems() {
			group := ""
			switch item.action {
			case renameAction, confirmArchiveAction, openSubHuddlesAction:
				group = "HUDDLE"
			case openGoAction:
				group = "TOOLS"
			}
			v.items = append(v.items, menuItem{
				label: item.label, hotkey: item.shortcut, group: group,
				opensMenu: item.action == confirmArchiveAction || item.action == openGoAction,
			})
		}
		v.selected = min(v.selected, len(v.items)-1)
		v.showHints = true
	}
	return v.render(s, m.height, history)
}

func (m model) menuHuddle() (huddle, bool) {
	for _, h := range m.huddles {
		if h.UID == m.menuUID {
			return h, true
		}
	}
	return huddle{}, false
}

// Use the huddle the popup was opened for, even if the history list changes.
func (m model) huddleMenuTitle() string {
	if h, ok := m.menuHuddle(); ok {
		name := strings.TrimSpace(plain(h.Title))
		rest := name
		for range 10 {
			if rest == "" {
				break
			}
			cluster, _ := ansi.FirstGraphemeCluster(rest, ansi.GraphemeWidth)
			rest = rest[len(cluster):]
		}
		if label := strings.TrimSpace(name[:len(name)-len(rest)]); label != "" {
			return label + " · " + plain(m.menuUID)
		}
	}
	return "Untitled huddle · " + plain(m.menuUID)
}
