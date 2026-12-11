//go:build !embedded_worker

package main

import (
	"context"
	"os"

	"github.com/dector/pwk/server/pkg/pidur"
)

func newServerWorker(ctx context.Context) (*pidur.Worker, error) {
	return pidur.NewWorker(ctx, os.Getenv("WORKER_PATH"), os.Getenv("ENGINE_DATA_DIR"))
}
