package durable

// ObserveLiveState watches existing publications without activating a huddle.
// Notifications can coalesce: readers use LiveState to obtain the latest state.
func (w *Worker) ObserveLiveState(uid string) (<-chan struct{}, func()) {
	changed := make(chan struct{}, 1)
	w.mu.Lock()
	if w.liveStateObservers == nil {
		w.liveStateObservers = make(map[string]map[chan struct{}]struct{})
	}
	if w.liveStateObservers[uid] == nil {
		w.liveStateObservers[uid] = make(map[chan struct{}]struct{})
	}
	w.liveStateObservers[uid][changed] = struct{}{}
	w.mu.Unlock()
	return changed, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		delete(w.liveStateObservers[uid], changed)
		if len(w.liveStateObservers[uid]) == 0 {
			delete(w.liveStateObservers, uid)
		}
	}
}

func (w *Worker) liveStateChangedLocked(uid string) {
	for ch := range w.liveStateObservers[uid] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
