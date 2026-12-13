package huddles

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/dector/pwk/server/internal/gitstats"
	"github.com/dector/pwk/server/pkg/go-durable"
)

func (h *handler) historyPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	huddle, err := h.store.Get(r.Context(), r.PathValue("uid"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if huddle.Lifecycle == "created" {
		writeJSON(w, http.StatusOK, durable.HistoryPreview{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var preview durable.HistoryPreview
	var state durable.State
	if huddle.Config != nil && huddle.Config.WorkspaceKey() != "" {
		if engine, ok := h.engine.(projectHistoryEngine); ok {
			preview, state, err = engine.HistoryPreviewForProject(ctx, huddle.UID, huddle.Config.WorkspaceKey())
		} else {
			err = &durable.Error{Code: "configuration", Message: "engine does not support project history"}
		}
	} else {
		preview, state, err = h.engine.HistoryPreview(ctx, huddle.UID)
	}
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
	writeJSON(w, http.StatusOK, historyWithActivity(preview, state))
}

func (h *handler) gitStats(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	huddle, err := h.store.Get(r.Context(), r.PathValue("uid"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	read := gitstats.Read
	if r.URL.Query().Get("view") == "sidebar" {
		read = gitstats.ReadSidebar
	}
	stats, err := read(ctx, huddle.CWD)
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

func (h *handler) readQueue(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	itemID := r.PathValue("itemID")
	if itemID != "" && !validQueueItemID(itemID) {
		writeError(w, http.StatusBadRequest, "invalid queue item ID")
		return
	}
	var offset int
	if raw := r.URL.Query().Get("offset"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 31)
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid queue offset")
			return
		}
		offset = int(n)
	}
	uid := r.PathValue("uid")
	huddle, err := h.store.Get(r.Context(), uid)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	queue, ok := h.engine.(promptQueueEngine)
	if !ok || huddle.Config == nil || huddle.Config.WorkspaceKey() == "" {
		writeError(w, http.StatusNotFound, "no queue for this huddle")
		return
	}
	if huddle.Lifecycle != "started" {
		if itemID != "" {
			writeError(w, http.StatusNotFound, "queued prompt not found")
		} else {
			writeJSON(w, http.StatusOK, []durable.QueuePreview{})
		}
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var result any
	if itemID == "" {
		result, err = queue.QueuePreviews(ctx, uid, huddle.Config.WorkspaceKey(), offset)
	} else {
		result, err = queue.QueueItem(ctx, uid, huddle.Config.WorkspaceKey(), itemID)
	}
	if err != nil {
		var engineErr *durable.Error
		if errors.As(err, &engineErr) && engineErr.Code == "not_active" {
			writeError(w, http.StatusConflict, "huddle is not connected")
		} else if errors.As(err, &engineErr) && engineErr.Code == "not_found" {
			writeError(w, http.StatusNotFound, "queued prompt not found")
		} else if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "queue lookup timed out")
		} else if !errors.Is(err, context.Canceled) {
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// Results are fetched from Durable history, not the bounded live transcript.
func (h *handler) toolResult(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	entryID := r.PathValue("entryId")
	if !durable.ValidEntryID(entryID) {
		writeError(w, http.StatusBadRequest, "invalid result entry ID")
		return
	}
	uid := r.PathValue("uid")
	// This is a read, not a huddle mutation. Get provides a consistent config
	// snapshot; a concurrent settings change is reported as a retryable conflict.
	huddle, err := h.store.Get(r.Context(), uid)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	if huddle.Lifecycle != "started" || huddle.Config == nil {
		writeError(w, http.StatusConflict, "huddle has not started")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	result, err := h.engine.ToolResult(ctx, uid, *huddle.Config, entryID)
	if err != nil {
		var engineErr *durable.Error
		if errors.As(err, &engineErr) {
			switch engineErr.Code {
			case "not_found":
				writeError(w, http.StatusNotFound, "tool result not found")
				return
			case "not_active", "busy":
				writeError(w, http.StatusConflict, "huddle state changed; retry the lookup")
				return
			case "configuration":
				writeError(w, http.StatusConflict, "huddle settings changed; retry the lookup")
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
