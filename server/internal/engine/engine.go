package engine

import "context"

type Message struct {
	ID        string `json:"id"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	Thinking  string `json:"thinking,omitempty"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

type State struct {
	Messages []Message `json:"messages"`
	Status   string    `json:"status"`
	Error    string    `json:"error,omitempty"`
}

type Frame struct {
	Type     string `json:"type"`
	Revision uint64 `json:"revision"`
	State    State  `json:"state"`
}

// Subscription atomically captures the initial snapshot and subsequent state.
// Frames coalesces full replacement updates to the latest state. Done signals
// engine shutdown; Cancel only unsubscribes.
type Subscription struct {
	Snapshot Frame
	Frames   <-chan Frame
	Done     <-chan struct{}
	Cancel   func()
}

type Config struct {
	Provider      string   `json:"provider"`
	Model         string   `json:"model"`
	BaseURL       string   `json:"base_url"`
	CWD           string   `json:"cwd"`
	Tools         []string `json:"tools"`
	Skills        []string `json:"skills"`
	SystemPrompt  string   `json:"system_prompt"`
	ThinkingLevel string   `json:"thinking_level"`
}

type Engine interface {
	Preview(context.Context, string) (Config, error)
	Prepare(context.Context, string, Config) error
	Release(context.Context, string, Config) error
	Configure(context.Context, string, Config, Config) error
	Subscribe(context.Context, string, Config) (*Subscription, error)
	Submit(context.Context, string, Config, string, string) (string, error)
	Interrupt(context.Context, string, Config, string) error
	Close() error
}

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }
