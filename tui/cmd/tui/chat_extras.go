package main

import tea "charm.land/bubbletea/v2"

var chatExtrasActions = chatPaletteLevel{section: "Tools / Extras", itemsForChat: func(c *chatScreen) []chatAction {
	state := menuToggleOn
	if c.spanishOff {
		state = menuToggleOff
	}
	return []chatAction{{label: "Spanish", hotkey: "s", toggle: state, run: toggleSpanish}}
}}

func toggleSpanish(m *model) tea.Cmd {
	c := m.chat
	off := !c.spanishOff
	if err := saveSpanishPreference(off); err != nil {
		c.notice = "Could not save Spanish preference: " + plain(err.Error())
	} else {
		m.config.SpanishOff, c.spanishOff = off, off
		c.notice = "Spanish on"
		if off {
			c.notice = "Spanish off"
		}
	}
	c.palette = nil
	return nil
}

func (c *chatScreen) spanishOnSend() *bool {
	if c.serverSpanish == nil {
		return nil
	}
	enabled := !c.spanishOff
	// A first prompt can load new AGENTS.md instructions on the server.
	if c.huddle.Lifecycle == "created" || *c.serverSpanish != enabled {
		return &enabled
	}
	return nil
}
