// Package pwkapi is a Go client for PWK's HTTP and WebSocket API.
package pwkapi

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/dector/pwk/api/internal/httpclient"
)

const (
	ProtocolVersionHeader = httpclient.ProtocolVersionHeader
	ProtocolVersion       = httpclient.ProtocolVersion
)

// Client is safe to share across goroutines. The zero value is not usable.
type Client struct {
	baseURL string
	http    *http.Client
}

// NewClient accepts an HTTP(S) base URL, optionally with a reverse proxy path.
// A supplied HTTP client is copied; its transport is wrapped to check the PWK
// protocol on HTTP responses and WebSocket upgrades. Pass nil for defaults.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	client, err := httpclient.NewClient(baseURL, httpClient)
	if err != nil {
		return nil, err
	}
	return &Client{baseURL: client.BaseURL, http: client.HTTP}, nil
}

// HTTPError is an unexpected HTTP status from a server using this protocol.
type HTTPError = httpclient.HTTPError

func escapeSegment(s string) string {
	// A reverse proxy or HTTP mux may normalize unescaped dot segments.
	if s == "." || s == ".." {
		return strings.Repeat("%2E", len(s))
	}
	return url.PathEscape(s)
}

func huddlePath(uid string) string { return "/huddles/" + escapeSegment(uid) }

func (c *Client) request(ctx context.Context, method, path string, input any, output any, limit int64, statuses ...int) (int, error) {
	return c.requestWithHeaders(ctx, method, path, nil, input, output, limit, statuses...)
}

func (c *Client) requestWithHeaders(ctx context.Context, method, path string, headers http.Header, input any, output any, limit int64, statuses ...int) (int, error) {
	client := httpclient.Client{BaseURL: c.baseURL, HTTP: c.http}
	return client.Request(ctx, method, path, headers, input, output, limit, statuses...)
}
