package huddles

import (
	"context"
	"slices"
	"time"
)

const workerColumns = "request_id, prompt, started_at, child_uid, status, output"

func scanWorker(row interface{ Scan(...any) error }) (w workerEntry, err error) {
	err = row.Scan(&w.RequestID, &w.Prompt, &w.Timestamp, &w.ChildUID, &w.Status, &w.Output)
	return
}

func (s *Store) workerHistory(ctx context.Context, parent string) ([]workerEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+workerColumns+` FROM huddle_workers
		WHERE parent_uid = ? AND request_id NOT GLOB ? ORDER BY started_at DESC, rowid DESC LIMIT 20`, parent, agentWorkerPrefix+"*")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []workerEntry
	for rows.Next() {
		entry, err := scanWorker(rows)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	slices.Reverse(entries)
	return entries, rows.Err()
}

func (s *Store) workerEntry(ctx context.Context, parent, requestID string) (workerEntry, error) {
	return scanWorker(s.db.QueryRowContext(ctx, `SELECT `+workerColumns+`
		FROM huddle_workers WHERE parent_uid = ? AND request_id = ?`, parent, requestID))
}

func (s *Store) reserveWorker(ctx context.Context, parent, requestID, prompt string) (workerEntry, error) {
	entry := workerEntry{RequestID: requestID, Prompt: prompt, Timestamp: time.Now().UnixMilli(), Status: "running"}
	_, err := s.db.ExecContext(ctx, `INSERT INTO huddle_workers (parent_uid, request_id, prompt, started_at)
		VALUES (?, ?, ?, ?)`, parent, requestID, prompt, entry.Timestamp)
	return entry, err
}

func (s *Store) saveWorker(ctx context.Context, uid string, entry workerEntry) error {
	_, err := s.db.ExecContext(ctx, `UPDATE huddle_workers SET child_uid = ?, status = ?, output = ?
		WHERE parent_uid = ? AND request_id = ?`, entry.ChildUID, entry.Status, entry.Output, uid, entry.RequestID)
	return err
}
