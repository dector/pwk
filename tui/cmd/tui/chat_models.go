package main

import (
	"context"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

var chatModelsActions = chatPaletteLevel{section: "Models"}

var thinkingActions = chatPaletteLevel{section: "Thinking", itemsForChat: thinkingPaletteItems}

type chatModelCatalog struct {
	configured, advertised []string
	status                 string
}

type chatModelsLoaded struct {
	catalog *chatModelCatalog
	ids     []string
	err     error
}

func (m model) loadChatModels(p *chatPalette) tea.Cmd {
	catalog := &chatModelCatalog{configured: m.config.Models}
	p.models = catalog
	if m.client == nil {
		return nil
	}
	catalog.status = "Loading server models…"
	return func() tea.Msg {
		ids, err := m.client.ListModels(context.Background())
		return chatModelsLoaded{catalog, ids, err}
	}
}

func (m model) updateChatModels(msg chatModelsLoaded) {
	if m.chat == nil || m.chat.palette == nil || m.chat.palette.models != msg.catalog {
		return
	}
	p := m.chat.palette
	level := p.level()
	var selected chatAction
	if level == &chatModelsActions || level.modelGroup != "" {
		if items := p.items(); p.index < len(items) {
			selected = items[p.index]
		}
	}
	p.models.advertised, p.models.status = msg.ids, ""
	if msg.err != nil {
		p.models.status = "Server models unavailable"
	}
	if level.modelGroup != "" {
		for _, item := range p.models.items() {
			if item.submenu != nil && item.submenu.modelGroup == level.modelGroup {
				p.levels[len(p.levels)-1] = item.submenu
				break
			}
		}
		if p.level() == level {
			p.backFromModelGroup()
			return
		}
	}
	if selected.label != "" {
		if i := slices.IndexFunc(p.items(), func(item chatAction) bool {
			if selected.submenu != nil && selected.submenu.modelGroup != "" {
				return item.submenu != nil && item.submenu.modelGroup == selected.submenu.modelGroup
			}
			if selected.modelName == "" {
				return item.modelName == "" && item.label == selected.label && item.hotkey == selected.hotkey
			}
			if item.submenu != nil && item.submenu.modelGroup != "" {
				return item.submenu.modelGroup == chatModelBase(selected.modelName)
			}
			return item.modelName == selected.modelName
		}); i >= 0 {
			p.index = i
		}
	}
}

func validModelName(name string) bool {
	fields := strings.Fields(name)
	return len(name) <= 512 && len(fields) == 1 && fields[0] == name && plain(name) == name
}

func (catalog *chatModelCatalog) items() []chatAction {
	items := []chatAction{
		{label: "Thinking", hotkey: "t", available: func(c *chatScreen) bool {
			return len(c.advertisedThinkingLevels()) > 0
		}, submenu: &thinkingActions},
		{label: "Default", hotkey: "0", italic: true, run: applyChatSetting("/set default")},
	}
	advertised := make(map[string]bool)
	for _, id := range catalog.advertised {
		advertised[id] = true
	}
	seen := make(map[string]bool)
	var models []chatAction
	add := func(name, id string, exact bool) {
		if !validModelName(name) || seen[id] {
			return
		}
		seen[id] = true
		command := "/set model " + name
		if exact {
			command = exactModelCommand(id)
		}
		label := strings.TrimPrefix(name, "pwk/")
		if label == "" {
			label = name
		}
		models = append(models, chatAction{label: label, modelName: id, run: applyChatSetting(command)})
	}
	for _, label := range catalog.configured {
		label = strings.TrimSpace(label)
		id := label
		if !advertised[label] {
			id = strings.TrimPrefix(label, "pwk/")
		}
		add(label, id, advertised[label])
	}
	for _, id := range catalog.advertised {
		add(id, id, true)
	}
	slices.SortStableFunc(models, compareChatModels)
	models = groupChatModels(models)
	for i := range models {
		if i < 9 {
			models[i].hotkey = string('1' + rune(i))
		}
	}
	items = append(items, models...)
	if catalog.status != "" {
		items = append(items, chatAction{label: catalog.status, disabled: func(*chatScreen) bool { return true }})
	}
	return append(items, chatAction{label: "Custom model…", hotkey: "c", run: func(m *model) tea.Cmd {
		m.chat.palette.custom = &customModelDialog{}
		return nil
	}})
}

func chatModelBase(id string) string {
	base, suffix, _ := strings.Cut(id, "+")
	if base == "" || suffix == "" {
		return id
	}
	return base
}

// Keep each group where its first member appeared in the sorted list, but
// prefer the exact base ID when choosing the group's default.
func groupChatModels(models []chatAction) []chatAction {
	families := make(map[string][]chatAction)
	for _, item := range models {
		base := chatModelBase(item.modelName)
		families[base] = append(families[base], item)
	}
	var rows []chatAction
	for _, item := range models {
		base := chatModelBase(item.modelName)
		variants := families[base]
		delete(families, base)
		switch len(variants) {
		case 0:
			continue
		case 1:
			rows = append(rows, item)
			continue
		}
		if i := slices.IndexFunc(variants, func(variant chatAction) bool {
			return variant.modelName == base
		}); i > 0 {
			bare := variants[i]
			copy(variants[1:i+1], variants[:i])
			variants[0] = bare
		}
		label := strings.TrimPrefix(base, "pwk/")
		if label == "" {
			label = base
		}
		rows = append(rows, chatAction{
			label: label, modelName: variants[0].modelName, run: variants[0].run,
			submenu: &chatPaletteLevel{section: label, items: variants, modelGroup: base},
		})
	}
	return rows
}

func (p *chatPalette) backFromModelGroup() {
	group := p.level().modelGroup
	p.levels = p.levels[:len(p.levels)-1]
	p.resetSelection()
	p.setQuery(p.modelGroupQuery)
	p.modelGroupQuery = ""
	for i, item := range p.items() {
		if item.submenu != nil && item.submenu.modelGroup == group {
			p.index = i
			break
		}
	}
}

func compareChatModels(a, b chatAction) int {
	aLabel, bLabel := strings.ToLower(a.label), strings.ToLower(b.label)
	aName, aSuffix, _ := strings.Cut(aLabel, "+")
	bName, bSuffix, _ := strings.Cut(bLabel, "+")
	if aSuffix == "" {
		if bSuffix != "" {
			return 1
		}
		return strings.Compare(aLabel, bLabel)
	}
	if bSuffix == "" {
		return -1
	}
	if order := strings.Compare(aSuffix, bSuffix); order != 0 {
		return order
	}
	return strings.Compare(aName, bName)
}

func exactModelCommand(id string) string {
	// Older servers already accept unqualified IDs via /set model.
	if !strings.HasPrefix(id, "pwk/") {
		return "/set model " + id
	}
	return "/set model-id " + id
}

type customModelDialog struct {
	name, errorText string
	cursor          int
}

func (d *customModelDialog) insert(text string) {
	text = plain(text)
	runes := []rune(d.name)
	d.name = string(runes[:d.cursor]) + text + string(runes[d.cursor:])
	d.cursor += len([]rune(text))
	d.errorText = ""
}

func (m *model) updateCustomModel(key tea.KeyPressMsg) tea.Cmd {
	p := m.chat.palette
	d := p.custom
	if isMenuKey(key) || isCloseMenuKey(key.String()) {
		m.chat.palette = nil
		return nil
	}
	runes := []rune(d.name)
	switch key.String() {
	case "esc", "ctrl+c", "ctrl+q":
		p.custom = nil
	case "enter":
		id := strings.TrimSpace(d.name)
		if !validModelName(id) {
			d.errorText = "Enter a model ID without spaces (max 512 bytes)."
			return nil
		}
		return applyChatSetting(exactModelCommand(id))(m)
	case "left":
		d.cursor = max(0, d.cursor-1)
	case "right":
		d.cursor = min(len(runes), d.cursor+1)
	case "home", "ctrl+a":
		d.cursor = 0
	case "end", "ctrl+e":
		d.cursor = len(runes)
	case "backspace":
		if d.cursor > 0 {
			d.name = string(runes[:d.cursor-1]) + string(runes[d.cursor:])
			d.cursor--
			d.errorText = ""
		}
	case "delete":
		if d.cursor < len(runes) {
			d.name = string(runes[:d.cursor]) + string(runes[d.cursor+1:])
			d.errorText = ""
		}
	case "ctrl+u":
		*d = customModelDialog{}
	default:
		if key.Text != "" {
			d.insert(key.Text)
		}
	}
	return nil
}

func (d *customModelDialog) render(s *screen, height int, view tea.View) tea.View {
	width := min(52, s.width)
	if width < 1 {
		return view
	}
	rows, cursor := s.textFieldRows(textField{label: "Custom model", placeholder: "Model ID", value: d.name}, width, width >= 18 && height >= 3, true, d.cursor)
	if height < 2 {
		rows, cursor.Y = rows[1:], 0
	}
	if height > len(rows) {
		footer := s.muted("Enter Apply · Esc Back")
		if d.errorText != "" {
			footer = s.paint(d.errorText, ansi.AttrBrightRedForegroundColor)
		}
		rows = append(rows, footer)
	}
	for i, row := range rows {
		row = ansi.Truncate(row, width, "…")
		rows[i] = row + strings.Repeat(" ", width-ansi.StringWidth(row))
	}
	x, y := (s.width-width)/2, (max(1, height)-len(rows))/2
	popup := lipgloss.NewLayer(strings.Join(rows, "\n")).X(x).Y(y).Z(1)
	view.Content = lipgloss.NewCompositor(lipgloss.NewLayer(view.Content), popup).Render()
	cursor.X, cursor.Y = x+cursor.X, y+cursor.Y
	view.Cursor = cursor
	return view
}
