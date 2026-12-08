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
	submenu       *chatPaletteLevel
	run           func(model) tea.Cmd
}

type chatPaletteLevel struct {
	prompt string
	items  []chatAction
}

var chatActions = chatPaletteLevel{items: []chatAction{
	{label: "Stash >", hotkey: "s", submenu: &chatPaletteLevel{items: []chatAction{
		{label: "Save draft...", hotkey: "s", run: stashDraft},
		{label: "Restore draft...", hotkey: "r", run: restoreDraft},
	}}},
	{label: "Chat...", hotkey: "c", submenu: &chatPaletteLevel{items: []chatAction{
		{label: "Archive...", hotkey: "A", submenu: &chatPaletteLevel{
			prompt: "Archive this chat?",
			items: []chatAction{
				{label: "Cancel", hotkey: "n"},
				{label: "Archive...", hotkey: "y", run: archiveChat},
			},
		}},
	}}},
}}

type chatPalette struct {
	levels    []*chatPaletteLevel
	index     int
	searching bool
	query     string
	archiving bool
}

func (p *chatPalette) level() *chatPaletteLevel {
	return p.levels[len(p.levels)-1]
}

func (p *chatPalette) items() []chatAction {
	items := p.level().items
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

func (m model) updateChatPalette(key tea.KeyPressMsg) tea.Cmd {
	c := m.chat
	pressed := key.String()
	p := c.palette
	if p != nil && p.archiving {
		return nil
	}
	if pressed == chatPaletteKey {
		if p == nil {
			c.showShortcuts = false
			c.palette = &chatPalette{levels: []*chatPaletteLevel{&chatActions}}
		} else {
			c.palette = nil
		}
		return nil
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
		return nil
	}
	if p.searching {
		switch pressed {
		case "backspace":
			_, n := utf8.DecodeLastRuneInString(p.query)
			p.setQuery(p.query[:len(p.query)-n])
			return nil
		case "up", "down", "enter":
		default:
			if key.Text != "" {
				p.setQuery(p.query + plain(key.Text))
			}
			return nil
		}
	} else if pressed == "/" && p.level().prompt == "" {
		p.searching = true
		return nil
	}

	items := p.items()
	if len(items) == 0 {
		return nil
	}
	switch pressed {
	case "j", "down":
		p.index = (p.index + 1) % len(items)
	case "k", "up":
		p.index = (p.index + len(items) - 1) % len(items)
	case "enter":
		return m.selectChatAction(items[p.index])
	default:
		for _, item := range items {
			shifted := item.hotkey != strings.ToLower(item.hotkey) && strings.EqualFold(key.Keystroke(), "shift+"+item.hotkey)
			if pressed == item.hotkey || shifted {
				return m.selectChatAction(item)
			}
		}
	}
	return nil
}

func (m model) selectChatAction(item chatAction) tea.Cmd {
	c := m.chat
	if item.submenu != nil {
		c.palette.levels = append(c.palette.levels, item.submenu)
		c.palette.resetSelection()
		return nil
	}
	if item.run != nil {
		return item.run(m)
	}
	c.palette = nil
	return nil
}

type chatArchived struct{ sessionArchived }

func archiveChat(m model) tea.Cmd {
	m.chat.palette.archiving = true
	uid := m.chat.session.UID
	return func() tea.Msg { return chatArchived{m.postArchive(uid)} }
}

type stashedDraft struct {
	text   string
	cursor int
}

func stashDraft(m model) tea.Cmd {
	c := m.chat
	c.palette = nil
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
	return nil
}

func restoreDraft(m model) tea.Cmd {
	c := m.chat
	c.palette = nil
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
	return nil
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
	if p.archiving {
		row(s.muted("Archiving…"), "", false)
	} else {
		if prompt := p.level().prompt; prompt != "" && capacity > 1 {
			row(s.muted(prompt), "", false)
			capacity--
		} else if capacity > 1 && (p.searching || p.query != "") {
			query := p.query
			if p.searching && inner > 2 {
				query, _ = composerCursorLine(query, "", inner-2)
				query += "▏"
			}
			row(s.muted("/ ")+query, "", false)
			capacity--
		}
		items := p.items()
		if len(items) == 0 {
			row(s.muted("No matching actions"), "", false)
		} else {
			first := max(0, p.index-capacity+1)
			for i := first; i < min(first+capacity, len(items)); i++ {
				row(items[i].label, items[i].hotkey, i == p.index)
			}
		}
		if p.level().prompt == "" && !p.searching && p.query == "" && capacity > len(items) {
			row(s.muted("/ Search · j/k Move"), "", false)
		}
	}
	if boxed {
		rows = append(rows, s.accent("╰"+strings.Repeat("─", width-2)+"╯"))
	}
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X((s.width - width) / 2).Y((height - len(rows)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(chat), popup).Render()
}
