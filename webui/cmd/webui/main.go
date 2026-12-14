package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/a-h/templ"
	"github.com/dector/pwk/webui/internal/pages"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "10788"
	}

	mux := http.NewServeMux()
	mux.Handle("GET /{$}", templ.Handler(pages.Home()))

	server := &http.Server{
		Addr:              net.JoinHostPort("127.0.0.1", port),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("PWK Web UI listening on http://%s", server.Addr)
	log.Fatal(server.ListenAndServe())
}
