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
	"github.com/charmbracelet/x/ansi"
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
	session         string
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
	ctx, generation, uid := c.ctx, c.generation, c.session.UID
	client := m.client
	endpoint := strings.TrimRight(m.serverURL, "/") + "/sessions/" + url.PathEscape(uid) + "/tool-results/" + url.PathEscape(id)
	return func() tea.Msg {
		msg := toolResultLoaded{session: uid, generation: generation, entryID: id, callID: call.ID}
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
	if c == nil || c.session.UID != msg.session || c.generation != msg.generation || c.ctx == nil || c.ctx.Err() != nil || !c.tools.loading[msg.entryID] {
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

// Split before sanitizing so text keeps newlines but never terminal controls.
func toolTextLines(text string, width int) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		lines = append(lines, strings.Split(ansi.Hardwrap(plain(line), max(1, width), true), "\n")...)
	}
	return lines
}

// The transcript shows a compact summary. Full arguments stay in /tools.
func (s *screen) toolSummaryLines(call toolCall, width int) []string {
	var marker string
	switch call.Status {
	case "pending", "running", "sleeping", "waiting":
		marker = "·"
	case "succeeded":
		marker = "✓"
	case "failed", "interrupted":
		marker = "✗"
	default:
		marker = "?"
	}

	label := marker + " "
	var timeout float64
	if json.Unmarshal(call.Arguments["timeout"], &timeout) == nil && timeout > 0 {
		label += "[" + strconv.FormatFloat(timeout, 'g', -1, 64) + "s] "
	}
	label += plain(call.Name)
	arg := func(key string) string {
		var value string
		if json.Unmarshal(call.Arguments[key], &value) != nil {
			return ""
		}
		return strings.TrimSpace(plain(value))
	}
	if call.Name == "read" || call.Name == "write" || call.Name == "edit" {
		if path := arg("path"); path != "" {
			label += " " + path
		}
	}
	mutedLine := func(text string) string {
		return s.muted(ansi.Truncate(text, width, "…"))
	}
	lines := []string{mutedLine(label)}
	if call.Name == "bash" {
		if command := arg("command"); command != "" {
			if width > 2 {
				command = "  " + command
			}
			lines = append(lines, mutedLine(command))
		}
	}
	return lines
}

func toolCallLines(call toolCall, width int) []string {
	status := call.Status
	if status == "" {
		status = "unknown"
	}
	lines := toolTextLines("[tool "+call.Name+" · "+status+"]", width)
	if call.ArgumentsTruncated {
		return append(lines, "[arguments omitted: snapshot size limit]")
	}
	args, err := json.MarshalIndent(call.Arguments, "", "  ")
	if err != nil {
		return append(lines, "[invalid arguments]")
	}
	if call.Arguments == nil {
		args = []byte("{}")
	}
	return append(lines, toolTextLines(string(args), width)...)
}

func (c *chatScreen) toolPanelLines(width int) []string {
	lines := toolTextLines("Tool calls — ↑/↓ select · Enter result · Esc closes", width)
	lines = append(lines, "")
	selected, ok := c.selectedTool()
	if !ok {
		return append(lines, "No tool calls in this transcript")
	}
	for _, call := range c.transcriptCalls() {
		prefix := "  "
		if call.ID == selected.ID {
			prefix = "> "
			c.tools.selectedLine = len(lines)
		}
		lines = append(lines, toolTextLines(prefix+call.Name+" · "+call.Status+" · "+call.ID, width)...)
		lines = append(lines, toolCallLines(call, width)...)
		id := call.ResultEntryID
		switch {
		case c.tools.loading[id]:
			lines = append(lines, "Loading result…")
		case c.tools.errors[id] != "":
			lines = append(lines, toolTextLines("Error: "+c.tools.errors[id]+" · Enter retries", width)...)
		case c.tools.expanded[id]:
			if result, exists := c.tools.cache[id]; exists {
				label := "Result"
				if result.IsError {
					label += " (error)"
				}
				lines = append(lines, label)
				if len(result.Content) == 0 {
					lines = append(lines, "[empty result]")
				}
				for _, block := range result.Content {
					switch block.Type {
					case "text":
						lines = append(lines, toolTextLines(block.Text, width)...)
					case "image":
						lines = append(lines, "[image omitted]")
					default:
						lines = append(lines, "[non-text block omitted]")
					}
				}
			}
		}
		lines = append(lines, "")
	}
	return lines
}
