package main

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const chatPaletteKey = "ctrl+,"

type chatAction struct {
	label, hotkey string
	children      []chatAction
	run           func(*chatScreen)
}

var chatActions = []chatAction{
	{label: "Stash", hotkey: "s", children: []chatAction{
		{label: "Save draft", hotkey: "s", run: stashDraft},
		{label: "Restore draft", hotkey: "r", run: restoreDraft},
	}},
}

func (a chatAction) displayLabel() string {
	if len(a.children) > 0 {
		return a.label + " >"
	}
	return a.label + "..."
}

type chatPalette struct {
	levels    [][]chatAction
	index     int
	searching bool
	query     string
}

func (p *chatPalette) items() []chatAction {
	items := p.levels[len(p.levels)-1]
	query := strings.ToLower(strings.TrimSpace(p.query))
	if query == "" {
		return items
	}
	var matches []chatAction
	for _, item := range items {
		if strings.Contains(strings.ToLower(item.label), query) {
			matches = append(matches, item)
		}
	}
	return matches
}

func (p *chatPalette) setQuery(query string) {
	p.query, p.index = query, 0
}

func (p *chatPalette) resetSelection() {
	p.setQuery("")
	p.searching = false
}

func (c *chatScreen) handleChatPalette(key tea.KeyPressMsg) bool {
	pressed := key.String()
	p := c.palette
	if pressed == chatPaletteKey {
		if p == nil {
			c.showShortcuts = false
			c.palette = &chatPalette{levels: [][]chatAction{chatActions}}
		} else {
			c.palette = nil
		}
		return true
	}
	if p == nil {
		return false
	}
	if pressed == "esc" {
		switch {
		case p.searching:
			p.searching = false
		case len(p.levels) > 1:
			p.levels = p.levels[:len(p.levels)-1]
			p.resetSelection()
		default:
			c.palette = nil
		}
		return true
	}
	if p.searching {
		switch pressed {
		case "backspace":
			_, n := utf8.DecodeLastRuneInString(p.query)
			p.setQuery(p.query[:len(p.query)-n])
			return true
		case "up", "down", "enter":
		default:
			if key.Text != "" {
				p.setQuery(p.query + plain(key.Text))
			}
			return true
		}
	} else if pressed == "/" {
		p.searching = true
		return true
	}

	items := p.items()
	if len(items) == 0 {
		return true
	}
	switch pressed {
	case "j", "down":
		p.index = (p.index + 1) % len(items)
	case "k", "up":
		p.index = (p.index + len(items) - 1) % len(items)
	case "enter":
		c.selectChatAction(items[p.index])
	default:
		for _, item := range items {
			if strings.EqualFold(pressed, item.hotkey) {
				c.selectChatAction(item)
				break
			}
		}
	}
	return true
}

func (c *chatScreen) selectChatAction(item chatAction) {
	if len(item.children) > 0 {
		c.palette.levels = append(c.palette.levels, item.children)
		c.palette.resetSelection()
		return
	}
	c.palette = nil
	item.run(c)
}

type stashedDraft struct {
	text   string
	cursor int
}

func stashDraft(c *chatScreen) {
	switch {
	case c.stash.text != "":
		c.notice = "A draft is already stashed"
	case c.draft == "":
		c.notice = "No draft to stash"
	default:
		c.stash = stashedDraft{text: c.draft, cursor: c.cursor}
		c.draft, c.cursor = "", 0
		c.composerTop, c.composerManualScroll = 0, false
		c.notice = "Draft stashed · Ctrl+, then s r to restore"
	}
}

func restoreDraft(c *chatScreen) {
	switch {
	case c.stash.text == "":
		c.notice = "No stashed draft"
	case c.draft != "":
		c.notice = "Empty the composer before restoring the stash"
	case c.pending != nil && c.pending.Type != "toggle_preset" && c.pending.Content == c.stash.text:
		c.notice = "Wait for acknowledgement before restoring this draft"
	default:
		c.draft, c.cursor = c.stash.text, c.stash.cursor
		c.stash = stashedDraft{}
		c.composerTop, c.composerManualScroll = 0, false
		c.notice = "Draft restored"
	}
}

func (m model) renderChatPalette(s *screen, chat string) string {
	p := m.chat.palette
	width, height := min(38, s.width), max(1, m.height)
	boxed := width >= 8 && height >= 3
	inner, capacity := width, height
	var rows []string
	if boxed {
		inner -= 4
		capacity -= 2
		rows = append(rows, s.accent("╭"+strings.Repeat("─", width-2)+"╮"))
	}
	row := func(label, hotkey string, selected bool) {
		if inner <= len(hotkey)+1 {
			hotkey = ""
		}
		available := inner - len(hotkey)
		labelWidth := available
		if hotkey != "" {
			labelWidth--
		}
		label = ansi.Truncate(label, labelWidth, "…")
		label += strings.Repeat(" ", available-ansi.StringWidth(label))
		if boxed {
			label, hotkey = " "+label, hotkey+" "
		}
		if selected {
			label = s.paint(label, 1, 30, 46)
			hotkey = s.paint(hotkey, 2, 30, 46)
		} else {
			hotkey = s.muted(hotkey)
		}
		text := label + hotkey
		if boxed {
			text = s.accent("│") + text + s.accent("│")
		}
		rows = append(rows, text)
	}
	if capacity > 1 && (p.searching || p.query != "") {
		query := p.query
		if p.searching && inner > 2 {
			query, _ = composerCursorLine(query, "", inner-2)
			query += "▏"
		}
		row(s.muted("/ ")+query, "", false)
		capacity--
	}
	items := p.items()
	showHint := !p.searching && p.query == "" && capacity > len(items)
	if len(items) == 0 {
		row(s.muted("No matching actions"), "", false)
	} else {
		first := max(0, p.index-capacity+1)
		for i := first; i < min(first+capacity, len(items)); i++ {
			row(items[i].displayLabel(), items[i].hotkey, i == p.index)
		}
	}
	if showHint {
		row(s.muted("/ Search · j/k Move"), "", false)
	}
	if boxed {
		rows = append(rows, s.accent("╰"+strings.Repeat("─", width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(chat), popup).Render()
}
