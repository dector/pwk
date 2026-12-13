package durable

import "container/list"

type queueCountEvent struct {
	uid   string
	count int
}

type queueCountObserver struct {
	fn      func(uid string, count int)
	pending list.List
	byUID   map[string]*list.Element
}

func (w *Worker) observeQueueCounts(fn func(uid string, count int)) (cancel func()) {
	var o *queueCountObserver
	if fn != nil {
		o = &queueCountObserver{fn: fn, byUID: make(map[string]*list.Element)}
	}
	w.mu.Lock()
	if !w.closed {
		w.queueObserver = o
	}
	w.mu.Unlock()
	return func() {
		w.mu.Lock()
		if w.queueObserver == o {
			w.queueObserver = nil
		}
		w.mu.Unlock()
	}
}

// Called with Worker.mu held, in engine wire order. An invalidation supersedes
// queued events from the failed engine; no new generation can precede it.
func (w *Worker) enqueueQueueCountLocked(uid string, count int) {
	o := w.queueObserver
	if o == nil {
		return
	}
	if uid == "" {
		o.pending.Init()
		clear(o.byUID)
	}
	event := queueCountEvent{uid, count}
	if entry := o.byUID[uid]; entry != nil {
		entry.Value = event
		o.pending.MoveToBack(entry)
	} else {
		o.byUID[uid] = o.pending.PushBack(event)
	}
	if !w.deliveringQueueCounts {
		w.deliveringQueueCounts = true
		go w.deliverQueueCounts()
	}
}

func (w *Worker) deliverQueueCounts() {
	for {
		w.mu.Lock()
		o := w.queueObserver
		if o == nil || o.pending.Len() == 0 {
			w.deliveringQueueCounts = false
			w.mu.Unlock()
			return
		}
		event := o.pending.Remove(o.pending.Front()).(queueCountEvent)
		delete(o.byUID, event.uid)
		w.mu.Unlock()
		o.fn(event.uid, event.count)
	}
}
