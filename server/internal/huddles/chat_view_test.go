package huddles

import (
	"encoding/json"
	"testing"

	"github.com/dector/pwk/server/internal/askuser"
	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

func TestProjectChatQuestionLifecycle(t *testing.T) {
	ask := func(id string) durable.Message {
		return durable.Message{Role: "assistant", ToolCalls: []durable.ToolCall{{
			Name: askuser.Tool, Status: "succeeded", ResultEntryID: id,
			Arguments: json.RawMessage(`{"questions":"question \"Which topic?\" {\noption \"Games\"\n}"}`),
		}}}
	}
	for _, tc := range []struct {
		name    string
		later   []durable.Message
		pending string
		skipped bool
	}{
		{name: "assistant can finish its reply", later: []durable.Message{{Role: "assistant", Content: "Let me know"}}, pending: "1"},
		{name: "queued steering isn't in the transcript yet", pending: "1"},
		{name: "normal message skips the picker", later: []durable.Message{{Role: "user", Content: "Let's talk about something else"}}, skipped: true},
		{name: "picker answer closes it without marking it skipped", later: []durable.Message{{Role: "user", Content: askuser.AnswerPrefix + "1\n\nGames"}}},
		{name: "a new batch can open on a later turn", later: []durable.Message{{Role: "user", Content: "New topic"}, ask("2")}, pending: "2", skipped: true},
		{name: "a newer batch replaces the old picker", later: []durable.Message{ask("2")}, pending: "2", skipped: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			version := durable.VersionedState{State: durable.State{
				Messages:       append([]durable.Message{ask("1")}, tc.later...),
				SteeringQueued: len(tc.later) == 0,
			}}
			for _, kind := range []string{"snapshot", "update"} {
				state := projectChatState(kind, version, pwkpolicy.LiveState{}).State
				if batch := state.Messages[0].QuestionBatch; batch == nil || batch.Skipped != tc.skipped || state.PendingQuestionID != tc.pending {
					t.Fatalf("%s: batch = %+v, pending = %q; want skipped = %t, pending = %q", kind, batch, state.PendingQuestionID, tc.skipped, tc.pending)
				}
			}
		})
	}
}
