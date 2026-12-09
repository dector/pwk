//go:build feat.gitloom

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/git-loom/pkg/gitloom"
	"github.com/dector/git-loom/pkg/vcp"
)

func init() {
	const group = "TOOLS"
	firstTool := slices.IndexFunc(chatActions.items, func(action chatAction) bool {
		return action.group == group
	})
	if firstTool < 0 {
		firstTool = len(chatActions.items)
	}
	chatActions.items = slices.Insert(chatActions.items, firstTool, chatAction{
		label: "Go", hotkey: "g", group: group,
		available: func(c *chatScreen) bool { return c.huddle.CWD != "" },
		submenu: &chatPaletteLevel{section: "Go", items: []chatAction{
			{label: "Git Loom", hotkey: "g", run: openGitloom},
		}},
	})
}

func openGitloom(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	cwd := c.huddle.CWD
	fail := func(err error) tea.Cmd {
		c.blurSidebar()
		c.notice = "Open Git Loom: " + err.Error()
		return nil
	}
	if !filepath.IsAbs(cwd) {
		return fail(errors.New("huddle working directory is not an absolute path"))
	}
	// go-git searches parent directories, even if the requested path is missing.
	info, err := os.Stat(cwd)
	if err != nil {
		return fail(err)
	}
	if !info.IsDir() {
		return fail(errors.New("huddle working directory is not a directory"))
	}
	dir, err := os.Open(cwd)
	if err != nil {
		return fail(err)
	}
	dir.Close()

	ctx, cancel := context.WithCancel(context.Background())
	child, err := gitloom.NewWithContext(ctx, vcp.Git{
		Backend: vcp.Local{Path: cwd, ReadOnly: true},
	})
	if err != nil {
		cancel()
		return fail(err)
	}
	v := &gitloomView{
		child: child, owner: c, uid: c.huddle.UID, cwd: cwd, ctx: ctx, cancel: cancel,
		closeRequested: func(msg tea.Msg) bool {
			_, ok := msg.(gitloom.CloseRequestedMsg)
			return ok
		},
	}
	m.gitloom = v
	initCmd := v.scope(child.Init())
	return tea.Batch(initCmd, v.update(tea.WindowSizeMsg{Width: m.width, Height: m.height}))
}
