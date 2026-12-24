package main

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

type chatAction struct {
	label, hotkey, group string
	modelName            string
	italic               bool
	toggle               menuToggle
	toggleChange         string
	submenu              *chatPaletteLevel
	run                  func(*model) tea.Cmd
	available            func(*chatScreen) bool // When set, the action requires an open chat.
	disabled             func(*chatScreen) bool // Keep the action visible but inactive.
}

type chatPaletteLevel struct {
	section      string
	items        []chatAction
	itemsForChat func(*chatScreen) []chatAction
	modelGroup   string
}

var blackoutAction = chatAction{label: "Blackout", hotkey: "b", run: toggleBlackout}
var chatGoActions = chatPaletteLevel{section: "Go", items: []chatAction{blackoutAction}}

var chatArchiveConfirmation = chatPaletteLevel{}

var chatActions = chatPaletteLevel{items: []chatAction{
	{label: "Start", hotkey: "s", group: "CHAT", run: startChatFromMenu, available: func(c *chatScreen) bool {
		return c.huddle.Lifecycle == "created"
	}},
	{label: "Notes", hotkey: "n", group: "INPUT", submenu: &chatPaletteLevel{section: "Notes", items: []chatAction{
		{label: "Save draft", hotkey: "s", run: stashDraft},
		{label: "Restore draft", hotkey: "r", run: restoreDraft},
	}}},
	{label: "Models", hotkey: "m", group: "INPUT", submenu: &chatModelsActions, disabled: (*chatScreen).isUFO},
	{label: "Attach", hotkey: "a", group: "INPUT", available: func(c *chatScreen) bool {
		return !c.timeline && c.queueView == nil
	}, submenu: &chatPaletteLevel{section: "Attach", items: []chatAction{
		{label: "File", hotkey: "f", run: openFilePicker},
	}}},
	{label: "Tools", hotkey: "t", group: "INPUT", submenu: &chatToolActions, available: func(c *chatScreen) bool {
		return c.huddle.Config != nil
	}},
	{label: "Drafts", hotkey: "d", group: "INPUT", available: func(c *chatScreen) bool {
		return c.canReviewDraft() || c.canReviewRecovery()
	}, submenu: &chatPaletteLevel{section: "Drafts", items: []chatAction{
		{label: "Resolve conflict", hotkey: "r", run: reviewDraftConflict, available: (*chatScreen).canReviewDraft},
		{label: "Restore recovery copy", hotkey: "u", run: reviewDraftRecovery, available: (*chatScreen).canReviewRecovery},
	}}},
	{label: "Go", hotkey: "g", group: "TOOLS", submenu: &chatGoActions},
	{label: "View", hotkey: "v", group: "TOOLS", submenu: &chatPaletteLevel{section: "View", items: []chatAction{
		{label: "Focus", hotkey: "f", run: func(m *model) tea.Cmd {
			m.chat.palette = nil
			return m.toggleFocusView()
		}},
	}}},
	{label: "Panel", hotkey: "p", group: "TOOLS", submenu: &chatPaletteLevel{section: "Panel", items: []chatAction{
		{label: "Focus", hotkey: "f", run: toggleSidebarFocus},
		{label: "Toggle", hotkey: "t", run: toggleChatSidebar},
		{label: "Shrink −4 columns", hotkey: ")", run: resizeChatSidebar(-4)},
		{label: "Expand +4 columns", hotkey: "(", run: resizeChatSidebar(4)},
		{label: "Shrink −1 column", hotkey: "}", run: resizeChatSidebar(-1)},
		{label: "Expand +1 column", hotkey: "{", run: resizeChatSidebar(1)},
	}}},
	{label: "Huddle", hotkey: "h", group: "TOOLS", submenu: &chatPaletteLevel{section: "Huddle", items: []chatAction{
		{label: "Queue", hotkey: "q", group: "RUN", run: openQueue, available: func(c *chatScreen) bool {
			return !c.isUFO() && c.huddle.Config.WorkspaceKey() != ""
		}},
		{label: "Interrupt", hotkey: "x", group: "RUN", run: interruptFromPalette, available: (*chatScreen).canInterrupt},
		{label: "Timeline", hotkey: "t", group: "INSPECT", run: openTimeline},
		{label: "Go", hotkey: "g", group: "INSPECT", submenu: &chatPaletteLevel{section: "Huddle / Go", items: []chatAction{
			{label: "Parent", hotkey: "p", run: openForkParent, disabled: func(c *chatScreen) bool {
				return c == nil || c.huddle.ForkSourceUID == ""
			}},
		}}},
		{label: "Sub-huddles", hotkey: "s", group: "INSPECT", run: openChatSubHuddles},
		{label: "Log", hotkey: "l", group: "INSPECT", run: openHuddleLog},
		{label: "Rename", hotkey: "r", group: "MANAGE", run: renameChat},
		{label: "Export", hotkey: "E", group: "MANAGE", submenu: &chatExportActions},
		{label: "Archive", hotkey: "a", group: "MANAGE", submenu: &chatArchiveConfirmation},
	}}},
}}

