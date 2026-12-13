// Package pwkhistory defines PWK's bounded guest history projections.
package pwkhistory

import "context"

// Provider supplies PWK-specific reads from the application's existing worker.
type Provider interface {
	PWKHistory() Projections
}

// Projections reads the saved route without activating it. Preview is a fallback
// for entries too large to cross the bridge. SharedTranscript is filtered in
// the guest before it crosses the bridge.
type Projections struct {
	Preview          func(ctx context.Context, id, workspaceKey string) (Preview, error)
	SharedTranscript func(ctx context.Context, id, workspaceKey string) ([]TranscriptEntry, error)
}

type Excerpt struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type Preview struct {
	First       *Excerpt `json:"first,omitempty"`
	Last        *Excerpt `json:"last,omitempty"`
	HasMessages *bool    `json:"hasMessages,omitempty"`
}

// TranscriptEntry contains only the guest's allowed display fields.
type TranscriptEntry struct {
	Role      string `json:"role"`
	Timestamp int64  `json:"timestamp"`
	Text      string `json:"text"`
	Tool      string `json:"tool"`
	CallID    string `json:"callId"`
	IsError   bool   `json:"isError"`
}
