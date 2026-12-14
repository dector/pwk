package pwkapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"unicode"
)

func (c *Client) ListHuddles(ctx context.Context, options ListHuddlesOptions) ([]Huddle, error) {
	query := url.Values{}
	if options.ParentUID != "" {
		query.Set("parent_uid", options.ParentUID)
	}
	if options.TopLevel {
		query.Set("top_level", "true")
	}
	if options.Archived != "" {
		query.Set("archived", string(options.Archived))
	}
	if options.Completed {
		query.Set("completed", "true")
	}
	path := "/huddles"
	if len(query) != 0 {
		path += "?" + query.Encode()
	}
	var huddles []Huddle
	_, err := c.request(ctx, http.MethodGet, path, nil, &huddles, 8<<20, http.StatusOK)
	return huddles, err
}

func (c *Client) GetHuddle(ctx context.Context, uid string) (Huddle, error) {
	var huddle Huddle
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid), nil, &huddle, 8<<20, http.StatusOK)
	if err == nil && huddle.UID != uid {
		err = fmt.Errorf("huddle identity mismatch")
	}
	return huddle, err
}

// WorkingHuddles requests activity, attention, queue, and child counts.
// Deprecated: use ConnectStatus.
func (c *Client) WorkingHuddles(ctx context.Context) (WorkingHuddles, error) {
	return c.workingHuddles(ctx, "/huddles/working?attention=true&queue=true&children=true")
}

// WorkingHuddlesWithoutQueue requests the same data without asking for queue counts.
// Deprecated: use ConnectStatus.
func (c *Client) WorkingHuddlesWithoutQueue(ctx context.Context) (WorkingHuddles, error) {
	return c.workingHuddles(ctx, "/huddles/working?attention=true&children=true")
}

func (c *Client) workingHuddles(ctx context.Context, path string) (WorkingHuddles, error) {
	var payload json.RawMessage
	_, err := c.request(ctx, http.MethodGet, path, nil, &payload, 1<<20, http.StatusOK)
	if err != nil {
		return WorkingHuddles{}, err
	}
	var result WorkingHuddles
	// Older servers return only the working IDs.
	if payload[0] == '[' {
		err = json.Unmarshal(payload, &result.Working)
	} else if err = json.Unmarshal(payload, &result); err == nil && result.Attention == nil {
		err = fmt.Errorf("working huddles response is missing needs_attention")
	}
	return result, err
}

func (c *Client) CreateHuddle(ctx context.Context, input CreateHuddleRequest) (Huddle, error) {
	var huddle Huddle
	status, err := c.request(ctx, http.MethodPost, "/huddles", input, &huddle, 64<<10, http.StatusCreated)
	if err != nil {
		switch status {
		case 0:
			err = fmt.Errorf("creation could not be confirmed; refresh before retrying: %w", err)
		case http.StatusCreated:
			err = fmt.Errorf("created, but response unreadable; refresh before retrying: %w", err)
		}
	}
	return huddle, err
}

func (c *Client) RenameHuddle(ctx context.Context, uid, title string) (Huddle, error) {
	input := struct {
		Title string `json:"title"`
	}{Title: title}
	var huddle Huddle
	_, err := c.request(ctx, http.MethodPatch, huddlePath(uid), input, &huddle, 8<<20, http.StatusOK)
	return huddle, err
}

func (c *Client) SetHuddleHeadless(ctx context.Context, uid string, headless bool) error {
	input := struct {
		Headless bool `json:"headless"`
	}{Headless: headless}
	_, err := c.request(ctx, http.MethodPut, huddlePath(uid)+"/headless", input, nil, 0, http.StatusNoContent)
	return err
}

// ForkHuddle does not retry. When retrying an unconfirmed fork, reuse the
// original request ID so the server can recognize it.
func (c *Client) ForkHuddle(ctx context.Context, uid string, input ForkRequest) (Huddle, error) {
	var huddle Huddle
	_, err := c.request(ctx, http.MethodPost, huddlePath(uid)+"/fork", input, &huddle, 2<<20, http.StatusCreated, http.StatusOK)
	return huddle, err
}

func (c *Client) ArchiveHuddle(ctx context.Context, uid string) error {
	_, err := c.request(ctx, http.MethodPost, huddlePath(uid)+"/archive", nil, nil, 0, http.StatusOK)
	return err
}

