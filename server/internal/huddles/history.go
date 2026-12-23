package huddles

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkhistory"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

const historyTextLimit = 640

type historyPreview struct {
	First       *historyExcerptView `json:"first,omitempty"`
	Last        *historyExcerptView `json:"last,omitempty"`
	HasMessages *bool               `json:"hasMessages,omitempty"`
	Commit      string              `json:"commit,omitempty"`
	Activity    *historyActivity    `json:"activity,omitempty"`
}

type historyExcerptView struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type historyActivity struct {
	Thinking string           `json:"thinking,omitempty"`
	ToolCall *historyToolCall `json:"toolCall,omitempty"`
}

type historyToolCall struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Arguments          json.RawMessage `json:"arguments"`
	ArgumentsTruncated bool            `json:"argumentsTruncated,omitempty"`
	Status             string          `json:"status"`
}

type committedHistoryEngine interface {
	CommittedHistory(string, string) durable.EntryReader
	LiveState(string) durable.State
}

func (h *handler) readHuddleHistoryPreview(ctx context.Context, huddle Huddle, workspaceKey string, withActivity bool) (historyPreview, error) {
	if !usesUFO(huddle.Config) {
		return readHistoryPreview(ctx, h.engine, huddle.UID, workspaceKey, withActivity)
	}
	entries, err := h.store.ufo.transcript(ctx, huddle.Config)
	if err != nil {
		return historyPreview{}, err
	}
	hasMessages := len(entries) != 0
	preview := historyPreview{HasMessages: &hasMessages}
	for _, entry := range entries {
		excerpt := &historyExcerptView{Role: entry.Role, Text: limitHistoryText(entry.Text, historyTextLimit)}
		if preview.First == nil {
			preview.First = excerpt
		}
		preview.Last = excerpt
	}
	return preview, nil
}

func readHistoryPreview(ctx context.Context, engine Engine, id, workspaceKey string, withActivity bool) (historyPreview, error) {
	// Capture the commit before reading storage: never tag older excerpts with
	// a commit that arrived while the read was in flight.
	var state durable.State
	if source, ok := engine.(interface{ LiveState(string) durable.State }); ok {
		state = source.LiveState(id)
	}
	project := func(preview historyPreview) historyPreview {
		preview.Commit = latestPreviewCommit(state)
		if withActivity {
			return historyWithActivity(preview, state)
		}
		return preview
	}
	if history, ok := engine.(committedHistoryEngine); ok {
		reader := history.CommittedHistory(id, workspaceKey)
		preview, err := committedHistoryPreview(ctx, reader)
		if err == nil {
			return project(preview), nil
		}
		var engineErr *durable.Error
		if !errors.As(err, &engineErr) || engineErr.Code != "entry_page_too_large" {
			return historyPreview{}, err
		}
		// The guest can produce excerpts without sending oversized entries over the bridge.
	}

	fallback, ok := engine.(interface {
		pwkhistory.Provider
		LiveState(string) durable.State
	})
	if !ok {
		return historyPreview{}, &durable.Error{Code: "configuration", Message: "engine does not support project history"}
	}
	projected, err := fallback.PWKHistory().Preview(ctx, id, workspaceKey)
	if err != nil {
		return historyPreview{}, err
	}
	preview := historyPreview{
		First:       projectedExcerpt(projected.First),
		Last:        projectedExcerpt(projected.Last),
		HasMessages: projected.HasMessages,
	}
	return project(preview), nil
}

func projectedExcerpt(excerpt *pwkhistory.Excerpt) *historyExcerptView {
	if excerpt == nil {
		return nil
	}
	return &historyExcerptView{Role: excerpt.Role, Text: excerpt.Text}
}

func committedHistoryPreview(ctx context.Context, reader durable.EntryReader) (historyPreview, error) {
	hasMessages := false
	find := func(order string) (uint64, *historyExcerptView, error) {
		var cursor durable.EntryCursor
		for {
			page, err := reader.Entries(ctx, durable.EntryQuery{Order: order}, 16, cursor)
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
			if page.Next.IsZero() {
				return 0, nil, nil
			}
			cursor = page.Next
		}
	}
	firstID, first, err := find("ascending")
	if err != nil {
		return historyPreview{}, err
	}
	lastID, last, err := find("descending")
	if err != nil {
		return historyPreview{}, err
	}
	if firstID == lastID {
		last = nil
	}
	return historyPreview{First: first, Last: last, HasMessages: &hasMessages}, nil
}

func committedExcerpt(entry durable.EntryRecord, allowAssistant bool) (*historyExcerptView, bool) {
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
			Tone pwkpolicy.Tone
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

func historyExcerpt(role, text string) *historyExcerptView {
	var excerpt strings.Builder
	length := 0
	space := false
	for _, r := range text {
		// Match JavaScript's /\s/u on the guest fallback path.
		if r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r)) {
			space = length > 0
			continue
		}
		if length == historyTextLimit || (space && length == historyTextLimit-1) {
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
	return &historyExcerptView{Role: role, Text: excerpt.String()}
}

func latestPreviewCommit(state durable.State) string {
	for i := len(state.Messages) - 1; i >= 0; i-- {
		m := state.Messages[i]
		if (m.Role == "user" || m.Role == "assistant") && !strings.HasPrefix(m.ID, "stream:") {
			return m.ID
		}
	}
	return ""
}

func historyWithActivity(preview historyPreview, state durable.State) historyPreview {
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
				preview.Last = &historyExcerptView{Role: "assistant", Text: limitHistoryText(text, historyTextLimit)}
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
		return &historyActivity{Thinking: limitHistoryText(line, historyTextLimit)}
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
			summary[key] = limitHistoryText(value, historyTextLimit)
		}
	}
	arguments, _ := json.Marshal(summary)
	return &historyActivity{ToolCall: &historyToolCall{
		ID:                 limitHistoryText(call.ID, 128),
		Name:               limitHistoryText(call.Name, 128),
		Arguments:          arguments,
		ArgumentsTruncated: call.ArgumentsTruncated,
		Status:             call.Status,
	}}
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
