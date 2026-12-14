package durable

import (
	"context"
	"slices"
)

// ConversationID identifies a Durable conversation within its session.
type ConversationID uint64

type conversationIdentity struct {
	ConversationID       ConversationID `json:"conversationId,omitempty"`
	ActivationGeneration uint64         `json:"activationGeneration,omitempty"`
}

// Conversation is an activation-scoped handle. Releasing the conversation or
// replacing the worker invalidates the handle, even if its ID is reused.
type Conversation struct {
	worker   *Worker
	process  *process
	routeID  string
	identity conversationIdentity
	config   Config
}

// OpenConversation activates the routed conversation if needed.
func (w *Worker) OpenConversation(ctx context.Context, routeID string, config Config) (*Conversation, error) {
	p, identity, err := w.activate(ctx, routeID, config)
	if err != nil {
		return nil, err
	}
	config.Tools = slices.Clone(config.Tools)
	config.Skills = slices.Clone(config.Skills)
	return &Conversation{worker: w, process: p, routeID: routeID, identity: identity, config: config}, nil
}

// ID returns the conversation's session-scoped Durable ID.
func (c *Conversation) ID() ConversationID { return c.identity.ConversationID }

// Subscribe atomically snapshots this activation and watches it for changes.
// A replacement activation never sends updates to this subscription.
func (c *Conversation) Subscribe(ctx context.Context) (*Subscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	w := c.worker
	w.mu.Lock()
	defer w.mu.Unlock()
	p := c.process
	if !w.closed && w.process == p {
		select {
		case <-p.done:
		default:
			if a := p.active[c.routeID]; a != nil && a.identity == c.identity && a.releasing == nil {
				return w.subscribeLocked(c.routeID, p), nil
			}
		}
	}
	return nil, &Error{"stale_conversation", "Conversation activation is no longer active"}
}

// Release deactivates an idle conversation without removing committed history.
func (c *Conversation) Release(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.worker.release(ctx, c.routeID, c.config, c)
}

// Caller holds the worker lock. Route subscriptions used by PWK are unscoped.
func (s *huddleState) endScopedListeners(p *process) {
	for l := range s.listeners {
		if l.process == p {
			delete(s.listeners, l)
			close(l.done)
		}
	}
}
