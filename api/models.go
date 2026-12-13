package pwkapi

import (
	"context"
	"net/http"
)

// ListModels returns the IDs advertised by the server's default model provider.
func (c *Client) ListModels(ctx context.Context) ([]string, error) {
	var catalog struct {
		Models []string `json:"models"`
	}
	_, err := c.request(ctx, http.MethodGet, "/models", nil, &catalog, 2<<20, http.StatusOK)
	return catalog.Models, err
}
