package apiv2

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/dector/pwk/server/internal/huddles"
)

type huddleListItem struct {
	UID         string      `json:"uid"`
	Title       string      `json:"title"`
	Project     *projectRef `json:"project"`
	CreatedAt   time.Time   `json:"created_at"`
	HasDraft    bool        `json:"has_draft"`
	IsArchived  bool        `json:"archived"`
	IsCompleted bool        `json:"completed"`
	IsHeadless  bool        `json:"headless"`
}

type projectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func Register(mux *http.ServeMux, store *huddles.Store) {
	mux.HandleFunc("GET /v2/huddles", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query["project_id"]) > 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expected a valid query with at most one project_id"})
			return
		}

		summaries, err := store.ListSummaries(r.Context(), query.Get("project_id"))
		if err != nil {
			slog.Error("list v2 huddles", "error", err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal server error"})
			return
		}
		items := make([]huddleListItem, 0, len(summaries))
		for _, summary := range summaries {
			item := huddleListItem{
				UID:         summary.UID,
				Title:       summary.Title,
				CreatedAt:   summary.CreatedAt,
				HasDraft:    summary.HasDraft,
				IsArchived:  summary.IsArchived,
				IsCompleted: summary.IsCompleted,
				IsHeadless:  summary.IsHeadless,
			}
			if summary.ProjectID != "" {
				item.Project = &projectRef{ID: summary.ProjectID, Name: summary.ProjectName}
			}
			items = append(items, item)
		}
		writeJSON(w, http.StatusOK, struct {
			Items []huddleListItem `json:"items"`
		}{Items: items})
	})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write v2 response", "error", err)
	}
}
