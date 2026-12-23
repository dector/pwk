package huddles

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/base64"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"time"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkhistory"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

const sharePath = "/share/"

type sharedTranscriptReader func(context.Context, string, string) ([]pwkhistory.TranscriptEntry, error)

// RegisterSharedPage exposes only the token-protected browser view, outside the
// protocol-header middleware used by the management API.
func RegisterSharedPage(mux *http.ServeMux, store *Store, history pwkhistory.Provider) {
	read := history.PWKHistory().SharedTranscript
	mux.HandleFunc("GET "+sharePath+"{token}", func(w http.ResponseWriter, r *http.Request) {
		serveSharedPage(w, r, store, read)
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
	w.Header().Set("Content-Security-Policy", sharedPageCSP)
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
	page := sharedPageData{Title: h.Title, CreatedAt: h.CreatedAt, UpdatedAt: h.UpdatedAt}
	var workspaceKey string
	if h.Config != nil {
		workspaceKey = h.Config.WorkspaceKey()
		page.Model, page.Instructions = h.Config.Model, h.Config.SystemPrompt
	}
	if h.Lifecycle == "started" && r.Method != http.MethodHead {
		var entries []pwkhistory.TranscriptEntry
		if usesUFO(h.Config) {
			entries, err = store.ufo.transcript(ctx, h.Config)
		} else {
			entries, err = reader(ctx, h.UID, workspaceKey)
		}
		if err != nil {
			var engineErr *durable.Error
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
		page.setTranscript(entries)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	if err := sharedPage.Execute(w, page); err != nil && r.Context().Err() == nil {
		slog.Debug("write shared huddle page", "uid", h.UID, "error", err)
	}
}

type sharedPageEntry struct {
	pwkhistory.TranscriptEntry
	Number int // Only displayed user and assistant messages receive a number.
}

type sharedPageBlock struct {
	Entry       sharedPageEntry
	Tools       []pwkhistory.TranscriptEntry
	CallCount   int
	ResultCount int
}

type sharedPageData struct {
	Title, Model, Instructions string
	CreatedAt, UpdatedAt       time.Time
	Blocks                     []sharedPageBlock
	MessageCount               int
}

func (p *sharedPageData) setTranscript(entries []pwkhistory.TranscriptEntry) {
	for _, entry := range entries {
		if entry.Role == "tool-call" || entry.Role == "tool-result" {
			// Only wrap adjacent tool activity so the transcript keeps its original order.
			if len(p.Blocks) == 0 || len(p.Blocks[len(p.Blocks)-1].Tools) == 0 {
				p.Blocks = append(p.Blocks, sharedPageBlock{})
			}
			group := &p.Blocks[len(p.Blocks)-1]
			group.Tools = append(group.Tools, entry)
			if entry.Role == "tool-call" {
				group.CallCount++
			} else {
				group.ResultCount++
			}
			continue
		}
		row := sharedPageEntry{TranscriptEntry: entry}
		if entry.Role == "user" || entry.Role == "assistant" {
			p.MessageCount++
			row.Number = p.MessageCount
		}
		p.Blocks = append(p.Blocks, sharedPageBlock{Entry: row})
	}
}

//go:embed share_page.html
var sharedPageHTML string

//go:embed share_page.js
var sharedPageScript string

// Only the embedded script is allowed; the report loads no external resources.
var sharedPageCSP = func() string {
	hash := sha256.Sum256([]byte(sharedPageScript))
	return "default-src 'none'; script-src 'sha256-" + base64.StdEncoding.EncodeToString(hash[:]) + "'; style-src 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'"
}()

// Keep Goldmark's safe HTML defaults, and render images as text so the page
// never requests image URLs from the transcript.
var sharedMarkdown = goldmark.New(goldmark.WithRendererOptions(
	html.WithHardWraps(),
	renderer.WithNodeRenderers(util.Prioritized(sharedImageAltRenderer{}, 100)),
))

type sharedImageAltRenderer struct{}

func (sharedImageAltRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(ast.KindImage, func(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			html.DefaultWriter.Write(w, node.Text(source))
		}
		return ast.WalkSkipChildren, nil
	})
}

func renderSharedMarkdown(text string) (template.HTML, error) {
	var out bytes.Buffer
	if err := sharedMarkdown.Convert([]byte(text), &out); err != nil {
		return "", err
	}
	return template.HTML(out.String()), nil
}

var sharedPage = template.Must(template.New("share").Funcs(template.FuncMap{
	"markdown":  renderSharedMarkdown,
	"script":    func() template.JS { return template.JS(sharedPageScript) },
	"timestamp": func(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05 UTC") },
	"entryTime": func(ms int64) time.Time { return time.UnixMilli(ms) },
	"label": func(entry pwkhistory.TranscriptEntry) string {
		switch entry.Role {
		case "user":
			return "User"
		case "assistant":
			return "Agent"
		case "shell":
			return "Shell"
		}
		return "Message"
	},
}).Parse(sharedPageHTML))
