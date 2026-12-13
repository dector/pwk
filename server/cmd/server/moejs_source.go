//go:build !embedded_moejs

package main

import (
	"context"
	"errors"
	"os"

	"github.com/dector/pwk/server/pkg/go-durable"
)

func newServerMoeWorker(ctx context.Context, dataDir string, provider durable.ProviderConfig) (*durable.Worker, error) {
	bundle := os.Getenv("PWK_MOEJS_BUNDLE")
	if bundle == "" {
		return nil, errors.New("set PWK_MOEJS_BUNDLE or use ror server to build and load the moejs bundle")
	}
	return durable.NewMoeWorker(ctx, bundle, dataDir, provider)
}
