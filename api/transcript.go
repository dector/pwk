package pwkapi

import (
	"context"
	"net/http"
)

type Transcript struct {
	Title   string            `json:"title"`
	Entries []TranscriptEntry `json:"entries"`
}

type TranscriptEntry struct {
	Role      string `json:"role"`
	Timestamp int64  `json:"timestamp"`
	Text      string `json:"text"`
	Tool      string `json:"tool"`
	CallID    string `json:"callId"`
	IsError   bool   `json:"isError"`
}

// Transcript returns the saved discussion and tool activity without opening a chat session.
func (c *Client) Transcript(ctx context.Context, uid string) (Transcript, error) {
	var transcript Transcript
	_, err := c.request(ctx, http.MethodGet, huddlePath(uid)+"/transcript", nil, &transcript, 8<<20, http.StatusOK)
	return transcript, err
}
