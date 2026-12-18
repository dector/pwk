package main

import (
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

const maxComposerRows = 7

func composerInputText(text string) string {
	text = strings.ReplaceAll(ansi.Strip(text), "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		if r == '\r' {
			return '\n'
		}
		if r != '\n' && unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)
}

func (c *chatScreen) insert(text string) {
	text = composerInputText(text)
	if text == "" {
		return
	}
	r := []rune(c.draft)
	c.draft = string(r[:c.cursor]) + text + string(r[c.cursor:])
	c.cursor += len([]rune(text))
	c.composerManualScroll = false
}

func (c *chatScreen) editDraftKey(key tea.KeyPressMsg) {
	draft, cursor := c.draft, c.cursor
	defer func() {
		if c.draft != draft || c.cursor != cursor {
			c.composerWrapEnd = false
		}
	}()
	r := []rune(c.draft)
	switch key.String() {
	case "left":
		c.cursor = max(0, c.cursor-1)
	case "right":
		c.cursor = min(len(r), c.cursor+1)
	case "ctrl+left":
		c.cursor = draftPreviousWordStart(r, c.cursor)
		c.composerManualScroll = false
	case "ctrl+right":
		c.cursor = draftNextWordStart(r, c.cursor)
		c.composerManualScroll = false
	case "up", "down", "home", "end":
		c.moveDraftCursor(r, key.String())
	case "shift+enter":
		c.insert("\n")
	case "ctrl+a", "ctrl+e":
		c.jumpDraftEdge(key.String() == "ctrl+e")
	case "backspace":
		if c.cursor > 0 {
			c.draft = string(r[:c.cursor-1]) + string(r[c.cursor:])
			c.cursor--
		}
	case "delete":
		if c.cursor < len(r) {
			c.draft = string(r[:c.cursor]) + string(r[c.cursor+1:])
		}
	case "ctrl+k":
		end := draftLineEnd(r, c.cursor)
		if end == c.cursor && end < len(r) {
			end++
		}
		c.draft = string(r[:c.cursor]) + string(r[end:])
	case "ctrl+w":
		c.deletePreviousWord(r)
	case "ctrl+c", "ctrl+u":
		c.draft, c.cursor = "", 0
		c.composerTop, c.composerManualScroll = 0, false
	default:
		if key.Text != "" {
			c.insert(key.Text)
		}
	}
}

func (c *chatScreen) jumpDraftEdge(end bool) {
	c.cursor = 0
	if end {
		c.cursor = len([]rune(c.draft))
	}
	c.composerWrapEnd = false
}

func draftLineEnd(r []rune, end int) int {
	for end < len(r) && r[end] != '\n' {
		end++
	}
	return end
}

func draftPreviousWordStart(r []rune, pos int) int {
	for pos > 0 && unicode.IsSpace(r[pos-1]) {
		pos--
	}
	for pos > 0 && !unicode.IsSpace(r[pos-1]) {
		pos--
	}
	return pos
}

func draftNextWordStart(r []rune, pos int) int {
	for pos < len(r) && !unicode.IsSpace(r[pos]) {
		pos++
	}
	for pos < len(r) && unicode.IsSpace(r[pos]) {
		pos++
	}
	return pos
}

func (c *chatScreen) deletePreviousWord(r []rune) {
	start := c.cursor
	for start > 0 && unicode.IsSpace(r[start-1]) {
		start--
	}
	if start > 0 {
		separator := draftWordSeparator(r[start-1])
		for start > 0 && !unicode.IsSpace(r[start-1]) && draftWordSeparator(r[start-1]) == separator {
			start--
		}
	}
	c.draft = string(r[:start]) + string(r[c.cursor:])
	c.cursor = start
}

func draftWordSeparator(r rune) bool {
	return strings.ContainsRune(`/\.-_:@`, r)
}

func (c *chatScreen) moveDraftCursor(r []rune, key string) {
	start, end := c.cursor, draftLineEnd(r, c.cursor)
	for start > 0 && r[start-1] != '\n' {
		start--
	}
	column := c.cursor - start
	switch key {
	case "home":
		c.cursor = start
	case "end":
		c.cursor = end
	case "up":
		if start > 0 {
			prevEnd := start - 1
			start = prevEnd
			for start > 0 && r[start-1] != '\n' {
				start--
			}
			c.cursor = min(start+column, prevEnd)
		}
	case "down":
		if end < len(r) {
			start = end + 1
			c.cursor = min(start+column, draftLineEnd(r, start))
		}
	}
	c.composerManualScroll = false
}

type composerSize uint8

const (
	composerNormal composerSize = iota
	composerIncreased
	composerMax
)

type composerLine struct {
	text         string
	start        int // Byte offset in the original draft.
	continuation bool
}

type composerViewport struct {
	editor                  *composerEditor
	lines                   []composerLine
	cursorRow, cursorColumn int // Column is a byte offset within the cursor row.
	top, rows               int
	y, height               int // Screen coordinates, including borders.
	boxed, actionFeedback   bool
	statusRow, startHint    bool
	softWrap                bool
	wrapMarker              string
	vimNormalMode           bool
	label                   string
	edited                  bool
	tone                    chatTone
	inputAccent             ansi.RGBColor
	templateExact           bool
	toneBadge               string
	toneLoading             bool
}

const composerListRows = 10

func (c *chatScreen) composerListOpen() bool { return c.queueView != nil || c.subs != nil }

