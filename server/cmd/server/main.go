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
	"strings"
	"syscall"
	"time"

	apiv2 "github.com/dector/pwk/server/internal/api/v2"
	"github.com/dector/pwk/server/internal/huddles"
	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/joho/godotenv"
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

	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	finished := make(chan struct{})
	defer close(finished)
	ctx := context.Background()

	databasePath := os.Getenv("DATABASE_PATH")
	if databasePath == "" {
		databasePath = "pwk.db"
	}
	store, err := huddles.Open(ctx, databasePath)
	if err != nil {
		return err
	}
	defer store.Close()

	if err := loadMoeProviderEnv(os.Getenv("PWK_MOEJS_ENV_FILE")); err != nil {
		return err
	}
	dataDir := os.Getenv("ENGINE_DATA_DIR")
	if dataDir == "" {
		dataDir = ".pwk/engine"
	}
	worker, err := newServerWorker(ctx, dataDir, moeProviderConfigFromEnv())
	if err != nil {
		return err
	}
	closeWorker := func() {
		if err := worker.Close(); err != nil {
			slog.Warn("close worker", "error", err)
		}
	}
	defer closeWorker()
	api := http.NewServeMux()
	apiv2.Register(api, store)
	notifications := apiv2.RegisterNotifications(api, store)
	defer notifications.Close()
	closeStatus := huddles.Register(api, store, worker)
	defer closeStatus()
	chat := huddles.RegisterChat(api, store, worker)
	api.HandleFunc("POST /capabilities/check", chat.CheckCapabilities)
	api.HandleFunc("GET /models", modelsHandler(worker.ListModels))
	worker.ObserveFinishedReplies(func(ctx context.Context, uid string, id uint64) error {
		changed, err := chat.RecordFinishedReply(ctx, uid, id)
		if err == nil && changed {
			notifications.Publish(ctx, apiv2.ReplyReady, uid)
		}
		return err
	})
	worker.ObserveRunErrors(func(ctx context.Context, uid, failureID, message string) error {
		changed, err := store.RecordRunError(ctx, uid, failureID, message)
		if err == nil && changed {
			notifications.Publish(ctx, apiv2.RunFailed, uid)
		}
		return err
	})
	worker.HandleDelegation(chat.Delegate)
	worker.HandleHandoff(chat.CreateHandoff)
	worker.SetRecoveryResolver(store.ResolveProjectRecovery)
	defer chat.Close()

	mux := http.NewServeMux()
	mux.Handle("/", requireProtocolVersion(api))
	huddles.RegisterSharedPage(mux, store, worker)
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
	case <-signals:
	}

	const gracePeriod = 30 * time.Second
	deadline := time.Now().Add(gracePeriod)
	go func() {
		timer := time.NewTimer(time.Until(deadline))
		defer timer.Stop()
		exitCode := 1
		select {
		case sig := <-signals:
			slog.Warn("forcing server shutdown", "signal", sig)
			exitCode = 128 + int(sig.(syscall.Signal))
		case <-timer.C:
			slog.Warn("server shutdown timed out")
		case <-finished:
			return
		}
		worker.Kill()
		os.Exit(exitCode)
	}()

	chat.BeginDrain()
	closeStatus()
	active := chat.ActiveHuddleCount()
	slog.Info("shutting down server", "active_huddles", active, "grace_period", gracePeriod)
	shutdownErr := make(chan error, 1)
	go func() {
		// Close HTTP listeners now. Shutdown does not close hijacked WebSockets.
		shutdownErr <- server.Shutdown(context.Background())
	}()

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	// Recheck idle once: worker updates can trail a command acknowledgment,
	// and connected clients need a chance to receive their final frames.
	for {
		<-ticker.C
		remaining := chat.ActiveHuddleCount()
		if active == 0 && remaining == 0 {
			break
		}
		active = remaining
	}
	chat.Close()
	closeWorker()
	return <-shutdownErr
}

func moeProviderConfigFromEnv() durable.ProviderConfig {
	baseURL := strings.TrimSpace(os.Getenv("PWK_PROVIDER_BASE_URL"))
	if baseURL == "" {
		baseURL = "http://127.0.0.1:23162/v1"
	}
	return durable.ProviderConfig{
		BaseURL: baseURL,
		Model:   os.Getenv("PWK_MODEL"),
		APIKey:  os.Getenv("PWK_PROVIDER_API_KEY"),
	}
}

// Import only provider settings. Explicit environment variables take precedence.
func loadMoeProviderEnv(path string) error {
	if path == "" {
		return nil
	}
	values, err := godotenv.Read(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	// A dotenv parse error can contain a line with a secret.
	if err != nil {
		return errors.New("could not read provider settings from PWK_MOEJS_ENV_FILE")
	}
	for _, key := range []string{"PWK_MODEL", "PWK_PROVIDER_BASE_URL", "PWK_PROVIDER_API_KEY"} {
		if _, ok := os.LookupEnv(key); ok {
			continue
		}
		if value, ok := values[key]; ok {
			if err := os.Setenv(key, value); err != nil {
				return fmt.Errorf("invalid %s in PWK_MOEJS_ENV_FILE", key)
			}
		}
	}
	return nil
}
