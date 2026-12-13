package durable

import (
	"encoding/json"
	"strconv"
)

type Message struct {
	ID             string     `json:"id"`
	ForkEntryID    string     `json:"forkEntryId,omitempty"`
	Role           string     `json:"role"`
	Content        string     `json:"content"`
	ToneChange     Tone       `json:"toneChange,omitempty"`
	Thinking       string     `json:"thinking,omitempty"`
	LatestActivity string     `json:"latestActivity,omitempty"`
	Timestamp      int64      `json:"timestamp,omitempty"`
	ToolCalls      []ToolCall `json:"toolCalls,omitempty"`
}

// ToolCall is a lightweight projection; result content is fetched separately.
type ToolCall struct {
	ID                 string          `json:"id"`
	Name               string          `json:"name"`
	Arguments          json.RawMessage `json:"arguments"`
	ArgumentsTruncated bool            `json:"argumentsTruncated,omitempty"`
	Status             string          `json:"status"`
	ResultEntryID      string          `json:"resultEntryId,omitempty"`
}

type ToolResult struct {
	EntryID string            `json:"entryId"`
	CallID  string            `json:"callId"`
	Name    string            `json:"name"`
	Content []json.RawMessage `json:"content"`
	IsError bool              `json:"isError"`
}

// ValidEntryID accepts canonical IDs that Durable can represent exactly in JavaScript.
func ValidEntryID(id string) bool {
	n, err := strconv.ParseUint(id, 10, 53)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == id
}

type ContextUsage struct {
	Tokens        int64 `json:"tokens"`
	ContextWindow int64 `json:"contextWindow"`
}

type SessionUsage struct {
	Input     int64  `json:"input"`
	Output    int64  `json:"output"`
	CacheRead *int64 `json:"cacheRead,omitempty"`
}

type RateLimitWindow struct {
	UsedPercent   float64 `json:"usedPercent"`
	WindowMinutes int     `json:"windowMinutes"`
	ResetAtUnix   int64   `json:"resetAtUnix,omitempty"`
}

type RateLimits struct {
	Model   string            `json:"model"`
	Windows []RateLimitWindow `json:"windows"`
}

type ModelThinkingLevels struct {
	Model  string   `json:"model"`
	Levels []string `json:"levels"`
}

type Tone string

func (t Tone) Valid() bool { return t == "raw" || t == "iterate" || t == "tell" }

// ToneTransition carries the caller's instruction, applied only when the tone changes.
type ToneTransition struct {
	Tone        Tone   `json:"tone"`
	Instruction string `json:"toneInstruction"`
}

type SubmissionReceipt struct {
	ID   string
	Tone Tone // Current active tone when the submission requested a tone, including replays.
}

type ModelRetry struct {
	Attempt       int   `json:"attempt"`
	MaxAttempts   int   `json:"maxAttempts"`
	RetryAtUnixMs int64 `json:"retryAtUnixMs,omitempty"`
}

type State struct {
	Queue                 *QueueSummary        `json:"queue,omitempty"`
	Tone                  Tone                 `json:"tone,omitempty"`
	FinishedReplyID       uint64               `json:"finishedReplyId,omitempty"`
	SteeringQueued        bool                 `json:"steeringQueued,omitempty"`
	Messages              []Message            `json:"messages"`
	Status                string               `json:"status"`
	Error                 string               `json:"error,omitempty"`
	ContinueFailureID     string               `json:"continueFailureId,omitempty"`
	Retry                 *ModelRetry          `json:"retry,omitempty"`
	UsageLimitResetAtUnix int64                `json:"usageLimitResetAtUnix,omitempty"`
	ContextUsage          *ContextUsage        `json:"contextUsage,omitempty"`
	SessionUsage          *SessionUsage        `json:"sessionUsage,omitempty"`
	RateLimits            *RateLimits          `json:"rateLimits,omitempty"`
	ThinkingLevels        *ModelThinkingLevels `json:"thinkingLevels,omitempty"`
}

// VersionedState holds a read-only conversation state and its revision.
type VersionedState struct {
	Revision uint64
	State    State
}

// Subscription atomically captures the initial snapshot and registers for updates.
// Updates coalesces full replacement states to the latest state. Done closes on
// engine shutdown or Cancel. Cancel only unsubscribes.
type Subscription struct {
	Snapshot VersionedState
	Updates  <-chan VersionedState
	Done     <-chan struct{}
	Cancel   func()
}

type Config struct {
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	BaseURL       string   `json:"base_url"`
	CWD           string   `json:"cwd"`
	ProjectName   string   `json:"project_name,omitempty"`
	ProjectUUID   string   `json:"project_uuid,omitempty"`
	DirectoryKey  string   `json:"directory_key,omitempty"`
	Tools         []string `json:"tools"`
	Skills        []string `json:"skills"`
	Mode          string   `json:"mode,omitempty"`
	SystemPrompt  string   `json:"system_prompt"`
	ThinkingLevel string   `json:"thinking_level"`
}

// WorkspaceKey selects shared V2 storage; an empty key selects legacy storage.
func (c Config) WorkspaceKey() string {
	if c.ProjectUUID != "" {
		return c.ProjectUUID
	}
	return c.DirectoryKey
}

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }
