package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	gonanoid "github.com/matoous/go-nanoid/v2"
)

type forkEngine interface {
	Fork(ctx context.Context, source, destination string, config durable.Config, entryID, role string) (string, error)
}

type forkSelection struct {
	RequestID string `json:"requestId"`
	EntryID   string `json:"entryId"`
	Role      string `json:"role"`
}

type forkOperation struct {
	forkSelection
	destination, title, config string
	completed                  bool
}

var forkRequestID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func (s *Store) forkOperation(ctx context.Context, source, requestID string) (forkOperation, error) {
	op := forkOperation{forkSelection: forkSelection{RequestID: requestID}}
	err := s.db.QueryRowContext(ctx, `SELECT entry_id, role, destination_uid, title, config, completed
		FROM huddle_forks WHERE source_uid = ? AND request_id = ?`, source, requestID).
		Scan(&op.EntryID, &op.Role, &op.destination, &op.title, &op.config, &op.completed)
	return op, err
}

func (s *Store) reserveFork(ctx context.Context, source Huddle, selection forkSelection) (forkOperation, error) {
	id, err := gonanoid.Generate(uidAlphabet, uidLength)
	if err != nil {
		return forkOperation{}, err
	}
	config, err := json.Marshal(source.Config)
	if err != nil {
		return forkOperation{}, err
	}
	// Use a disjoint namespace from regular huddle IDs. The source's saved
	// config travels with the reservation, even if a retry follows a settings change.
	_, err = s.db.ExecContext(ctx, `INSERT INTO huddle_forks
		(source_uid, request_id, entry_id, role, destination_uid, title, config) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(source_uid, request_id) DO NOTHING`,
		source.UID, selection.RequestID, selection.EntryID, selection.Role, "fork-"+id, source.Title+" (Fork)", string(config))
	if err != nil {
		return forkOperation{}, err
	}
	return s.forkOperation(ctx, source.UID, selection.RequestID)
}

func (s *Store) publishFork(ctx context.Context, op forkOperation, cwd, draft string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE huddle_forks SET completed = 1 WHERE destination_uid = ? AND completed = 0`, op.destination)
	if err != nil {
		return err
	}
	changed, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 1 {
		now := time.Now().UTC().Format(timestampLayout)
		_, err = tx.ExecContext(ctx, `INSERT INTO huddles
			(uid, title, cwd, lifecycle, config, created_at, updated_at, draft_text, draft_revision)
			VALUES (?, ?, ?, 'started', ?, ?, ?, ?, (? <> ''))`,
			op.destination, op.title, cwd, op.config, now, now, draft, draft)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (h *handler) fork(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	engine, supported := h.engine.(forkEngine)
	if !supported {
		writeError(w, http.StatusConflict, "This server does not support forks")
		return
	}
	var input forkSelection
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || !forkRequestID.MatchString(input.RequestID) ||
		!durable.ValidEntryID(input.EntryID) || (input.Role != "user" && input.Role != "assistant") {
		writeError(w, http.StatusBadRequest, "expected requestId, a durable entryId, and user or assistant role")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	source := r.PathValue("uid")
	unlock, err := h.store.lockHuddle(ctx, source)
	if err != nil {
		writeError(w, http.StatusGatewayTimeout, "Fork timed out; retry the same request")
		return
	}
	defer unlock()

	op, err := h.store.forkOperation(ctx, source, input.RequestID)
	if errors.Is(err, sql.ErrNoRows) {
		var original Huddle
		original, err = h.store.Get(ctx, source)
		if err == nil {
			if original.Lifecycle != "started" || original.Config == nil || usesUFO(original.Config) || original.Config.WorkspaceKey() == "" {
				writeError(w, http.StatusConflict, "This huddle does not support forks")
				return
			}
			op, err = h.store.reserveFork(ctx, original, input)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if op.forkSelection != input {
		writeError(w, http.StatusConflict, "Fork request ID was already used for a different selection")
		return
	}
	status := http.StatusOK
	if !op.completed {
		var config durable.Config
		if err := json.Unmarshal([]byte(op.config), &config); err != nil {
			internalError(w, err)
			return
		}
		draft, err := engine.Fork(ctx, source, op.destination, config, op.EntryID, op.Role)
		if err != nil {
			var workerErr *durable.Error
			switch {
			case errors.As(err, &workerErr) && workerErr.Code == "fork_ineligible":
				writeError(w, http.StatusUnprocessableEntity, workerErr.Message)
			case errors.Is(err, context.DeadlineExceeded):
				writeError(w, http.StatusGatewayTimeout, "Fork timed out; retry the same request")
			default:
				internalError(w, err)
			}
			return
		}
		if len(draft) > maxDraftText || strings.ContainsFunc(draft, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
			internalError(w, errors.New("worker returned an unrepresentable fork draft"))
			return
		}
		if err := h.store.publishFork(ctx, op, config.CWD, draft); err != nil {
			internalError(w, err)
			return
		}
		status = http.StatusCreated
	}
	result, err := h.store.Get(ctx, op.destination)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "fork was deleted")
	} else if err != nil {
		internalError(w, err)
	} else {
		w.Header().Set("Location", "/huddles/"+result.UID)
		writeJSON(w, status, result)
	}
}
