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
// A zero cursor starts a scan or indicates that there are no more results.
// Cursors are for in-process pagination and are not serialized with EntryPage.
type EntryCursor struct {
	token string
}

func (c EntryCursor) IsZero() bool { return c.token == "" }

type EntryPage struct {
	Items []EntryRecord `json:"items"`
	Next  EntryCursor   `json:"-"`
}

type entryScan struct {
	Query  EntryQuery      `json:"query"`
	Limit  int             `json:"limit"`
	Cursor json.RawMessage `json:"cursor,omitempty"`
}

type entryScanPage struct {
	Items []EntryRecord   `json:"items"`
	Next  json.RawMessage `json:"next,omitempty"`
}

// EntryReader reads pages of committed entries.
type EntryReader interface {
	Entries(ctx context.Context, query EntryQuery, limit int, cursor EntryCursor) (EntryPage, error)
}

// Entries reads committed entries for this conversation without reactivating it.
func (c *Conversation) Entries(ctx context.Context, query EntryQuery, limit int, cursor EntryCursor) (EntryPage, error) {
	return c.worker.scanEntries(ctx, c.process, c.routeID, c.config.WorkspaceKey(), c.identity, query, limit, cursor)
}

type committedHistory struct {
	worker       *Worker
	routeID      string
	workspaceKey string
}

// CommittedHistory reads the saved route without activating it. A genuinely
// missing conversation has no entries.
func (w *Worker) CommittedHistory(routeID, workspaceKey string) EntryReader {
	return committedHistory{worker: w, routeID: routeID, workspaceKey: workspaceKey}
}

func (h committedHistory) Entries(ctx context.Context, query EntryQuery, limit int, cursor EntryCursor) (EntryPage, error) {
	w := h.worker
	w.mu.Lock()
	p, err := w.startLocked()
	w.mu.Unlock()
	if err != nil {
		return EntryPage{}, err
	}
	return w.scanEntries(ctx, p, h.routeID, h.workspaceKey, conversationIdentity{}, query, limit, cursor)
}

// ScanEntries reads committed entries in the saved huddle route without
// activating the huddle. A missing conversation has no entries. A page that
// cannot cross the worker bridge returns an entry_page_too_large error.
func (w *Worker) ScanEntries(ctx context.Context, id, workspaceKey string, query EntryQuery, limit int, cursor EntryCursor) (EntryPage, error) {
	return w.CommittedHistory(id, workspaceKey).Entries(ctx, query, limit, cursor)
}

func (w *Worker) scanEntries(ctx context.Context, p *process, routeID, workspaceKey string, expected conversationIdentity, query EntryQuery, limit int, cursor EntryCursor) (EntryPage, error) {
	r, err := w.call(ctx, p, command{
		Method: "scan_entries", HuddleID: routeID, WorkspaceKey: workspaceKey, conversationIdentity: expected,
		EntryScan: &entryScan{Query: query, Limit: limit, Cursor: json.RawMessage(cursor.token)},
	})
	if err != nil {
		return EntryPage{}, err
	}
	if r.EntryPage == nil {
		return EntryPage{}, &Error{"engine_error", "worker returned no entry page"}
	}
	return EntryPage{Items: r.EntryPage.Items, Next: EntryCursor{token: string(r.EntryPage.Next)}}, nil
}
