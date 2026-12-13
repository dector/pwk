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