func (c *chatScreen) advertisedThinkingLevels() []string {
	if c == nil || !c.ready || c.huddle.Config == nil {
		return nil
	}
	if levels := c.state.ThinkingLevels; levels != nil && levels.Model == c.huddle.Config.Model {
		return levels.Levels
	}
	return nil
}

func thinkingPaletteItems(c *chatScreen) []chatAction {
	var items []chatAction
	for _, level := range c.advertisedThinkingLevels() {
		items = append(items, chatAction{label: plain(level), run: applyChatSetting("/set reason " + level)})
	}
	return items
}

func applyChatSetting(input string) func(*model) tea.Cmd {
	return func(m *model) tea.Cmd {
		c := m.chat
		c.palette = nil
		return c.sendChatInput("enter", input, true)
	}
}

type chatPalette struct {
	chat            *chatScreen
	levels          []*chatPaletteLevel
	index           int
	searching       bool
	toolPrefix      string
	query           string
	archiving       bool
	share           *chatShareMenu
	models          *chatModelCatalog
	modelGroupQuery string
	custom          *customModelDialog
}

func (p *chatPalette) level() *chatPaletteLevel {
	return p.levels[len(p.levels)-1]
}

func (p *chatPalette) items() []chatAction {
	query := strings.ToLower(strings.TrimSpace(p.query))
	level := p.level()
	items := level.items
	if level == &chatExportActions {
		items = p.share.items()
	} else if level == &chatModelsActions {
		items = p.models.items()
	} else if level.itemsForChat != nil {
		items = level.itemsForChat(p.chat)
	}
	var matches []chatAction
	for _, item := range items {
		if item.available != nil && (p.chat == nil || !item.available(p.chat)) {
			continue
		}
		if item.matchesQuery(query) {
			matches = append(matches, item)
		}
	}
	return matches
}

func (item chatAction) matchesQuery(query string) bool {
	if strings.Contains(strings.ToLower(item.label), query) {
		return true
	}
	if item.submenu != nil && item.submenu.modelGroup != "" {
		for _, variant := range item.submenu.items {
			if strings.Contains(strings.ToLower(variant.label), query) {
				return true
			}
		}
	}
	return false
}

func (p *chatPalette) setQuery(query string) {
	p.query, p.index = query, 0
}

func (p *chatPalette) resetSelection() {
	p.setQuery("")
	p.searching = false
}

func (c *chatScreen) openChatPalette() {
	c.showShortcuts = false
	c.palette = &chatPalette{chat: c, levels: []*chatPaletteLevel{&chatActions}}
}

func (m *model) updateChatPalette(key tea.KeyPressMsg) tea.Cmd {
	c := m.chat
	if c.palette == nil && isMenuKey(key) {
		c.openChatPalette()
		return nil
	}
	if c.palette != nil && c.palette.custom != nil {
		return m.updateCustomModel(key)
	}
	return m.updatePalette(key, &c.palette)
}

