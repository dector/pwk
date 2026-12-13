package huddles

import (
	"context"

	"github.com/dector/pwk/server/pkg/go-durable"
)

// Engine is the worker API used by the huddle handlers.
type Engine interface {
	Preview(context.Context, string) (durable.Config, error)
	Prepare(context.Context, string, durable.Config) error
	Release(context.Context, string, durable.Config) error
	Configure(context.Context, string, durable.Config, durable.Config) error
	Subscribe(context.Context, string, durable.Config) (*durable.Subscription, error)
	SubmitInput(context.Context, string, durable.Config, durable.InputDraft) (string, error)
	SubmitWithTone(context.Context, string, durable.Config, string, string, durable.ToneTransition) (durable.SubmissionReceipt, error)
	Steer(context.Context, string, durable.Config, string, string) (string, error)
	RunShell(context.Context, string, durable.Config, string, bool) (string, error)
	Interrupt(context.Context, string, durable.Config, string) error
	ToolResult(context.Context, string, durable.Config, string) (durable.ToolResult, error)
	HistoryPreview(context.Context, string) (durable.HistoryPreview, durable.State, error)
	WorkingHuddles() []string
	HuddleActivity() durable.HuddleActivity
	Close() error
}

type continueEngine interface {
	Continue(context.Context, string, durable.Config, string, string) (string, error)
}

type promptQueueEngine interface {
	RecallQueueItem(context.Context, string, string, string, int, string) (durable.QueueSummary, error)
	PromptQueue(context.Context, string, string, string, string, bool) (durable.QueueSummary, string, error)
	QueuePreviews(context.Context, string, string, int) ([]durable.QueuePreview, error)
	QueueItem(context.Context, string, string, string) (durable.QueueItem, error)
	ChangeQueueItem(context.Context, string, string, string, int, string, bool) (durable.QueueSummary, string, error)
}

// Project previews need only the saved route, not a model or runtime config.
type projectHistoryEngine interface {
	HistoryPreviewForProject(context.Context, string, string) (durable.HistoryPreview, durable.State, error)
}
