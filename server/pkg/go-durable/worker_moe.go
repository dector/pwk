package durable

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/dector/pwk/server/pkg/go-durable/internal/moe"
)

// ProviderConfig configures the worker's default model provider. BaseURL is required.
type ProviderConfig struct {
	BaseURL string
	Model   string
	APIKey  string
}

// NewMoeWorker loads a browser-target PWK guest bundle. The data directory can
// reuse Bun storage after the old server has been stopped.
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
func NewEmbeddedMoeWorker(ctx context.Context, source, dataDir string, provider ProviderConfig) (*Worker, error) {
	backend, err := moe.Compile(source, provider.BaseURL, provider.Model, provider.APIKey)
	if err != nil {
		return nil, err
	}
	if dataDir == "" {
		dataDir = ".pwk/moejs/engine"
	}
	return newWorker(ctx, dataDir, backend)
}
