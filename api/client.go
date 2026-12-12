// Package pwkapi is a Go client for PWK's HTTP and WebSocket API.
package pwkapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	ProtocolVersionHeader = "PWK-Protocol-Version"
	ProtocolVersion       = "1"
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
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(baseURL, "#") {
		return nil, fmt.Errorf("PWK base URL must be an HTTP(S) URL without a query or fragment")
	}
	hc := http.Client{Timeout: 10 * time.Second}
	if httpClient != nil {
		hc = *httpClient
	}
	transport := hc.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	hc.Transport = protocolTransport{transport}
	return &Client{baseURL: strings.TrimRight(u.String(), "/"), http: &hc}, nil
}

type protocolTransport struct{ next http.RoundTripper }

func (t protocolTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set(ProtocolVersionHeader, ProtocolVersion)
	res, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	// Let the HTTP client follow proxy redirects before checking the protocol.
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		if res.Header.Get("Location") != "" {
			return res, nil
		}
	}
	versions := res.Header.Values(ProtocolVersionHeader)
	if len(versions) == 1 && versions[0] == ProtocolVersion {
		return res, nil
	}
	_ = res.Body.Close()
	switch len(versions) {
	case 0:
		return nil, fmt.Errorf("cannot verify protocol %s: server did not send %s; check the server URL or update the server", ProtocolVersion, ProtocolVersionHeader)
	case 1:
		return nil, fmt.Errorf("incompatible protocol: client uses %s, server uses %q; update the older client or server", ProtocolVersion, versions[0])
	default:
		return nil, fmt.Errorf("cannot verify protocol %s: server sent multiple %s headers", ProtocolVersion, ProtocolVersionHeader)
	}
}

// HTTPError is an unexpected HTTP status from a server using this protocol.
type HTTPError struct {
	StatusCode int
	Status     string
	Message    string
}

func (e *HTTPError) Error() string {
	if e.Message == "" {
		return "server returned " + e.Status
	}
	return e.Status + ": " + e.Message
}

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
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return 0, err
	}
	if headers != nil {
		req.Header = headers.Clone()
	}
	if input != nil || method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	if !slices.Contains(statuses, res.StatusCode) {
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&problem)
		return res.StatusCode, &HTTPError{res.StatusCode, res.Status, problem.Error}
	}
	if output == nil {
		return res.StatusCode, nil
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return res.StatusCode, err
	}
	if int64(len(data)) > limit {
		return res.StatusCode, fmt.Errorf("response exceeds %d bytes", limit)
	}
	if err := json.Unmarshal(data, output); err != nil {
		return res.StatusCode, fmt.Errorf("invalid JSON response: %w", err)
	}
	return res.StatusCode, nil
}
