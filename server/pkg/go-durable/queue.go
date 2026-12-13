package durable

import (
	"context"
)

type QueueSummary struct {
	Revision      uint64 `json:"revision,omitempty"`
	AutoSendCount int    `json:"autoSendCount,omitempty"`
	Count         int    `json:"count"`
	AutoAdvance   bool   `json:"autoAdvance"`
}

type QueuePreview struct {
	AutoSend bool   `json:"autoSend,omitempty"`
	ID       string `json:"id"`
	Version  int    `json:"version"`
	Preview  string `json:"preview"`
}

type QueueItem struct {
	Version int    `json:"version"`
	Content string `json:"content"`
}

// QueueCounts reads persisted counts without activating the huddles.
func (w *Worker) QueueCounts(ctx context.Context, projects map[string][]string) (map[string]int, error) {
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

// PromptQueue appends a prompt, optionally eligible to send automatically.
func (w *Worker) PromptQueue(ctx context.Context, id, workspaceKey, requestID, content string, autoSend bool) (QueueSummary, string, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, WorkspaceKey: workspaceKey, RequestID: requestID, Content: content, QueueAutoSend: autoSend})
	if err != nil {
		return QueueSummary{}, "", err
	}
	if r.Queue == nil || r.Queue.Count < 0 {
		return QueueSummary{}, "", &Error{"engine_error", "worker returned an invalid queue summary"}
	}
	return *r.Queue, r.SubmissionID, nil
}

func (w *Worker) QueuePreviews(ctx context.Context, id, workspaceKey string, offset int) ([]QueuePreview, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, WorkspaceKey: workspaceKey, QueueOffset: &offset})
	if err != nil {
		return nil, err
	}
	if r.QueuePreviews == nil || len(r.QueuePreviews) > 10 {
		return nil, &Error{"engine_error", "worker returned invalid queue previews"}
	}
	return r.QueuePreviews, nil
}

func (w *Worker) QueueItem(ctx context.Context, id, workspaceKey, itemID string) (QueueItem, error) {
	r, err := w.promptQueue(ctx, command{HuddleID: id, WorkspaceKey: workspaceKey, QueueItemID: itemID})
	if err != nil {
		return QueueItem{}, err
	}
	if r.QueueItem == nil || r.QueueItem.Version < 1 {
		return QueueItem{}, &Error{"engine_error", "worker returned an invalid queued prompt"}
	}
	return *r.QueueItem, nil
}

func (w *Worker) ChangeQueueItem(ctx context.Context, id, workspaceKey, itemID string, version int, content string, send bool) (QueueSummary, string, error) {
	r, err := w.promptQueue(ctx, command{
		HuddleID: id, WorkspaceKey: workspaceKey, QueueItemID: itemID, QueueVersion: version, Content: content, QueueSend: send,
	})
	if err != nil {
		return QueueSummary{}, "", err
	}
	if r.Queue == nil || r.Queue.Count < 0 || send && r.SubmissionID == "" {
		return QueueSummary{}, "", &Error{"engine_error", "worker returned an invalid queue result"}
	}
	return *r.Queue, r.SubmissionID, nil
}

func (w *Worker) RecallQueueItem(ctx context.Context, id, workspaceKey, itemID string, version int, requestID string) (QueueSummary, error) {
	r, err := w.promptQueue(ctx, command{
		HuddleID: id, WorkspaceKey: workspaceKey, QueueItemID: itemID, QueueVersion: version, QueueRecall: true, RequestID: requestID,
	})
	if err != nil {
		return QueueSummary{}, err
	}
	if r.Queue == nil || r.Queue.Count < 0 {
		return QueueSummary{}, &Error{"engine_error", "worker returned an invalid queue result"}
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
