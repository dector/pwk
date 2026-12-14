package durable

import (
	"context"

	"github.com/dector/pwk/server/internal/pwkpolicy"
)

func (w *Worker) queueCounts(ctx context.Context, projects map[string][]string) (map[string]int, error) {
	if len(projects) == 0 {
		return map[string]int{}, nil
	}
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return nil, err
	}
	r, err := w.call(ctx, p, command{Method: "queue_counts", QueueProjects: projects})
	if err != nil {
		return nil, err
	}
	if r.QueueCounts == nil {
		return nil, &Error{"engine_error", "worker returned no queue counts"}
	}
	return r.QueueCounts, nil
}

func (w *Worker) enqueuePrompt(ctx context.Context, id, workspaceKey, requestID, content string, autoSend bool) (pwkpolicy.QueueSummary, string, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, WorkspaceKey: workspaceKey, RequestID: requestID, Content: content, QueueAutoSend: autoSend})
	if err != nil {
		return pwkpolicy.QueueSummary{}, "", err
	}
	if r.Queue == nil || r.Queue.Count < 0 {
		return pwkpolicy.QueueSummary{}, "", &Error{"engine_error", "worker returned an invalid queue summary"}
	}
	return *r.Queue, r.SubmissionID, nil
}

func (w *Worker) queuePreviews(ctx context.Context, id, workspaceKey string, offset int) ([]pwkpolicy.QueuePreview, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, WorkspaceKey: workspaceKey, QueueOffset: &offset})
	if err != nil {
		return nil, err
	}
	if r.QueuePreviews == nil || len(r.QueuePreviews) > 10 {
		return nil, &Error{"engine_error", "worker returned invalid queue previews"}
	}
	return r.QueuePreviews, nil
}

func (w *Worker) queueItem(ctx context.Context, id, workspaceKey, itemID string) (pwkpolicy.QueueItem, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, WorkspaceKey: workspaceKey, QueueItemID: itemID})
	if err != nil {
		return pwkpolicy.QueueItem{}, err
	}
	if r.QueueItem == nil || r.QueueItem.Version < 1 {
		return pwkpolicy.QueueItem{}, &Error{"engine_error", "worker returned an invalid queued prompt"}
	}
	return *r.QueueItem, nil
}

func (w *Worker) changeQueueItem(ctx context.Context, id, workspaceKey, itemID string, version int, content string, send bool) (pwkpolicy.QueueSummary, string, error) {
	r, err := w.promptQueue(ctx, command{
		HuddleID: id, WorkspaceKey: workspaceKey, QueueItemID: itemID, QueueVersion: version, Content: content, QueueSend: send,
	})
	if err != nil {
		return pwkpolicy.QueueSummary{}, "", err
	}
	if r.Queue == nil || r.Queue.Count < 0 || send && r.SubmissionID == "" {
		return pwkpolicy.QueueSummary{}, "", &Error{"engine_error", "worker returned an invalid queue result"}
	}
	return *r.Queue, r.SubmissionID, nil
}

func (w *Worker) recallQueueItem(ctx context.Context, id, workspaceKey, itemID string, version int, requestID string) (pwkpolicy.QueueSummary, error) {
	r, err := w.promptQueue(ctx, command{
		HuddleID: id, WorkspaceKey: workspaceKey, QueueItemID: itemID, QueueVersion: version, QueueRecall: true, RequestID: requestID,
	})
	if err != nil {
		return pwkpolicy.QueueSummary{}, err
	}
	if r.Queue == nil || r.Queue.Count < 0 {
		return pwkpolicy.QueueSummary{}, &Error{"engine_error", "worker returned an invalid queue result"}
	}
	return *r.Queue, nil
}

func (w *Worker) promptQueue(ctx context.Context, cmd command) (reply, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return reply{}, err
	}
	cmd.Method = "prompt_queue"
	return w.call(ctx, p, cmd)
}
