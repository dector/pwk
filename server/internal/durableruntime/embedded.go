package durable

import (
	"bytes"
	"compress/gzip"
	"context"
	_ "embed"
	"io"
	"sync"
)

//go:generate bash ../../bundle-moejs.sh --embed
//go:embed guest.js.gz
var compressedGuest []byte

var embeddedSource = sync.OnceValues(func() (string, error) {
	r, err := gzip.NewReader(bytes.NewReader(compressedGuest))
	if err != nil {
		return "", err
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	return string(data), err
})

// OpenEmbedded opens the embedded engine with PWK-compatible storage routing.
func OpenEmbedded(ctx context.Context, dataDir string, provider ProviderConfig) (*Worker, error) {
	return openEmbedded(ctx, dataDir, provider, false)
}

// OpenStandalone opens the same engine with independently keyed root sessions.
func OpenStandalone(ctx context.Context, dataDir string, provider ProviderConfig) (*Worker, error) {
	return openEmbedded(ctx, dataDir, provider, true)
}

func openEmbedded(ctx context.Context, dataDir string, provider ProviderConfig, standalone bool) (*Worker, error) {
	source, err := embeddedSource()
	if err != nil {
		return nil, err
	}
	return openEngine(ctx, source, dataDir, provider, standalone)
}
