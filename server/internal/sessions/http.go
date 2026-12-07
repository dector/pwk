package sessions

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type handler struct {
	store *Store
}

func Register(mux *http.ServeMux, store *Store) {
	h := &handler{store: store}
	mux.HandleFunc("POST /sessions", h.create)
	mux.HandleFunc("GET /sessions", h.list)
	mux.HandleFunc("GET /sessions/{uid}", h.get)
	mux.HandleFunc("PATCH /sessions/{uid}", h.rename)
	mux.HandleFunc("DELETE /sessions/{uid}", h.delete)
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
	session, err := h.store.Create(r.Context(), title, cwd)
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Location", "/sessions/"+session.UID)
	writeJSON(w, http.StatusCreated, session)
}

func (h *handler) list(w http.ResponseWriter, r *http.Request) {
	sessions, err := h.store.List(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	session, err := h.store.Get(r.Context(), r.PathValue("uid"))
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
	session, err := h.store.Rename(r.Context(), r.PathValue("uid"), strings.TrimSpace(*input.Title))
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
	err := h.store.Delete(r.Context(), r.PathValue("uid"))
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
