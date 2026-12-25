// Package pwkengine is PWK's adapter to the live Durable runtime.
package pwkengine

import (
	"context"

	core "github.com/dector/pwk/server/internal/durableruntime"
	"github.com/dector/pwk/server/internal/pwkhistory"
	"github.com/dector/pwk/server/internal/pwkpolicy"
)

// Worker binds PWK storage routing, policy and compatibility operations to the
// same live engine that serves the ordinary Go API.
type Worker struct{ *core.Worker }

type (
	Config           = core.Config
	SkillSelection   = core.SkillSelection
	ProviderConfig   = core.ProviderConfig
	RecoveryRequest  = core.RecoveryRequest
	RecoveryResolver = core.RecoveryResolver
	DelegationResult = core.DelegationResult
	Conversation     = core.Conversation
	InputDraft       = core.InputDraft
	SubmissionID     = core.SubmissionID
	State            = core.State
	VersionedState   = core.VersionedState
	ContextUsage     = core.ContextUsage
	SessionUsage     = core.SessionUsage
	Subscription     = core.Subscription
	Message          = core.Message
	ToolCall         = core.ToolCall
	ToolResult       = core.ToolResult
	EntryCursor      = core.EntryCursor
	EntryPage        = core.EntryPage
	EntryQuery       = core.EntryQuery
	EntryReader      = core.EntryReader
	EntryRecord      = core.EntryRecord
	Error            = core.Error
)

const (
	RejectWhenBusy = core.RejectWhenBusy
	SteerWhenBusy  = core.SteerWhenBusy
	RejectWhenIdle = core.RejectWhenIdle
)

func Open(ctx context.Context, dataDir string, provider ProviderConfig) (*Worker, error) {
	engine, err := core.OpenEmbedded(ctx, dataDir, provider)
	if err != nil {
		return nil, err
	}
	return &Worker{engine}, nil
}

// OpenBundle is the source-development override; ordinary consumers use the embedded engine.
func OpenBundle(ctx context.Context, bundlePath, dataDir string, provider ProviderConfig) (*Worker, error) {
	engine, err := core.NewMoeWorker(ctx, bundlePath, dataDir, provider)
	if err != nil {
		return nil, err
	}
	return &Worker{engine}, nil
}

func (w *Worker) PWKPolicy() pwkpolicy.Operations[Config] { return core.BindPolicy(w.Worker) }
func (w *Worker) PWKHistory() pwkhistory.Projections      { return core.BindHistory(w.Worker) }

func PWKState(state State) pwkpolicy.LiveState { return core.PWKState(state) }
func ValidEntryID(id string) bool              { return core.ValidEntryID(id) }

func SubmitHandoff(ctx context.Context, c *Conversation, draft InputDraft) (core.Submission, error) {
	return core.SubmitHandoff(ctx, c, draft)
}
