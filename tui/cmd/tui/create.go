package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type createForm struct {
	cwd        string
	title      string
	field      int
	cursor     int
	submitting bool
	err        error
}

type sessionCreated struct {
	session session
	err     error
}

func (f *createForm) value() *string {
	if f.field == 0 {
		return &f.cwd
	}
	return &f.title
}

func (f *createForm) insertText(text string) {
	value := f.value()
	runes := []rune(*value)
	insert := []rune(plain(text))
	*value = string(runes[:f.cursor]) + string(insert) + string(runes[f.cursor:])
	f.cursor += len(insert)
}

func (m model) updateCreateForm(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	f := m.form
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if f.submitting {
		return m, nil
	}
	value := f.value()
	runes := []rune(*value)
	switch msg.String() {
	case "esc":
		m.form = nil
	case "tab", "shift+tab", "up", "down":
		f.field = 1 - f.field
		f.cursor = len([]rune(*f.value()))
	case "left":
		f.cursor = max(0, f.cursor-1)
	case "right":
		f.cursor = min(len(runes), f.cursor+1)
	case "home", "ctrl+a":
		f.cursor = 0
	case "end", "ctrl+e":
		f.cursor = len(runes)
	case "backspace":
		if f.cursor > 0 {
			*value = string(runes[:f.cursor-1]) + string(runes[f.cursor:])
			f.cursor--
		}
	case "delete":
		if f.cursor < len(runes) {
			*value = string(runes[:f.cursor]) + string(runes[f.cursor+1:])
		}
	case "ctrl+u":
		*value, f.cursor = "", 0
	case "enter":
		if strings.TrimSpace(f.cwd) == "" {
			f.err = fmt.Errorf("working directory is required")
			return m, nil
		}
		f.submitting, f.err = true, nil
		return m, m.createSession(f.cwd, f.title)
	default:
		if msg.Text != "" {
			f.insertText(msg.Text)
		}
	}
	return m, nil
}

func (m model) createSession(cwd, title string) tea.Cmd {
	return func() tea.Msg {
		body, err := json.Marshal(struct {
			CWD   string `json:"cwd"`
			Title string `json:"title"`
		}{CWD: cwd, Title: title})
		if err != nil {
			return sessionCreated{err: err}
		}
		response, err := m.client.Post(m.serverURL+"/sessions", "application/json", strings.NewReader(string(body)))
		if err != nil {
			return sessionCreated{err: fmt.Errorf("creation could not be confirmed; refresh before retrying: %w", err)}
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusCreated {
			var problem struct {
				Error string `json:"error"`
			}
			_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
			if problem.Error != "" {
				return sessionCreated{err: fmt.Errorf("%s: %s", response.Status, problem.Error)}
			}
			return sessionCreated{err: fmt.Errorf("server returned %s", response.Status)}
		}
		var created session
		if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&created); err != nil {
			return sessionCreated{err: fmt.Errorf("created, but response unreadable; cancel and refresh: %w", err)}
		}
		return sessionCreated{session: created}
	}
}

func (m model) createFormView() tea.View {
	f := m.form
	s := newScreen(m.width)
	s.header("New session", m.serverURL)
	for i, field := range []struct{ label, value string }{
		{"Working directory (on server)", f.cwd},
		{"Title (optional)", f.title},
	} {
		before, after := field.value, ""
		if f.field == i {
			runes := []rune(field.value)
			before, after = string(runes[:f.cursor]), string(runes[f.cursor:])
		}
		s.field(field.label, before, after, f.field == i)
		s.line("")
	}
	if f.submitting {
		s.line(s.accent("◌ Creating session…"))
	} else {
		if f.err != nil {
			s.line(s.failure(f.err))
		}
		s.help("Tab", "switch field", "Enter", "create", "Esc", "cancel")
	}
	return s.view()
}
