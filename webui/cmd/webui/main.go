package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/a-h/templ"
	pwkapi "github.com/dector/pwk/api"
	"github.com/dector/pwk/webui/internal/pages"
)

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

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		huddles, err := client.ListHuddles(r.Context(), pwkapi.ListHuddlesOptions{})
		if err != nil {
			log.Printf("list huddles: %v", err)
			templ.Handler(pages.Home(nil, "Could not load sessions from the PWK server."), templ.WithStatus(http.StatusBadGateway)).ServeHTTP(w, r)
			return
		}
		templ.Handler(pages.Home(huddles, "")).ServeHTTP(w, r)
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
