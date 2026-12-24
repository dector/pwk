package main

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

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
	switch strings.ToLower(call.Name) {
	case "read", "write", "edit":
		if path := arg("path"); path != "" {
			label += " " + path
		}
	}
	mutedLine := func(text string) string {
		return s.muted(ansi.Truncate(text, width, "…"))
	}
	lines := []string{mutedLine(label)}
	if strings.EqualFold(call.Name, "bash") {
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
