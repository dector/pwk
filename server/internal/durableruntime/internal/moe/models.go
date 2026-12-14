package moe

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode"
)

var modelCatalogClient = &http.Client{
	Transport: &http.Transport{}, // Match the worker's direct provider connection.
	Timeout:   10 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

// ListModels reads the default provider's advertised IDs. It never forwards
// upstream response bodies, credentials, or transport errors to the caller.
func (b *Backend) ListModels(ctx context.Context) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.base.String()+"/models", nil)
	if err != nil {
		return nil, errors.New("could not create model discovery request")
	}
	req.Header.Set("Accept", "application/json")
	if b.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+b.apiKey)
	}
	res, err := modelCatalogClient.Do(req)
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
	var catalog struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &catalog); err != nil || catalog.Data == nil {
		return nil, errors.New("model discovery response must contain a data array")
	}
	ids := make([]string, 0, len(catalog.Data))
	seen := make(map[string]bool)
	for _, raw := range catalog.Data {
		var entry struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(raw, &entry) == nil && entry.ID != "" && len(entry.ID) <= 512 &&
			!strings.ContainsFunc(entry.ID, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) && !seen[entry.ID] {
			ids = append(ids, entry.ID)
			seen[entry.ID] = true
		}
	}
	return ids, nil
}
