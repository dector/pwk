package durable

import (
	"slices"
	"testing"
)

func TestLiveRunStatusesUsesLiveState(t *testing.T) {
	p := &process{active: map[string]*activation{"running": {}, "idle": {}, "failed": {}, "unreported": {}}}
	w := &Worker{process: p, huddles: make(map[string]*huddleState)}
	publish := func(id, status string) {
		w.receive(p, reply{Event: "state", HuddleID: id, State: wireState{State: State{Status: status}}})
	}
	publish("running", "running")
	publish("idle", "idle")
	publish("failed", "failed")
	publish("released", "running")
	working := func() []string {
		var ids []string
		for id, status := range w.LiveRunStatuses() {
			if status == "running" {
				ids = append(ids, id)
			}
		}
		return ids
	}
	if got := working(); !slices.Equal(got, []string{"running"}) {
		t.Fatalf("expected only the active running huddle, got %v", got)
	}
	publish("running", "idle")
	if got := working(); len(got) != 0 {
		t.Fatalf("expected no working huddles after completion, got %v", got)
	}
}
