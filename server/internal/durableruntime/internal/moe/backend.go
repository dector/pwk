package moe

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"

	"github.com/MoeForge/moejs"
)

// Backend holds the compiled bundle and provider configuration across guest runs.
type Backend struct {
	mod           *moejs.Module
	base          *url.URL // canonical default endpoint prefix
	defaultBase   string   // original spelling used by preview and the provider SDK
	providersMu   sync.RWMutex
	providers     map[string]struct{}
	model, apiKey string
}

func Compile(source, baseURL, model, apiKey string) (*Backend, error) {
	if strings.TrimSpace(source) == "" {
		return nil, errors.New("moejs bundle is empty")
	}
	baseURL = strings.TrimSpace(baseURL)
	base, err := ParseProviderBase(baseURL)
	if err != nil {
		return nil, err
	}
	entry, err := moejs.Compile("pwk-moejs.js", source)
	if err != nil {
		return nil, fmt.Errorf("compile moejs bundle: %w", err)
	}
	// The protocol only needs POSIX absolute-path detection (the server is POSIX).
	path, err := moejs.Compile("node:path", `export const isAbsolute = path => path.startsWith("/");`)
	if err != nil {
		return nil, err
	}
	mod, err := moejs.Link(entry, func(_ moejs.Referrer, specifier string) (*moejs.Module, error) {
		if specifier == "node:path" {
			return path, nil
		}
		return nil, fmt.Errorf("unsupported import %q", specifier)
	})
	if err != nil {
		return nil, err
	}
	return &Backend{
		mod: mod, base: base, defaultBase: strings.TrimRight(baseURL, "/"),
		model: model, apiKey: apiKey,
	}, nil
}

// DefaultBaseURL returns the configured spelling used by the provider SDK.
func (b *Backend) DefaultBaseURL() string { return b.defaultBase }
