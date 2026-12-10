package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type createForm struct {
	cwd        string
	title      string
	field      int
	cursor     int
	submitting bool
	err        error
}

type huddleCreated struct {
	huddle huddle
	err    error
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
		if m.historyDirty {
			return m.refreshHistory()
		}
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
		return m, m.createHuddle(f.cwd, f.title)
	default:
		if msg.Text != "" {
			f.insertText(msg.Text)
		}
	}
	return m, nil
}

func (m model) createHuddle(cwd, title string) tea.Cmd {
	return func() tea.Msg {
		created, err := postHuddle(context.Background(), m.client, m.serverURL, createHuddleRequest{
			CWD: cwd, Title: title, Preset: m.config.DefaultPreset,
		})
		return huddleCreated{huddle: created, err: err}
	}
}

type createHuddleRequest struct {
	CWD           string `json:"cwd"`
	Title         string `json:"title"`
	Preset        string `json:"preset,omitempty"`
	ParentUID     string `json:"parent_uid,omitempty"`
	Headless      bool   `json:"headless,omitempty"`
	Model         string `json:"model,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
}

func postHuddle(ctx context.Context, client *http.Client, serverURL string, input createHuddleRequest) (huddle, error) {
	body, err := json.Marshal(input)
	if err != nil {
		return huddle{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, serverURL+"/huddles", bytes.NewReader(body))
	if err != nil {
		return huddle{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return huddle{}, fmt.Errorf("creation could not be confirmed; refresh before retrying: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&problem)
		if problem.Error != "" {
			return huddle{}, fmt.Errorf("%s: %s", response.Status, problem.Error)
		}
		return huddle{}, fmt.Errorf("server returned %s", response.Status)
	}
	var created huddle
	if err := json.NewDecoder(io.LimitReader(response.Body, 64<<10)).Decode(&created); err != nil {
		return huddle{}, fmt.Errorf("created, but response unreadable; cancel and refresh: %w", err)
	}
	return created, nil
}

func (m model) createFormView() tea.View {
	f := m.form
	s := newScreen(m.width)
	width := min(56, s.width)
	if s.width >= 24 {
		width = min(width, s.width-4)
	}
	left := (s.width - width) / 2
	// Keep room for the fields and shortcuts when the terminal is very short.
	boxed := width >= 9 && m.height >= 11
	spacious := m.height >= 16
	gold := ansi.NewStyle().ForegroundColor(composerGold)
	accent := func(text string) string {
		if s.styled {
			return gold.Styled(text)
		}
		return text
	}
	rows := 0
	row := func(text string) {
		if text == "" {
			s.line("")
		} else {
			s.line(strings.Repeat(" ", left) + ansi.Truncate(text, width, "…"))
		}
		rows++
	}

	row(s.bold("New chat"))
	if spacious {
		row(s.muted("Choose where this chat will work."))
		row("")
	}

	var cursor *tea.Cursor
	for i, field := range []textField{
		{"Working directory", "Path on the server", f.cwd, true},
		{"Title", "Name this chat", f.title, false},
	} {
		fieldRows, fieldCursor := s.textFieldRows(field, width, boxed, f.field == i && !f.submitting, f.cursor)
		if fieldCursor != nil {
			cursor = fieldCursor
			cursor.X += left
			cursor.Y += rows
		}
		for _, line := range fieldRows {
			row(line)
		}
		if spacious {
			row("")
		}
	}

	if f.submitting {
		row(accent("Starting chat…"))
	} else {
		if f.err != nil {
			row(s.failure(f.err))
		}
		var actions string
		for i, shortcut := range []struct{ key, action string }{
			{"Enter", "Start chat"}, {"Tab", "Next field"}, {"Esc", "Cancel"},
		} {
			key := shortcut.key
			if s.styled {
				bg, fg := ansi.RGBColor{R: 40, G: 40, B: 40}, ansi.RGBColor{R: 228, G: 223, B: 213}
				if i == 0 {
					bg, fg = composerGold, ansi.RGBColor{R: 32, G: 26, B: 18}
				}
				if width >= 24 {
					key = " " + key + " "
				}
				key = ansi.NewStyle().Bold().BackgroundColor(bg).ForegroundColor(fg).Styled(key)
			}
			action := key + " " + shortcut.action
			if actions != "" && ansi.StringWidth(actions+"  "+action) > width {
				row(actions)
				actions = ""
			}
			if actions != "" {
				actions += "  "
			}
			actions += action
		}
		row(actions)
	}
	if spacious && m.serverURL != "" {
		row(s.muted("Server · " + plain(m.serverURL)))
	}

	view := s.view()
	top := max(0, (m.height-rows)/2)
	view.Content = strings.Repeat("\n", top) + strings.TrimSuffix(view.Content, "\n")
	if cursor != nil {
		cursor.Position.Y += top
		view.Cursor = cursor
	}
	return view
}
