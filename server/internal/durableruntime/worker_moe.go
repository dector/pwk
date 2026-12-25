package durable

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/dector/pwk/server/internal/durableruntime/internal/moe"
)

// ProviderConfig configures the worker's default model provider. BaseURL is required.
type ProviderConfig struct {
	BaseURL string
	Model   string
	APIKey  string
}

// NewMoeWorker loads a browser-target PWK guest bundle. It requires a data
// directory, which can reuse Bun storage after the old server has been stopped.
func NewMoeWorker(ctx context.Context, bundlePath, dataDir string, provider ProviderConfig) (*Worker, error) {
	if bundlePath == "" {
		return nil, errors.New("moejs bundle path is required")
	}
	source, err := os.ReadFile(bundlePath)
	if err != nil {
		return nil, fmt.Errorf("read moejs bundle: %w", err)
	}
	return NewEmbeddedMoeWorker(ctx, string(source), dataDir, provider)
}

// NewEmbeddedMoeWorker loads a browser-target PWK guest bundle from memory.
// It requires a data directory.
func NewEmbeddedMoeWorker(ctx context.Context, source, dataDir string, provider ProviderConfig) (*Worker, error) {
	return openEngine(ctx, source, dataDir, provider, false)
}

func openEngine(ctx context.Context, source, dataDir string, provider ProviderConfig, standalone bool) (*Worker, error) {
	if dataDir == "" {
		return nil, errors.New("engine data directory is required")
	}
	backend, err := moe.Compile(source, provider.BaseURL, provider.Model, provider.APIKey)
	if err != nil {
		return nil, err
	}
	return newWorker(ctx, dataDir, backend, standalone)
}

// ListModels returns the model IDs advertised by the default provider.
func (w *Worker) ListModels(ctx context.Context) ([]string, error) {
	return w.moe.ListModels(ctx)
}

// AdvertisedDefaultModel returns the default model advertised by Ruta, if any.
func (w *Worker) AdvertisedDefaultModel(ctx context.Context) (string, error) {
	return w.moe.AdvertisedDefaultModel(ctx)
}

// SuggestTitle generates a title without opening or changing a huddle.
func (w *Worker) SuggestTitle(ctx context.Context, text string) (string, error) {
	title, err := w.moe.SuggestTitle(ctx, text)
	if errors.Is(err, moe.ErrTitlerUnavailable) {
		return "", &Error{Code: "titler_unavailable", Message: err.Error()}
	}
	return title, err
}

func (w *Worker) ResponsesModel(ctx context.Context, model string) (supported bool, contextWindow int, err error) {
	return w.moe.ResponsesModel(ctx, model)
}
