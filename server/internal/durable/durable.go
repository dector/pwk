// Package durable exposes a Go subset of Pi Durable's conversation API.
package durable

import (
	"context"
	"fmt"
)

type ConversationID uint64
type SubmissionID uint64
type EntryID uint64

type ConversationOwnership struct {
	Kind   string `json:"kind"`
	TaskID uint64 `json:"taskId,omitempty"`
}

type ConversationCreateOptions struct {
	Ownership ConversationOwnership `json:"ownership"`
}

type Conversation struct {
	h  *Harness
	id ConversationID
}

func (c *Conversation) ID() ConversationID { return c.id }

func (h *Harness) CreateConversation(ctx context.Context, options ConversationCreateOptions) (*Conversation, error) {
	id, err := invoke[ConversationID](ctx, h, request{Method: "createConversation", Options: &options})
	if err != nil {
		return nil, err
	}
	return &Conversation{h: h, id: id}, nil
}

// EntryDraft supports passive entries with application data. Model messages
// and context edits are not part of this subset.
type EntryDraft struct {
	Kind string `json:"kind"`
	Data any    `json:"data,omitempty"`
}

type EntryRecord struct {
	ID             EntryID        `json:"id"`
	ConversationID ConversationID `json:"conversationId"`
	EntryDraft
}

type SubmissionType string

const WriteSubmission SubmissionType = "write"

type SubmissionDraft struct {
	Type      SubmissionType `json:"type"`
	RequestID string         `json:"requestId,omitempty"`
	Entry     EntryDraft     `json:"entry"`
}

type Submission struct {
	h  *Harness
	id SubmissionID
}

func (s *Submission) ID() SubmissionID { return s.id }

// Submit admits a write. Wait reports when it has settled.
func (c *Conversation) Submit(ctx context.Context, draft SubmissionDraft) (*Submission, error) {
	if draft.Type != WriteSubmission {
		return nil, fmt.Errorf("unsupported submission type %q", draft.Type)
	}
	id, err := invoke[SubmissionID](ctx, c.h, request{Method: "submit", ConversationID: c.id, Draft: &draft})
	if err != nil {
		return nil, err
	}
	return &Submission{h: c.h, id: id}, nil
}

type SettledSubmissionRecord struct {
	ID             SubmissionID   `json:"id"`
	ConversationID ConversationID `json:"conversationId"`
	RequestID      string         `json:"requestId"`
	Type           SubmissionType `json:"type"`
	Status         string         `json:"status"`
	Entry          EntryID        `json:"entry"`
	Reason         string         `json:"reason"`
	Detail         any            `json:"detail"`
}

func (s *Submission) Wait(ctx context.Context) (SettledSubmissionRecord, error) {
	return invoke[SettledSubmissionRecord](ctx, s.h, request{Method: "wait", SubmissionID: s.id})
}

type EntryQuery struct {
	MinEntryID EntryID `json:"minEntryId,omitempty"`
	MaxEntryID EntryID `json:"maxEntryId,omitempty"`
	Order      string  `json:"order,omitempty"`
}

// Cursor is backend-owned continuation state. Pass it back unchanged.
type Cursor map[string]any

type EntryPage struct {
	Items []EntryRecord `json:"items"`
	Next  Cursor        `json:"next"`
}

func (c *Conversation) Entries(ctx context.Context, query EntryQuery, limit int, cursor Cursor) (EntryPage, error) {
	return invoke[EntryPage](ctx, c.h, request{Method: "entries", ConversationID: c.id, Query: &query, Limit: limit, Cursor: cursor})
}
