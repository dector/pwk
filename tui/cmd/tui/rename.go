package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type renameDialog struct {
	uid, title     string
	cursor         int
	saving         bool
	err            error
	preview        *historyExcerpt
	previewLoading bool
	previewErr     error
}

type huddleRenamed struct {
	huddle huddle
	err    error
}

type renamePreviewLoaded struct {
	dialog *renameDialog
	first  *historyExcerpt
	err    error
}

func (m model) loadRenamePreview() tea.Cmd {
	d := m.rename
	d.previewLoading = true
	endpoint := m.serverURL + "/huddles/" + url.PathEscape(d.uid) + "/history-preview"
	return func() tea.Msg {
		var preview historyPreview
		err := fetchHistoryPreview(context.Background(), m.client, endpoint, &preview)
		return renamePreviewLoaded{dialog: d, first: preview.First, err: err}
	}
}

func (m *model) openRenameDialog(h huddle) {
	title := plain(h.Title)
	m.rename = &renameDialog{uid: h.UID, title: title, cursor: len([]rune(title))}
}

func (d *renameDialog) insertText(text string) {
	title := []rune(d.title)
	insert := plain(text)
	d.title = string(title[:d.cursor]) + insert + string(title[d.cursor:])
	d.cursor += len([]rune(insert))
}

func (m model) updateRenameDialog(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	d := m.rename
	pressed := key.String()
	if pressed == "ctrl+c" || pressed == "ctrl+q" {
		if m.chat != nil {
			// In chat, dismiss the modal without quitting the app.
			if !d.saving {
				m.rename = nil
			}
			return m, nil
		}
		m.git.stop()
		return m, tea.Quit
	}
	if d.saving {
		return m, nil
	}
	title := []rune(d.title)
	switch pressed {
	case "esc":
		m.rename = nil
	case "enter":
		value := strings.TrimSpace(d.title)
		if value == "" {
			d.err = fmt.Errorf("title is required")
			return m, nil
		}
		d.saving, d.err = true, nil
		return m, m.renameHuddle(d.uid, value)
	case "left":
		d.cursor = max(0, d.cursor-1)
	case "right":
		d.cursor = min(len(title), d.cursor+1)
	case "home", "ctrl+a":
		d.cursor = 0
	case "end", "ctrl+e":
		d.cursor = len(title)
	case "backspace":
		if d.cursor > 0 {
			d.title = string(title[:d.cursor-1]) + string(title[d.cursor:])
			d.cursor--
		}
	case "delete":
		if d.cursor < len(title) {
			d.title = string(title[:d.cursor]) + string(title[d.cursor+1:])
		}
	case "ctrl+u":
		d.title, d.cursor = "", 0
	default:
		if key.Text != "" {
			d.insertText(key.Text)
		}
	}
	return m, nil
}

func (m model) renameHuddle(uid, title string) tea.Cmd {
	return func() tea.Msg {
		var result huddleRenamed
		result.huddle, result.err = m.patchHuddleTitle(uid, title)
		return result
	}
}

