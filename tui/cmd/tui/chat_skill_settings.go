package main

import (
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

var chatSkillActions = chatPaletteLevel{section: "Skills", itemsForChat: chatSkillItems}

func chatSkillItems(c *chatScreen) []chatAction {
	if c == nil || c.huddle.Config == nil || c.skillMenu == nil || c.skillMenu.Unavailable {
		return nil
	}
	path := c.skillMenu.Path
	state, change := toolSwitch(c.skillEnabled(path), c.stagedSkills, path)
	items := []chatAction{{
		label: "[" + plain(path) + "]", toggle: state, toggleChange: change,
		run: stageChatSkill(path), disabled: cannotStageChatSkill,
	}}
	inactive := state == menuToggleOff
	for _, name := range c.skillMenu.Names {
		state, change := toolSwitch(c.skillEnabled(name), c.stagedSkills, name)
		items = append(items, chatAction{
			label: "  " + plain(name), toggle: state, toggleChange: change,
			run: stageChatSkill(name), disabled: func(c *chatScreen) bool { return inactive || cannotStageChatSkill(c) },
		})
	}
	return items
}

func (c *chatScreen) skillEnabled(key string) bool {
	selection := c.huddle.Config.SkillSelection
	if selection == nil {
		return true
	}
	if key == c.skillMenu.Path {
		return !selection.PathDisabled
	}
	return !slices.Contains(selection.Disabled, key)
}

func (c *chatScreen) skillReadEnabled() bool {
	if desired, staged := c.stagedTools["read"]; staged {
		return desired
	}
	return c.huddle.Config != nil && slices.Contains(c.huddle.Config.Tools, "read")
}

func cannotStageChatSkill(c *chatScreen) bool {
	return !c.skillReadEnabled() || c.pending != nil && len(c.pending.SkillChanges) != 0
}

func stageChatSkill(key string) func(*model) tea.Cmd {
	return func(m *model) tea.Cmd {
		c := m.chat
		if _, staged := c.stagedSkills[key]; staged {
			delete(c.stagedSkills, key)
		} else {
			if c.stagedSkills == nil {
				c.stagedSkills = make(map[string]bool)
			}
			c.stagedSkills[key] = !c.skillEnabled(key)
		}
		return nil
	}
}

func (c *chatScreen) pruneStagedSkills() {
	if c.huddle.Config == nil || c.skillMenu == nil || c.skillMenu.Unavailable || c.pending != nil && len(c.pending.SkillChanges) != 0 {
		return
	}
	for key, desired := range c.stagedSkills {
		if (key != c.skillMenu.Path && !slices.Contains(c.skillMenu.Names, key)) || desired == c.skillEnabled(key) {
			delete(c.stagedSkills, key)
		}
	}
}

func (c *chatScreen) stagedSettingsBadge() string {
	var badges []string
	if badge := c.stagedToolBadge(); badge != "" {
		badges = append(badges, badge)
	}
	if len(c.stagedSkills) > 0 && c.huddle.Config != nil && c.huddle.Config.Mode == "normal" {
		badges = append(badges, "Skills pending")
	}
	return strings.Join(badges, " · ")
}
