package huddles

import (
	"context"

	durable "github.com/dector/pwk/server/internal/pwkengine"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

// Engine is the worker API used by the huddle handlers.
type Engine interface {
	Preview(context.Context, string) (durable.Config, error)
	Prepare(context.Context, string, durable.Config) error
	Release(context.Context, string, durable.Config) error
	Configure(context.Context, string, durable.Config, durable.Config) error
	Subscribe(context.Context, string, durable.Config) (*durable.Subscription, error)
	OpenConversation(context.Context, string, durable.Config) (*durable.Conversation, error)
	RunShell(context.Context, string, durable.Config, string, bool) (string, error)
	Interrupt(context.Context, string, durable.Config, string) error
	ToolResult(context.Context, string, durable.Config, string) (durable.ToolResult, error)
	LiveRunStatuses() map[string]string
	Close() error
}

type continueEngine interface {
	Continue(context.Context, string, durable.Config, string, string) (string, error)
}

type pwkPolicyEngine interface {
	PWKPolicy() pwkpolicy.Operations[durable.Config]
}

func policyOperations(engine Engine) pwkpolicy.Operations[durable.Config] {
	if engine, ok := engine.(pwkPolicyEngine); ok {
		return engine.PWKPolicy()
	}
	return pwkpolicy.Operations[durable.Config]{}
}
