package pwkapi

import (
	"context"
	"net/http"
)

const CapabilitySameBoot = "same_boot"

// CheckCapabilities checks the requested capabilities in one call. Only an
// explicit true result confirms a capability. bootID is optional proof for same_boot.
func (c *Client) CheckCapabilities(ctx context.Context, checks []string, bootID string) (map[string]bool, error) {
	headers := make(http.Header)
	if bootID != "" {
		headers.Set(bootIDHeader, bootID)
	}
	// Never forward the boot ID to a redirect target.
	hc := *c.http
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	client := Client{baseURL: c.baseURL, http: &hc}
	input := struct {
		Checks []string `json:"checks"`
	}{checks}
	var output struct {
		Results map[string]bool `json:"results"`
	}
	_, err := client.requestWithHeaders(ctx, http.MethodPost, "/capabilities/check", headers, input, &output, 64<<10, http.StatusOK)
	return output.Results, err
}