func (m *model) updatePalette(key tea.KeyPressMsg, palette **chatPalette) tea.Cmd {
	p := *palette
	if p == nil || p.archiving || (p.share != nil && p.share.saving) {
		return nil
	}
	pressed := key.String()
	if isMenuKey(key) || isCloseMenuKey(pressed) {
		*palette = nil
		return nil
	}
	if p.toolPrefix != "" {
		if key.IsRepeat {
			return nil
		}
		prefix := p.toolPrefix
		p.toolPrefix = ""
		for _, item := range p.items() {
			if item.hotkey == prefix+strings.ToLower(pressed) {
				return m.selectPaletteAction(palette, item)
			}
		}
		return nil
	}
	if pressed == "esc" {
		switch {
		case p.searching:
			p.searching = false
		case p.level().modelGroup != "":
			p.backFromModelGroup()
		case len(p.levels) > 1:
			p.levels = p.levels[:len(p.levels)-1]
			p.resetSelection()
		default:
			*palette = nil
		}
		return nil
	}
	if p.level() == &chatArchiveConfirmation {
		submit, yes := menuConfirmationKey(pressed, &p.index)
		if submit {
			if yes {
				return archiveChat(m)
			}
			*palette = nil
		}
		return nil
	}

	if p.level() == &chatShareConfirmation {
		submit, yes := menuConfirmationKey(pressed, &p.index)
		if submit && yes {
			return m.setChatShare(p, true)
		}
		if submit {
			p.levels = p.levels[:len(p.levels)-1]
			p.resetSelection()
		}
		return nil
	}

	if p.searching {
		switch pressed {
		case "backspace":
			_, n := utf8.DecodeLastRuneInString(p.query)
			p.setQuery(p.query[:len(p.query)-n])
			return nil
		case "up", "down", "enter", "right":
		default:
			if key.Text != "" {
				p.setQuery(p.query + plain(key.Text))
			}
			return nil
		}
	} else if pressed == "/" {
		p.searching = true
		return nil
	}

	items := p.items()
	if len(items) == 0 {
		return nil
	}
	p.index = min(p.index, len(items)-1)
	if moveMenuSelection(pressed, &p.index, len(items)) {
		for tries := 1; tries < len(items) && items[p.index].isDisabled(p.chat); tries++ {
			moveMenuSelection(pressed, &p.index, len(items))
		}
		return nil
	}
	if submenu := items[p.index].submenu; submenu != nil && submenu.modelGroup != "" &&
		(pressed == "l" || pressed == "right") {
		p.modelGroupQuery = p.query
		p.levels = append(p.levels, submenu)
		p.resetSelection()
		return nil
	}
	switch pressed {
	case "enter":
		if key.IsRepeat && (p.level() == &chatToolActions || p.level() == &chatSkillActions || p.level() == &chatExtrasActions) {
			return nil
		}
		return m.selectPaletteAction(palette, items[p.index])
	default:
		if p.level() == &chatToolActions {
			if key.IsRepeat {
				return nil
			}
			if pressed == "w" || pressed == "c" {
				for _, item := range items {
					if strings.HasPrefix(item.hotkey, pressed) && !item.isDisabled(p.chat) {
						p.toolPrefix = pressed
						break
					}
				}
				return nil
			}
		}
		if p.level() == &chatExtrasActions && key.IsRepeat {
			return nil
		}
		for _, item := range items {
			shifted := item.hotkey != strings.ToLower(item.hotkey) && strings.EqualFold(key.Keystroke(), "shift+"+item.hotkey)
			if pressed == item.hotkey || shifted || (item.submenu == &chatSkillActions && pressed == "s") {
				return m.selectPaletteAction(palette, item)
			}
		}
	}
	return nil
}

func (item chatAction) isDisabled(c *chatScreen) bool {
	return item.disabled != nil && item.disabled(c)
}

func (m *model) selectPaletteAction(palette **chatPalette, item chatAction) tea.Cmd {
	p := *palette
	if item.isDisabled(p.chat) {
		return nil
	}
	submenu := item.submenu
	if submenu != nil && submenu.modelGroup == "" {
		p.levels = append(p.levels, submenu)
		p.resetSelection()
		if submenu == &chatModelsActions {
			return m.loadChatModels(p)
		}
		if submenu == &chatExportActions {
			return m.fetchChatShare(p)
		}
		return nil
	}
	if item.run != nil {
		return item.run(m)
	}
	*palette = nil
	return nil
}

func startChatFromMenu(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	// Return to chat so startup progress and connection notices are visible.
	c.blurSidebar()
	return c.sendChatInput("enter", "/start", true)
}

