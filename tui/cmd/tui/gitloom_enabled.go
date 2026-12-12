//go:build feat.gitloom

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/dector/git-loom/pkg/gitloom"
	"github.com/dector/git-loom/pkg/vcp"
	"github.com/dector/pwk/api"
)

const gitloomEnabled = true

func init() {
	chatGoActions.items = append(chatGoActions.items, chatAction{
		label: gitloomLabel, hotkey: gitloomHotkey, run: openGitloom,
		available: func(c *chatScreen) bool { return c.huddle.CWD != "" },
	})
}

func gitloomBootID() string {
	if os.Getenv("PWK_NO_BOOT_ID") == "1" {
		return ""
	}
	id, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(id))
}

func openGitloom(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	m.newGitloomView(c, c.huddle)
	// A boot ID match is a locality hint, not proof of a shared worktree.
	return m.finishGitloomOpen(c.conn != nil && c.conn.SameBoot())
}

func (m *model) openHistoryGitloom(h huddle) tea.Cmd {
	v := m.newGitloomView(nil, h)
	bootID, client := gitloomBootID(), m.client
	if bootID == "" || client == nil {
		return m.finishGitloomOpen(false)
	}
	return v.scope(func() tea.Msg {
		ctx, cancel := context.WithTimeout(v.ctx, 2*time.Second)
		defer cancel()
		results, err := client.CheckCapabilities(ctx, []string{pwkapi.CapabilitySameBoot}, bootID)
		return gitloomSameBootChecked(err == nil && results[pwkapi.CapabilitySameBoot])
	})
}

func (m *model) newGitloomView(owner *chatScreen, h huddle) *gitloomView {
	ctx, cancel := context.WithCancel(context.Background())
	m.gitloom = &gitloomView{owner: owner, uid: h.UID, cwd: h.CWD, ctx: ctx, cancel: cancel}
	return m.gitloom
}

func (m *model) finishGitloomOpen(sameBoot bool) tea.Cmd {
	v := m.gitloom
	cwd := v.cwd
	fail := func(err error) tea.Cmd {
		m.closeGitloom()
		notice := "Open Git Loom: " + err.Error()
		if c := v.owner; c != nil {
			c.blurSidebar()
			c.notice = notice
		} else {
			m.gitloomNotice = notice
		}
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

	child, err := gitloom.NewWithContext(v.ctx, vcp.Git{
		Backend: vcp.Local{
			Path:     cwd,
			ReadOnly: !sameBoot,
			Operations: &vcp.GitOperations{
				Stage:  true,
				Commit: true,
				Stash:  true,
				Push:   true,
				Pull:   true,
			},
		},
	})
	if err != nil {
		return fail(err)
	}
	v.child = child
	v.closeRequested = func(msg tea.Msg) bool {
		_, ok := msg.(gitloom.CloseRequestedMsg)
		return ok
	}
	initCmd := v.scope(child.Init())
	return tea.Batch(initCmd, v.update(tea.WindowSizeMsg{Width: m.width, Height: m.height}))
}
