package durable

import (
	"context"
	"encoding/json"
	"strings"
)

// Read the projection without activating the huddle or holding the worker lock
// while formatting. Published states are replaced, not edited in place.
func (w *Worker) historyWithLiveActivity(id string, preview HistoryPreview) HistoryPreview {
	w.mu.Lock()
	var state State
	if p, s := w.process, w.huddles[id]; p != nil && (p.live[id] || p.active[id] != nil) && s != nil {
		state = s.state
	}
	w.mu.Unlock()
	return historyWithActivity(preview, state)
}

func historyWithActivity(preview HistoryPreview, state State) HistoryPreview {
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
				preview.Last = &HistoryExcerpt{Role: "assistant", Text: limitHistoryText(text, 640)}
				break
			}
		}
	}
	return preview
}

func latestHistoryActivity(message Message) *HistoryActivity {
	thinking := func() *HistoryActivity {
		text := strings.TrimSpace(message.Thinking)
		if text == "" {
			return nil
		}
		line := strings.TrimSpace(text[strings.LastIndexByte(text, '\n')+1:])
		return &HistoryActivity{Thinking: limitHistoryText(line, 640)}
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
	return &HistoryActivity{ToolCall: &call}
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

// TranscriptEntry contains only the display fields allowed on a shared page.
type TranscriptEntry struct {
	Role      string `json:"role"`
	Timestamp int64  `json:"timestamp"`
	Text      string `json:"text"`
	Tool      string `json:"tool"`
	CallID    string `json:"callId"`
	IsError   bool   `json:"isError"`
}

// SharedTranscript reads committed history without activating the huddle.
func (w *Worker) SharedTranscript(ctx context.Context, id, workspaceKey string) ([]TranscriptEntry, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return nil, err
	}
	r, err := w.call(ctx, p, command{Method: "shared_transcript", HuddleID: id, WorkspaceKey: workspaceKey})
	if err != nil {
		return nil, err
	}
	if r.Transcript == nil {
		return nil, &Error{"engine_error", "worker returned no shared transcript"}
	}
	return *r.Transcript, nil
}
