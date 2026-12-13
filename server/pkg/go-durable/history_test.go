package durable

import (
	"encoding/json"
	"testing"
)

func TestHistoryPreviewShowsLatestActivityOnlyWhileWorking(t *testing.T) {
	preview := HistoryPreview{Last: &HistoryExcerpt{Role: "user", Text: "Current prompt"}}
	state := State{Status: "running", Messages: []Message{
		{Role: "assistant", Thinking: "Previous turn"},
		{Role: "user", Content: "Current prompt"},
		{Role: "assistant", Content: "Latest\nreply", Thinking: "Earlier idea\n**Latest idea**\n\n", LatestActivity: "thinking", ToolCalls: []ToolCall{
			{Name: "write"},
			{Name: "read", Status: "running", Arguments: json.RawMessage(`{"path":"file","timeout":2,"other":"omitted"}`)},
		}},
	}}
	got := historyWithActivity(preview, state)
	if got.Activity == nil || got.Activity.Thinking != "**Latest idea**" || got.Activity.ToolCall != nil || got.Last.Text != "Latest reply" || got.Last.Role != "assistant" {
		t.Fatalf("expected the last thinking line under the latest reply, got %+v", got)
	}
	state.Messages[2].LatestActivity = "tool"
	got = historyWithActivity(preview, state)
	if got.Activity == nil || got.Activity.ToolCall == nil || got.Activity.Thinking != "" {
		t.Fatalf("expected one tool call, got %+v", got.Activity)
	}
	call := got.Activity.ToolCall
	if call.Name != "read" || call.Status != "running" || string(call.Arguments) != `{"path":"file","timeout":2}` {
		t.Fatalf("expected only the latest tool's compact summary, got %+v", call)
	}
	state.Status = "idle"
	if got := historyWithActivity(preview, state); got.Activity != nil || got.Last != preview.Last {
		t.Fatal("idle preview must preserve the durable excerpts with no activity")
	}
	state.Status = "running"
	state.Messages = state.Messages[:2]
	if got := historyWithActivity(preview, state); got.Activity != nil {
		t.Fatal("must not show activity from before the latest user prompt")
	}
}
