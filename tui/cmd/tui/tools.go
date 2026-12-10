package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

type toolCall struct {
	ID                 string                     `json:"id"`
	Name               string                     `json:"name"`
	Arguments          map[string]json.RawMessage `json:"arguments"`
	ArgumentsTruncated bool                       `json:"argumentsTruncated,omitempty"`
	Status             string                     `json:"status"`
	ResultEntryID      string                     `json:"resultEntryId,omitempty"`
}

type toolResult struct {
	EntryID string `json:"entryId"`
	CallID  string `json:"callId"`
	Name    string `json:"name"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

type toolPanel struct {
	selected     string
	selectedLine int
	follow       bool
	cache        map[string]toolResult
	loading      map[string]bool
	errors       map[string]string
	expanded     map[string]bool
}

type toolResultLoaded struct {
	huddle          string
	generation      uint64
	entryID, callID string
	result          toolResult
	err             error
}

func (c *chatScreen) transcriptCalls() []toolCall {
	var calls []toolCall
	for _, message := range c.state.Messages {
		calls = append(calls, message.ToolCalls...)
	}
	return calls
}

func (c *chatScreen) selectedTool() (toolCall, bool) {
	calls := c.transcriptCalls()
	for _, call := range calls {
		if call.ID == c.tools.selected {
			return call, true
		}
	}
	if len(calls) > 0 {
		c.tools.selected = calls[len(calls)-1].ID
		return calls[len(calls)-1], true
	}
	return toolCall{}, false
}

func (c *chatScreen) moveToolSelection(down bool) {
	call, ok := c.selectedTool()
	if !ok {
		return
	}
	calls := c.transcriptCalls()
	for i := range calls {
		if calls[i].ID == call.ID {
			next := max(0, i-1)
			if down {
				next = min(len(calls)-1, i+1)
			}
			c.tools.selected = calls[next].ID
			c.tools.follow = true
			return
		}
	}
}

func toolDone(status string) bool {
	switch status {
	case "succeeded", "failed", "interrupted", "unknown":
		return true
	default:
		return false
	}
}

func (m model) expandTool() tea.Cmd {
	c := m.chat
	call, ok := c.selectedTool()
	if !ok {
		return nil
	}
	if !toolDone(call.Status) || call.ResultEntryID == "" {
		c.notice = "No completed result available for this call"
		return nil
	}
	id := call.ResultEntryID
	if c.tools.expanded == nil {
		c.tools.expanded = make(map[string]bool)
	}
	if _, cached := c.tools.cache[id]; cached {
		c.tools.expanded[id] = !c.tools.expanded[id]
		return nil
	}
	if c.tools.loading[id] {
		return nil
	}
	if c.ctx == nil || c.ctx.Err() != nil {
		c.notice = "Reconnect to fetch tool results"
		return nil
	}
	if c.tools.loading == nil {
		c.tools.loading = make(map[string]bool)
	}
	c.tools.loading[id] = true
	c.tools.expanded[id] = true
	delete(c.tools.errors, id)
	ctx, generation, uid := c.ctx, c.generation, c.huddle.UID
	client := m.client
	endpoint := strings.TrimRight(m.serverURL, "/") + "/huddles/" + url.PathEscape(uid) + "/tool-results/" + url.PathEscape(id)
	return func() tea.Msg {
		msg := toolResultLoaded{huddle: uid, generation: generation, entryID: id, callID: call.ID}
		requestCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
		if err != nil {
			msg.err = err
			return msg
		}
		response, err := client.Do(req)
		if err != nil {
			msg.err = err
			return msg
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			msg.err = fmt.Errorf("server returned %s", response.Status)
			return msg
		}
		const maxBody = 8 << 20
		body, err := io.ReadAll(io.LimitReader(response.Body, maxBody+1))
		if err != nil {
			msg.err = err
			return msg
		}
		if len(body) > maxBody {
			msg.err = fmt.Errorf("tool result exceeds 8 MiB")
			return msg
		}
		if err := json.Unmarshal(body, &msg.result); err != nil {
			msg.err = fmt.Errorf("invalid tool result: %w", err)
		} else if msg.result.EntryID != id || msg.result.CallID != call.ID {
			msg.err = fmt.Errorf("tool result identity mismatch")
		}
		return msg
	}
}

func (m model) updateToolResult(msg toolResultLoaded) (tea.Model, tea.Cmd) {
	c := m.chat
	if c == nil || c.huddle.UID != msg.huddle || c.generation != msg.generation || c.ctx == nil || c.ctx.Err() != nil || !c.tools.loading[msg.entryID] {
		return m, nil
	}
	delete(c.tools.loading, msg.entryID)
	// A new transcript snapshot may remove or replace the original call.
	valid := false
	for _, call := range c.transcriptCalls() {
		if call.ID == msg.callID && call.ResultEntryID == msg.entryID {
			valid = true
			break
		}
	}
	if !valid {
		delete(c.tools.expanded, msg.entryID)
		return m, nil
	}
	if msg.err != nil {
		if c.tools.errors == nil {
			c.tools.errors = make(map[string]string)
		}
		c.tools.errors[msg.entryID] = msg.err.Error()
	} else {
		if c.tools.cache == nil {
			c.tools.cache = make(map[string]toolResult)
		}
		c.tools.cache[msg.entryID] = msg.result
	}
	return m, nil
}
