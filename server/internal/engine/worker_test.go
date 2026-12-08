package engine

import (
	"slices"
	"testing"
)

func TestWorkingSessionsUsesLiveState(t *testing.T) {
	p := &process{active: map[string]*activation{"running": {}, "idle": {}, "failed": {}, "unreported": {}}}
	w := &Worker{process: p, sessions: make(map[string]*sessionState)}
	publish := func(id, status string) {
		w.receive(p, reply{Event: "state", SessionID: id, State: State{Status: status}})
	}
	publish("running", "running")
	publish("idle", "idle")
	publish("failed", "failed")
	publish("released", "running")
	if got := w.WorkingSessions(); !slices.Equal(got, []string{"running"}) {
		t.Fatalf("expected only the active running session, got %v", got)
	}
	publish("running", "idle")
	if got := w.WorkingSessions(); len(got) != 0 {
		t.Fatalf("expected no working sessions after completion, got %v", got)
	}
}
