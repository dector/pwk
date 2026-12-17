package main

import (
	"context"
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
	return huddleArchived{uid: uid, err: m.client.ArchiveHuddle(context.Background(), uid)}
}

type huddleHeadlessSet struct {
	uid      string
	headless bool
	err      error
}

func (m model) setHuddleHeadless(h huddle) tea.Cmd {
	return func() tea.Msg {
		headless := !h.Headless
		return huddleHeadlessSet{uid: h.UID, headless: headless, err: m.client.SetHuddleHeadless(context.Background(), h.UID, headless)}
	}
}

type historyMenuLevel int

const (
	historyMenuRoot historyMenuLevel = iota
	historyMenuGo
	historyMenuHuddle
	historyMenuArchive
	historyMenuView
)

type huddleMenuAction int

const (
	openHuddleMenuAction huddleMenuAction = iota
	confirmArchiveAction
	renameAction
	openGoAction
	toggleBlackoutAction
	openSubHuddlesAction
	openGitloomAction
	openViewAction
	toggleFocusViewAction
	toggleHeadlessAction
)

type huddleMenuItem struct {
	label, shortcut string
	action          huddleMenuAction
}

func (m model) huddleMenuItems() []huddleMenuItem {
	switch m.menuLevel {
	case historyMenuGo:
		items := []huddleMenuItem{{blackoutAction.label, blackoutAction.hotkey, toggleBlackoutAction}}
		if h, ok := m.menuHuddle(); ok && historyGitloomAvailable(h) {
			items = append(items, huddleMenuItem{gitloomLabel, gitloomHotkey, openGitloomAction})
		}
		return items
	case historyMenuHuddle:
		return m.historyHuddleActions()
	case historyMenuView:
		return []huddleMenuItem{{"Focus", "f", toggleFocusViewAction}}
	}
	items := []huddleMenuItem{{"Go", "g", openGoAction}}
	if len(m.historyHuddleActions()) > 0 {
		items = append(items, huddleMenuItem{"Huddle", "h", openHuddleMenuAction})
	}
	return append(items, huddleMenuItem{"View", "v", openViewAction})
}

func (m model) historyHuddleActions() []huddleMenuItem {
	h, found := m.menuHuddle()
	if !found {
		return nil
	}
	var items []huddleMenuItem
	if (m.subHuddleParent() == "" && !m.showArchived) || (m.subHuddleParent() != "" && !h.Archived) {
		items = append(items, huddleMenuItem{"Rename", "r", renameAction}, huddleMenuItem{"Archive", "a", confirmArchiveAction})
	}
	if m.canToggleHeadless(h) {
		items = append(items, huddleMenuItem{"Headless", "H", toggleHeadlessAction})
	}
	if h.ChildCount > 0 {
		items = append(items, huddleMenuItem{"Sub-huddles", "s", openSubHuddlesAction})
	}
	return items
}

func (m model) canToggleHeadless(h huddle) bool {
	return !m.showArchived && !m.draftRecovery && m.subHuddleParent() == "" && h.ParentUID == "" && !h.Archived
}

func (m model) huddleMenuOpen() bool {
	return m.generalMenu || m.menuUID != ""
}

func (m *model) closeHuddleMenu() {
	m.menuUID = ""
	m.menuIndex, m.menuLevel, m.generalMenu = 0, historyMenuRoot, false
}

func (m model) updateHuddleMenu(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	pressed := key.String()
	switch {
	case pressed == "ctrl+c" || pressed == "ctrl+q":
		return m, tea.Quit
	case m.settingHeadless:
		return m, nil
	case isMenuKey(key), pressed == closeMenuKey && !m.archiving:
		m.closeHuddleMenu()
		return m, nil
	case pressed == "esc":
		switch m.menuLevel {
		case historyMenuArchive:
			m.menuIndex, m.menuLevel = 0, historyMenuHuddle
		case historyMenuHuddle, historyMenuGo, historyMenuView:
			m.menuIndex, m.menuLevel = 0, historyMenuRoot
		default:
			m.closeHuddleMenu()
		}
		return m, nil
	}
	if m.archiving {
		return m, nil
	}
	if m.menuLevel == historyMenuArchive {
		submit, yes := menuConfirmationKey(pressed, &m.menuIndex)
		if submit {
			if yes {
				m.archiving = true
				return m, m.archiveHuddle(m.menuUID)
			}
			m.closeHuddleMenu()
		}
		return m, nil
	}
	items := m.huddleMenuItems()
	if len(items) == 0 {
		return m, nil
	}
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
	case openGitloomAction:
		if h, ok := m.menuHuddle(); ok && historyGitloomAvailable(h) {
			m.closeHuddleMenu()
			cmd := m.openHistoryGitloom(h)
			return m, cmd
		}
	case openSubHuddlesAction:
		if h, ok := m.menuHuddle(); ok {
			cmd := m.enterSubHuddles(h)
			return m, cmd
		}
	case openGoAction:
		m.menuIndex, m.menuLevel = 0, historyMenuGo
	case openHuddleMenuAction:
		m.menuIndex, m.menuLevel = 0, historyMenuHuddle
	case openViewAction:
		m.menuIndex, m.menuLevel = 0, historyMenuView
	case toggleFocusViewAction:
		m.closeHuddleMenu()
		cmd := m.toggleFocusView()
		return m, cmd
	case toggleBlackoutAction:
		m.closeHuddleMenu()
		cmd := toggleBlackout(&m)
		return m, cmd
	case toggleHeadlessAction:
		if h, ok := m.menuHuddle(); ok && m.canToggleHeadless(h) {
			m.settingHeadless = true
			return m, m.setHuddleHeadless(h)
		}
	case confirmArchiveAction:
		m.menuIndex, m.menuLevel = 0, historyMenuArchive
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
	if m.archiving {
		v.status = "Archiving…"
		return v.render(s, m.height, history)
	}
	if m.settingHeadless {
		v.status = "Saving Headless setting…"
		return v.render(s, m.height, history)
	}
	switch m.menuLevel {
	case historyMenuArchive:
		v.confirmation = []string{"Archive this huddle?"}
		return v.render(s, m.height, history)
	case historyMenuHuddle:
		v.section = "Huddle"
	case historyMenuGo:
		v.section = chatGoActions.section
	case historyMenuView:
		v.section = "View"
	}
	for _, item := range m.huddleMenuItems() {
		group := ""
		if m.menuLevel == historyMenuRoot {
			group = "TOOLS"
		}
		v.items = append(v.items, menuItem{
			label: item.label, hotkey: item.shortcut, group: group,
			opensMenu: item.action == confirmArchiveAction || item.action == openGoAction || item.action == openHuddleMenuAction || item.action == openViewAction,
		})
	}
	v.showHints = true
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
