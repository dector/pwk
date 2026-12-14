package durable

import (
	"context"

	core "github.com/dector/pwk/server/internal/durableruntime"
)

// Conversation is a handle to an active conversation. Releasing it or closing
// its runtime invalidates the handle, even if the same key is opened again.
type Conversation struct{ active *core.Conversation }

// ID returns the session-scoped Durable ID.
func (c *Conversation) ID() ConversationID { return c.active.ID() }

// InputDraft is the text subset of Pi Durable's input draft. A zero policy
// queues a follow-up when busy. Steering requires both SteerWhenBusy and
// RejectWhenIdle. RequestID is optional and identifies a replay of the input.
type InputDraft struct {
	Content   string
	RequestID string
	WhenBusy  InputWhenBusy
	WhenIdle  InputWhenIdle
}

// Submit returns an admission receipt, not a run result. Cancellation after
// dispatch can stop the wait without undoing admission. Use the same nonempty
// RequestID to retry without admitting the same input twice.
func (c *Conversation) Submit(ctx context.Context, draft InputDraft) (Submission, error) {
	if err := ctx.Err(); err != nil {
		return Submission{}, err
	}
	return c.active.Submit(ctx, core.InputDraft(draft))
}

// Subscribe atomically captures the current state and registers for updates.
// Updates coalesce to the latest state. Call Cancel to unsubscribe; Done also
// closes when the activation ends. The context controls registration only.
func (c *Conversation) Subscribe(ctx context.Context) (*Subscription, error) {
	return c.active.Subscribe(ctx)
}

// Entries reads committed history through this activation without reactivating it.
func (c *Conversation) Entries(ctx context.Context, query EntryQuery, limit int, cursor EntryCursor) (EntryPage, error) {
	return c.active.Entries(ctx, query, limit, cursor)
}

// Release deactivates an idle conversation and frees its live resources. Its
// committed history stays available. A busy conversation cannot be released.
func (c *Conversation) Release(ctx context.Context) error { return c.active.Release(ctx) }
