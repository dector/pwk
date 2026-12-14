package durable

import (
	"testing"
	"time"
)

func nextQueueCount(t *testing.T, events <-chan queueCountEvent, want queueCountEvent) {
	t.Helper()
	select {
	case got := <-events:
		if got != want {
			t.Fatalf("queue count event = %+v, want %+v", got, want)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no queue count event, want %+v", want)
	}
}

func TestQueueCountObserverCoalescesByUIDInOrder(t *testing.T) {
	p := newProcess()
	w := &Worker{process: p}
	events := make(chan queueCountEvent, 8)
	unblock := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-unblock:
		default:
			close(unblock)
		}
	})
	cancel := BindPolicy(w).QueueStatus.ObserveQueueCounts(func(uid string, count int) {
		// Acquires Worker.mu; callbacks must not run while holding it.
		w.LiveRunStatuses()
		events <- queueCountEvent{uid, count}
		if uid == "hold" {
			<-unblock
		}
	})
	defer cancel()
	send := func(uid string, count int) {
		w.receive(p, reply{Event: "queue_count", HuddleID: uid, QueueCount: &count})
	}
	send("hold", 0)
	nextQueueCount(t, events, queueCountEvent{"hold", 0})
	// Receive can keep processing while delivery is blocked. Updates for b
	// must not be overwritten by a, and the final zero must not be dropped.
	send("a", 1)
	send("b", 2)
	send("a", 0)
	close(unblock)
	nextQueueCount(t, events, queueCountEvent{"b", 2})
	nextQueueCount(t, events, queueCountEvent{"a", 0})
	// A persisted snapshot can read a transient count during immediate
	// auto-send. The next publication must be delivered even if unchanged.
	send("a", 0)
	nextQueueCount(t, events, queueCountEvent{"a", 0})
}

func TestQueueCountInvalidationDiscardsOldPendingEvents(t *testing.T) {
	p := newProcess()
	w := &Worker{process: p}
	events := make(chan queueCountEvent, 8)
	release := make(chan struct{})
	defer close(release)
	cancel := BindPolicy(w).QueueStatus.ObserveQueueCounts(func(uid string, count int) {
		events <- queueCountEvent{uid, count}
		if uid == "hold" {
			<-release
		}
	})
	defer cancel()
	one := 1
	w.receive(p, reply{Event: "queue_count", HuddleID: "hold", QueueCount: &one})
	nextQueueCount(t, events, queueCountEvent{"hold", 1})
	w.receive(p, reply{Event: "queue_count", HuddleID: "stale", QueueCount: &one})
	w.receive(p, reply{Event: "queue_counts_invalidated"})
	w.receive(p, reply{Event: "queue_count", HuddleID: "new", QueueCount: &one})
	release <- struct{}{}
	nextQueueCount(t, events, queueCountEvent{})
	nextQueueCount(t, events, queueCountEvent{"new", 1})
}
