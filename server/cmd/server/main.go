package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/dector/pwk/server/internal/huddles"
	"github.com/dector/pwk/server/pkg/pidur"
)

func main() {
	if err := run(); err != nil {
		slog.Error("server failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	port := os.Getenv("PORT")
	if port == "" {
		port = "10789"
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("invalid PORT %q: must be an integer between 1 and 65535", port)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	databasePath := os.Getenv("DATABASE_PATH")
	if databasePath == "" {
		databasePath = "pwk.db"
	}
	store, err := huddles.Open(ctx, databasePath)
	if err != nil {
		return err
	}
	defer store.Close()

	worker, err := pidur.NewWorker(ctx, os.Getenv("WORKER_PATH"), os.Getenv("ENGINE_DATA_DIR"))
	if err != nil {
		return err
	}
	defer worker.Close()
	api := http.NewServeMux()
	huddles.Register(api, store, worker)
	chat := huddles.RegisterChat(api, store, worker)
	worker.ObserveFinishedReplies(chat.RecordFinishedReply)
	worker.HandleDelegation(chat.Delegate)
	worker.LoadProjectRecoveryConfig(store.ProjectRecoveryConfig)
	defer chat.Close()

	mux := http.NewServeMux()
	mux.Handle("/", requireProtocolVersion(api))
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{\"status\":\"ok\"}\n"))
	})

	host := os.Getenv("HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	server := &http.Server{
		Addr:              net.JoinHostPort(host, strconv.Itoa(portNumber)),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		slog.Info("starting server", "addr", server.Addr)
		serveErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		stop()
	}

	slog.Info("shutting down server")
	chat.Close()
	_ = worker.Close()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return err
	}
	return nil
}
