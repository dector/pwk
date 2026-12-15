package huddles

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"
)

const runErrorLogLimit = 100

type runErrorEntry struct {
	Timestamp int64  `json:"timestamp"`
	Message   string `json:"message"`
}

// RecordRunError reports whether the failure was newly recorded.
func (s *Store) RecordRunError(ctx context.Context, uid, failureID, message string) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	// Reopening a huddle can surface the same durable failure again.
	result, err := tx.ExecContext(ctx, `
		INSERT INTO huddle_run_errors (huddle_uid, failure_id, observed_at, message)
		SELECT uid, ?, ?, ? FROM huddles WHERE uid = ? AND deleted_at IS NULL
		ON CONFLICT(huddle_uid, failure_id) DO NOTHING`, failureID, time.Now().UnixMilli(), message, uid)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM huddle_run_errors WHERE rowid IN (
			SELECT rowid FROM huddle_run_errors WHERE huddle_uid = ? ORDER BY rowid DESC LIMIT -1 OFFSET ?
		)`, uid, runErrorLogLimit); err != nil {
		return false, err
	}
	err = tx.Commit()
	return err == nil, err
}

func (h *handler) runErrorLog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	uid := r.PathValue("uid")
	if _, err := h.store.Get(ctx, uid); errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	} else if err != nil {
		internalError(w, err)
		return
	}
	rows, err := h.store.db.QueryContext(ctx, `
		SELECT observed_at, message FROM huddle_run_errors WHERE huddle_uid = ? ORDER BY rowid DESC`, uid)
	if err != nil {
		internalError(w, err)
		return
	}
	defer rows.Close()
	entries := []runErrorEntry{}
	for rows.Next() {
		var entry runErrorEntry
		if err := rows.Scan(&entry.Timestamp, &entry.Message); err != nil {
			internalError(w, err)
			return
		}
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entries)
}
