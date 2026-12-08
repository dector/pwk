package huddles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode"
)

const maxDraftText = 64 << 10

type draftVersion struct {
	Text     string `json:"text"`
	Revision int64  `json:"revision"`
}

func (s *Store) draft(ctx context.Context, uid string) (draftVersion, error) {
	var draft draftVersion
	err := s.db.QueryRowContext(ctx, `SELECT draft_text, draft_revision FROM huddles WHERE uid = ? AND deleted_at IS NULL`, uid).
		Scan(&draft.Text, &draft.Revision)
	return draft, err
}

func (s *Store) saveDraft(ctx context.Context, uid string, base int64, text string) (draftVersion, bool, error) {
	var draft draftVersion
	// Keep the revision even after clearing, so an offline client cannot
	// resurrect a cleared draft with a stale write.
	err := s.db.QueryRowContext(ctx, `UPDATE huddles
		SET draft_revision = draft_revision + (draft_text <> ?), draft_text = ?
		WHERE uid = ? AND deleted_at IS NULL AND draft_revision = ?
		RETURNING draft_text, draft_revision`, text, text, uid, base).Scan(&draft.Text, &draft.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		draft, err = s.draft(ctx, uid)
		return draft, false, err
	}
	return draft, err == nil, err
}

func (h *handler) getDraft(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	draft, err := h.store.draft(r.Context(), r.PathValue("uid"))
	writeDraft(w, http.StatusOK, draft, err)
}

func (h *handler) putDraft(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	r.Body = http.MaxBytesReader(w, r.Body, 6*maxDraftText+1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input struct {
		BaseRevision *int64  `json:"base_revision"`
		Text         *string `json:"text"`
	}
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF ||
		input.BaseRevision == nil || *input.BaseRevision < 0 || input.Text == nil {
		writeError(w, http.StatusBadRequest, "expected text and a non-negative base_revision")
		return
	}
	if len(*input.Text) > maxDraftText {
		writeError(w, http.StatusRequestEntityTooLarge, "draft text exceeds 64 KiB")
		return
	}
	if strings.ContainsFunc(*input.Text, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
		writeError(w, http.StatusBadRequest, "draft text cannot contain control characters other than newlines")
		return
	}
	draft, saved, err := h.store.saveDraft(r.Context(), r.PathValue("uid"), *input.BaseRevision, *input.Text)
	status := http.StatusOK
	if !saved {
		status = http.StatusConflict
	}
	writeDraft(w, status, draft, err)
}

func writeDraft(w http.ResponseWriter, status int, draft draftVersion, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
	} else if err != nil {
		internalError(w, err)
	} else {
		writeJSON(w, status, draft)
	}
}
