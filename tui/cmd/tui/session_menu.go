package main

import (
	"fmt"
	"net/http"
	"net/url"

	tea "charm.land/bubbletea/v2"
)

type sessionArchived struct {
	uid string
	err error
}

func (m model) archiveSession(uid string) tea.Cmd {
	return func() tea.Msg {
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
}

func (m model) updateSessionMenu(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if key.String() == "ctrl+c" || key.String() == "ctrl+q" {
		return m, tea.Quit
	}
	if m.archiving {
		return m, nil
	}
	if m.confirmArchive {
		switch key.String() {
		case "y", "Y":
			m.archiving = true
			return m, m.archiveSession(m.menuUID)
		case "n", "N", "esc":
			m.menuUID, m.menuTitle = "", ""
			m.confirmArchive = false
		}
		return m, nil
	}
	switch key.String() {
	case "enter":
		m.confirmArchive = true
	case "esc", "ctrl+o":
		m.menuUID, m.menuTitle = "", ""
	}
	return m, nil
}
