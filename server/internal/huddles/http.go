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
	"slices"
	"strings"
	"time"
)

type handler struct {
	store           *Store
	engine          Engine
	status          *queueStatus
	pollQueueCounts func(context.Context, map[string][]string) (map[string]int, error)
}

// RegisterOptions configures optional HTTP features.
type RegisterOptions struct {
	AllowQueuePolling bool
}

// Register installs the HTTP routes and returns a function to close the status sockets.
func Register(mux *http.ServeMux, store *Store, e Engine, options RegisterOptions) func() {
	h := &handler{store: store, engine: e}
	status := policyOperations(e).QueueStatus
	if options.AllowQueuePolling {
		h.pollQueueCounts = status.QueueCounts
	}
	closeStatus := func() {}
	if status.QueueCounts != nil && status.ObserveQueueCounts != nil {
		h.status = newQueueStatus(store.queueProjects, status)
		mux.HandleFunc("GET /huddles/status", h.status.connect)
		activity, stopActivity := newActivityStatus(h.status.ctx, store, e)
		h.status.activity = activity
		h.status.previewSource, _ = e.(previewStateSource)
		closeStatus = func() {
			h.status.close()
			stopActivity()
		}
	}
	mux.HandleFunc("POST /huddles", h.create)
	mux.HandleFunc("GET /huddles", h.list)
	mux.HandleFunc("GET /huddles/working", h.workingHuddles)
	mux.HandleFunc("GET /huddles/{uid}", h.get)
	mux.HandleFunc("GET /huddles/{uid}/share", h.shareStatus)
	mux.HandleFunc("PUT /huddles/{uid}/share", h.enableShare)
	mux.HandleFunc("DELETE /huddles/{uid}/share", h.disableShare)
	mux.HandleFunc("GET /huddles/{uid}/draft", h.getDraft)
	mux.HandleFunc("GET /huddles/{uid}/log", h.runErrorLog)
	mux.HandleFunc("GET /huddles/{uid}/queue", h.readQueue)
	mux.HandleFunc("GET /huddles/{uid}/queue/{itemID}", h.readQueue)
	mux.HandleFunc("PUT /huddles/{uid}/draft", h.putDraft)
	mux.HandleFunc("GET /huddles/{uid}/history-preview", h.historyPreview)
	mux.HandleFunc("GET /huddles/{uid}/git-stats", h.gitStats)
	mux.HandleFunc("GET /huddles/{uid}/tool-results/{entryId}", h.toolResult)
	mux.HandleFunc("PATCH /huddles/{uid}", h.rename)
	mux.HandleFunc("PUT /huddles/{uid}/headless", h.setHeadless)
	mux.HandleFunc("DELETE /huddles/{uid}", h.delete)
	mux.HandleFunc("POST /huddles/{uid}/fork", h.fork)
	mux.HandleFunc("POST /huddles/{uid}/archive", h.archive)
	mux.HandleFunc("POST /huddles/{uid}/complete", h.complete)
	return closeStatus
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
	if input.Model != "" {
		input.Model = normalizeModelID(input.Model)
		if !validSettingsModel(input.Model) {
			writeError(w, http.StatusBadRequest, invalidSettingsModel)
			return
		}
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
	if projectUUID == "" {
		config.DirectoryKey = directoryKey(cwd)
	}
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

func huddleRunLists(statuses map[string]string) (working, failed []string) {
	working, failed = []string{}, []string{}
	for uid, status := range statuses {
		switch status {
		case "running":
			working = append(working, uid)
		case "failed":
			failed = append(failed, uid)
		}
	}
	slices.Sort(working)
	slices.Sort(failed)
	return working, failed
}

// Deprecated: use the /huddles/status WebSocket.
func (h *handler) workingHuddles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Deprecation", "@1797206400") // 2026-12-14 UTC
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("attention") != "true" {
		working, _ := huddleRunLists(h.engine.LiveRunStatuses())
		writeJSON(w, http.StatusOK, working)
		return
	}
	attention, err := h.store.attentionHuddles(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	working, failed := huddleRunLists(h.engine.LiveRunStatuses())
	status := struct {
		Working            []string        `json:"working"`
		Failed             []string        `json:"failed"`
		Attention          []string        `json:"needs_attention"`
		QueueCounts        *map[string]int `json:"queue_counts,omitempty"`
		ChildCounts        *map[string]int `json:"child_counts,omitempty"`
		ChildRunningCounts *map[string]int `json:"child_running_counts,omitempty"`
	}{Working: working, Failed: failed, Attention: attention}
	if r.URL.Query().Get("children") == "true" {
		total, running, err := h.store.childCounts(r.Context(), status.Working)
		if err != nil {
			slog.Debug("load sub-huddle counts", "error", err)
		} else {
			status.ChildCounts, status.ChildRunningCounts = &total, &running
		}
	}
	if read := h.pollQueueCounts; read != nil && r.URL.Query().Get("queue") == "true" {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		projects, err := h.store.queueProjects(ctx)
		if err == nil {
			var counts map[string]int
			counts, err = read(ctx, projects)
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

func (h *handler) setHeadless(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Headless *bool `json:"headless"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Headless == nil {
		writeError(w, http.StatusBadRequest, "body must be a JSON object with a headless boolean")
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		writeError(w, http.StatusBadRequest, "body must contain exactly one JSON object")
		return
	}
	err := h.store.setHeadless(r.Context(), r.PathValue("uid"), *input.Headless)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "non-archived top-level huddle not found")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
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
	uid := r.PathValue("uid")
	err = h.store.Delete(r.Context(), uid)
	if err == nil && h.status != nil {
		h.status.remove(uid)
	}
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
