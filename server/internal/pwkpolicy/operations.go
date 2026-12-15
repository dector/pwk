package pwkpolicy

import "context"

// Operations binds PWK-specific operations to the existing conversation worker.
// A nil operation is unavailable.
type Operations[Config any] struct {
	// SubmitWithTone atomically admits a prompt and applies a tone transition.
	SubmitWithTone    func(ctx context.Context, id string, config Config, requestID, content string, tone ToneTransition) (SubmissionReceipt, error)
	SubmitWithTools   func(ctx context.Context, id string, config Config, requestID, content string, tools []string, tone *ToneTransition) (SubmissionReceipt, error)
	ToolSubmitReceipt func(ctx context.Context, id, workspaceKey, requestID string) (string, error)
	Queue             QueueOperations
	QueueStatus       QueueStatusOperations
}

type QueueOperations struct {
	// PromptQueue appends a prompt, optionally eligible to send automatically.
	PromptQueue     func(ctx context.Context, id, workspaceKey, requestID, content string, autoSend bool) (QueueSummary, string, error)
	QueuePreviews   func(ctx context.Context, id, workspaceKey string, offset int) ([]QueuePreview, error)
	QueueItem       func(ctx context.Context, id, workspaceKey, itemID string) (QueueItem, error)
	ChangeQueueItem func(ctx context.Context, id, workspaceKey, itemID string, version int, content string, send bool) (QueueSummary, string, error)
	RecallQueueItem func(ctx context.Context, id, workspaceKey, itemID string, version int, requestID string) (QueueSummary, error)
}

// Available reports whether the full prompt queue capability is bound.
func (q QueueOperations) Available() bool {
	return q.PromptQueue != nil && q.QueuePreviews != nil && q.QueueItem != nil &&
		q.ChangeQueueItem != nil && q.RecallQueueItem != nil
}

type QueueStatusOperations struct {
	// QueueCounts reads persisted counts without activating the huddles.
	QueueCounts func(ctx context.Context, projects map[string][]string) (map[string]int, error)

	// ObserveQueueCounts installs the worker-wide observer (replacing any previous
	// one). It does not activate huddles or replay a snapshot. Register before
	// reading QueueCounts; buffer the latest event per UID during the read and
	// merge it over the seed. Counts are absolute, may repeat, and include zero.
	// A blank UID invalidates the seed and any earlier events; re-read persisted
	// counts before serving the cache again. The engine may still be restarting.
	//
	// Callbacks are serialized outside Worker.mu and off the engine reader. They
	// should stage changes quickly and not wait for another callback or perform
	// socket I/O. Pending events may be coalesced by UID, retaining the order of
	// the surviving events. Neither cancellation nor Close waits for a callback
	// already taken for delivery. Cancel only removes this registration. A nil
	// callback clears the current observer.
	ObserveQueueCounts func(fn func(uid string, count int)) (cancel func())
}
