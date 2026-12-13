package huddles

import (
	"encoding/json"
	"strings"

	"github.com/dector/pwk/server/pkg/go-durable"
)

type liveHistoryPreview struct {
	durable.HistoryPreview
	Activity *historyActivity `json:"activity,omitempty"`
}

type historyActivity struct {
	Thinking string            `json:"thinking,omitempty"`
	ToolCall *durable.ToolCall `json:"toolCall,omitempty"`
}

func historyWithActivity(committed durable.HistoryPreview, state durable.State) liveHistoryPreview {
	preview := liveHistoryPreview{HistoryPreview: committed}
	if state.Status != "running" {
		return preview
	}
	for i := len(state.Messages) - 1; i >= 0; i-- {
		message := state.Messages[i]
		if message.Role == "user" {
			break // Don't surface activity from before the latest prompt.
		}
		if message.Role == "assistant" {
			if activity := latestHistoryActivity(message); activity != nil {
				preview.Activity = activity
				break
			}
		}
	}
	if preview.Activity != nil {
		for i := len(state.Messages) - 1; i >= 0; i-- {
			message := state.Messages[i]
			if message.Role != "assistant" {
				continue
			}
			if text := strings.Join(strings.Fields(message.Content), " "); text != "" {
				preview.Last = &durable.HistoryExcerpt{Role: "assistant", Text: limitHistoryText(text, 640)}
				break
			}
		}
	}
	return preview
}

func latestHistoryActivity(message durable.Message) *historyActivity {
	thinking := func() *historyActivity {
		text := strings.TrimSpace(message.Thinking)
		if text == "" {
			return nil
		}
		line := strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
		return &historyActivity{Thinking: limitHistoryText(line, 640)}
	}
	if message.LatestActivity == "thinking" {
		if activity := thinking(); activity != nil {
			return activity
		}
	}
	if len(message.ToolCalls) == 0 {
		return thinking()
	}
	call := message.ToolCalls[len(message.ToolCalls)-1]
	// Keep only the arguments used by the chat's compact tool summary.
	var args map[string]json.RawMessage
	_ = json.Unmarshal(call.Arguments, &args)
	summary := make(map[string]any)
	var timeout float64
	if json.Unmarshal(args["timeout"], &timeout) == nil && timeout > 0 {
		summary["timeout"] = timeout
	}
	var key string
	switch call.Name {
	case "bash":
		key = "command"
	case "read", "edit", "write":
		key = "path"
	}
	if key != "" {
		var value string
		if json.Unmarshal(args[key], &value) == nil {
			summary[key] = limitHistoryText(value, 640)
		}
	}
	call.Arguments, _ = json.Marshal(summary)
	call.ID = limitHistoryText(call.ID, 128)
	call.Name = limitHistoryText(call.Name, 128)
	call.ResultEntryID = ""
	return &historyActivity{ToolCall: &call}
}

func limitHistoryText(text string, runes int) string {
	for index := range text {
		if runes == 0 {
			return text[:index] + "…"
		}
		runes--
	}
	return text
}
