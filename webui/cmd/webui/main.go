package main

import (
	"embed"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/a-h/templ"
	pwkapi "github.com/dector/pwk/api"
	apiv2 "github.com/dector/pwk/api/v2"
	"github.com/dector/pwk/webui/internal/pages"
)

//go:embed assets
var assets embed.FS

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "10788"
	}

	serverURL := os.Getenv("SERVER_URL")
	if serverURL == "" {
		serverURL = "http://127.0.0.1:10789"
	}
	client, err := pwkapi.NewClient(serverURL, nil)
	if err != nil {
		log.Fatalf("invalid SERVER_URL: %v", err)
	}
	listClient, err := apiv2.NewClient(serverURL, nil)
	if err != nil {
		log.Fatalf("invalid SERVER_URL: %v", err)
	}

	mux := http.NewServeMux()
	mux.Handle("GET /assets/", http.FileServer(http.FS(assets)))
	mux.HandleFunc("GET /app/notifications", desktopNotifications(listClient))
	mux.HandleFunc("GET /h/{uid}/preview", huddlePreview(client))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		target := *r.URL
		target.Path = "/app"
		target.RawPath = ""
		http.Redirect(w, r, target.RequestURI(), http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("GET /app", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		filters := pages.ParseSessionFilters(r.URL.Query())
		huddles, err := listClient.ListHuddles(r.Context(), apiv2.ListHuddlesOptions{})
		if err != nil {
			log.Printf("list huddles: %v", err)
			templ.Handler(pages.Home(nil, filters, "Could not load sessions from the PWK server."), templ.WithStatus(http.StatusBadGateway)).ServeHTTP(w, r)
			return
		}
		templ.Handler(pages.Home(filters.Apply(huddles.Items), filters, "")).ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /h/{uid}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fragment := r.URL.Query().Get("fragment")
		transcript, err := client.Transcript(r.Context(), r.PathValue("uid"))
		if err != nil {
			status, problem := http.StatusBadGateway, "Could not load the transcript from the PWK server."
			var upstream *pwkapi.HTTPError
			if errors.As(err, &upstream) {
				switch upstream.StatusCode {
				case http.StatusNotFound:
					status, problem = http.StatusNotFound, "Session or transcript endpoint not found."
				case http.StatusRequestEntityTooLarge:
					status, problem = http.StatusRequestEntityTooLarge, "This transcript is too large to display."
				}
			}
			log.Printf("load transcript: %v", err)
			if fragment == "transcript" {
				http.Error(w, problem, status)
				return
			}
			page := pages.Transcript(transcript, problem)
			if fragment == "view" {
				page = pages.TranscriptView(transcript, problem)
			}
			templ.Handler(page, templ.WithStatus(status)).ServeHTTP(w, r)
			return
		}
		page := pages.Transcript(transcript, "")
		switch fragment {
		case "transcript":
			page = pages.TranscriptMessages(transcript, "")
		case "view":
			page = pages.TranscriptView(transcript, "")
		}
		templ.Handler(page).ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	server := &http.Server{
		Addr:              net.JoinHostPort("127.0.0.1", port),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("PWK Web UI listening on http://%s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
