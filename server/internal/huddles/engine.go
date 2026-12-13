package huddles

import (
	"context"

	"github.com/dector/pwk/server/pkg/go-durable"
)

// Engine is the worker API used by the huddle handlers.
type Engine interface {
	Preview(context.Context, string) (pidur.Config, error)
	Prepare(context.Context, string, pidur.Config) error
	Release(context.Context, string, pidur.Config) error
	Configure(context.Context, string, pidur.Config, pidur.Config) error
	Subscribe(context.Context, string, pidur.Config) (*pidur.Subscription, error)
	Submit(context.Context, string, pidur.Config, string, string) (string, error)
	SubmitWithTone(context.Context, string, pidur.Config, string, string, pidur.ToneTransition) (pidur.SubmissionReceipt, error)
	Steer(context.Context, string, pidur.Config, string, string) (string, error)
	RunShell(context.Context, string, pidur.Config, string, bool) (string, error)
	Interrupt(context.Context, string, pidur.Config, string) error
	ToolResult(context.Context, string, pidur.Config, string) (pidur.ToolResult, error)
	HistoryPreview(context.Context, string) (pidur.HistoryPreview, error)
	WorkingHuddles() []string
	HuddleActivity() pidur.HuddleActivity
	Close() error
}

type continueEngine interface {
	Continue(context.Context, string, pidur.Config, string, string) (string, error)
}

type promptQueueEngine interface {
	RecallQueueItem(context.Context, string, string, string, int, string) (pidur.QueueSummary, error)
	PromptQueue(context.Context, string, string, string, string, bool) (pidur.QueueSummary, string, error)
	QueuePreviews(context.Context, string, string, int) ([]pidur.QueuePreview, error)
	QueueItem(context.Context, string, string, string) (pidur.QueueItem, error)
	ChangeQueueItem(context.Context, string, string, string, int, string, bool) (pidur.QueueSummary, string, error)
}

// Project previews need only the saved route, not a model or runtime config.
type projectHistoryEngine interface {
	HistoryPreviewForProject(context.Context, string, string) (pidur.HistoryPreview, error)
}
