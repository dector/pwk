package huddles

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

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

type committedHistoryReader interface {
	ScanEntries(context.Context, string, string, durable.EntryQuery, int, durable.EntryCursor) (durable.EntryPage, error)
	LiveState(string) durable.State
}

func readHistoryPreview(ctx context.Context, engine Engine, id, workspaceKey string) (liveHistoryPreview, error) {
	if reader, ok := engine.(committedHistoryReader); ok {
		preview, err := committedHistoryPreview(ctx, reader, id, workspaceKey)
		if err == nil {
			return historyWithActivity(preview, reader.LiveState(id)), nil
		}
		var engineErr *durable.Error
		if !errors.As(err, &engineErr) || engineErr.Code != "entry_page_too_large" {
			return liveHistoryPreview{}, err
		}
		// The guest can produce excerpts without sending oversized entries over the bridge.
	}

	var preview durable.HistoryPreview
	var state durable.State
	var err error
	if workspaceKey == "" {
		preview, state, err = engine.HistoryPreview(ctx, id)
	} else if reader, ok := engine.(projectHistoryEngine); ok {
		preview, state, err = reader.HistoryPreviewForProject(ctx, id, workspaceKey)
	} else {
		return liveHistoryPreview{}, &durable.Error{Code: "configuration", Message: "engine does not support project history"}
	}
	if err != nil {
		return liveHistoryPreview{}, err
	}
	return historyWithActivity(preview, state), nil
}

func committedHistoryPreview(ctx context.Context, reader committedHistoryReader, id, workspaceKey string) (durable.HistoryPreview, error) {
	hasMessages := false
	find := func(order string) (uint64, *durable.HistoryExcerpt, error) {
		var cursor durable.EntryCursor
		for {
			page, err := reader.ScanEntries(ctx, id, workspaceKey, durable.EntryQuery{Order: order}, 16, cursor)
			if err != nil {
				return 0, nil, err
			}
			for _, entry := range page.Items {
				excerpt, hasMessage := committedExcerpt(entry, order == "descending")
				hasMessages = hasMessages || hasMessage
				if excerpt != nil {
					return entry.ID, excerpt, nil
				}
			}
			if len(page.Next) == 0 {
				return 0, nil, nil
			}
			cursor = page.Next
		}
	}
	firstID, first, err := find("ascending")
	if err != nil {
		return durable.HistoryPreview{}, err
	}
	lastID, last, err := find("descending")
	if err != nil {
		return durable.HistoryPreview{}, err
	}
	if firstID == lastID {
		last = nil
	}
	return durable.HistoryPreview{First: first, Last: last, HasMessages: &hasMessages}, nil
}

func committedExcerpt(entry durable.EntryRecord, allowAssistant bool) (*durable.HistoryExcerpt, bool) {
	var messages []struct {
		Role    string
		Content json.RawMessage
	}
	_ = json.Unmarshal(entry.Model, &messages)
	hasMessages := false
	for _, message := range messages {
		hasMessages = hasMessages || message.Role == "user" || message.Role == "assistant"
	}

	var role string
	switch entry.Kind {
	case "pwk.tone-input":
		var transition struct {
			Tone durable.Tone
			Text *string
		}
		if json.Unmarshal(entry.Data, &transition) == nil && transition.Tone.Valid() && transition.Text != nil {
			return historyExcerpt("user", *transition.Text), hasMessages
		}
	case "pi.user":
		role = "user"
	case "pi.assistant":
		if allowAssistant {
			role = "assistant"
		}
	}
	if role != "" {
		for _, message := range messages {
			if message.Role == role {
				return historyExcerpt(role, committedMessageText(message.Content)), hasMessages
			}
		}
	}
	return nil, hasMessages
}

func committedMessageText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var parts []struct {
		Type string
		Text json.RawMessage
	}
	_ = json.Unmarshal(content, &parts)
	var lines []string
	for _, part := range parts {
		switch part.Type {
		case "text":
			var text *string
			if json.Unmarshal(part.Text, &text) == nil && text != nil {
				lines = append(lines, *text)
			}
		case "image":
			lines = append(lines, "[image]")
		}
	}
	return strings.Join(lines, "\n")
}

func historyExcerpt(role, text string) *durable.HistoryExcerpt {
	var excerpt strings.Builder
	length := 0
	space := false
	for _, r := range text {
		// Match JavaScript's /\s/u on the guest fallback path.
		if r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r)) {
			space = length > 0
			continue
		}
		if length == 640 || (space && length == 639) {
			excerpt.WriteRune('…')
			break
		}
		if space {
			excerpt.WriteByte(' ')
			length++
			space = false
		}
		excerpt.WriteRune(r)
		length++
	}
	if excerpt.Len() == 0 {
		return nil
	}
	return &durable.HistoryExcerpt{Role: role, Text: excerpt.String()}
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
