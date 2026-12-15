package huddles

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

type titleSuggester interface {
	SuggestTitle(context.Context, string) (string, error)
}

func (h *handler) suggestTitle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 9*time.Second)
	defer cancel()
	huddle, err := h.store.Get(ctx, r.PathValue("uid"))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	suggester, ok := h.engine.(titleSuggester)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "Titler is unavailable")
		return
	}
	noMessage := func() { writeError(w, http.StatusConflict, "no saved user message to title") }
	if huddle.Lifecycle == "created" {
		noMessage()
		return
	}
	var workspaceKey string
	if huddle.Config != nil {
		workspaceKey = huddle.Config.WorkspaceKey()
	}
	preview, err := readHistoryPreview(ctx, h.engine, huddle.UID, workspaceKey, false)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "history preview timed out")
		} else if r.Context().Err() == nil {
			internalError(w, err)
		}
		return
	}
	first := preview.First
	if first == nil || first.Role != "user" || strings.TrimSpace(first.Text) == "" {
		noMessage()
		return
	}
	title, err := suggester.SuggestTitle(ctx, limitHistoryText(first.Text, historyTextLimit))
	if r.Context().Err() != nil {
		return
	}
	var engineErr *durable.Error
	switch {
	case errors.As(err, &engineErr) && engineErr.Code == "titler_unavailable":
		writeError(w, http.StatusServiceUnavailable, "enable Titler for the PWK client in Ruta")
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "Titler timed out")
	case err != nil:
		writeError(w, http.StatusBadGateway, "could not generate a title with Ruta")
	default:
		writeJSON(w, http.StatusOK, map[string]string{"title": title})
	}
}
