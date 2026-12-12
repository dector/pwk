package main

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
)

var chatExportActions = chatPaletteLevel{section: "Export"}
var chatShareConfirmation = chatPaletteLevel{section: "Share"}

type chatShareMenu struct {
	url    string
	loaded bool
	err    error
	saving bool
}

func (s *chatShareMenu) items() []chatAction {
	share := chatAction{hotkey: "S"}
	switch {
	case s.url != "":
		share.label = "Share [ON]"
		share.run = func(m *model) tea.Cmd { return m.setChatShare(m.chat.palette, false) }
	case s.err != nil:
		share.label = "Share (retry status)"
		share.run = func(m *model) tea.Cmd { return m.fetchChatShare(m.chat.palette) }
	case s.loaded:
		share.label = "Share"
		share.submenu = &chatShareConfirmation
	default:
		share.label = "Share (checking…)"
		share.run = noExportAction
	}
	return []chatAction{share, {label: "File", hotkey: "F", run: noExportAction}}
}

func noExportAction(*model) tea.Cmd { return nil }

type chatShareResult struct {
	share *chatShareMenu
	url   string
	err   error
}

func (m *model) fetchChatShare(p *chatPalette) tea.Cmd {
	share := &chatShareMenu{}
	p.share = share
	client, uid := m.client, p.chat.huddle.UID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		url, err := client.HuddleShareURL(ctx, uid)
		return chatShareResult{share, url, err}
	}
}

func (m *model) setChatShare(p *chatPalette, enabled bool) tea.Cmd {
	share := p.share
	share.saving = true
	client, uid := m.client, p.chat.huddle.UID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		url, err := client.SetHuddleShare(ctx, uid, enabled)
		return chatShareResult{share, url, err}
	}
}

func (m *model) finishChatShare(msg chatShareResult) tea.Cmd {
	c := m.chat
	if c == nil || c.palette == nil || c.palette.share != msg.share {
		return nil
	}
	share := msg.share
	if !share.saving {
		share.url, share.loaded, share.err = msg.url, msg.err == nil, msg.err
		if msg.err != nil {
			c.notice = "Could not check sharing: " + plain(msg.err.Error())
		}
		return nil
	}
	c.palette = nil
	switch {
	case msg.err != nil:
		c.notice = "Share update unconfirmed; reopen Export to check: " + plain(msg.err.Error())
	case msg.url != "":
		c.notice = "Sharing on · Link copied: " + msg.url
		return tea.SetClipboard(msg.url)
	default:
		c.notice = "Sharing off · Link revoked"
	}
	return nil
}