func (c *Client) CompleteHuddle(ctx context.Context, uid string) error {
	_, err := c.request(ctx, http.MethodPost, huddlePath(uid)+"/complete", nil, nil, 0, http.StatusNoContent)
	return err
}

func (c *Client) HistoryPreview(ctx context.Context, uid string) (HistoryPreview, error) {
	var preview HistoryPreview
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/history-preview", nil, &preview, 16<<10, http.StatusOK)
	return preview, err
}

// GitStats returns nil, nil if Git stats are unavailable. Set sidebar to
// request the worktree summary used inside the chat sidebar.
// HistoryExcerpts reads committed preview text without including live activity.
func (c *Client) HistoryExcerpts(ctx context.Context, uid string) (HistoryPreview, error) {
	var preview HistoryPreview
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/history-preview?activity=false", nil, &preview, 16<<10, http.StatusOK)
	return preview, err
}

func (c *Client) GitStats(ctx context.Context, uid string, sidebar bool) (*GitStats, error) {
	path := huddlePath(uid) + "/git-stats"
	if sidebar {
		path += "?view=sidebar"
	}
	var payload struct {
		Git *GitStats `json:"git"`
	}
	_, err := c.request(ctx, http.MethodGet, path, nil, &payload, 4<<10, http.StatusOK)
	return payload.Git, err
}

func (c *Client) QueuePreviews(ctx context.Context, uid string, offset int) ([]QueuePreview, error) {
	var items []QueuePreview
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/queue?offset="+strconv.Itoa(offset), nil, &items, 64<<10, http.StatusOK)
	return items, err
}

func (c *Client) QueueItem(ctx context.Context, uid, itemID string) (QueueItem, error) {
	var item QueueItem
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/queue/"+escapeSegment(itemID), nil, &item, 128<<10, http.StatusOK)
	return item, err
}

func (c *Client) ToolResult(ctx context.Context, uid, entryID string) (ToolResult, error) {
	var result ToolResult
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/tool-results/"+escapeSegment(entryID), nil, &result, 8<<20, http.StatusOK)
	if err == nil && result.EntryID != entryID {
		err = fmt.Errorf("tool result identity mismatch")
	}
	return result, err
}

const MaxDraftText = 64 << 10

type draftResponse struct {
	Text     *string `json:"text"`
	Revision *int64  `json:"revision"`
}

func (d draftResponse) version() (DraftVersion, error) {
	if d.Text == nil || d.Revision == nil || *d.Revision < 0 || len(*d.Text) > MaxDraftText ||
		strings.ContainsFunc(*d.Text, func(r rune) bool { return r != '\n' && unicode.IsControl(r) }) {
		return DraftVersion{}, fmt.Errorf("invalid draft response")
	}
	return DraftVersion{Text: *d.Text, Revision: *d.Revision}, nil
}

func (c *Client) GetDraft(ctx context.Context, uid string) (DraftVersion, error) {
	var payload draftResponse
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/draft", nil, &payload, 6*MaxDraftText+1024, http.StatusOK)
	if err != nil {
		return DraftVersion{}, err
	}
	return payload.version()
}

// PutDraft returns the server's current draft. If the base revision was stale,
// conflict is true and the update was not saved.
func (c *Client) PutDraft(ctx context.Context, uid string, input PutDraftRequest) (version DraftVersion, conflict bool, err error) {
	var payload draftResponse
	status, err := c.request(ctx, http.MethodPut, huddlePath(uid)+"/draft", input, &payload, 6*MaxDraftText+1024, http.StatusOK, http.StatusConflict)
	if err != nil {
		return DraftVersion{}, false, err
	}
	version, err = payload.version()
	return version, err == nil && status == http.StatusConflict, err
}

// RunErrorEntry records a failed huddle run. Timestamp is Unix milliseconds.
type RunErrorEntry struct {
	Timestamp int64  `json:"timestamp"`
	Message   string `json:"message"`
}

func (c *Client) HuddleLog(ctx context.Context, uid string) ([]RunErrorEntry, error) {
	var entries []RunErrorEntry
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/log", nil, &entries, 4<<20, http.StatusOK)
	return entries, err
}
