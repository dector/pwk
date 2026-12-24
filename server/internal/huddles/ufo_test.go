package huddles

import (
	"slices"
	"testing"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
	ufo "github.com/dector/ufo/pkg/harness"
)

func TestUFOStateKeepsSavedAttempts(t *testing.T) {
	history := []ufo.HistoryTurn{
		{UID: "first", Input: "First prompt", Status: ufo.HistoryTurnFailed, Failure: "tool limit", Steps: []ufo.TurnStep{
			ufo.AssistantStep{Text: "Partial answer", ToolCalls: []ufo.ToolCall{{ID: "saved", Name: "Bash"}, {ID: "missing", Name: "Bash"}}},
			ufo.ToolResultStep{CallID: "saved", Status: ufo.ToolCallSucceeded, Output: []byte("output")},
		}},
		{UID: "second", Input: "Second prompt", Status: ufo.HistoryTurnAbandoned, Failure: "server stopped"},
		{UID: "third", Input: "Third prompt", Status: ufo.HistoryTurnFailed, Failure: ufo.ErrTurnCanceled.Error()},
		{UID: "fourth", Input: "Follow-up", Status: ufo.HistoryTurnCompleted, Steps: []ufo.TurnStep{ufo.AssistantStep{Text: "Reply"}}},
	}
	if got := ufoState(history[:3]).FinishedReplyID; got != 0 {
		t.Fatalf("unfinished attempts advanced finished reply ID to %d", got)
	}
	state := ufoState(history)
	chat := projectChatState("snapshot", durable.VersionedState{State: state}, pwkpolicy.LiveState{}).State
	if chat.FinishedReplyID != 1 {
		t.Fatalf("finished reply ID = %d, want 1", chat.FinishedReplyID)
	}
	var attempts []string
	for _, msg := range chat.Messages {
		if msg.Role == "user" {
			attempts = append(attempts, msg.ID+":"+msg.AttemptStatus+":"+msg.AttemptFailure)
		}
	}
	if want := []string{"first:failed:tool limit", "second:interrupted:server stopped", "third:interrupted:" + ufo.ErrTurnCanceled.Error(), "fourth:completed:"}; !slices.Equal(attempts, want) {
		t.Fatalf("attempts = %v, want %v", attempts, want)
	}
	first, partial := chat.Messages[0], chat.Messages[1]
	if first.Content != "First prompt" || partial.Content != "Partial answer" || len(partial.ToolCalls) != 2 {
		t.Fatalf("lost first attempt: %+v %+v", first, partial)
	}
	if call := partial.ToolCalls[0]; call.Status != "succeeded" || call.ResultEntryID != ufoResultID(0, 1) {
		t.Fatalf("saved result not inspectable: %+v", call)
	}
	if call := partial.ToolCalls[1]; call.Status != "interrupted" || call.ResultEntryID != "" {
		t.Fatalf("missing result should be interrupted: %+v", call)
	}
}
