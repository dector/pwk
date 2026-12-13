package durable

import (
	"context"

	"github.com/dector/pwk/server/internal/pwkhistory"
)

// PWKHistory supplies legacy read projections to PWK.
// These are not general-purpose conversation reads; use Entries for those.
func (w *Worker) PWKHistory() pwkhistory.Projections {
	return pwkhistory.Projections{
		Preview:          w.legacyHistoryPreview,
		SharedTranscript: w.sharedTranscript,
	}
}

func (w *Worker) legacyHistoryPreview(ctx context.Context, id, workspaceKey string) (pwkhistory.Preview, error) {
	r, err := w.readHistoryProjection(ctx, command{Method: "history_preview", HuddleID: id, WorkspaceKey: workspaceKey})
	if err != nil {
		return pwkhistory.Preview{}, err
	}
	if r.HistoryPreview == nil {
		return pwkhistory.Preview{}, &Error{"engine_error", "worker returned no history preview"}
	}
	return *r.HistoryPreview, nil
}

func (w *Worker) sharedTranscript(ctx context.Context, id, workspaceKey string) ([]pwkhistory.TranscriptEntry, error) {
	r, err := w.readHistoryProjection(ctx, command{Method: "shared_transcript", HuddleID: id, WorkspaceKey: workspaceKey})
	if err != nil {
		return nil, err
	}
	if r.Transcript == nil {
		return nil, &Error{"engine_error", "worker returned no shared transcript"}
	}
	return *r.Transcript, nil
}

func (w *Worker) readHistoryProjection(ctx context.Context, c command) (reply, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return reply{}, err
	}
	return w.call(ctx, p, c)
}
