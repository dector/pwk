package main

import (
	"iter"

	tea "charm.land/bubbletea/v2"

	"pwk/tui/internal/fantail"
)

func (c *chatScreen) fantailWaitingToHatch() bool {
	// The lifecycle update can arrive before the acknowledgment of the start request.
	return c.fantailHatch == fantail.Unhatched && (c.huddle.Lifecycle == "created" ||
		c.pending != nil && c.pending.startsHuddle)
}

func (m model) fantailFits(composer composerViewport) bool {
	c := m.chat
	return c.composerSize != composerMax && composer.boxed && composer.y >= fantail.Rows && m.width >= sidebarMinimumWidth &&
		!c.showInfo && !c.showHelp && !c.showTools
}

func (m model) perchFantail(content string, composer composerViewport, sidebarVisible bool) string {
	top := composer.y - fantail.Rows
	return m.fantail.Perch(content, m.width, top, m.fantailLeft(sidebarVisible), m.fantailViewState())
}

func (m model) fantailLeft(sidebarVisible bool) int {
	if !sidebarVisible {
		return m.width - fantail.Width
	}
	width := m.sidebarWidth()
	return m.width - width + 2*width/3 - fantail.Width/2
}

func (m model) fantailViewState() fantail.ViewState {
	return fantail.ViewState{
		Hatch:          m.chat.fantailHatch,
		WaitingToHatch: m.chat.fantailWaitingToHatch(),
		Busy:           m.chat.composerBusy(),
		Blurred:        m.terminalBlurred,
	}
}

func (m *model) syncFantail(previousChat *chatScreen, wasBusy bool) tea.Cmd {
	c := m.chat
	if !m.fantailEnabled || c == nil {
		m.fantail.Reset()
		return nil
	}
	hatch, cmd := m.fantail.Sync(fantail.Update{
		ViewState:   m.fantailViewState(),
		ChatChanged: c != previousChat,
		WasBusy:     wasBusy,
		Revision:    c.revision,
		Tools:       fantailTools(c.state, true),
		CanPerch: func() bool {
			room, composer := m.chatLayout()
			_, perch := m.chatSidebarFooter(room, composer, m.sidebarVisible(room))
			return perch
		},
	})
	c.fantailHatch = hatch
	return cmd
}

func fantailTools(state chatState, newestFirst bool) iter.Seq[fantail.ToolCall] {
	return func(yield func(fantail.ToolCall) bool) {
		for i := range state.Messages {
			message := i
			if newestFirst {
				message = len(state.Messages) - 1 - i
			}
			for _, call := range state.Messages[message].ToolCalls {
				if !yield(fantail.ToolCall{ID: call.ID, Name: call.Name, Status: call.Status, Arguments: call.Arguments}) {
					return
				}
			}
		}
	}
}
