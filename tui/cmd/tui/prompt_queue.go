package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const queuePreviewRows = 10

type queuePreview struct {
	ID, Preview string
	Version     int
}

type queueItem struct {
	Content string
	Version int
}

type queueView struct {
	offset, selection int
	previews          []queuePreview
	err               error
	notice            string
	request           *queueRequest
	edit              *queueEdit
}

type queueEdit struct {
	id               string
	number, version  int
	saved            string
	input            *chatScreen
	request          *queueRequest
	err              error
	discard, confirm bool
}

func (e *queueEdit) dirty() bool { return e.input != nil && e.saved != e.input.draft }

func (e *queueEdit) stop() {
	if e != nil && e.request != nil {
		e.request.cancel()
		e.request = nil
	}
}

type queueRequest struct {
	cancel     context.CancelFunc
	selectedID string
}

type queueLoaded[T any] struct {
	request *queueRequest
	value   T
	err     error
}

func (q *queueView) stop() {
	if q != nil && q.request != nil {
		q.request.cancel()
		q.request = nil
	}
}

func (q *queueView) selected() (queuePreview, bool) {
	i := q.selection - q.offset
	if i < 0 || i >= len(q.previews) {
		return queuePreview{}, false
	}
	item := q.previews[i]
	return item, item.ID != "" && item.Version > 0
}

func (c *chatScreen) closeQueue() {
	if q := c.queueView; q != nil {
		q.stop()
		q.edit.stop()
		c.queueView = nil
	}
}

func openQueue(m *model) tea.Cmd {
	c := m.chat
	c.palette = nil
	if m.width < sidebarMinimumWidth {
		c.blurSidebar() // The narrow sidebar replaces the chat instead of sitting beside it.
	}
	c.timeline = false
	if c.queueView == nil {
		c.queueView = &queueView{}
	}
	return m.loadQueuePreviews()
}

func (m model) scrollQueue(delta int) tea.Cmd {
	c := m.chat
	q := c.queueView
	if q.edit != nil {
		if input := q.edit.input; delta != 0 && !q.edit.discard && input != nil {
			_, v := m.chatLayout()
			input.composerTop = clamp(v.top+delta, 0, max(0, len(v.lines)-v.rows))
			input.composerManualScroll = true
		}
		return nil
	}
	if delta != 0 {
		q.notice = ""
	}
	q.selection = clamp(q.selection+delta, 0, max(0, c.queue.Count-1))
	if delta != 0 && q.request != nil {
		item, _ := q.selected()
		q.request.selectedID = item.ID
	}
	if !m.fitQueuePage() {
		return nil
	}
	return m.loadQueuePreviews()
}

func (m model) fitQueuePage() bool {
	c := m.chat
	q := c.queueView
	_, composer := m.chatLayout()
	q.selection = clamp(q.selection, 0, max(0, c.queue.Count-1))
	offset := min(q.offset, max(0, c.queue.Count-composer.rows))
	offset = clamp(offset, max(0, q.selection-composer.rows+1), q.selection)
	if offset == q.offset {
		return false
	}
	q.offset, q.previews = offset, nil
	return true
}

func (m model) loadQueuePreviews() tea.Cmd {
	c := m.chat
	q := c.queueView
	if q == nil || q.edit != nil {
		return nil
	}
	q.stop()
	q.err = nil
	item, _ := q.selected()
	m.fitQueuePage()
	if c.huddle.Lifecycle != "started" || c.queue.Count == 0 {
		q.previews = nil
		return nil
	}
	if !c.ready || c.ctx == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	q.request = &queueRequest{cancel: cancel, selectedID: item.ID}
	return fetchQueue[[]queuePreview](m, ctx, q.request, "?offset="+strconv.Itoa(q.offset), 64<<10)
}

func fetchQueue[T any](m model, ctx context.Context, request *queueRequest, path string, limit int64) tea.Cmd {
	endpoint := strings.TrimRight(m.serverURL, "/") + "/huddles/" + url.PathEscape(m.chat.huddle.UID) + "/queue" + path
	client := m.client
	return func() tea.Msg {
		defer request.cancel()
		msg := queueLoaded[T]{request: request}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			msg.err = err
			return msg
		}
		res, err := client.Do(req)
		if err != nil {
			msg.err = err
			return msg
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			msg.err = fmt.Errorf("server returned %s", res.Status)
			return msg
		}
		msg.err = json.NewDecoder(io.LimitReader(res.Body, limit)).Decode(&msg.value)
		return msg
	}
}

func (m model) openQueuedPrompt() tea.Cmd {
	c := m.chat
	q := c.queueView
	if item, ok := q.selected(); ok && c.ready && c.ctx != nil {
		q.stop()
		q.notice = ""
		ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
		edit := &queueEdit{id: item.ID, number: q.selection + 1, request: &queueRequest{cancel: cancel}}
		q.edit = edit
		return fetchQueue[queueItem](m, ctx, edit.request, "/"+url.PathEscape(item.ID), 128<<10)
	}
	return nil
}

func (c *chatScreen) queueCommand(cmd command, notice string) tea.Cmd {
	q := c.queueView
	if !c.ready || c.conn == nil {
		q.notice = "Not connected; Ctrl+R reconnect"
		return nil
	}
	if c.writing || c.pending != nil {
		q.notice = "Wait for the current request or Ctrl+T to retry"
		return nil
	}
	cmd.RequestID, cmd.keepDraft = newRequestID(), true
	if encoded, err := json.Marshal(cmd); err != nil || len(encoded) > 64<<10 {
		q.notice = "Prompt exceeds the 64 KiB request limit"
		return nil
	}
	c.pending, q.notice = &cmd, notice
	return writeSocket(c, cmd)
}

func (m model) sendQueuedPrompt() tea.Cmd {
	c := m.chat
	if item, ok := c.queueView.selected(); ok {
		return c.queueCommand(command{Type: "send_queued", QueueItemID: item.ID, QueueVersion: item.Version}, "Sending queued prompt…")
	}
	return nil
}

func (c *chatScreen) recallingQueuedPrompt() bool {
	return c.pending != nil && c.pending.Type == "recall_queued"
}

func (c *chatScreen) recallQueuedPrompt(e *queueEdit) tea.Cmd {
	switch {
	case c.draft != "":
		c.queueView.notice = "Empty the chat input before moving a queued prompt"
	case e.input != nil && strings.TrimSpace(e.input.draft) != "":
		return c.queueCommand(command{
			Type: "recall_queued", QueueItemID: e.id, QueueVersion: e.version, recalledDraft: e.input.draft,
		}, "Moving prompt to input…")
	case e.input != nil:
		c.queueView.notice = "The queued prompt is empty"
	}
	return nil
}

func (m model) updateQueueEditor(key tea.KeyPressMsg) tea.Cmd {
	c := m.chat
	q, pressed := c.queueView, key.Keystroke()
	e := q.edit
	closeEditor := func() tea.Cmd {
		e.stop()
		q.edit, q.notice = nil, ""
		return m.loadQueuePreviews()
	}
	if e.discard {
		switch strings.ToLower(pressed) {
		case "esc":
			e.discard = false
		case "h", "left":
			e.confirm = true
		case "l", "right":
			e.confirm = false
		case "y":
			if !key.IsRepeat {
				return closeEditor()
			}
		case "enter":
			if !key.IsRepeat {
				if e.confirm {
					return closeEditor()
				}
				e.discard = false
			}
		}
		return nil
	}
	// Keep both inputs unchanged until the queue removal is acknowledged.
	if c.recallingQueuedPrompt() && pressed != "ctrl+t" {
		return nil
	}
	switch pressed {
	case "ctrl+enter":
		if !key.IsRepeat {
			return c.recallQueuedPrompt(e)
		}
	case "esc":
		if key.IsRepeat {
			return nil
		}
		if !e.dirty() {
			return closeEditor()
		}
		e.discard, e.confirm = true, false
	case "ctrl+s":
		if !key.IsRepeat && e.dirty() {
			if text := strings.TrimSpace(e.input.draft); text == "" || strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!") {
				q.notice = "Only plain prompts can be queued"
				return nil
			}
			return c.queueCommand(command{Type: "edit_queued", Content: e.input.draft, QueueItemID: e.id, QueueVersion: e.version}, "Saving queued prompt…")
		}
	case "ctrl+t":
		q.notice = ""
		return c.sendChatInput("ctrl+t", "", true)
	default:
		if e.input != nil {
			if pressed == "enter" {
				e.input.insert("\n")
			} else {
				e.input.editDraftKey(key)
			}
		}
	}
	return nil
}

func (c *chatScreen) renderQueue(s *screen, v composerViewport) *tea.Cursor {
	q := c.queueView
	if e := q.edit; e != nil && e.input != nil {
		return s.composer(v, nil, composerLabelColor, false, nil, "", false, false)
	}
	for row := range v.rows {
		var line string
		switch {
		case q.edit != nil:
			if row == 0 {
				if q.edit.err != nil {
					line = s.failure(fmt.Errorf("load prompt: %w", q.edit.err))
				} else {
					line = s.muted("Loading queued prompt…")
				}
			}
		case row == 0 && q.err != nil:
			line = s.failure(fmt.Errorf("load queue: %w", q.err))
		case row < len(q.previews):
			index := q.offset + row
			label := strconv.Itoa(index+1) + ". " + strings.Join(strings.Fields(plain(q.previews[row].Preview)), " ")
			if index == q.selection {
				line = s.paint("› "+label, ansi.AttrReverse)
			} else {
				line = "  " + label
			}
		case row == 0 && q.request != nil:
			line = s.muted("Loading queue…")
		case row == 0 && c.ready:
			line = s.muted("Queue is empty · Esc to close")
		case row == 0:
			line = s.muted("Connect to view queue · Esc to close")
		}
		s.line(line)
	}
	return nil
}

func (m model) renderQueueDiscard(s *screen, chat string) string {
	e := m.chat.queueView.edit
	button := func(label string, selected bool) string {
		if selected {
			return s.paint("["+label+"]", ansi.AttrReverse)
		}
		return " " + label + " "
	}
	width := min(s.width, 30)
	row := func(text string) string {
		text = ansi.Truncate(text, width, "…")
		padding := width - ansi.StringWidth(text)
		return strings.Repeat(" ", padding/2) + text + strings.Repeat(" ", padding-padding/2)
	}
	lines := []string{
		row("Unsaved changes will"), row("be discarded."), row(""),
		row(button("Confirm Y", e.confirm) + "    " + button("Cancel Esc", !e.confirm)),
	}
	popup := lipgloss.NewLayer(strings.Join(lines, "\n")).X((s.width - width) / 2).Y(max(0, (m.height-len(lines))/2)).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(chat), popup).Render()
}
