package durable

import "context"

// TranscriptEntry contains only the display fields allowed on a shared page.
type TranscriptEntry struct {
	Role      string `json:"role"`
	Timestamp int64  `json:"timestamp"`
	Text      string `json:"text"`
	Tool      string `json:"tool"`
	CallID    string `json:"callId"`
	IsError   bool   `json:"isError"`
}

// SharedTranscript reads committed history without activating the huddle.
func (w *Worker) SharedTranscript(ctx context.Context, id, workspaceKey string) ([]TranscriptEntry, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return nil, err
	}
	r, err := w.call(ctx, p, command{Method: "shared_transcript", HuddleID: id, WorkspaceKey: workspaceKey})
	if err != nil {
		return nil, err
	}
	if r.Transcript == nil {
		return nil, &Error{"engine_error", "worker returned no shared transcript"}
	}
	return *r.Transcript, nil
}
