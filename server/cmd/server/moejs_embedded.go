//go:build embedded_moejs

package main

import (
	"context"
	_ "embed"

	"github.com/dector/pwk/server/pkg/go-durable"
)

//go:embed moejs-bin/guest.js
var embeddedMoeJS string

func newServerMoeWorker(ctx context.Context, dataDir string, provider durable.ProviderConfig) (*durable.Worker, error) {
	return durable.NewEmbeddedMoeWorker(ctx, embeddedMoeJS, dataDir, provider)
}
