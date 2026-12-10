package huddles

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
	"strconv"
	"strings"
	"time"

	"github.com/dector/pwk/server/internal/gitstats"
	"github.com/dector/pwk/server/pkg/pidur"
)

type handler struct {
	store  *Store
	engine Engine
}

func Register(mux *http.ServeMux, store *Store, e Engine) {
	h := &handler{store: store, engine: e}
	mux.HandleFunc("POST /huddles", h.create)
	mux.HandleFunc("GET /huddles", h.list)
	mux.HandleFunc("GET /huddles/working", h.workingHuddles)
	mux.HandleFunc("GET /huddles/{uid}", h.get)
	mux.HandleFunc("GET /huddles/{uid}/draft", h.getDraft)
	mux.HandleFunc("GET /huddles/{uid}/queue", h.readQueue)
	mux.HandleFunc("GET /huddles/{uid}/queue/{itemID}", h.readQueue)
	mux.HandleFunc("PUT /huddles/{uid}/draft", h.putDraft)
	mux.HandleFunc("GET /huddles/{uid}/history-preview", h.historyPreview)
	mux.HandleFunc("GET /huddles/{uid}/git-stats", h.gitStats)
	mux.HandleFunc("GET /huddles/{uid}/tool-results/{entryId}", h.toolResult)
	mux.HandleFunc("PATCH /huddles/{uid}", h.rename)
	mux.HandleFunc("DELETE /huddles/{uid}", h.delete)
	mux.HandleFunc("POST /huddles/{uid}/fork", h.fork)
	mux.HandleFunc("POST /huddles/{uid}/archive", h.archive)
	mux.HandleFunc("POST /huddles/{uid}/complete", h.complete)
}

