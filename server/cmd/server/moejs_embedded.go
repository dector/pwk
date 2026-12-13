//go:build embedded_moejs

package main

import (
	"context"
	_ "embed"

	"github.com/dector/pwk/server/pkg/pidur"
)

const embedsMoeJS = true

//go:embed moejs-bin/guest.js
var embeddedMoeJS string

func newServerMoeWorker(ctx context.Context, dataDir string) (*pidur.Worker, error) {
	return pidur.NewEmbeddedMoeWorker(ctx, embeddedMoeJS, dataDir)
}
