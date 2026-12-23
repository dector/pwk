package huddles

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkhistory"
)

func modelUnavailableSnapshot(ctx context.Context, engine Engine, huddle Huddle) chatStateFrame {
	state := chatState{Status: "read_only", Error: "Saved model unavailable: " + huddle.Config.Model, Messages: []chatMessage{}}
	provider, ok := engine.(pwkhistory.Provider)
	var read sharedTranscriptReader
	if ok {
		read = provider.PWKHistory().SharedTranscript
	}
	if read == nil {
		state.Error += " · Saved transcript unavailable"
	} else if entries, err := read(ctx, huddle.UID, huddle.Config.WorkspaceKey()); err != nil {
		slog.Warn("load read-only transcript", "uid", huddle.UID, "error", err)
		state.Error += " · Could not load saved transcript"
	} else {
		for i, entry := range entries {
			role, text := entry.Role, entry.Text
			if entry.Tool != "" {
				role += ": " + entry.Tool
			}
			if entry.IsError {
				role += " (error)"
			}
			state.Messages = append(state.Messages, chatMessage{
				ID: fmt.Sprintf("saved-%d", i), Role: role, Content: text, Timestamp: entry.Timestamp,
			})
		}
	}
	return chatStateFrame{Type: "snapshot", State: state}
}

func (h *handler) transcript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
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
	entries := []pwkhistory.TranscriptEntry{}
	if huddle.Lifecycle == "started" && r.Method != http.MethodHead {
		if usesUFO(huddle.Config) {
			entries, err = h.store.ufo.transcript(ctx, huddle.Config)
		} else {
			provider, ok := h.engine.(pwkhistory.Provider)
			if !ok {
				writeError(w, http.StatusNotImplemented, "transcript unavailable")
				return
			}
			read := provider.PWKHistory().SharedTranscript
			if read == nil {
				writeError(w, http.StatusNotImplemented, "transcript unavailable")
				return
			}
			entries, err = read(ctx, huddle.UID, huddle.Config.WorkspaceKey())
		}
		if err != nil {
			var engineErr *durable.Error
			switch {
			case errors.Is(err, context.DeadlineExceeded):
				writeError(w, http.StatusGatewayTimeout, "transcript timed out")
			case errors.As(err, &engineErr) && engineErr.Code == "transcript_too_large":
				writeError(w, http.StatusRequestEntityTooLarge, "transcript is too large to display")
			default:
				internalError(w, err)
			}
			return
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Title   string                       `json:"title"`
		Entries []pwkhistory.TranscriptEntry `json:"entries"`
	}{Title: huddle.Title, Entries: entries})
}
