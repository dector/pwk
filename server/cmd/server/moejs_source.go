//go:build !embedded_moejs

package main

import (
	"context"
	"os"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func newServerWorker(ctx context.Context, dataDir string, provider durable.ProviderConfig) (*durable.Worker, error) {
	if bundle := os.Getenv("PWK_MOEJS_BUNDLE"); bundle != "" {
		return durable.OpenBundle(ctx, bundle, dataDir, provider)
	}
	return durable.Open(ctx, dataDir, provider)
}
