package huddles

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	"github.com/dector/pwk/server/pkg/pidur"
)

const sharePath = "/share/"

type sharedTranscriptReader interface {
	SharedTranscript(context.Context, string, string) ([]pidur.TranscriptEntry, error)
}

// RegisterSharedPage exposes only the token-protected browser view, outside the
// protocol-header middleware used by the management API.
func RegisterSharedPage(mux *http.ServeMux, store *Store, reader sharedTranscriptReader) {
	mux.HandleFunc("GET "+sharePath+"{token}", func(w http.ResponseWriter, r *http.Request) {
		serveSharedPage(w, r, store, reader)
	})
}

func (h *handler) shareStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var token string
	err := h.store.db.QueryRowContext(r.Context(), `SELECT COALESCE(share_token, '') FROM huddles WHERE uid = ? AND deleted_at IS NULL`, r.PathValue("uid")).Scan(&token)
	writeShareStatus(w, token, err)
}

func (h *handler) enableShare(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var token string
	err := h.store.db.QueryRowContext(r.Context(), `
		UPDATE huddles SET share_token = COALESCE(share_token, ?)
		WHERE uid = ? AND deleted_at IS NULL RETURNING share_token`, rand.Text(), r.PathValue("uid")).Scan(&token)
	writeShareStatus(w, token, err)
}

func (h *handler) disableShare(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var uid string
	err := h.store.db.QueryRowContext(r.Context(), `
		UPDATE huddles SET share_token = NULL WHERE uid = ? AND deleted_at IS NULL RETURNING uid`, r.PathValue("uid")).Scan(&uid)
	writeShareStatus(w, "", err)
}

func writeShareStatus(w http.ResponseWriter, token string, err error) {
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "huddle not found")
	} else if err != nil {
		internalError(w, err)
	} else {
		path := ""
		if token != "" {
			path = sharePath + token
		}
		writeJSON(w, http.StatusOK, struct {
			Path string `json:"path"`
		}{path})
	}
}

func serveSharedPage(w http.ResponseWriter, r *http.Request, store *Store, reader sharedTranscriptReader) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	token := r.PathValue("token")
	if len(token) != 26 {
		http.NotFound(w, r)
		return
	}
	h, err := scanHuddle(store.db.QueryRowContext(ctx, `SELECT `+huddleColumns+` FROM huddles WHERE share_token = ? AND deleted_at IS NULL`, token))
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "Could not load shared huddle", http.StatusInternalServerError)
		return
	}
	page := struct {
		Title, Model, Instructions string
		CreatedAt, UpdatedAt       time.Time
		Entries                    []pidur.TranscriptEntry
	}{Title: h.Title, CreatedAt: h.CreatedAt, UpdatedAt: h.UpdatedAt}
	var workspaceKey string
	if h.Config != nil {
		workspaceKey = h.Config.WorkspaceKey()
		page.Model, page.Instructions = h.Config.Model, h.Config.SystemPrompt
	}
	if h.Lifecycle == "started" && r.Method != http.MethodHead {
		page.Entries, err = reader.SharedTranscript(ctx, h.UID, workspaceKey)
		if err != nil {
			var engineErr *pidur.Error
			if errors.As(err, &engineErr) && engineErr.Code == "transcript_too_large" {
				http.Error(w, "Shared transcript is too large to display", http.StatusRequestEntityTooLarge)
			} else if errors.Is(err, context.DeadlineExceeded) {
				http.Error(w, "Shared transcript timed out", http.StatusGatewayTimeout)
			} else {
				http.Error(w, "Could not load shared transcript", http.StatusInternalServerError)
			}
			return
		}
		// Recheck after the history read in case the owner revoked the link meanwhile.
		var uid string
		err = store.db.QueryRowContext(ctx, `SELECT uid FROM huddles WHERE share_token = ? AND deleted_at IS NULL`, token).Scan(&uid)
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "Could not verify shared link", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	if err := sharedPage.Execute(w, page); err != nil && r.Context().Err() == nil {
		slog.Debug("write shared huddle page", "uid", h.UID, "error", err)
	}
}

var sharedPage = template.Must(template.New("share").Funcs(template.FuncMap{
	"timestamp": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05 UTC") },
	"entryTime": func(ms int64) time.Time { return time.UnixMilli(ms) },
	"label": func(entry pidur.TranscriptEntry) string {
		switch entry.Role {
		case "user":
			return "User"
		case "assistant":
			return "Assistant"
		case "shell":
			return "Shell"
		case "tool-call":
			return "Tool call: " + entry.Tool
		case "tool-result":
			if entry.IsError {
				return "Tool error: " + entry.Tool
			}
			return "Tool result: " + entry.Tool
		}
		return "Message"
	},
}).Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · PWK</title>
<style>
:root { color-scheme: light dark; }
body { font: 1rem/1.55 system-ui, sans-serif; max-width: 54rem; margin: 2rem auto; padding: 0 1rem; }
article { border: 1px solid GrayText; border-radius: .5rem; margin: .75rem 0; padding: .75rem 1rem; }
pre { white-space: pre-wrap; overflow-wrap: anywhere; }
small { color: GrayText; }
summary { cursor: pointer; }
</style>
</head>
<body>
<header>
<h1>{{.Title}}</h1>
<p>{{if .Model}}Model: {{.Model}}<br>{{end}}Created: {{timestamp .CreatedAt}}<br>Updated: {{timestamp .UpdatedAt}}</p>
</header>
<main>
<article><details><summary>Stored huddle instructions</summary>
{{if .Instructions}}<pre>{{.Instructions}}</pre>{{else}}<p>No stored huddle instructions.</p>{{end}}
</details></article>
<h2>Transcript</h2>
{{range .Entries}}
<article>
{{if .Timestamp}}<small>{{timestamp (entryTime .Timestamp)}}</small>{{end}}
{{if or (eq .Role "tool-call") (eq .Role "tool-result")}}
<details><summary>{{label .}}</summary>{{if .CallID}}<small>Call ID: {{.CallID}}</small>{{end}}<pre>{{.Text}}</pre></details>
{{else}}<div><strong>{{label .}}</strong></div><pre>{{.Text}}</pre>{{end}}
</article>
{{else}}<p>No saved messages.</p>{{end}}
</main>
</body>
</html>`))
