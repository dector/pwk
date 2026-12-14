// Package apiv2 provides a Go client for PWK's v2 HTTP API.
package apiv2

import (
	"context"
	"net/http"
	"net/url"
	"time"

	"github.com/dector/pwk/api/internal/httpclient"
)

// Client is safe to share across goroutines. The zero value is not usable.
type Client struct {
	http *httpclient.Client
}

// NewClient accepts a server base URL, optionally with a reverse proxy path.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	client, err := httpclient.NewClient(baseURL, httpClient)
	if err != nil {
		return nil, err
	}
	return &Client{http: client}, nil
}

// HTTPError is an unexpected HTTP status from the server.
type HTTPError = httpclient.HTTPError

type ListHuddlesOptions struct {
	ProjectID string // Empty means all projects.
}

type HuddleList struct {
	Items []HuddleListItem `json:"items"`
}

type HuddleListItem struct {
	UID         string         `json:"uid"`
	Title       string         `json:"title"`
	Project     *ProjectRef    `json:"project"`
	Location    HuddleLocation `json:"location"`
	CreatedAt   time.Time      `json:"created_at"`
	HasDraft    bool           `json:"has_draft"`
	IsArchived  bool           `json:"archived"`
	IsCompleted bool           `json:"completed"`
	IsHeadless  bool           `json:"headless"`
}

type ProjectRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type HuddleLocation struct {
	CWD string `json:"cwd"` // The server may shorten its home directory to ~.
}

func (c *Client) ListHuddles(ctx context.Context, opts ListHuddlesOptions) (HuddleList, error) {
	path := "/v2/huddles"
	if opts.ProjectID != "" {
		path += "?" + url.Values{"project_id": {opts.ProjectID}}.Encode()
	}
	var result HuddleList
	_, err := c.http.Request(ctx, http.MethodGet, path, nil, nil, &result, 8<<20, http.StatusOK)
	return result, err
}