func (m model) chatLayout() (room int, v composerViewport) {
	c := m.chat
	height := max(1, m.height)
	v.actionFeedback = height > 1 && (c.showSteerWarning() || c.showInterruptPrompt() || !c.interruptNoticeUntil.IsZero())
	if v.actionFeedback {
		height--
	}
	// Keep one row immediately above the input, even when there is no feedback.
	statusRows := 0
	if height > 1 {
		statusRows = 1
	}
	if c.composerListOpen() {
		v.rows = min(composerListRows, max(1, height-statusRows-1))
		v.height = v.rows
		v.y = height - v.height
		if q := c.queueView; q != nil && q.edit != nil && q.edit.input != nil {
			e := q.edit
			boxed := v.rows >= 3 && m.width >= 8
			rows := v.rows
			if boxed {
				rows -= 2
			}
			editor := e.input.draftViewport(rows, rows)
			editor.y, editor.height, editor.actionFeedback, editor.boxed = v.y, v.height, v.actionFeedback, boxed
			editor.label, editor.edited = "\U000f03eb Queue ["+strconv.Itoa(e.number)+"]", e.dirty() // nf-md-pencil
			v = editor
		}
		v.statusRow = statusRows > 0
		return v.y - statusRows, v
	}
	if e := c.questions; e != nil && e.focused {
		rows := clamp(height-statusRows-3, 1, 3) // Prefer to leave at least three transcript rows.
		v.height, v.y, v.statusRow = rows, height-rows, statusRows > 0
		return v.y - statusRows, v
	}
	boxed := m.width >= 5 && height >= 7
	borderRows := 0
	if boxed {
		borderRows = 2
	}
	available := height - borderRows - statusRows
	expandedRows := clamp(m.height/2-borderRows, 1, available)
	minRows, maxRows := 1, available
	switch c.composerSize {
	case composerIncreased:
		minRows, maxRows = expandedRows, expandedRows
	case composerMax:
		minRows = available
	default:
		// Leave room for chat when a narrow terminal wraps the draft every few columns.
		minChatRows := 1
		if m.width < 8 {
			minChatRows = 2 // The reserved status row also sits above the draft.
		}
		maxRows = min(maxComposerRows, max(1, available-minChatRows))
		if c.composerEditor != nil && expandedRows > 2 {
			// The embedded editor needs a text row and a status row. Give it
			// half the extra room that Alt+E would otherwise add.
			minRows = (2 + expandedRows) / 2
			maxRows = max(minRows, min(maxRows, expandedRows-1))
		}
	}
	actionFeedback := v.actionFeedback
	if c.composerEditor != nil {
		v = composerViewport{editor: c.composerEditor, rows: clamp(strings.Count(c.draft, "\n")+2, minRows, maxRows)}
	} else if m.width > 0 {
		v = c.wrappedDraftViewport(m.width, minRows, maxRows, boxed)
	} else {
		v = c.draftViewport(minRows, maxRows)
	}
	v.actionFeedback, v.boxed = actionFeedback, boxed
	v.height = v.rows + borderRows
	v.statusRow = statusRows > 0
	v.y = height - v.height
	room = v.y - statusRows
	if c.timeline && room == 0 {
		// A maximized composer can leave no chat area to reuse.
		room = max(1, m.height)
		return room, composerViewport{y: room}
	}
	if room > 1 && c.huddle.Lifecycle == "created" && !c.timeline && c.composerSize != composerMax && !c.showInfo && !c.showHelp && !c.showTools {
		v.startHint = true
		room--
	}
	return room, v
}

func (c *chatScreen) draftViewport(minRows, maxRows int) (v composerViewport) {
	start := 0
	for text := range strings.SplitSeq(c.draft, "\n") {
		v.lines = append(v.lines, composerLine{text: text, start: start})
		start += len(text) + 1
	}
	c.positionDraftViewport(&v, c.draftCursorByte(), minRows, maxRows)
	return v
}

func (c *chatScreen) draftCursorByte() int {
	remaining := c.cursor
	for offset := range c.draft {
		if remaining == 0 {
			return offset
		}
		remaining--
	}
	return len(c.draft)
}

func (c *chatScreen) positionDraftViewport(v *composerViewport, cursor, minRows, maxRows int) {
	v.rows = clamp(len(v.lines), minRows, maxRows)
	for i, line := range v.lines {
		if line.start > cursor || (line.start == cursor && line.continuation && c.composerWrapEnd) {
			break
		}
		v.cursorRow, v.cursorColumn = i, cursor-line.start
	}
	v.top = min(c.composerTop, max(0, len(v.lines)-v.rows))
	// Wheel scrolling can look past the cursor until the next draft edit or move.
	if !c.composerManualScroll {
		v.top = clamp(v.top, max(0, v.cursorRow-v.rows+1), v.cursorRow)
	}
}

func clamp(value, low, high int) int { return min(max(value, low), high) }

func (m model) scrollChatAt(y, delta int) tea.Cmd {
	_, v := m.chatLayout()
	if y >= v.y && y < v.y+v.height {
		if m.chat.queueView != nil {
			return m.scrollQueue(delta)
		}
		if m.chat.subs != nil {
			m.scrollChatSubHuddles(delta)
			return nil
		}
		if len(v.lines) > v.rows {
			m.chat.composerTop = clamp(v.top+delta, 0, len(v.lines)-v.rows)
			m.chat.composerManualScroll = true
			return nil
		}
	}
	m.chat.scrollBy(delta)
	return nil
}
