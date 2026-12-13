package durable

import (
	"context"
	"encoding/json"
)

// EntryRecord is a committed Pi Durable entry. Model messages, application
// data, and context edits retain their upstream JSON shapes.
type EntryRecord struct {
	ID             uint64          `json:"id"`
	ConversationID uint64          `json:"conversationId"`
	Kind           string          `json:"kind"`
	Model          json.RawMessage `json:"model,omitempty"`
	Data           json.RawMessage `json:"data,omitempty"`
	Head           *uint64         `json:"head,omitempty"`
	Edits          json.RawMessage `json:"edits,omitempty"`
	ByTaskID       *uint64         `json:"byTaskId,omitempty"`
}

// EntryQuery provides inclusive ID bounds. Order is "ascending" or
// "descending"; the default is descending, or the cursor's order.
type EntryQuery struct {
	MinEntryID uint64 `json:"minEntryId,omitempty"`
	MaxEntryID uint64 `json:"maxEntryId,omitempty"`
	Order      string `json:"order,omitempty"`
}

// EntryCursor is an opaque continuation for the same scan. Pass it back unchanged.
type EntryCursor = json.RawMessage

type EntryPage struct {
	Items []EntryRecord `json:"items"`
	Next  EntryCursor   `json:"next,omitempty"`
}

type entryScan struct {
	Query  EntryQuery  `json:"query"`
	Limit  int         `json:"limit"`
	Cursor EntryCursor `json:"cursor,omitempty"`
}

// ScanEntries reads committed entries in the saved huddle route without
// activating the huddle. A missing conversation has no entries. A page that
// cannot cross the worker bridge returns an entry_page_too_large error.
func (w *Worker) ScanEntries(ctx context.Context, id, workspaceKey string, query EntryQuery, limit int, cursor EntryCursor) (EntryPage, error) {
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return EntryPage{}, err
	}
	r, err := w.call(ctx, p, command{
		Method: "scan_entries", HuddleID: id, WorkspaceKey: workspaceKey,
		EntryScan: &entryScan{Query: query, Limit: limit, Cursor: cursor},
	})
	if err != nil {
		return EntryPage{}, err
	}
	if r.EntryPage == nil {
		return EntryPage{}, &Error{"engine_error", "worker returned no entry page"}
	}
	return *r.EntryPage, nil
}