func (h *handler) create(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title         string `json:"title"`
		CWD           string `json:"cwd"`
		Preset        string `json:"preset"`
		ParentUID     string `json:"parent_uid"`
		Headless      bool   `json:"headless"`
		Model         string `json:"model"`
		ThinkingLevel string `json:"thinking_level"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "body must be a JSON object with cwd and optional title, preset, headless, parent_uid, model, and thinking_level")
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
	switch input.Preset {
	case "", "bare", "basic":
	default:
		writeError(w, http.StatusBadRequest, "preset must be bare or basic")
		return
	}
	if input.Model != "" && !validSettingsModel(input.Model) {
		writeError(w, http.StatusBadRequest, invalidSettingsModel)
		return
	}
	if input.ThinkingLevel != "" && !validThinkingLevel(input.ThinkingLevel) {
		writeError(w, http.StatusBadRequest, "thinking_level must be off, minimal, low, medium, high, xhigh, or max")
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
	projectUUID, err := discoverProjectUUID(cwd)
	if err != nil {
		writeError(w, http.StatusBadRequest, "repository "+projectFile+": "+err.Error())
		return
	}
	config, err := h.engine.Preview(r.Context(), cwd)
	if err != nil {
		internalError(w, err)
		return
	}
	if input.Preset == "basic" {
		config = withBasicPreset(config)
	}
	if input.ParentUID != "" && (input.Model == "" || input.ThinkingLevel == "") {
		parent, err := h.store.Get(r.Context(), input.ParentUID)
		if errors.Is(err, sql.ErrNoRows) {
			writeError(w, http.StatusNotFound, "parent huddle not found")
			return
		}
		if err != nil {
			internalError(w, err)
			return
		}
		if parent.Config == nil {
			// Legacy huddles without saved config use their own preview defaults.
			preview, err := h.engine.Preview(r.Context(), parent.CWD)
			if err != nil {
				internalError(w, err)
				return
			}
			parent.Config = &preview
		}
		config.Model, config.ThinkingLevel = parent.Config.Model, parent.Config.ThinkingLevel
	}
	if input.Model != "" {
		config.Model = input.Model
	}
	if input.ThinkingLevel != "" {
		config.ThinkingLevel = input.ThinkingLevel
	}
	project, warning := huddleProject(cwd)
	config.ProjectName = project
	config.ProjectUUID = projectUUID
	huddle, err := h.store.create(r.Context(), title, cwd, config, input.Headless, input.ParentUID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "parent huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	huddle.ProjectWarning = warning
	w.Header().Set("Location", "/huddles/"+huddle.UID)
	writeJSON(w, http.StatusCreated, huddle)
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
	completedOnly := false
	switch r.URL.Query().Get("completed") {
	case "":
	case "true":
		completedOnly = true
	default:
		writeError(w, http.StatusBadRequest, "completed must be true or omitted")
		return
	}
	parentUID := r.URL.Query().Get("parent_uid")
	topLevel := r.URL.Query().Get("top_level") == "true"
	if topLevel && parentUID != "" {
		writeError(w, http.StatusBadRequest, "top_level and parent_uid cannot be combined")
		return
	}
	huddles, err := h.store.list(r.Context(), filter, completedOnly, parentUID, topLevel)
	if err != nil {
		internalError(w, err)
		return
	}
	for i, huddle := range huddles {
		huddles[i], err = h.ensureConfig(r.Context(), huddle)
		if err != nil {
			internalError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, huddles)
}

func (h *handler) workingHuddles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("attention") != "true" {
		writeJSON(w, http.StatusOK, h.engine.WorkingHuddles())
		return
	}
	attention, err := h.store.attentionHuddles(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	status := struct {
		pidur.HuddleActivity
		Attention   []string        `json:"needs_attention"`
		QueueCounts *map[string]int `json:"queue_counts,omitempty"`
		ChildCounts *map[string]int `json:"child_counts,omitempty"`
	}{HuddleActivity: h.engine.HuddleActivity(), Attention: attention}
	if r.URL.Query().Get("children") == "true" {
		counts, err := h.store.childCounts(r.Context())
		if err != nil {
			slog.Debug("load sub-huddle counts", "error", err)
		} else {
			status.ChildCounts = &counts
		}
	}
	if engine, ok := h.engine.(interface {
		QueueCounts(context.Context, map[string][]string) (map[string]int, error)
	}); ok && r.URL.Query().Get("queue") == "true" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		projects, err := h.store.queueProjects(ctx)
		if err == nil {
			var counts map[string]int
			counts, err = engine.QueueCounts(ctx, projects)
			if err == nil && counts != nil {
				status.QueueCounts = &counts
			}
		}
		if err != nil {
			slog.Debug("load huddle queue counts", "error", err)
		}
	}
	writeJSON(w, http.StatusOK, status)
}

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	huddle, err := h.store.Get(r.Context(), r.PathValue("uid"))
	if err == nil {
		huddle, err = h.ensureConfig(r.Context(), huddle)
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, huddle)
}

func (h *handler) ensureConfig(ctx context.Context, huddle Huddle) (Huddle, error) {
	if huddle.Config != nil {
		return huddle, nil
	}
	config, err := h.engine.Preview(ctx, huddle.CWD)
	if err != nil {
		return Huddle{}, err
	}
	return h.store.EnsureConfig(ctx, huddle.UID, config)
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
	unlock, err := h.store.tryLockHuddle(r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusConflict, "huddle is busy")
		return
	}
	huddle, err := h.store.Rename(r.Context(), r.PathValue("uid"), strings.TrimSpace(*input.Title))
	unlock()
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, huddle)
}

func (h *handler) archive(w http.ResponseWriter, r *http.Request) {
	unlock, err := h.store.tryLockHuddle(r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusConflict, "huddle is busy")
		return
	}
	defer unlock()
	huddle, err := h.store.SetArchived(r.Context(), r.PathValue("uid"), true)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, huddle)
}

func (h *handler) complete(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("uid")
	unlock, err := h.store.tryLockHuddle(uid)
	if err != nil {
		writeError(w, http.StatusConflict, "huddle is busy")
		return
	}
	defer unlock()
	err = h.store.Complete(r.Context(), uid)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) delete(w http.ResponseWriter, r *http.Request) {
	unlock, err := h.store.tryLockHuddle(r.PathValue("uid"))
	if err != nil {
		writeError(w, http.StatusConflict, "huddle is busy")
		return
	}
	err = h.store.Delete(r.Context(), r.PathValue("uid"))
	unlock()
	if errors.Is(err, errHuddleHasChildren) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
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
		writeJSON(w, http.StatusOK, pidur.HistoryPreview{})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var preview pidur.HistoryPreview
	if huddle.Config != nil && huddle.Config.ProjectUUID != "" {
		if engine, ok := h.engine.(projectHistoryEngine); ok {
			preview, err = engine.HistoryPreviewForProject(ctx, huddle.UID, huddle.Config.ProjectUUID)
		} else {
			err = &pidur.Error{Code: "configuration", Message: "engine does not support project history"}
		}
	} else {
		preview, err = h.engine.HistoryPreview(ctx, huddle.UID)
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
	writeJSON(w, http.StatusOK, preview)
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
	if !ok || huddle.Config == nil || huddle.Config.ProjectUUID == "" {
		writeError(w, http.StatusNotFound, "no queue for this huddle")
		return
	}
	if huddle.Lifecycle != "started" {
		if itemID != "" {
			writeError(w, http.StatusNotFound, "queued prompt not found")
		} else {
			writeJSON(w, http.StatusOK, []pidur.QueuePreview{})
		}
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var result any
	if itemID == "" {
		result, err = queue.QueuePreviews(ctx, uid, huddle.Config.ProjectUUID, offset)
	} else {
		result, err = queue.QueueItem(ctx, uid, huddle.Config.ProjectUUID, itemID)
	}
	if err != nil {
		var engineErr *pidur.Error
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
	if !pidur.ValidEntryID(entryID) {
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
		var engineErr *pidur.Error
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

func internalError(w http.ResponseWriter, err error) {
	slog.Error("huddle request failed", "error", err)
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
