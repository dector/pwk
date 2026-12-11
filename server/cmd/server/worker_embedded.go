//go:build embedded_worker

package main

import (
	"context"
	_ "embed"
	"os"

	"github.com/dector/pwk/server/pkg/pidur"
)

//go:embed worker-bin/pwk-worker
var embeddedWorker []byte

func newServerWorker(ctx context.Context) (*pidur.Worker, error) {
	return pidur.NewEmbeddedWorker(ctx, embeddedWorker, os.Getenv("ENGINE_DATA_DIR"), os.Getenv("PWK_WORKER_RUNTIME_DIR"))
}
