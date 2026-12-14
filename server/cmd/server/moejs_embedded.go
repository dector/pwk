//go:build embedded_moejs

package main

import (
	"context"

	durable "github.com/dector/pwk/server/internal/pwkengine"
)

func newServerWorker(ctx context.Context, dataDir string, provider durable.ProviderConfig) (*durable.Worker, error) {
	return durable.Open(ctx, dataDir, provider)
}
