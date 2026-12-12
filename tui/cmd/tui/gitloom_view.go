package main

import (
	"context"

	tea "charm.land/bubbletea/v2"
)

const (
	gitloomLabel  = "Git Loom"
	gitloomHotkey = "g"
)

func historyGitloomAvailable(h huddle) bool {
	return gitloomEnabled && h.CWD != ""
}

type gitloomView struct {
	child          tea.Model
	owner          *chatScreen
	uid, cwd       string
	ctx            context.Context
	cancel         context.CancelFunc
	closeRequested func(tea.Msg) bool
}

type gitloomResult struct {
	view *gitloomView
	msg  tea.Msg
}

type gitloomSameBootChecked bool

func (v *gitloomView) matches(m model) bool {
	if c := m.chat; c != nil {
		return c == v.owner && c.huddle.UID == v.uid && c.huddle.CWD == v.cwd
	}
	if v.owner != nil || m.form != nil || m.loading || m.err != nil || m.selected >= len(m.huddles) {
		return false
	}
	h := m.huddles[m.selected]
	return h.UID == v.uid && h.CWD == v.cwd
}

func (m *model) closeGitloom() {
	if m.gitloom != nil {
		m.gitloom.cancel()
		m.gitloom = nil
	}
}

func (v *gitloomView) update(msg tea.Msg) tea.Cmd {
	if v.child == nil {
		return nil
	}
	next, cmd := v.child.Update(msg)
	v.child = next
	return v.scope(cmd)
}

// Keep Gitloom's async replies (including close requests) tied to this view.
// Let Bubble Tea schedule batches, but scope each command inside them.
func (v *gitloomView) scope(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return func() tea.Msg {
		if v.ctx.Err() != nil {
			return nil
		}
		msg := cmd()
		if msg == nil || v.ctx.Err() != nil {
			return nil
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			scoped := make(tea.BatchMsg, len(batch))
			for i, sub := range batch {
				scoped[i] = v.scope(sub)
			}
			return scoped
		}
		return gitloomResult{view: v, msg: msg}
	}
}
