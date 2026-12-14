package pwkapi

import "time"

type HuddleConfig struct {
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	BaseURL       string   `json:"base_url"`
	CWD           string   `json:"cwd"`
	ProjectName   string   `json:"project_name"`
	ProjectUUID   string   `json:"project_uuid"`
	DirectoryKey  string   `json:"directory_key,omitempty"`
	Tools         []string `json:"tools"`
	Skills        []string `json:"skills"`
	Mode          string   `json:"mode"`
	SystemPrompt  string   `json:"system_prompt"`
	ThinkingLevel string   `json:"thinking_level"`
}

// WorkspaceKey is empty for legacy huddles. A directory key is not a UUID.
func (c *HuddleConfig) WorkspaceKey() string {
	if c == nil {
		return ""
	}
	if c.ProjectUUID != "" {
		return c.ProjectUUID
	}
	return c.DirectoryKey
}

type SystemNotice struct {
	ID        string    `json:"id"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type Huddle struct {
	UID            string         `json:"uid"`
	Title          string         `json:"title"`
	CWD            string         `json:"cwd"`
	Lifecycle      string         `json:"lifecycle"`
	Completed      bool           `json:"completed"`
	ParentUID      string         `json:"parent_uid"`
	ChainID        string         `json:"chain_id,omitempty"`
	ForkSourceUID  string         `json:"fork_source_uid,omitempty"`
	ForkEntryID    string         `json:"fork_entry_id,omitempty"`
	ChildCount     int            `json:"child_count"`
	Archived       bool           `json:"archived"`
	Headless       bool           `json:"headless"`
	NeedsAttention bool           `json:"needs_attention"`
	Config         *HuddleConfig  `json:"config"`
	ProjectWarning string         `json:"project_warning"`
	Notices        []SystemNotice `json:"notices"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
}

type CreateHuddleRequest struct {
	CWD           string `json:"cwd"`
	Title         string `json:"title"`
	Preset        string `json:"preset,omitempty"`
	ParentUID     string `json:"parent_uid,omitempty"`
	Headless      bool   `json:"headless,omitempty"`
	Model         string `json:"model,omitempty"`
	ThinkingLevel string `json:"thinking_level,omitempty"`
}

type ForkRequest struct {
	EntryID   string `json:"entryId"`
	Role      string `json:"role"`
	RequestID string `json:"requestId"`
}

type HistoryExcerpt struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

type HistoryActivity struct {
	Thinking string    `json:"thinking"`
	ToolCall *ToolCall `json:"toolCall"`
}

type HistoryPreview struct {
	First       *HistoryExcerpt  `json:"first"`
	Last        *HistoryExcerpt  `json:"last"`
	Activity    *HistoryActivity `json:"activity"`
	HasMessages *bool            `json:"hasMessages"`
	Commit      string           `json:"commit"`
}

type DraftVersion struct {
	Text     string `json:"text"`
	Revision int64  `json:"revision"`
}

type QueuePreview struct {
	AutoSend bool   `json:"autoSend,omitempty"`
	ID       string `json:"id"`
	Preview  string `json:"preview"`
	Version  int    `json:"version"`
}

type QueueItem struct {
	Content string `json:"content"`
	Version int    `json:"version"`
}

type GitStats struct {
	Added   int              `json:"added"`
	Removed int              `json:"removed"`
	Ahead   *int             `json:"ahead"`
	Behind  *int             `json:"behind"`
	Sidebar *GitSidebarStats `json:"sidebar"`
}

type GitSidebarStats struct {
	Branch   string `json:"branch"`
	Added    int    `json:"added"`
	Removed  int    `json:"removed"`
	Modified int    `json:"modified"`
}

type ToolResult struct {
	EntryID string `json:"entryId"`
	CallID  string `json:"callId"`
	Name    string `json:"name"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

// ArchivedFilter controls which archived huddles are listed. The zero value
// leaves the server's default filter in place.
type ArchivedFilter string

const (
	ArchivedOnly ArchivedFilter = "true"
	ArchivedAll  ArchivedFilter = "all"
)

type ListHuddlesOptions struct {
	ParentUID string
	TopLevel  bool
	Archived  ArchivedFilter
	Completed bool
}

type WorkingHuddles struct {
	Working         []string       `json:"working"`
	Failed          []string       `json:"failed"`
	Attention       []string       `json:"needs_attention"`
	Queues          map[string]int `json:"queue_counts"`
	Children        map[string]int `json:"child_counts"`
	RunningChildren map[string]int `json:"child_running_counts"`
}

type PutDraftRequest struct {
	Text         string `json:"text"`
	BaseRevision int64  `json:"base_revision"`
}