func (m model) patchHuddleTitle(uid, title string) (huddle, error) {
	body, err := json.Marshal(struct {
		Title string `json:"title"`
	}{Title: title})
	if err != nil {
		return huddle{}, err
	}
	endpoint := m.serverURL + "/huddles/" + url.PathEscape(uid)
	req, err := http.NewRequest(http.MethodPatch, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return huddle{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := m.client.Do(req)
	if err != nil {
		return huddle{}, err
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode != http.StatusOK {
		var problem struct {
			Error string `json:"error"`
		}
		if decoder.Decode(&problem) == nil && problem.Error != "" {
			return huddle{}, fmt.Errorf("%s", problem.Error)
		}
		return huddle{}, fmt.Errorf("rename failed: server returned %s", res.Status)
	}
	var renamed huddle
	if err := decoder.Decode(&renamed); err != nil {
		return huddle{}, fmt.Errorf("rename response unreadable: %w", err)
	}
	return renamed, nil
}

func (m model) renderRenameDialog(s *screen, view tea.View) tea.View {
	d := m.rename
	width, height := min(56, s.width), max(1, m.height)
	inset, space := 0, height
	boxed := width >= 8 && height >= 5
	var rows []string
	border := func(text string) string { return s.paint(text, ansi.AttrBrightWhiteForegroundColor) }
	if boxed {
		inset, space = 2, height-2
		top := "╭" + strings.Repeat("━", width-2) + "╮"
		if width >= 14 {
			top = "╭━╾ Rename ╼" + strings.Repeat("━", width-13) + "╮"
		}
		rows = append(rows, border(top))
	}
	inner := width - 2*inset
	row := func(text string) {
		text = ansi.Truncate(text, inner, "…")
		text += strings.Repeat(" ", inner-ansi.StringWidth(text))
		if boxed {
			text = border("┃") + " " + text + " " + border("┃")
		}
		rows = append(rows, text)
		space--
	}
	var status string
	if d.saving {
		status = s.muted("Saving…")
	} else if d.err != nil {
		status = s.failure(d.err)
	}
	statusRows := 0
	if status != "" {
		statusRows = 1
	}
	fieldRows, cursor := s.textFieldRows(textField{label: "Title", value: d.title}, inner, inner >= 9 && space-statusRows >= 4, !d.saving, d.cursor)
	if space == 1 {
		fieldRows = fieldRows[1:] // Keep the editable row when there's no room for a label.
		if cursor != nil {
			cursor.Y--
		}
	}
	var preview []string
	first, loading, err := m.preview.First, m.preview.cancel != nil, m.preview.err
	if m.chat != nil {
		first, loading, err = d.preview, d.previewLoading, d.previewErr
	}
	hasPrompt := first != nil && first.Role == "user"
	previewRoom := space - len(fieldRows) - statusRows
	if previewRoom > 0 {
		switch {
		case hasPrompt:
			preview = s.renamePromptRows(first.Text, inner, previewRoom)
		case loading:
			preview = []string{s.muted("Loading first message…")}
		case err != nil:
			preview = []string{s.muted("First message unavailable")}
		default:
			preview = []string{s.muted("No messages yet")}
		}
	}
	spare := previewRoom - len(preview)
	if spare > 0 {
		row("") // Before the Title field.
	}
	if cursor != nil {
		cursor.Y += len(rows)
	}
	for _, line := range fieldRows {
		row(line)
	}
	if len(preview) > 0 && spare > 1 && (!hasPrompt || spare > 2) {
		row("")
	}
	for _, line := range preview {
		row(line)
	}
	if spare > 1 && hasPrompt {
		row("") // After the prompt block.
	}
	if status != "" && space > 0 {
		row(status)
	}
	if boxed {
		rows = append(rows, border("╰"+strings.Repeat("━", width-2)+"╯"))
	}
	x, y := (s.width-width)/2, (height-len(rows))/2
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X(x).Y(y).Z(1)
	view.Content = lipgloss.NewCompositor(lipgloss.NewLayer(view.Content), popup).Render()
	if cursor != nil {
		cursor.X += x + inset
		cursor.Y += y
		view.Cursor = cursor
	}
	return view
}

func (s *screen) renamePromptRows(text string, width, room int) []string {
	padding := min(2, max(0, (width-6)/2))
	inner := width - 2*padding
	pad := strings.Repeat(" ", padding)
	line := func(text string, header bool) string {
		text = ansi.Truncate(text, inner, "…")
		text = pad + text + strings.Repeat(" ", width-padding-ansi.StringWidth(text))
		if !s.styled {
			return text
		}
		style := userMessageStyle
		if header {
			style = style.Bold().ForegroundColor(historyPreviewColor)
		}
		return style.Styled(text)
	}

	wrapped := strings.Split(ansi.Wrap(plain(text), inner, ""), "\n")
	limit := min(10, room)
	if len(wrapped) > limit {
		wrapped = wrapped[:limit]
		dots := strings.Repeat(".", min(3, inner))
		wrapped[limit-1] = ansi.Truncate(wrapped[limit-1], inner-len(dots), "") + dots
	}
	spare := room - len(wrapped)
	showHeader := spare > 0 && inner >= ansi.StringWidth(previewUserLabel)
	if showHeader {
		spare--
	}
	var rows []string
	if spare >= 2 {
		rows = append(rows, line("", false))
	}
	if showHeader {
		rows = append(rows, line(previewUserLabel, true))
	}
	for _, text := range wrapped {
		rows = append(rows, line(text, false))
	}
	if spare >= 2 {
		rows = append(rows, line("", false))
	}
	return rows
}
