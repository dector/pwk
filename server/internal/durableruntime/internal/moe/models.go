package moe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
)

var providerClient = &http.Client{
	Transport: &http.Transport{}, // Match the worker's direct provider connection.
	Timeout:   10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type modelCatalog struct {
	Data []json.RawMessage `json:"data"`
	Ruta json.RawMessage   `json:"ext-ruta"`
}

// readModelCatalog never forwards upstream bodies, credentials, or transport errors.
func (b *Backend) readModelCatalog(ctx context.Context) (*modelCatalog, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base.String()+"/models", nil)
	if err != nil {
		return nil, errors.New("could not create model discovery request")
	}
	req.Header.Set("Accept", "application/json")
	if b.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.apiKey)
	}
	res, err := providerClient.Do(req)
	if err != nil {
		return nil, errors.New("model discovery request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("model discovery failed (HTTP %d)", res.StatusCode)
	}
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(body) > limit {
		return nil, errors.New("could not read model discovery response within 2 MiB limit")
	}
	var catalog modelCatalog
	if err := json.Unmarshal(body, &catalog); err != nil || catalog.Data == nil {
		return nil, errors.New("model discovery response must contain a data array")
	}
	return &catalog, nil
}

func validModelID(id string) bool {
	return id != "" && len(id) <= 512 && !strings.ContainsFunc(id, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	})
}

// ListModels reads the default provider's advertised IDs.
func (b *Backend) ListModels(ctx context.Context) ([]string, error) {
	catalog, err := b.readModelCatalog(ctx)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(catalog.Data))
	seen := make(map[string]bool)
	for _, raw := range catalog.Data {
		var entry struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &entry) == nil && validModelID(entry.ID) && !seen[entry.ID] {
			ids = append(ids, entry.ID)
			seen[entry.ID] = true
		}
	}
	return ids, nil
}

// AdvertisedDefaultModel returns an empty ID if Ruta does not advertise a default.
func (b *Backend) AdvertisedDefaultModel(ctx context.Context) (string, error) {
	catalog, err := b.readModelCatalog(ctx)
	if err != nil || len(catalog.Ruta) == 0 {
		return "", err
	}
	var ruta struct {
		Defaults struct {
			Model string `json:"model"`
		} `json:"defaults"`
	}
	if json.Unmarshal(catalog.Ruta, &ruta) != nil || (ruta.Defaults.Model != "" && !validModelID(ruta.Defaults.Model)) {
		return "", errors.New("model discovery returned an invalid Ruta default model")
	}
	return ruta.Defaults.Model, nil
}

// ResponsesModel reads the Responses capability and advertised context limit from the model catalog.
func (b *Backend) ResponsesModel(ctx context.Context, model string) (supported bool, contextWindow int, err error) {
	catalog, err := b.readModelCatalog(ctx)
	if err != nil {
		return false, 0, err
	}
	type extension struct {
		Endpoints     []string        `json:"supported_endpoints"`
		ContextWindow json.RawMessage `json:"context_window"`
	}
	for _, raw := range catalog.Data {
		var entry struct {
			ID     string     `json:"id"`
			Ruta   *extension `json:"ext-ruta"`
			Legacy *extension `json:"ext-pproxy"`
		}
		if json.Unmarshal(raw, &entry) != nil || entry.ID != model {
			continue
		}
		ext := entry.Ruta
		if ext == nil {
			ext = entry.Legacy
		}
		if ext == nil || !slices.Contains(ext.Endpoints, "/v1/responses") {
			break
		}
		// An absent or invalid limit is unknown, not a reason to block Responses.
		if json.Unmarshal(ext.ContextWindow, &contextWindow) != nil || contextWindow < 0 {
			contextWindow = 0
		}
		return true, contextWindow, nil
	}
	return false, 0, nil
}