func renameChat(m *model) tea.Cmd {
	m.chat.palette = nil
	m.openRenameDialog(m.chat.huddle)
	if m.chat.huddle.Lifecycle == "created" {
		return nil
	}
	return m.loadRenamePreview()
}

type chatArchived struct{ huddleArchived }

func archiveChat(m *model) tea.Cmd {
	m.chat.palette.archiving = true
	uid := m.chat.huddle.UID
	return func() tea.Msg { return chatArchived{m.postArchive(uid)} }
}

type stashedDraft struct {
	text   string
	cursor int
}

func stashDraft(m *model) tea.Cmd {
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
		c.notice = "Draft stashed · Ctrl+, then n r to restore"
	}
	return nil
}

func restoreDraft(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	switch {
	case c.stash.text == "":
		c.notice = "No stashed draft"
	case c.draft != "":
		c.notice = "Empty the composer before restoring the stash"
	case c.pending != nil && c.pending.matchesDraft(c.stash.text):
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
	return m.chat.palette.render(s, m.height, "Actions", chat)
}

func (p *chatPalette) render(s *screen, height int, title, background string) string {
	if p.archiving {
		return (menuView{title: title, status: "Archiving…"}).render(s, height, background)
	}
	v := menuView{title: title, selected: p.index, section: p.level().section}
	if p.level() == &chatArchiveConfirmation {
		v.confirmation = []string{"Archive this huddle?"}
		return v.render(s, height, background)
	}
	if p.share != nil && p.share.saving {
		return (menuView{title: title, section: "Export", status: "Updating share…"}).render(s, height, background)
	}
	if p.level() == &chatShareConfirmation {
		v.confirmation = []string{"Anyone with the link can see new turns.", "Prompts and tool data may hold secrets."}
		return v.render(s, height, background)
	}
	items := p.items()
	if p.level() == &chatToolActions {
		v.extraHint = "Enter Toggle · / Search"
		if p.toolPrefix == "c" {
			v.extraHint = "c j JavaScript · c p Python · Esc Cancel"
		} else if p.toolPrefix != "" {
			v.extraHint = p.toolPrefix + "… · Esc Cancel"
		} else if len(p.chat.stagedTools) > 0 {
			v.extraHint = "Applies on next send"
		} else if !p.chat.toolChangesOnSend {
			v.extraHint = "Update server to stage tools"
		}
	}
	if p.level() == &chatSkillActions {
		v.extraHint = "Enter Toggle · / Search"
		switch {
		case p.chat.skillMenu == nil:
			if p.chat.huddle.Config != nil && p.chat.huddle.Config.Mode != "normal" {
				v.status = "Skills require normal mode"
			} else {
				v.status = "No skill catalog reported by the server"
			}
		case p.chat.skillMenu.Unavailable:
			v.status = "Skill catalog unavailable"
		case !p.chat.skillReadEnabled():
			v.extraHint = "Enable read to change skills"
		case len(p.chat.stagedSkills) > 0:
			v.extraHint = "Applies on next send"
		case len(p.chat.skillMenu.Names) == 0:
			v.extraHint = "No skills found"
		}
	}
	if p.level() == &chatExtrasActions {
		v.extraHint = "Applies on next direct send"
		if p.chat.serverSpanish == nil {
			v.extraHint = "Connect to an updated server"
		}
	}
	for i, item := range items {
		if i == p.index && item.submenu != nil && item.submenu.modelGroup != "" {
			v.extraHint = "l/→ Variants · / Search"
		}
		v.items = append(v.items, menuItem{
			label: item.label, hotkey: item.hotkey, group: item.group, italic: item.italic,
			toggle: item.toggle, toggleChange: item.toggleChange,
			opensMenu: item.submenu != nil,
			disabled:  item.isDisabled(p.chat),
		})
	}
	if p.searching || p.query != "" {
		v.search = &menuSearch{query: p.query, editing: p.searching}
		v.showHints = p.toolPrefix != ""
	} else {
		v.showHints = true
		if v.extraHint == "" {
			v.extraHint = "/ Search"
		}
	}
	return v.render(s, height, background)
}
