package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

var chatToolActions = chatPaletteLevel{section: "Tools", itemsForChat: chatToolItems}

const (
	codemodeJS = "codemode_js"
	codemodePy = "codemode_py"
)

var chatToolHotkeys = map[string]string{
	codemodeJS:   "cj",
	codemodePy:   "cp",
	"web_fetch":  "wf",
	"web_search": "ws",
	"worker":     "W",
}

func chatToolItems(c *chatScreen) []chatAction {
	if c == nil || c.huddle.Config == nil {
		return nil
	}
	enabled := c.huddle.Config.Tools
	if c.isUFO() {
		items := make([]chatAction, 0, len(enabled))
		for _, name := range enabled {
			items = append(items, chatAction{label: plain(name) + " (read-only)", toggle: menuToggleOn, disabled: readOnlyChatTool})
		}
		return items
	}
	items := []chatAction{{label: "Skills", hotkey: "S", submenu: &chatSkillActions}}
	seen := make(map[string]bool)
	for _, command := range c.commands {
		usage, ok := strings.CutPrefix(command.Command, "/tool ")
		if !ok {
			continue
		}
		// Use the server's advertised /tool choices instead of duplicating its list.
		choices := slashUsageChoices(usage)
		for _, choice := range choices {
			name, add := strings.CutPrefix(choice, "+")
			if !add || name == "" || seen[name] || !slices.Contains(choices, "-"+name) {
				continue
			}
			seen[name] = true
			active := slices.Contains(enabled, name)
			state, change := toolSwitch(active, c.stagedTools, name)
			label := plain(name)
			if name == codemodePy {
				label += " (not sandboxed)"
			}
			items = append(items, chatAction{
				label: label, hotkey: chatToolHotkeys[name], toggle: state, toggleChange: change,
				run: stageChatTool(name), disabled: cannotStageChatTool,
			})
		}
	}
	if seen[codemodeJS] && seen[codemodePy] {
		items = append(items, chatAction{label: "Toggle both code modes", hotkey: "C", run: stageBothCodemodes, disabled: cannotStageChatTool})
	}
	for _, name := range enabled {
		if !seen[name] {
			seen[name] = true
			items = append(items, chatAction{label: plain(name) + " (read-only)", toggle: menuToggleOn, disabled: readOnlyChatTool})
		}
	}
	return append(items, chatAction{label: "Extras", hotkey: "X", submenu: &chatExtrasActions})
}

func readOnlyChatTool(*chatScreen) bool { return true }

func toolSwitch(active bool, staged map[string]bool, name string) (menuToggle, string) {
	change := ""
	if desired, ok := staged[name]; ok && desired != active {
		active = desired
		change = "+"
		if !desired {
			change = "−"
		}
	}
	if active {
		return menuToggleOn, change
	}
	return menuToggleOff, change
}

func cannotStageChatTool(c *chatScreen) bool {
	return !c.toolChangesOnSend || c.pending != nil && len(c.pending.ToolChanges) != 0
}

func stageChatTool(name string) func(*model) tea.Cmd {
	return func(m *model) tea.Cmd {
		c := m.chat
		if _, staged := c.stagedTools[name]; staged {
			delete(c.stagedTools, name)
		} else {
			if c.stagedTools == nil {
				c.stagedTools = make(map[string]bool)
			}
			c.stagedTools[name] = !slices.Contains(c.huddle.Config.Tools, name)
		}
		return nil
	}
}

func stageBothCodemodes(m *model) tea.Cmd {
	c := m.chat
	enabled := c.huddle.Config.Tools
	js, _ := toolSwitch(slices.Contains(enabled, codemodeJS), c.stagedTools, codemodeJS)
	py, _ := toolSwitch(slices.Contains(enabled, codemodePy), c.stagedTools, codemodePy)
	want := js == menuToggleOff && py == menuToggleOff
	for _, name := range [...]string{codemodeJS, codemodePy} {
		if slices.Contains(enabled, name) == want {
			delete(c.stagedTools, name)
		} else {
			if c.stagedTools == nil {
				c.stagedTools = make(map[string]bool)
			}
			c.stagedTools[name] = want
		}
	}
	return nil
}

func (c *chatScreen) pruneStagedTools() {
	if c.huddle.Config == nil || c.pending != nil && len(c.pending.ToolChanges) != 0 {
		return
	}
	for name, desired := range c.stagedTools {
		if desired == slices.Contains(c.huddle.Config.Tools, name) {
			delete(c.stagedTools, name)
		}
	}
}

func stagedSwitchDiff(staged map[string]bool) []string {
	var changes []string
	for name, enabled := range staged {
		sign := "-"
		if enabled {
			sign = "+"
		}
		changes = append(changes, sign+name)
	}
	slices.Sort(changes)
	return changes
}

func (c *chatScreen) stagedToolBadge() string {
	if len(c.stagedTools) == 0 {
		return ""
	}
	added := 0
	for _, enabled := range c.stagedTools {
		if enabled {
			added++
		}
	}
	return fmt.Sprintf("Tools +%d −%d", added, len(c.stagedTools)-added)
}
