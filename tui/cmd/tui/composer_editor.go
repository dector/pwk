package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/gdamore/tcell/v2"
	"i/core"
	"i/editor"
)

// composerEditor runs on Bubble Tea's event loop without opening a terminal.
type composerEditor struct {
	*editor.Editor
	screen        tcell.SimulationScreen
	view          *core.View
	text          string // Last draft shared with PWK.
	saveRequested bool
}

func (c *chatScreen) openComposerEditor() {
	var session core.Session
	id, err := session.AddBuffer(c.draft)
	if err != nil {
		c.notice = "Cannot open editor: " + err.Error()
		return
	}
	view := core.NewView(&session)
	if err = view.Select(id); err != nil {
		c.notice = "Cannot open editor: " + err.Error()
		return
	}
	// The composer counts runes across the draft; i uses line-relative bytes.
	line, column := 0, 0
	for _, r := range []rune(c.draft)[:c.cursor] {
		if r == '\n' {
			line, column = line+1, 0
		} else {
			column++
		}
	}
	_ = view.Move(line, 0)
	if column > 0 {
		_ = view.MoveMotion(core.ToRight, column)
	}
	screen := tcell.NewSimulationScreen("UTF-8")
	if err := screen.Init(); err != nil {
		c.notice = "Cannot open editor: " + err.Error()
		return
	}
	e := &composerEditor{screen: screen, view: view, text: c.draft}
	e.Editor = editor.NewWithOptions(screen, view, editor.Options{
		SingleBuffer:     true,
		DisableForceQuit: true,
		SoftWrap:         true,
		RequestSave:      func() { e.saveRequested = true },
	})
	c.composerEditor = e
}

func (c *chatScreen) closeComposerEditor() {
	if e := c.composerEditor; e != nil {
		e.Close()
		e.screen.Fini()
		c.composerEditor = nil
		c.composerTop, c.composerManualScroll, c.composerWrapEnd = 0, false, false
	}
}

func (e *composerEditor) syncDraft(c *chatScreen) {
	session, id := e.view.Session(), e.view.Active()
	info, err := session.BufferInfo(id)
	if err != nil {
		c.notice = err.Error()
		return
	}
	lines, _, err := session.ReadLines(id, 0, info.LineCount)
	if err != nil {
		c.notice = err.Error()
		return
	}
	pos := e.view.Cursor()
	cursor := utf8.RuneCountInString(lines[pos.Line][:pos.Byte])
	for _, line := range lines[:pos.Line] {
		cursor += utf8.RuneCountInString(line) + 1
	}
	e.text = strings.Join(lines, "\n")
	c.draft, c.cursor = e.text, cursor
}

func (m *model) updateComposerEditorKey(key tea.KeyPressMsg) tea.Cmd {
	c, e := m.chat, m.chat.composerEditor
	_, v := m.chatLayout()
	_, width := v.inputGeometry(max(1, m.width), false)
	e.resize(width, v.rows)

	var code tcell.Key
	switch key.Keystroke() {
	case "esc":
		code = tcell.KeyEsc
	case "enter", "shift+enter":
		code = tcell.KeyEnter
	case "backspace":
		code = tcell.KeyBackspace
	case "tab":
		code = tcell.KeyTab
	case "left":
		code = tcell.KeyLeft
	case "right":
		code = tcell.KeyRight
	case "up":
		code = tcell.KeyUp
	case "down":
		code = tcell.KeyDown
	case "ctrl+b":
		code = tcell.KeyCtrlB
	case "ctrl+d":
		code = tcell.KeyCtrlD
	case "ctrl+f":
		code = tcell.KeyCtrlF
	case "ctrl+r":
		code = tcell.KeyCtrlR
	case "ctrl+s":
		code = tcell.KeyCtrlS
	case "ctrl+u":
		code = tcell.KeyCtrlU
	default:
		if r, n := utf8.DecodeRuneInString(key.Text); n > 0 && n == len(key.Text) && !unicode.IsControl(r) {
			e.HandleEvent(tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone))
			e.syncDraft(c)
		} else if key.Text != "" {
			c.pasteComposerEditor(key.Text)
		}
		return nil
	}
	quit := e.HandleEvent(tcell.NewEventKey(code, 0, tcell.ModNone))
	e.syncDraft(c)
	if quit {
		c.closeComposerEditor()
	}
	if e.saveRequested {
		e.saveRequested = false
		return m.saveComposerDraft(c, e)
	}
	return nil
}

func (m *model) saveComposerDraft(c *chatScreen, e *composerEditor) tea.Cmd {
	if m.draftStore == "" || c.huddle.UID == "" {
		c.notice = "Local draft storage is unavailable"
		return nil
	}
	m.rememberDraft(c.huddle.UID, c.draft)
	m.queueDraftWrite(c, c.localDraft(), func(m *model, err error) tea.Cmd {
		if err == nil && m.chat == c && c.composerEditor == e {
			c.notice = "Draft saved locally"
		}
		return nil
	})
	return m.startDraftWrites()
}

func (c *chatScreen) pasteComposerEditor(text string) {
	e := c.composerEditor
	if e.view.Mode() != core.Insert {
		return
	}
	if text = composerInputText(text); text != "" {
		if err := e.view.InsertPastedText(text); err != nil {
			c.notice = err.Error()
		}
		e.syncDraft(c)
	}
}

func (e *composerEditor) resize(width, rows int) {
	// Reserve a virtual status row even if the terminal only fits one row.
	width, height := max(1, width), max(2, rows)
	if w, h := e.screen.Size(); w != width || h != height {
		e.screen.SetSize(width, height)
	}
}

func (e *composerEditor) draw(width, rows int, styled bool) ([]string, *tea.Cursor) {
	e.resize(width, rows)
	e.Draw()
	lines := make([]string, rows)
	for y := range lines {
		var line, run strings.Builder
		var style tcell.Style
		flush := func() {
			if run.Len() == 0 {
				return
			}
			text := run.String()
			if styled {
				text = composerEditorStyle(style).Styled(text)
			}
			line.WriteString(text)
			run.Reset()
		}
		for x := 0; x < width; {
			glyph, cellStyle, cells := e.screen.Get(x, y)
			if cellStyle != style {
				flush()
				style = cellStyle
			}
			if glyph == "" {
				glyph = " "
			}
			run.WriteString(glyph)
			x += max(1, cells)
		}
		flush()
		lines[y] = line.String()
	}
	x, y, visible := e.screen.GetCursor()
	if !visible || y >= rows || x >= width {
		return lines, nil
	}
	cursor := tea.NewCursor(x, y)
	cursor.Shape = tea.CursorBlock
	if e.view.Mode() == core.Insert {
		cursor.Shape = tea.CursorBar
	}
	return lines, cursor
}

func composerEditorStyle(style tcell.Style) ansi.Style {
	fg, bg, attrs := style.Decompose()
	var out ansi.Style
	if r, g, b := fg.RGB(); r >= 0 {
		out = out.ForegroundColor(ansi.RGBColor{R: uint8(r), G: uint8(g), B: uint8(b)})
	}
	if r, g, b := bg.RGB(); r >= 0 {
		out = out.BackgroundColor(ansi.RGBColor{R: uint8(r), G: uint8(g), B: uint8(b)})
	}
	if attrs&tcell.AttrBold != 0 {
		out = out.Bold()
	}
	return out
}
