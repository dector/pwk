package engine

import "context"

type Message struct {
	ID      string `json:"id"`
	Role    string `json:"role"`
	Content string `json:"content"`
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

type Engine interface {
	Subscribe(context.Context, string, string) (*Subscription, error)
	Submit(context.Context, string, string, string, string) (string, error)
	Interrupt(context.Context, string, string, string) error
	Close() error
}

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }
