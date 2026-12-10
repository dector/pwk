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
)

const queuePreviewRows = 10

type queueView struct {
	offset   int
	previews []string
	err      error
	request  *queueRequest
}

type queueRequest struct{ cancel context.CancelFunc }

type queuePreviewsLoaded struct {
	request  *queueRequest
	previews []string
	err      error
}

func (q *queueView) stop() {
	if q != nil && q.request != nil {
		q.request.cancel()
		q.request = nil
	}
}

func (c *chatScreen) closeQueue() {
	c.queueView.stop()
	c.queueView = nil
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
	_, composer := m.chatLayout()
	offset := clamp(q.offset+delta, 0, max(0, c.queue.Count-composer.rows))
	if offset == q.offset {
		return nil
	}
	q.offset, q.previews = offset, nil
	return m.loadQueuePreviews()
}

func (m model) loadQueuePreviews() tea.Cmd {
	c := m.chat
	q := c.queueView
	if q == nil {
		return nil
	}
	q.stop()
	q.err = nil
	_, composer := m.chatLayout()
	if offset := min(q.offset, max(0, c.queue.Count-composer.rows)); offset != q.offset {
		q.offset, q.previews = offset, nil
	}
	if c.huddle.Lifecycle != "started" || c.queue.Count == 0 {
		q.previews = nil
		return nil
	}
	if !c.ready || c.ctx == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	request := &queueRequest{cancel}
	q.request = request
	endpoint := strings.TrimRight(m.serverURL, "/") + "/huddles/" + url.PathEscape(c.huddle.UID) + "/queue?offset=" + strconv.Itoa(q.offset)
	return func() tea.Msg {
		defer cancel()
		msg := queuePreviewsLoaded{request: request}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			msg.err = err
			return msg
		}
		res, err := m.client.Do(req)
		if err != nil {
			msg.err = err
			return msg
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			msg.err = fmt.Errorf("server returned %s", res.Status)
			return msg
		}
		msg.err = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&msg.previews)
		return msg
	}
}

func (c *chatScreen) renderQueue(s *screen, rows int) {
	q := c.queueView
	for row := range rows {
		var line string
		switch {
		case row == 0 && q.err != nil:
			line = s.failure(fmt.Errorf("load queue: %w", q.err))
		case row < len(q.previews):
			line = s.muted(strconv.Itoa(q.offset+row+1)+". ") + strings.Join(strings.Fields(plain(q.previews[row])), " ")
		case row == 0 && q.request != nil:
			line = s.muted("Loading queue…")
		case row == 0 && c.ready:
			line = s.muted("Queue is empty · Esc to close")
		case row == 0:
			line = s.muted("Connect to view queue · Esc to close")
		}
		s.line(line)
	}
}
