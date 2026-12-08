package sessions

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pwk/server/internal/engine"
	"pwk/server/internal/gitstats"
)

type handler struct {
	store  *Store
	engine engine.Engine
}

func Register(mux *http.ServeMux, store *Store, e engine.Engine) {
	h := &handler{store: store, engine: e}
	mux.HandleFunc("POST /sessions", h.create)
	mux.HandleFunc("GET /sessions", h.list)
	mux.HandleFunc("GET /sessions/working", h.workingSessions)
	mux.HandleFunc("GET /sessions/{uid}", h.get)
	mux.HandleFunc("GET /sessions/{uid}/history-preview", h.historyPreview)
	mux.HandleFunc("GET /sessions/{uid}/git-stats", h.gitStats)
	mux.HandleFunc("GET /sessions/{uid}/tool-results/{entryId}", h.toolResult)
	mux.HandleFunc("PATCH /sessions/{uid}", h.rename)
	mux.HandleFunc("DELETE /sessions/{uid}", h.delete)
	mux.HandleFunc("POST /sessions/{uid}/archive", h.archive)
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title string `json:"title"`
		CWD   string `json:"cwd"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "body must be a JSON object with cwd and optional title")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, "body must contain exactly one JSON object")
		return
	}
	if strings.TrimSpace(input.CWD) == "" {
		writeError(w, http.StatusBadRequest, "cwd is required")
		return
	}
	cwd, err := filepath.Abs(input.CWD)
	if err != nil {
		writeError(w, http.StatusBadRequest, "cwd cannot be resolved to an absolute path")
		return
	}
	info, err := os.Stat(cwd)
	if err != nil || !info.IsDir() {
		writeError(w, http.StatusBadRequest, "cwd must be an existing directory on the server")
		return
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		title = filepath.Base(cwd)
	}
	config, err := h.engine.Preview(r.Context(), cwd)
	if err != nil {
		internalError(w, err)
		return
	}
	session, err := h.store.Create(r.Context(), title, cwd, config)
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Location", "/sessions/"+session.UID)
	writeJSON(w, http.StatusCreated, session)
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	archived := false
	var filter *bool = &archived
	switch r.URL.Query().Get("archived") {
	case "", "false":
	case "true":
		archived = true
	case "all":
		filter = nil
	default:
		writeError(w, http.StatusBadRequest, "archived must be false, true, or all")
		return
	}
	sessions, err := h.store.List(r.Context(), filter)
	if err != nil {
		internalError(w, err)
		return
	}
	for i, session := range sessions {
		sessions[i], err = h.ensureConfig(r.Context(), session)
		if err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (h *handler) workingSessions(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, h.engine.WorkingSessions())
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	session, err := h.store.Get(r.Context(), r.PathValue("uid"))
	if err == nil {
		session, err = h.ensureConfig(r.Context(), session)
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (h *handler) ensureConfig(ctx context.Context, session Session) (Session, error) {
	if session.Config != nil {
		return session, nil
	}
	config, err := h.engine.Preview(ctx, session.CWD)
	if err != nil {
		return Session{}, err
	}
	return h.store.EnsureConfig(ctx, session.UID, config)
}

func (h *handler) rename(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title *string `json:"title"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "body must be a JSON object with title only")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, "body must contain exactly one JSON object")
		return
	}
	if input.Title == nil || strings.TrimSpace(*input.Title) == "" {
		writeError(w, http.StatusBadRequest, "title must be a non-empty string")
		return
	}
	unlock, err := h.store.tryLockSession(r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusConflict, "session is busy")
		return
	}
	session, err := h.store.Rename(r.Context(), r.PathValue("uid"), strings.TrimSpace(*input.Title))
	unlock()
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (h *handler) archive(w http.ResponseWriter, r *http.Request) {
	unlock, err := h.store.tryLockSession(r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusConflict, "session is busy")
		return
	}
	defer unlock()
	session, err := h.store.SetArchived(r.Context(), r.PathValue("uid"), true)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, session)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	unlock, err := h.store.tryLockSession(r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusConflict, "session is busy")
		return
	}
	err = h.store.Delete(r.Context(), r.PathValue("uid"))
	unlock()
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) historyPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	session, err := h.store.Get(r.Context(), r.PathValue("uid"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if session.Lifecycle == "created" {
		writeJSON(w, http.StatusOK, engine.HistoryPreview{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	preview, err := h.engine.HistoryPreview(ctx, session.UID)
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusGatewayTimeout, "history preview timed out")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (h *handler) gitStats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	session, err := h.store.Get(r.Context(), r.PathValue("uid"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	stats, err := gitstats.Read(ctx, session.CWD)
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusGatewayTimeout, "git stats timed out")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Git *gitstats.Stats `json:"git"`
	}{Git: stats})
}

// Results are fetched from Durable history, not the bounded live transcript.
func (h *handler) toolResult(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	entryID := r.PathValue("entryId")
	if !engine.ValidEntryID(entryID) {
		writeError(w, http.StatusBadRequest, "invalid result entry ID")
		return
	}
	uid := r.PathValue("uid")
	// This is a read, not a session mutation. Get provides a consistent config
	// snapshot; a concurrent settings change is reported as a retryable conflict.
	session, err := h.store.Get(r.Context(), uid)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "session not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if session.Lifecycle != "started" || session.Config == nil {
		writeError(w, http.StatusConflict, "session has not started")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	result, err := h.engine.ToolResult(ctx, uid, *session.Config, entryID)
	if err != nil {
		var engineErr *engine.Error
		if errors.As(err, &engineErr) {
			switch engineErr.Code {
			case "not_found":
				writeError(w, http.StatusNotFound, "tool result not found")
				return
			case "not_active", "busy":
				writeError(w, http.StatusConflict, "session state changed; retry the lookup")
				return
			case "configuration":
				writeError(w, http.StatusConflict, "session settings changed; retry the lookup")
				return
			case "result_too_large":
				writeError(w, http.StatusRequestEntityTooLarge, "tool result exceeds response limit")
				return
			}
		}
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "tool result lookup timed out")
			return
		}
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func internalError(w http.ResponseWriter, err error) {
	slog.Error("session request failed", "error", err)
	writeError(w, http.StatusInternalServerError, "internal server error")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write JSON response", "error", err)
	}
}
