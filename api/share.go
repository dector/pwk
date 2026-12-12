package pwkapi

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// HuddleShareURL returns the browser URL, or an empty string when sharing is off.
func (c *Client) HuddleShareURL(ctx context.Context, uid string) (string, error) {
	return c.huddleShare(ctx, uid, http.MethodGet)
}

// SetHuddleShare enables or revokes the browser URL for a huddle.
func (c *Client) SetHuddleShare(ctx context.Context, uid string, enabled bool) (string, error) {
	method := http.MethodDelete
	if enabled {
		method = http.MethodPut
	}
	return c.huddleShare(ctx, uid, method)
}

func (c *Client) huddleShare(ctx context.Context, uid, method string) (string, error) {
	var result struct {
		Path *string `json:"path"`
	}
	_, err := c.request(ctx, method, huddlePath(uid)+"/share", nil, &result, 4<<10, http.StatusOK)
	if err != nil {
		return "", err
	}
	if result.Path == nil {
		return "", fmt.Errorf("missing huddle share path")
	}
	if *result.Path == "" {
		if method == http.MethodPut {
			return "", fmt.Errorf("server did not enable sharing")
		}
		return "", nil
	}
	token, ok := strings.CutPrefix(*result.Path, "/share/")
	if !ok || len(token) != 26 || strings.Trim(token, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" || method == http.MethodDelete {
		return "", fmt.Errorf("invalid huddle share response")
	}
	base, err := url.Parse(c.baseURL)
	if err != nil {
		return "", err
	}
	base.User = nil // Never copy credentials from the configured API URL.
	return base.String() + *result.Path, nil
}
